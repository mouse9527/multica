// Added by the mouse9527/multica fork: generic OpenID Connect web sign-in (M-881).
// Modified for the mouse9527/multica fork: accounts bound to the provider's user id (M-891).

package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/multica-ai/multica/server/internal/auth"
	"github.com/multica-ai/multica/server/internal/oidcauth"
	"github.com/multica-ai/multica/server/internal/oidcauth/oidctest"
	"github.com/multica-ai/multica/server/internal/testutil"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

const oidcTestRedirect = "http://localhost:3000/login/oidc"

func passThrough(next http.Handler) http.Handler { return next }

// oidcRoutes mounts the OIDC routes of a handler with the given signup
// policy against a fresh fake provider. The provider gets a subject no other
// test uses, and the bindings made under its issuer go when the test ends.
func oidcRoutes(t *testing.T, cfg Config) (chi.Router, *oidctest.Server) {
	t.Helper()
	return oidcRoutesOn(t, newOIDCTestHandler(cfg))
}

// oidcRoutesOn is oidcRoutes on a handler the test already has.
func oidcRoutesOn(t *testing.T, h *Handler) (chi.Router, *oidctest.Server) {
	t.Helper()
	idp := oidctest.New(t)
	provider, err := oidcauth.New(context.Background(), oidcauth.Config{
		Issuer:       idp.URL,
		ClientID:     oidctest.ClientID,
		ClientSecret: oidctest.ClientSecret,
		RedirectURI:  oidcTestRedirect,
		Scopes:       []string{"openid", "email", "profile"},
		ButtonLabel:  "Authentik",
		// The fake provider listens on plain http on a loopback address.
		AllowLoopbackHTTP: true,
	}, auth.JWTSecret(), idp.Client())
	if err != nil {
		t.Fatal(err)
	}
	idp.Set(func(s *oidctest.Server) { s.Subject = oidcTestSubject("subject") })
	dbfx.Cleanup(t, `DELETE FROM user_oidc_identity WHERE issuer = $1`, idp.URL)
	r := chi.NewRouter()
	h.mountOIDCAuth(r, provider, passThrough)
	return r, idp
}

// newOIDCTestHandler is a handler with the given signup policy on the test
// database.
func newOIDCTestHandler(cfg Config) *Handler {
	h := newTestHandler(cfg)
	h.Queries = testHandler.Queries
	h.DB = testHandler.DB
	h.TxStarter = testHandler.TxStarter
	return h
}

// oidcSignIn runs start → provider → exchange the way the browser and the
// /login/oidc page do. state overrides the state posted back when not empty.
func oidcSignIn(t *testing.T, r chi.Router, idp *oidctest.Server, state string) *testutil.Response {
	t.Helper()
	start := httptest.NewRecorder()
	r.ServeHTTP(start, httptest.NewRequest(http.MethodGet, "/auth/oidc/start", nil))
	if start.Code != http.StatusFound {
		t.Fatalf("start: status %d: %s", start.Code, start.Body.String())
	}
	if cc := start.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("start: Cache-Control = %q", cc)
	}
	var tx *http.Cookie
	for _, c := range start.Result().Cookies() {
		if c.Name == oidcauth.TransactionCookieName {
			tx = c
		}
	}
	if tx == nil {
		t.Fatal("start set no transaction cookie")
	}
	code, gotState := idp.Authorize(t, start.Header().Get("Location"))
	if state == "" {
		state = gotState
	}
	req := testutil.JSONRequest(http.MethodPost, "/auth/oidc/exchange", map[string]string{"code": code, "state": state})
	req.AddCookie(tx)
	return testutil.Call(t, r.ServeHTTP, req)
}

func hasAuthCookie(resp *testutil.Response) bool {
	for _, c := range resp.Result().Cookies() {
		if c.Name == auth.AuthCookieName && c.Value != "" {
			return true
		}
	}
	return false
}

func oidcTestEmail(label string) string {
	return fmt.Sprintf("oidc-%s-%d@example.test", label, time.Now().UnixNano())
}

func oidcTestSubject(label string) string {
	return fmt.Sprintf("%s-%d", label, time.Now().UnixNano())
}

