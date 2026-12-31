// Added by the mouse9527/multica fork (M-644).

package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/multica-ai/multica/server/internal/auth"
)

// cancellingAccountStates installs account states whose database read either
// cancels the request first and returns the context's error (the client went
// away while the read was in flight) or fails with a database error.
func cancellingAccountStates(t *testing.T, cancelRequest bool, cancel context.CancelFunc, ctx context.Context) {
	t.Helper()
	prev := auth.ActiveAccountStates()
	auth.SetAccountStates(auth.NewAccountStates(nil, func(context.Context, string) (auth.AccountState, error) {
		if cancelRequest {
			cancel()
			return "", ctx.Err()
		}
		return "", errors.New("database unreachable")
	}))
	t.Cleanup(func() { auth.SetAccountStates(prev) })
}

// TestRejectDeniedUser_CancelledAfterCredential pins M-244's cancel rule for
// the account checks that run after a credential is verified: a request its
// client cancelled during the account-state or allowlist read answers 499;
// any other failure of those reads stays 503.
func TestRejectDeniedUser_CancelledAfterCredential(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cancel bool
		want   int
	}{
		{"client cancelled", true, StatusClientClosedRequest},
		{"database error", false, http.StatusServiceUnavailable},
	} {
		t.Run("account state/"+tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cancellingAccountStates(t, tc.cancel, cancel, ctx)
			req := httptest.NewRequest("GET", "/api/me", nil).WithContext(ctx)
			w := httptest.NewRecorder()
			if !rejectDeniedUser(w, req, "user-1", "", "task_token") {
				t.Fatal("expected the request to be rejected")
			}
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
		t.Run("allowlist/"+tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			setAccessAllowlist(t, "*@multica.ai", func(context.Context, string) (string, error) {
				if tc.cancel {
					cancel()
					return "", ctx.Err()
				}
				return "", errors.New("database unreachable")
			})
			req := httptest.NewRequest("GET", "/api/me", nil).WithContext(ctx)
			w := httptest.NewRecorder()
			if !rejectDeniedUser(w, req, "user-1", "", "pat") {
				t.Fatal("expected the request to be rejected")
			}
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// The same through the middlewares, with the credential already accepted: a
// signed JWT on Auth, and a cached PAT on DaemonAuth (its token lookup
// succeeded; only the account-state read sees the cancellation).
func TestAuth_CancelledDuringAccountStateRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cancellingAccountStates(t, true, cancel, ctx)
	handler := authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("next handler should not be called")
	}))
	req := httptest.NewRequest("GET", "/api/me", nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+generateToken(validClaims(), auth.JWTSecret()))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != StatusClientClosedRequest {
		t.Fatalf("status = %d, want 499: %s", w.Code, w.Body.String())
	}
}

func TestDaemonAuth_CancelledAfterTokenLookup(t *testing.T) {
	rdb := newRedisTestClient(t)
	cache := auth.NewPATCache(rdb)
	const rawToken = "mul_daemon_pat_cancel_after_lookup"
	cache.Set(context.Background(), auth.HashToken(rawToken), "cached-user-id", auth.AuthCacheTTL)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cancellingAccountStates(t, true, cancel, ctx)
	handler := DaemonAuth(nil, cache, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("next handler should not be called")
	}))
	req := httptest.NewRequest("POST", "/api/daemon/heartbeat", nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+rawToken)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != StatusClientClosedRequest {
		t.Fatalf("status = %d, want 499: %s", w.Code, w.Body.String())
	}
}
