// Added by the mouse9527/multica fork: a suspended account cannot sign in
// with a password or through OpenID Connect.

package handler

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/auth"
	"github.com/multica-ai/multica/server/internal/maintenance"
	"github.com/multica-ai/multica/server/internal/testutil"
)

// forkSuspend suspends the account the way an operator does.
func forkSuspend(t *testing.T, userID string) {
	t.Helper()
	if _, err := testHandler.SuspendAccount(t.Context(), maintenance.AccountRequest{UserID: userID, Actor: "operator", Reason: "test"}); err != nil {
		t.Fatal(err)
	}
}

func forkUnsuspend(t *testing.T, userID string) {
	t.Helper()
	if _, err := testHandler.UnsuspendAccount(t.Context(), maintenance.AccountRequest{UserID: userID, Actor: "operator", Reason: "test"}); err != nil {
		t.Fatal(err)
	}
}

func wantOIDCSuspended(t *testing.T, resp *testutil.Response) {
	t.Helper()
	if got := resp.Want(http.StatusForbidden).Map()["code"]; got != googleLoginCodeAccountDisabled {
		t.Fatalf("code = %v, want %s", got, googleLoginCodeAccountDisabled)
	}
	if hasAuthCookie(resp) {
		t.Fatal("a suspended account got a session cookie")
	}
}

func TestPasswordLoginRefusesSuspendedAccount(t *testing.T) {
	s := newPasswordTestServer(t)
	userID, email := pwTestUser(t, "suspended")
	if err := s.svc.SetPassword(context.Background(), parseUUID(userID), "", pwTestPassword); err != nil {
		t.Fatal(err)
	}
	signIn := func(password string) *testutil.Response {
		return testutil.Call(t, s.router.ServeHTTP, testutil.JSONRequest(http.MethodPost, "/auth/password-login",
			PasswordLoginRequest{Email: email, Password: password}))
	}
	wantSessionFor(t, signIn(pwTestPassword), userID)

	forkSuspend(t, userID)
	refused := signIn(pwTestPassword).Want(http.StatusForbidden)
	if body := refused.Body.String(); !strings.Contains(body, auth.AccountSuspendedError) || strings.Contains(body, `"token"`) {
		t.Fatalf("suspended sign-in = %s", body)
	}
	if hasAuthCookie(refused) {
		t.Fatal("a suspended account got a session cookie")
	}
	// Only the right password learns that the account is suspended.
	if body := signIn(pwWrongPassword).Want(http.StatusUnauthorized).Body.String(); !strings.Contains(body, passwordCodeInvalidCredentials) {
		t.Fatalf("wrong password = %s", body)
	}

	forkUnsuspend(t, userID)
	wantSessionFor(t, signIn(pwTestPassword), userID)
}

// With two-step verification on, a suspended account is refused at the
// password and never gets a challenge.
func TestPasswordLoginSuspendedAccountGetsNoChallenge(t *testing.T) {
	_, userID, _, _, _, signIn := newPasswordTwoFactorUser(t)
	wantSecondFactorChallenge(t, signIn())
	challenges := func() int {
		return dbfx.Count(t, `SELECT count(*) FROM auth_login_challenge WHERE user_id = $1`, userID)
	}
	before := challenges()

	forkSuspend(t, userID)
	refused := signIn().Want(http.StatusForbidden)
	if !strings.Contains(refused.Body.String(), auth.AccountSuspendedError) || hasAuthCookie(refused) {
		t.Fatalf("suspended sign-in = %s, cookie %t", refused.Body, hasAuthCookie(refused))
	}
	if after := challenges(); after != before {
		t.Fatalf("challenges went from %d to %d", before, after)
	}

	forkUnsuspend(t, userID)
	wantSecondFactorChallenge(t, signIn())
}