// oidcBoundUser returns the user the fake provider's current subject is
// bound to, or "" when it has no binding.
func oidcBoundUser(t *testing.T, idp *oidctest.Server) string {
	t.Helper()
	var subject string
	idp.Set(func(s *oidctest.Server) { subject = s.Subject })
	var userID string
	err := testPool.QueryRow(context.Background(),
		`SELECT user_id::text FROM user_oidc_identity WHERE issuer = $1 AND subject = $2`,
		idp.URL, subject).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ""
	}
	if err != nil {
		t.Fatalf("look up binding: %v", err)
	}
	return userID
}

func TestOIDCSignInExistingUser(t *testing.T) {
	email := oidcTestEmail("existing")
	userID := dbfx.User(t, "Existing OIDC", email)
	r, idp := oidcRoutes(t, Config{AllowSignup: false})
	idp.Set(func(s *oidctest.Server) { s.Email = email })

	var out LoginResponse
	resp := oidcSignIn(t, r, idp, "").Want(http.StatusOK).JSON(&out)
	if out.Token == "" || out.User.ID != userID || out.User.Email != email {
		t.Fatalf("unexpected login response: %+v", out)
	}
	if out.User.Name != "Existing OIDC" {
		t.Fatalf("an existing account keeps its name, got %q", out.User.Name)
	}
	if !hasAuthCookie(resp) {
		t.Fatal("sign-in must set the session cookie")
	}
}

func TestOIDCSignInSignupPolicy(t *testing.T) {
	t.Run("signup allowed creates the account", func(t *testing.T) {
		email := oidcTestEmail("new")
		dbfx.Cleanup(t, `DELETE FROM "user" WHERE email = $1`, email)
		r, idp := oidcRoutes(t, Config{AllowSignup: true})
		idp.Set(func(s *oidctest.Server) { s.Email = email })

		var out LoginResponse
		oidcSignIn(t, r, idp, "").Want(http.StatusOK).JSON(&out)
		if out.User.Email != email || out.User.Name != "OIDC User" {
			t.Fatalf("new account: %+v", out.User)
		}
		if n := dbfx.Count(t, `SELECT count(*) FROM "user" WHERE email = $1`, email); n != 1 {
			t.Fatalf("users with the email = %d, want 1", n)
		}
	})

	t.Run("signup prohibited", func(t *testing.T) {
		email := oidcTestEmail("prohibited")
		dbfx.Cleanup(t, `DELETE FROM "user" WHERE email = $1`, email)
		r, idp := oidcRoutes(t, Config{AllowSignup: false})
		idp.Set(func(s *oidctest.Server) { s.Email = email })

		resp := oidcSignIn(t, r, idp, "").Want(http.StatusForbidden)
		if got := resp.Map()["code"]; got != googleLoginCodeSignupProhibited {
			t.Fatalf("code = %v", got)
		}
		if hasAuthCookie(resp) {
			t.Fatal("a refused sign-in must not set a session cookie")
		}
		if n := dbfx.Count(t, `SELECT count(*) FROM "user" WHERE email = $1`, email); n != 0 {
			t.Fatalf("refused signup created %d users", n)
		}
	})

	t.Run("email outside the domain allowlist", func(t *testing.T) {
		email := oidcTestEmail("outside")
		dbfx.Cleanup(t, `DELETE FROM "user" WHERE email = $1`, email)
		r, idp := oidcRoutes(t, Config{AllowSignup: true, AllowedEmailDomains: []string{"company.test"}})
		idp.Set(func(s *oidctest.Server) { s.Email = email })

		resp := oidcSignIn(t, r, idp, "").Want(http.StatusForbidden)
		if got := resp.Map()["code"]; got != googleLoginCodeEmailNotAllowed {
			t.Fatalf("code = %v", got)
		}
	})

	t.Run("suspended account", func(t *testing.T) {
		email := oidcTestEmail("suspended")
		userID := dbfx.User(t, "Suspended OIDC", email)
		r, idp := oidcRoutes(t, Config{AllowSignup: true})
		idp.Set(func(s *oidctest.Server) { s.Email = email })
		forkSuspend(t, userID)

		wantOIDCSuspended(t, oidcSignIn(t, r, idp, ""))
		if got := oidcBoundUser(t, idp); got != "" {
			t.Fatalf("the refused sign-in bound the identity to %s", got)
		}
		forkUnsuspend(t, userID)
		wantSessionFor(t, oidcSignIn(t, r, idp, ""), userID)
	})
}

