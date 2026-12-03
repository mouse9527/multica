// Added by the mouse9527/multica fork (M-244).

package middleware

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// failingDBTX answers every query with err, standing in for a database that
// either has no matching row (pgx.ErrNoRows) or cannot be reached at all.
type failingDBTX struct{ err error }

func (f failingDBTX) Exec(context.Context, string, ...interface{}) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, f.err
}

func (f failingDBTX) Query(context.Context, string, ...interface{}) (pgx.Rows, error) {
	return nil, f.err
}

func (f failingDBTX) QueryRow(context.Context, string, ...interface{}) pgx.Row {
	return failingRow{f.err}
}

type failingRow struct{ err error }

func (r failingRow) Scan(...any) error { return r.err }

// TestDaemonAuth_TokenLookupFailureStatus pins which lookup failures are the
// token's fault on the daemon API. An unknown daemon token or PAT is a 401
// with the branch's existing body; a lookup that failed for any other reason
// is a 503 the daemon retries, and a request the client cancelled is a 499.
func TestDaemonAuth_TokenLookupFailureStatus(t *testing.T) {
	dbDown := fmt.Errorf("failed to connect to `host=db.example.invalid`: hostname resolving error: %w",
		errors.New("lookup db.example.invalid: no such host"))

	cases := []struct {
		name           string
		token          string
		err            error
		cancelByClient bool
		wantCode       int
		wantBody       string
	}{
		{"daemon token unknown", "mdt_unknown", pgx.ErrNoRows, false, http.StatusUnauthorized, `{"error":"invalid daemon token"}`},
		{"daemon token unknown, wrapped", "mdt_unknown", fmt.Errorf("scan: %w", pgx.ErrNoRows), false, http.StatusUnauthorized, `{"error":"invalid daemon token"}`},
		{"daemon token, database unreachable", "mdt_valid", dbDown, false, http.StatusServiceUnavailable, `{"error":"auth backend unavailable"}`},
		{"daemon token, lookup timed out", "mdt_valid", context.DeadlineExceeded, false, http.StatusServiceUnavailable, `{"error":"auth backend unavailable"}`},
		{"daemon token, request cancelled by client", "mdt_valid", context.Canceled, true, StatusClientClosedRequest, ``},
		{"PAT unknown", "mul_unknown", pgx.ErrNoRows, false, http.StatusUnauthorized, `{"error":"invalid token"}`},
		{"PAT, database unreachable", "mul_valid", dbDown, false, http.StatusServiceUnavailable, `{"error":"auth backend unavailable"}`},
		{"PAT, lookup timed out", "mul_valid", context.DeadlineExceeded, false, http.StatusServiceUnavailable, `{"error":"auth backend unavailable"}`},
		{"PAT, request cancelled by client", "mul_valid", context.Canceled, true, StatusClientClosedRequest, ``},
		// A cancelled query whose request context is still live was not
		// cancelled by this client, so it is a backend failure.
		{"PAT, query cancelled server-side", "mul_valid", context.Canceled, false, http.StatusServiceUnavailable, `{"error":"auth backend unavailable"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			queries := db.New(failingDBTX{err: tc.err})
			handler := DaemonAuth(queries, nil, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Fatal("next handler must not run when the token lookup failed")
			}))

			req := httptest.NewRequest("POST", "/api/daemon/heartbeat", nil)
			if tc.cancelByClient {
				ctx, cancel := context.WithCancel(req.Context())
				cancel()
				req = req.WithContext(ctx)
			}
			req.Header.Set("Authorization", "Bearer "+tc.token)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)

			if w.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body %q)", w.Code, tc.wantCode, w.Body.String())
			}
			if got := strings.TrimSpace(w.Body.String()); got != tc.wantBody {
				t.Fatalf("body = %q, want %q", got, tc.wantBody)
			}
		})
	}
}
