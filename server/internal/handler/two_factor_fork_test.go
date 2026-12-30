// Added by the mouse9527/multica fork: password sign-ins ask for the second
// factor, OpenID Connect sign-ins do not.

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

// newPasswordTwoFactorUser creates an account that has a password and
// two-step verification on. signIn signs it in with that password.
func newPasswordTwoFactorUser(t *testing.T) (s *passwordTestServer, userID, email, secret string, recoveryCodes []string, signIn func() *testutil.Response) {
	t.Helper()
	enableTwoFactor(t)
	outbox := captureAccountEmails(t)
	s = newPasswordTestServer(t)
	userID, email = newTwoFactorUser(t)
	dbfx.Cleanup(t, `DELETE FROM user_credential WHERE user_id = $1`, userID)
	if err := s.svc.SetPassword(context.Background(), parseUUID(userID), "", pwTestPassword); err != nil {
		t.Fatal(err)
	}
	secret, recoveryCodes = enrollTwoFactor(t, outbox, userID)
	signIn = func() *testutil.Response {
		return testutil.Call(t, s.router.ServeHTTP, testutil.JSONRequest(http.MethodPost, "/auth/password-login",
			PasswordLoginRequest{Email: email, Password: pwTestPassword}))
	}
	return s, userID, email, secret, recoveryCodes, signIn
}

// wantSessionFor checks that resp signed userID in: a token and the cookie.
func wantSessionFor(t *testing.T, resp *testutil.Response, userID string) {
	t.Helper()
	var login LoginResponse
	resp.Want(http.StatusOK).JSON(&login)
	if login.Token == "" || login.User.ID != userID || !hasAuthCookie(resp) {
		t.Fatalf("token present %t, cookie %t, user %+v", login.Token != "", hasAuthCookie(resp), login.User)
	}
}

func TestPasswordLoginRequiresSecondFactor(t *testing.T) {
	s, userID, email, secret, recoveryCodes, signIn := newPasswordTwoFactorUser(t)

	// A wrong password must not tell that the account has a second factor.
	wrong := s.login(email, pwWrongPassword)
	if wrong.Code != http.StatusUnauthorized || !strings.Contains(wrong.Body.String(), passwordCodeInvalidCredentials) {
		t.Fatalf("wrong password: %d %s", wrong.Code, wrong.Body)
	}

	challenge := wantSecondFactorChallenge(t, signIn())
	completeSignIn(t, challenge, twoFactorMethodTOTP, "000000x").WantOneOf(http.StatusBadRequest, http.StatusUnauthorized)
	wantSessionFor(t, completeSignIn(t, challenge, twoFactorMethodTOTP, freshTOTP(t, userID, secret)), userID)
	wantSessionFor(t, completeSignIn(t, wantSecondFactorChallenge(t, signIn()), twoFactorMethodRecoveryCode, recoveryCodes[0]), userID)

	t.Run("switched off", func(t *testing.T) {
		withFeatureFlag(t, testHandler, featureflags.TwoFactorAuth, false)
		wantSessionFor(t, signIn(), userID)
	})
	if _, err := twofactor.Remove(context.Background(), testHandler.Queries, parseUUID(userID)); err != nil {
		t.Fatal(err)
	}
	wantSessionFor(t, signIn(), userID)
}

// The identity provider is trusted to do its own multi-factor check, so an
// OpenID Connect sign-in gives a session at once. The same account's other
// sign-ins must keep asking, before and after it.
func TestOIDCSignInSkipsSecondFactor(t *testing.T) {
	_, userID, email, _, _, passwordSignIn := newPasswordTwoFactorUser(t)
	prev := testHandler.OIDCAuth
	t.Cleanup(func() { testHandler.OIDCAuth = prev })
	r, idp := oidcRoutesOn(t, testHandler)
	idp.Set(func(s *oidctest.Server) { s.Email = email })

	wantSecondFactorChallenge(t, passwordSignIn())

	// The first sign-in binds the identity, the second one uses the binding.
	wantSessionFor(t, oidcSignIn(t, r, idp, ""), userID)
	if got := oidcBoundUser(t, idp); got != userID {
		t.Fatalf("identity bound to %q, want %q", got, userID)
	}
	wantSessionFor(t, oidcSignIn(t, r, idp, ""), userID)

	wantSecondFactorChallenge(t, passwordSignIn())
	startSignIn(t, email)
}