// The first OIDC sign-in finds the account by its verified email and binds
// the provider's subject to it.
func TestOIDCSignInBindsSubjectOnFirstLogin(t *testing.T) {
	email := oidcTestEmail("bind")
	userID := dbfx.User(t, "Bind OIDC", email)
	r, idp := oidcRoutes(t, Config{AllowSignup: false})
	idp.Set(func(s *oidctest.Server) { s.Email = email })

	if got := oidcBoundUser(t, idp); got != "" {
		t.Fatalf("binding before the first sign-in: %s", got)
	}
	var out LoginResponse
	oidcSignIn(t, r, idp, "").Want(http.StatusOK).JSON(&out)
	if out.User.ID != userID {
		t.Fatalf("signed in as %s, want %s", out.User.ID, userID)
	}
	if got := oidcBoundUser(t, idp); got != userID {
		t.Fatalf("bound to %q, want %s", got, userID)
	}
}

// A new account created by OIDC is bound in the same sign-in.
func TestOIDCSignInBindsNewAccount(t *testing.T) {
	email := oidcTestEmail("bind-new")
	dbfx.Cleanup(t, `DELETE FROM "user" WHERE email = $1`, email)
	r, idp := oidcRoutes(t, Config{AllowSignup: true})
	idp.Set(func(s *oidctest.Server) { s.Email = email })

	var out LoginResponse
	oidcSignIn(t, r, idp, "").Want(http.StatusOK).JSON(&out)
	if got := oidcBoundUser(t, idp); got == "" || got != out.User.ID {
		t.Fatalf("new account %s bound to %q", out.User.ID, got)
	}
}

// Later sign-ins find the account by the binding: signing in again keeps one
// binding and the same account.
func TestOIDCSignInAgainUsesBinding(t *testing.T) {
	email := oidcTestEmail("again")
	userID := dbfx.User(t, "Again OIDC", email)
	r, idp := oidcRoutes(t, Config{AllowSignup: false})
	idp.Set(func(s *oidctest.Server) { s.Email = email })

	for i := 1; i <= 2; i++ {
		var out LoginResponse
		oidcSignIn(t, r, idp, "").Want(http.StatusOK).JSON(&out)
		if out.User.ID != userID {
			t.Fatalf("sign-in %d: signed in as %s, want %s", i, out.User.ID, userID)
		}
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM user_oidc_identity WHERE user_id = $1`, userID); n != 1 {
		t.Fatalf("bindings of the account = %d, want 1", n)
	}
}

// An email changed at the provider does not move the sign-in: the bound
// account is used even when the new email is another account's, and with
// signup off when it is nobody's.
func TestOIDCSignInAfterEmailChangeKeepsAccount(t *testing.T) {
	email := oidcTestEmail("before")
	userID := dbfx.User(t, "Moving OIDC", email)
	otherEmail := oidcTestEmail("other")
	otherID := dbfx.User(t, "Other OIDC", otherEmail)
	r, idp := oidcRoutes(t, Config{AllowSignup: false})
	idp.Set(func(s *oidctest.Server) { s.Email = email })
	oidcSignIn(t, r, idp, "").Want(http.StatusOK)

	for _, changed := range []string{otherEmail, oidcTestEmail("nobody")} {
		idp.Set(func(s *oidctest.Server) { s.Email = changed })
		var out LoginResponse
		oidcSignIn(t, r, idp, "").Want(http.StatusOK).JSON(&out)
		if out.User.ID != userID || out.User.Email != email {
			t.Fatalf("email changed to %s: signed in as %s (%s), want %s (%s)", changed, out.User.ID, out.User.Email, userID, email)
		}
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM user_oidc_identity WHERE user_id = $1`, otherID); n != 0 {
		t.Fatalf("the other account got %d bindings", n)
	}
}

