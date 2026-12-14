// Added by the mouse9527/multica fork (M-898).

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
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// TestMCPAuth_TokenLookupFailureStatus pins the public MCP endpoint to the
// fork's lookup rule (M-244): an unknown moa_ or mul_ token is a 401 with an
// invalid_token challenge, a lookup that failed for any other reason is a 503
// without a challenge (the credential may be fine), and a request the client
// cancelled is a 499.
func TestMCPAuth_TokenLookupFailureStatus(t *testing.T) {
	const challenge = `Bearer realm="multica-mcp", resource_metadata="https://api.example.com/.well-known/oauth-protected-resource/mcp", error="invalid_token"`
	dbDown := fmt.Errorf("failed to connect to `host=db.example.invalid`: hostname resolving error: %w",
		errors.New("lookup db.example.invalid: no such host"))

	cases := []struct {
		name           string
		token          string
		err            error
		cancelByClient bool
		wantCode       int
		wantBody       string
		wantChallenge  bool
	}{
		{"OAuth token unknown", "moa_unknown", pgx.ErrNoRows, false, http.StatusUnauthorized, `{"error":"invalid or expired token"}`, true},
		{"OAuth token unknown, wrapped", "moa_unknown", fmt.Errorf("scan: %w", pgx.ErrNoRows), false, http.StatusUnauthorized, `{"error":"invalid or expired token"}`, true},
		{"OAuth token, database unreachable", "moa_valid", dbDown, false, http.StatusServiceUnavailable, `{"error":"auth backend unavailable"}`, false},
		{"OAuth token, lookup timed out", "moa_valid", context.DeadlineExceeded, false, http.StatusServiceUnavailable, `{"error":"auth backend unavailable"}`, false},
		{"OAuth token, request cancelled by client", "moa_valid", context.Canceled, true, StatusClientClosedRequest, ``, false},
		// A cancelled query whose request context is still live was not
		// cancelled by this client, so it is a backend failure.
		{"OAuth token, query cancelled server-side", "moa_valid", context.Canceled, false, http.StatusServiceUnavailable, `{"error":"auth backend unavailable"}`, false},
		{"PAT unknown", "mul_unknown", pgx.ErrNoRows, false, http.StatusUnauthorized, `{"error":"invalid token"}`, true},
		{"PAT, database unreachable", "mul_valid", dbDown, false, http.StatusServiceUnavailable, `{"error":"pat lookup unavailable"}`, false},
		{"PAT, request cancelled by client", "mul_valid", context.Canceled, true, StatusClientClosedRequest, ``, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			queries := db.New(failingDBTX{err: tc.err})
			handler := MCPAuthWithPublicURL(queries, nil, "https://api.example.com")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Fatal("next handler must not run when the token lookup failed")
			}))

			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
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
			got := w.Header().Get("WWW-Authenticate")
			if tc.wantChallenge && got != challenge {
				t.Fatalf("WWW-Authenticate = %q, want %q", got, challenge)
			}
			if !tc.wantChallenge && got != "" {
				t.Fatalf("WWW-Authenticate = %q on a %d, want none: the credential was not judged", got, w.Code)
			}
		})
	}
}
