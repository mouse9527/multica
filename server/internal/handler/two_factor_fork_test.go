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

// checkForkSignInSecondFactor runs a fork sign-in for an account that has
// two-step verification on: the first factor alone must give no session, the
// second must complete it, and without two-step verification, or with the
// switch off, the sign-in must work as before.
func checkForkSignInSecondFactor(t *testing.T, userID, secret string, recoveryCodes []string, signIn func() *testutil.Response) {
	t.Helper()

	// wantSecondFactorChallenge fails on a token or any cookie.
	challenge := wantSecondFactorChallenge(t, signIn())
	completeSignIn(t, challenge, twoFactorMethodTOTP, "000000x").WantOneOf(http.StatusBadRequest, http.StatusUnauthorized)
	var login LoginResponse
	resp := completeSignIn(t, challenge, twoFactorMethodTOTP, freshTOTP(t, userID, secret)).Want(http.StatusOK).JSON(&login)
	if login.Token == "" || login.User.ID != userID || !hasAuthCookie(resp) {
		t.Fatalf("second step = token present %t, cookie %t, user %+v", login.Token != "", hasAuthCookie(resp), login.User)
	}
	completeSignIn(t, wantSecondFactorChallenge(t, signIn()), twoFactorMethodRecoveryCode, recoveryCodes[0]).Want(http.StatusOK)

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