// Another subject with the email of a bound account is refused and binds
// nothing; the bound subject still signs in.
func TestOIDCSignInRejectsSecondSubjectForBoundAccount(t *testing.T) {
	email := oidcTestEmail("taken")
	userID := dbfx.User(t, "Taken OIDC", email)
	r, idp := oidcRoutes(t, Config{AllowSignup: true})
	idp.Set(func(s *oidctest.Server) { s.Email = email })
	oidcSignIn(t, r, idp, "").Want(http.StatusOK)
	var first string
	idp.Set(func(s *oidctest.Server) { first = s.Subject })

	idp.Set(func(s *oidctest.Server) { s.Subject = oidcTestSubject("intruder") })
	resp := oidcSignIn(t, r, idp, "").Want(http.StatusForbidden)
	if got := resp.Map()["code"]; got != oidcCodeIdentityConflict {
		t.Fatalf("code = %v", got)
	}
	if hasAuthCookie(resp) {
		t.Fatal("a refused sign-in must not set a session cookie")
	}
	if got := oidcBoundUser(t, idp); got != "" {
		t.Fatalf("the refused subject was bound to %s", got)
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM user_oidc_identity WHERE user_id = $1`, userID); n != 1 {
		t.Fatalf("bindings of the account = %d, want 1", n)
	}

	idp.Set(func(s *oidctest.Server) { s.Subject = first })
	var out LoginResponse
	oidcSignIn(t, r, idp, "").Want(http.StatusOK).JSON(&out)
	if out.User.ID != userID {
		t.Fatalf("the bound subject signed in as %s, want %s", out.User.ID, userID)
	}
}

// A bound account goes through the same access rules as before: a suspended
// account is refused until the suspension is lifted, and keeps its binding.
func TestOIDCSignInBoundAccountStillChecked(t *testing.T) {
	email := oidcTestEmail("bound-suspended")
	userID := dbfx.User(t, "Bound Suspended OIDC", email)
	r, idp := oidcRoutes(t, Config{AllowSignup: true})
	idp.Set(func(s *oidctest.Server) { s.Email = email })
	wantSessionFor(t, oidcSignIn(t, r, idp, ""), userID)

	forkSuspend(t, userID)
	wantOIDCSuspended(t, oidcSignIn(t, r, idp, ""))
	// An address changed at the provider is no way around it.
	idp.Set(func(s *oidctest.Server) { s.Email = oidcTestEmail("bound-renamed") })
	wantOIDCSuspended(t, oidcSignIn(t, r, idp, ""))

	forkUnsuspend(t, userID)
	wantSessionFor(t, oidcSignIn(t, r, idp, ""), userID)
}

// A bound account signs in even when the email the provider sends now is a
// suspended account's: the check applies to the account that signs in.
func TestOIDCSignInBoundAccountIgnoresSuspendedProviderEmail(t *testing.T) {
	email := oidcTestEmail("bound-live")
	userID := dbfx.User(t, "Bound Live OIDC", email)
	suspendedEmail := oidcTestEmail("suspended-other")
	forkSuspend(t, dbfx.User(t, "Suspended Other OIDC", suspendedEmail))
	r, idp := oidcRoutes(t, Config{AllowSignup: false})
	idp.Set(func(s *oidctest.Server) { s.Email = email })
	oidcSignIn(t, r, idp, "").Want(http.StatusOK)

	idp.Set(func(s *oidctest.Server) { s.Email = suspendedEmail })
	wantSessionFor(t, oidcSignIn(t, r, idp, ""), userID)
}

// A new account and its binding commit together: when the binding cannot be
// written no account is left behind, and the next attempt is a signup again.
func TestOIDCAccountCreatesUserAndBindingTogether(t *testing.T) {
	ctx := context.Background()
	h := newOIDCTestHandler(Config{AllowSignup: true})
	issuer := "https://idp.example.test/" + oidcTestSubject("atomic")
	email := oidcTestEmail("atomic")
	dbfx.Cleanup(t, `DELETE FROM "user" WHERE email = $1`, email)
	dbfx.Cleanup(t, `DELETE FROM user_oidc_identity WHERE issuer = $1`, issuer)

	// An empty subject violates the table's check, so Bind fails after the
	// user was created in the same transaction.
	if _, _, err := h.oidcAccount(ctx, oidcauth.Identity{Issuer: issuer, Subject: "", Email: email}); err == nil {
		t.Fatal("a binding with an empty subject was accepted")
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM "user" WHERE email = $1`, email); n != 0 {
		t.Fatalf("the failed binding left %d accounts", n)
	}

	user, isNew, err := h.oidcAccount(ctx, oidcauth.Identity{Issuer: issuer, Subject: "atomic-subject", Email: email})
	if err != nil {
		t.Fatal(err)
	}
	if !isNew {
		t.Fatal("the retry did not create the account as new")
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM user_oidc_identity WHERE issuer = $1 AND user_id = $2`, issuer, user.ID); n != 1 {
		t.Fatalf("bindings of the new account = %d, want 1", n)
	}
}

// An invited first sign-in runs entirely on its transaction's connection,
// including the invitation lookup: on a pool of one connection it finishes
// instead of waiting for a second connection.
func TestOIDCAccountInvitedSignupUsesOneConnection(t *testing.T) {
	cfg := testPool.Config()
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	h := newTestHandler(Config{AllowSignup: false})
	h.Queries = db.New(pool)
	h.DB = pool
	h.TxStarter = pool

	email := oidcTestEmail("invited")
	signupInvitation(t, email)
	dbfx.Cleanup(t, `DELETE FROM "user" WHERE email = $1`, email)
	issuer := "https://idp.example.test/" + oidcTestSubject("invited")
	dbfx.Cleanup(t, `DELETE FROM user_oidc_identity WHERE issuer = $1`, issuer)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	user, isNew, err := h.oidcAccount(ctx, oidcauth.Identity{Issuer: issuer, Subject: "invited-subject", Email: email})
	if err != nil {
		t.Fatalf("invited first sign-in on a one-connection pool: %v", err)
	}
	if !isNew {
		t.Fatal("the invited sign-in did not create the account")
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM user_oidc_identity WHERE issuer = $1 AND user_id = $2`, issuer, user.ID); n != 1 {
		t.Fatalf("bindings of the invited account = %d, want 1", n)
	}
}

