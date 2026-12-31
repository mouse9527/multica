// Added by the mouse9527/multica fork: the daily limit on sending sign-in codes
// and the lockout after wrong ones hold together, whatever address the client
// has, and leave the fork's password and OpenID Connect sign-ins alone.

package handler

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/multica-ai/multica/server/internal/oidcauth/oidctest"
	"github.com/multica-ai/multica/server/internal/testutil"
)

// forkCodeSignIn is a user signing in with emailed codes.
type forkCodeSignIn struct {
	codeRequest
	userID string
}

func newForkCodeSignIn(t *testing.T, email string) forkCodeSignIn {
	t.Helper()
	t.Setenv(devVerificationCodeEnv, "")
	userID := dbfx.User(t, "Code Limits Test", email)
	dbfx.Cleanup(t, `DELETE FROM verification_code_lockout WHERE email = $1`, email)
	return forkCodeSignIn{codeRequest: newLoginCodeRequest(t, email), userID: userID}
}

func forkCodeLimitsEmail() string {
	return "code-limits-" + uuid.NewString()[:8] + "@example.test"
}

func (c forkCodeSignIn) verify(t *testing.T, code string) *testutil.Response {
	t.Helper()
	return testutil.Call(t, testHandler.VerifyCode, testutil.JSONRequest(http.MethodPost, "/auth/verify-code",
		map[string]string{"email": c.email, "code": code}))
}

// guessWrong uses up the five attempts of the last code sent.
func (c forkCodeSignIn) guessWrong(t *testing.T) {
	t.Helper()
	wrong := "000000"
	if lastSentVerificationCode(t, c.email) == wrong {
		wrong = "111111"
	}
	for range 5 {
		c.verify(t, wrong).Want(http.StatusBadRequest)
	}
}

func (c forkCodeSignIn) wantSentCount(t *testing.T, want int) {
	t.Helper()
	if n := dbfx.Count(t, `SELECT COALESCE(sum(sent_count), 0) FROM verification_code_send WHERE email = $1 AND purpose = $2`, c.email, c.purpose); n != want {
		t.Fatalf("codes counted = %d, want %d", n, want)
	}
}

// reachDailyLimit sends codes until the daily limit and leaves the last one
// usable.
func (c forkCodeSignIn) reachDailyLimit(t *testing.T) {
	t.Helper()
	for i := range verificationCodeDailyLimit {
		if i > 0 {
			c.letTimePass(t, verificationCodeSendInterval)
		}
		c.send().Want(http.StatusOK)
	}
	wantRetryAfter(t, c.send(), verificationCodeSlowSendInterval)
}

func TestForkDailyLimitIgnoresClientAddress(t *testing.T) {
	c := newForkCodeSignIn(t, forkCodeLimitsEmail())
	client := 0
	sendFromNewAddress := func() *testutil.Response {
		client++
		ip := fmt.Sprintf("203.0.113.%d", client)
		req := testutil.WithHeaders(testutil.JSONRequest(http.MethodPost, "/auth/send-code", map[string]string{"email": c.email}),
			"X-Forwarded-For", ip, "X-Real-IP", ip)
		req.RemoteAddr = ip + ":1234"
		return testutil.Call(t, testHandler.SendCode, req)
	}
	for i := range verificationCodeDailyLimit {
		if i > 0 {
			c.letTimePass(t, verificationCodeSendInterval)
		}
		sendFromNewAddress().Want(http.StatusOK)
	}
	// Waiting out the usual minute does not help either.
	for range 3 {
		wantRetryAfter(t, sendFromNewAddress(), verificationCodeSlowSendInterval)
		c.letTimePass(t, verificationCodeSendInterval)
	}
	if n := c.emails(); n != verificationCodeDailyLimit {
		t.Fatalf("emails sent = %d, want %d", n, verificationCodeDailyLimit)
	}
}

func TestForkSignInBelowDailyLimit(t *testing.T) {
	c := newForkCodeSignIn(t, forkCodeLimitsEmail())
	for range verificationCodeDailyLimit - 2 {
		c.send().Want(http.StatusOK)
		c.letTimePass(t, verificationCodeSendInterval)
	}
	c.send().Want(http.StatusOK)
	wantSessionFor(t, c.redeem(), c.userID)
}

