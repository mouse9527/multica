// Added by the mouse9527/multica fork: password and OpenID Connect sign-ins
// ask for the second factor.

package handler

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/internal/oidcauth/oidctest"
	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/internal/twofactor"
)

// wantForkSecondFactorChallenge is upstream's wantSecondFactorChallenge for a
// sign-in that may clear a cookie of its own: an OpenID Connect exchange always
// drops its one-time transaction cookie. No cookie may carry a value.
func wantForkSecondFactorChallenge(t *testing.T, resp *testutil.Response) string {
	t.Helper()
	body := resp.Want(http.StatusForbidden).Map()
	if body["code"] != twoFactorRequiredCode {
		t.Fatalf("first factor response = %v, want %s", body, twoFactorRequiredCode)
	}
	if _, has := body["token"]; has {
		t.Fatal("the first factor must not return a token when a second factor is required")
	}
	for _, c := range resp.Result().Cookies() {
		if c.Value != "" {
			t.Fatalf("the first factor must not set cookies when a second factor is required, got %s", c.Name)
		}
	}
	challenge, _ := body["challenge"].(string)
	if challenge == "" {
		t.Fatalf("first factor response has no challenge: %v", body)
	}
	return challenge
}

// checkForkSignInSecondFactor runs a fork sign-in for an account that has
// two-step verification on: the first factor alone must give no session, the
// second must complete it, and without two-step verification, or with the
// switch off, the sign-in must work as before.
func checkForkSignInSecondFactor(t *testing.T, userID, secret string, recoveryCodes []string, signIn func() *testutil.Response) {
	t.Helper()

	challenge := wantForkSecondFactorChallenge(t, signIn())
	completeSignIn(t, challenge, twoFactorMethodTOTP, "000000x").WantOneOf(http.StatusBadRequest, http.StatusUnauthorized)
	var login LoginResponse
	resp := completeSignIn(t, challenge, twoFactorMethodTOTP, freshTOTP(t, userID, secret)).Want(http.StatusOK).JSON(&login)
	if login.Token == "" || login.User.ID != userID || !hasAuthCookie(resp) {
		t.Fatalf("second step = token present %t, cookie %t, user %+v", login.Token != "", hasAuthCookie(resp), login.User)
	}
	completeSignIn(t, wantForkSecondFactorChallenge(t, signIn()), twoFactorMethodRecoveryCode, recoveryCodes[0]).Want(http.StatusOK)

	wantSignedIn := func(when string) {
		t.Helper()
		var out LoginResponse
		resp := signIn().Want(http.StatusOK).JSON(&out)
		if out.Token == "" || out.User.ID != userID || !hasAuthCookie(resp) {
			t.Fatalf("%s: token present %t, cookie %t, user %+v", when, out.Token != "", hasAuthCookie(resp), out.User)
		}
	}
	t.Run("switched off", func(t *testing.T) {
		withFeatureFlag(t, testHandler, featureflags.TwoFactorAuth, false)
		wantSignedIn("switch off")
	})
	if _, err := twofactor.Remove(context.Background(), testHandler.Queries, parseUUID(userID)); err != nil {
		t.Fatal(err)
	}
	wantSignedIn("account without two-step verification")
}

func TestPasswordLoginRequiresSecondFactor(t *testing.T) {
	enableTwoFactor(t)
	outbox := captureAccountEmails(t)
	s := newPasswordTestServer(t)
	userID, email := newTwoFactorUser(t)
	dbfx.Cleanup(t, `DELETE FROM user_credential WHERE user_id = $1`, userID)
	if err := s.svc.SetPassword(context.Background(), parseUUID(userID), "", pwTestPassword); err != nil {
		t.Fatal(err)
	}
	secret, recoveryCodes := enrollTwoFactor(t, outbox, userID)

	// A wrong password must not tell that the account has a second factor.
	wrong := s.login(email, pwWrongPassword)
	if wrong.Code != http.StatusUnauthorized || !strings.Contains(wrong.Body.String(), passwordCodeInvalidCredentials) {
		t.Fatalf("wrong password: %d %s", wrong.Code, wrong.Body)
	}

	checkForkSignInSecondFactor(t, userID, secret, recoveryCodes, func() *testutil.Response {
		return testutil.Call(t, s.router.ServeHTTP, testutil.JSONRequest(http.MethodPost, "/auth/password-login",
			PasswordLoginRequest{Email: email, Password: pwTestPassword}))
	})
}

func TestOIDCSignInRequiresSecondFactor(t *testing.T) {
	enableTwoFactor(t)
	outbox := captureAccountEmails(t)
	userID, email := newTwoFactorUser(t)
	secret, recoveryCodes := enrollTwoFactor(t, outbox, userID)
	prev := testHandler.OIDCAuth
	t.Cleanup(func() { testHandler.OIDCAuth = prev })
	r, idp := oidcRoutesOn(t, testHandler)
	idp.Set(func(s *oidctest.Server) { s.Email = email })

	checkForkSignInSecondFactor(t, userID, secret, recoveryCodes, func() *testutil.Response {
		return oidcSignIn(t, r, idp, "")
	})
	if got := oidcBoundUser(t, idp); got != userID {
		t.Fatalf("identity bound to %q, want %q", got, userID)
	}
}