// tombstoneUser does what account deletion commits: deleted_at and a
// rewritten email. Runs on q, a transaction or the pool.
func tombstoneUser(t *testing.T, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, userID string) {
	t.Helper()
	if _, err := q.Exec(context.Background(), `
		UPDATE "user" SET deleted_at = now(), email = 'deleted-' || id::text || '@deleted.invalid'
		WHERE id = $1`, userID); err != nil {
		t.Fatalf("tombstone user: %v", err)
	}
}

// A bound account that was deleted is refused with account_deleted, by its
// id: the sign-in looks nothing up by email and creates no account, also
// while the deletion cleanup has not removed the binding yet.
func TestOIDCSignInBoundDeletedAccountRefused(t *testing.T) {
	email := oidcTestEmail("bound-deleted")
	userID := dbfx.User(t, "Bound Deleted OIDC", email)
	dbfx.Cleanup(t, `DELETE FROM "user" WHERE email = $1`, email)
	r, idp := oidcRoutes(t, Config{AllowSignup: true})
	idp.Set(func(s *oidctest.Server) { s.Email = email })
	oidcSignIn(t, r, idp, "").Want(http.StatusOK)

	tombstoneUser(t, testPool, userID)
	resp := oidcSignIn(t, r, idp, "").Want(http.StatusForbidden)
	if got := resp.Map()["code"]; got != auth.AccountDeletedCode {
		t.Fatalf("code = %v", got)
	}
	if hasAuthCookie(resp) {
		t.Fatal("a deleted account must not get a session")
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM "user" WHERE email = $1`, email); n != 0 {
		t.Fatalf("the refused sign-in created %d accounts with the old email", n)
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM "user" WHERE email = 'deleted-' || $1::text || '@deleted.invalid'`, userID); n != 1 {
		t.Fatalf("accounts with the tombstone email = %d, want only the tombstone", n)
	}
	if got := oidcBoundUser(t, idp); got != userID {
		t.Fatalf("binding now points to %q, want it left for the cleanup (%s)", got, userID)
	}
}