// The lockout starts first, and the daily limit is reached during it.
func TestForkLockoutAndDailyLimitHoldTogether(t *testing.T) {
	c := newForkCodeSignIn(t, forkCodeLimitsEmail())
	c.send().Want(http.StatusOK)
	c.guessWrong(t)
	c.letTimePass(t, verificationCodeSendInterval)
	c.send().Want(http.StatusOK)
	c.guessWrong(t)
	c.verify(t, lastSentVerificationCode(t, c.email)).Want(http.StatusTooManyRequests)
	// Wrong codes do not start the daily count over.
	c.wantSentCount(t, 2)

	// Codes sent during the lockout count, and do not lift it.
	for range verificationCodeDailyLimit - 2 {
		c.letTimePass(t, verificationCodeSendInterval)
		c.send().Want(http.StatusOK)
		c.verify(t, lastSentVerificationCode(t, c.email)).Want(http.StatusTooManyRequests)
	}
	wantRetryAfter(t, c.send(), verificationCodeSlowSendInterval)

	// The end of the lockout does not lift the daily limit.
	dbfx.Exec(t, `UPDATE verification_code_lockout SET locked_until = now() - interval '1 second' WHERE email = $1`, c.email)
	wantRetryAfter(t, c.send(), verificationCodeSlowSendInterval)
	c.wantSentCount(t, verificationCodeDailyLimit)

	// The last code sent still signs in, and that lifts both.
	wantSessionFor(t, c.redeem(), c.userID)
	c.wantSentCount(t, 0)
	if n := dbfx.Count(t, `SELECT count(*) FROM verification_code_lockout WHERE email = $1`, c.email); n != 0 {
		t.Fatalf("lockouts = %d, want 0", n)
	}
	c.send().Want(http.StatusOK)
}

// Past the daily limit wrong codes still lock the address.
func TestForkLockoutPastDailyLimit(t *testing.T) {
	c := newForkCodeSignIn(t, forkCodeLimitsEmail())
	c.reachDailyLimit(t)
	c.guessWrong(t)
	c.letTimePass(t, verificationCodeSlowSendInterval)
	c.send().Want(http.StatusOK)
	c.guessWrong(t)
	c.verify(t, lastSentVerificationCode(t, c.email)).Want(http.StatusTooManyRequests)
	wantRetryAfter(t, c.send(), verificationCodeSlowSendInterval)
}

// Someone else using up an address's codes and locking it does not keep its
// owner from the other sign-ins, and those do not start the count over.
func TestForkOtherSignInsIgnoreCodeLimits(t *testing.T) {
	c := newForkCodeSignIn(t, forkCodeLimitsEmail())
	passwords := newPasswordTestServer(t)
	dbfx.Cleanup(t, `DELETE FROM user_credential WHERE user_id = $1`, c.userID)
	if err := passwords.svc.SetPassword(t.Context(), parseUUID(c.userID), "", pwTestPassword); err != nil {
		t.Fatal(err)
	}
	oidcRouter, idp := oidcRoutes(t, Config{AllowSignup: false})
	idp.Set(func(s *oidctest.Server) { s.Email = c.email })

	c.reachDailyLimit(t)
	dbfx.Exec(t, `INSERT INTO verification_code_lockout (email, consecutive_failures, locked_until, updated_at) VALUES ($1, 10, now() + interval '15 minutes', now())`, c.email)
	c.verify(t, lastSentVerificationCode(t, c.email)).Want(http.StatusTooManyRequests)

	wantSessionFor(t, testutil.Call(t, passwords.router.ServeHTTP, testutil.JSONRequest(http.MethodPost, "/auth/password-login",
		PasswordLoginRequest{Email: c.email, Password: pwTestPassword})), c.userID)
	wantSessionFor(t, oidcSignIn(t, oidcRouter, idp, ""), c.userID)

	c.wantSentCount(t, verificationCodeDailyLimit)
	wantRetryAfter(t, c.send(), verificationCodeSlowSendInterval)
	c.verify(t, lastSentVerificationCode(t, c.email)).Want(http.StatusTooManyRequests)
}