// Sign-in and account deletion interleaved: while the deletion is in
// progress the bound sign-in reads the committed, live account and does not
// wait or create anything; once the deletion commits it is refused; once the
// deletion cleanup removed the binding, the provider user signs up again by
// email and is bound to the new account.
func TestOIDCSignInInterleavedWithAccountDeletion(t *testing.T) {
	ctx := context.Background()
	email := oidcTestEmail("interleaved")
	userID := dbfx.User(t, "Interleaved OIDC", email)
	dbfx.Cleanup(t, `DELETE FROM "user" WHERE email = $1`, email)
	r, idp := oidcRoutes(t, Config{AllowSignup: true})
	idp.Set(func(s *oidctest.Server) { s.Email = email })
	oidcSignIn(t, r, idp, "").Want(http.StatusOK)
	var subject string
	idp.Set(func(s *oidctest.Server) { subject = s.Subject })
	identity := oidcauth.Identity{Issuer: idp.URL, Subject: subject, Email: email}
	h := newOIDCTestHandler(Config{AllowSignup: true})

	// The deletion locks the row and tombstones it, not committed yet.
	tx, err := testPool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT 1 FROM "user" WHERE id = $1 FOR UPDATE`, userID); err != nil {
		t.Fatal(err)
	}
	tombstoneUser(t, tx, userID)

	during, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	user, isNew, err := h.oidcAccount(during, identity)
	if err != nil || isNew || uuidToString(user.ID) != userID {
		t.Fatalf("during the deletion: user %s, new %v, err %v; want the live account %s", uuidToString(user.ID), isNew, err, userID)
	}

	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.oidcAccount(ctx, identity); !errors.Is(err, auth.ErrAccountDeleted) {
		t.Fatalf("after the deletion: err = %v, want ErrAccountDeleted", err)
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM "user" WHERE email = $1`, email); n != 0 {
		t.Fatalf("sign-ins around the deletion created %d accounts", n)
	}

	// The cleanup's personal_data step removes the binding; then the same
	// provider user is a new identity again.
	if err := oidcauth.DeleteAccountData(ctx, testPool, parseUUID(userID)); err != nil {
		t.Fatal(err)
	}
	var out LoginResponse
	oidcSignIn(t, r, idp, "").Want(http.StatusOK).JSON(&out)
	if out.User.ID == userID || out.User.Email != email {
		t.Fatalf("after the cleanup: signed in as %s (%s), want a new account for %s", out.User.ID, out.User.Email, email)
	}
	if got := oidcBoundUser(t, idp); got != out.User.ID {
		t.Fatalf("after the cleanup: bound to %q, want the new account %s", got, out.User.ID)
	}
}

// A first sign-in racing an account deletion waits for the deletion's row
// lock and then refuses the deleted account, so no binding outlives the
// deletion cleanup.
func TestOIDCAccountWaitsForAccountDeletion(t *testing.T) {
	ctx := context.Background()
	email := oidcTestEmail("deleting")
	userID := dbfx.User(t, "Deleting OIDC", email)
	h := newOIDCTestHandler(Config{AllowSignup: false})
	issuer := "https://idp.example.test/" + oidcTestSubject("deleting")
	dbfx.Cleanup(t, `DELETE FROM user_oidc_identity WHERE issuer = $1`, issuer)

	// What account deletion does: lock the row, then tombstone it.
	tx, err := testPool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT 1 FROM "user" WHERE id = $1 FOR UPDATE`, userID); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, _, err := h.oidcAccount(ctx, oidcauth.Identity{Issuer: issuer, Subject: "deleting-subject", Email: email})
		done <- err
	}()

	// Wait until the sign-in blocks on the row lock Bind takes.
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting int
		if err := testPool.QueryRow(ctx, `
			SELECT count(*) FROM pg_stat_activity
			WHERE wait_event_type = 'Lock' AND query LIKE '%deleted_at IS NOT NULL FROM "user"%FOR SHARE%'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("the sign-in finished while the deletion held the row: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the sign-in never waited for the deletion's row lock")
		}
		time.Sleep(20 * time.Millisecond)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE "user" SET deleted_at = now(), email = 'deleted-' || id::text || '@deleted.invalid'
		WHERE id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-done:
		if !errors.Is(err, auth.ErrAccountDeleted) {
			t.Fatalf("err = %v, want ErrAccountDeleted", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the sign-in did not finish after the deletion committed")
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM user_oidc_identity WHERE user_id = $1`, userID); n != 0 {
		t.Fatalf("a binding to the deleted account was written (%d)", n)
	}
}

func TestOIDCSignInRejectsUnverifiedEmail(t *testing.T) {
	email := oidcTestEmail("unverified")
	dbfx.User(t, "Unverified OIDC", email)
	r, idp := oidcRoutes(t, Config{AllowSignup: true})
	idp.Set(func(s *oidctest.Server) {
		s.Email = email
		s.EmailVerified = false
	})

	resp := oidcSignIn(t, r, idp, "").Want(http.StatusForbidden)
	if got := resp.Map()["code"]; got != oidcCodeEmailUnverified {
		t.Fatalf("code = %v", got)
	}
	if hasAuthCookie(resp) {
		t.Fatal("an unverified email must not sign in to an existing account")
	}
}

func TestOIDCSignInRejectsForeignState(t *testing.T) {
	email := oidcTestEmail("state")
	dbfx.User(t, "State OIDC", email)
	r, idp := oidcRoutes(t, Config{})
	idp.Set(func(s *oidctest.Server) { s.Email = email })

	resp := oidcSignIn(t, r, idp, "state-from-another-login").Want(http.StatusBadRequest)
	if got := resp.Map()["code"]; got != oidcCodeStateInvalid {
		t.Fatalf("code = %v", got)
	}
	if hasAuthCookie(resp) {
		t.Fatal("a mismatched state must not sign in")
	}
}

func TestOIDCExchangeRejectsBadBody(t *testing.T) {
	r, _ := oidcRoutes(t, Config{})
	for _, body := range []string{"not json", `{"code":"x"}`, `{"state":"y"}`} {
		testutil.Call(t, r.ServeHTTP, testutil.JSONRequest(http.MethodPost, "/auth/oidc/exchange", body)).
			Want(http.StatusBadRequest)
	}
	// Without the transaction cookie a well-formed body is a stale login.
	resp := testutil.Call(t, r.ServeHTTP, testutil.JSONRequest(http.MethodPost, "/auth/oidc/exchange",
		map[string]string{"code": "x", "state": "y"})).Want(http.StatusBadRequest)
	if got := resp.Map()["code"]; got != oidcCodeStateInvalid {
		t.Fatalf("code = %v", got)
	}
}

func TestOIDCAuthSwitch(t *testing.T) {
	t.Cleanup(func() { testHandler.OIDCAuth = nil })
	idp := oidctest.New(t)
	status := func(r chi.Router, method, path string) int {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		return rec.Code
	}
	routes := func() chi.Router {
		testHandler.OIDCAuth = nil
		r := chi.NewRouter()
		testHandler.MountOIDCAuth(r, passThrough)
		return r
	}
	setFull := func() {
		// The fake provider is loopback http, allowed only in development
		// and test environments.
		t.Setenv("APP_ENV", "test")
		t.Setenv(oidcauth.EnvEnabled, "true")
		t.Setenv(oidcauth.EnvIssuer, idp.URL)
		t.Setenv(oidcauth.EnvClientID, oidctest.ClientID)
		t.Setenv(oidcauth.EnvClientSecret, oidctest.ClientSecret)
		t.Setenv(oidcauth.EnvRedirectURI, oidcTestRedirect)
		t.Setenv(oidcauth.EnvButtonLabel, "Authentik")
	}
	assertOff := func(label string) {
		t.Helper()
		r := routes()
		if got := status(r, http.MethodGet, "/auth/oidc/start"); got != http.StatusNotFound {
			t.Fatalf("%s: start = %d, want 404", label, got)
		}
		if got := status(r, http.MethodPost, "/auth/oidc/exchange"); got != http.StatusNotFound {
			t.Fatalf("%s: exchange = %d, want 404", label, got)
		}
		cfg := getConfigJSON(t)
		for _, field := range []string{"oidc_login_enabled", "oidc_login_label"} {
			if _, ok := cfg[field]; ok {
				t.Fatalf("%s: /api/config has %s", label, field)
			}
		}
	}

	// Everything else configured, switch off.
	setFull()
	for _, value := range []string{"", "false"} {
		t.Setenv(oidcauth.EnvEnabled, value)
		assertOff(fmt.Sprintf("switch %q", value))
	}

	// Switch on, configuration incomplete.
	setFull()
	t.Setenv(oidcauth.EnvClientSecret, "")
	assertOff("incomplete configuration")

	// Switch on, but loopback http outside development and test.
	for _, appEnv := range []string{"", "production"} {
		setFull()
		t.Setenv("APP_ENV", appEnv)
		assertOff(fmt.Sprintf("loopback http with APP_ENV %q", appEnv))
	}

	// Switch on, discovery fails.
	setFull()
	t.Setenv(oidcauth.EnvIssuer, idp.URL+"/no-such-issuer")
	assertOff("failed discovery")

	// Switch on and working.
	setFull()
	r := routes()
	if got := status(r, http.MethodGet, "/auth/oidc/start"); got != http.StatusFound {
		t.Fatalf("on: start = %d, want 302", got)
	}
	if got := status(r, http.MethodPost, "/auth/oidc/exchange"); got != http.StatusBadRequest {
		t.Fatalf("on: exchange with empty body = %d, want 400", got)
	}
	cfg := getConfigJSON(t)
	if cfg["oidc_login_enabled"] != true || cfg["oidc_login_label"] != "Authentik" {
		t.Fatalf("on: /api/config oidc fields = %v / %v", cfg["oidc_login_enabled"], cfg["oidc_login_label"])
	}
}
