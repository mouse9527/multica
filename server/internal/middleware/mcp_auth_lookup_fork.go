// Added by the mouse9527/multica fork (M-898): the public MCP endpoint's token
// lookups follow the fork's rule (M-244) that only a token that does not
// exist earns a 401.
//
// Upstream's MCPAuthWithPublicURL answers every failed moa_ lookup with 401
// and an invalid_token challenge, and sets that challenge before the mul_
// lookup too, so a database outage or a cancelled request tells an MCP client
// its credential is invalid and sends it back through authorization.

package middleware

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// rejectMCPOAuthTokenLookupError writes the response for a failed moa_ access
// token lookup. pgx.ErrNoRows (unknown, expired or revoked: the query filters
// on all three) is a 401 with upstream's body and challenge; a request the
// client cancelled is a 499; any other error says nothing about the token and
// is a 503 without a challenge.
func rejectMCPOAuthTokenLookupError(w http.ResponseWriter, r *http.Request, wwwAuthenticate string, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		w.Header().Set("WWW-Authenticate", wwwAuthenticate)
		writeError(w, http.StatusUnauthorized, "invalid or expired token")
		return
	}
	if writeClientClosedIfCancelled(w, r, err) {
		return
	}
	slog.Warn("mcp_auth: OAuth access token lookup unavailable", "path", r.URL.Path, "error", err)
	writeError(w, http.StatusServiceUnavailable, errAuthBackendUnavailable)
}

// challengeOnUnauthorized wraps w so that the WWW-Authenticate challenge is
// sent only with a 401. resolvePAT already answers 401 / 503 / 499 for the
// mul_ branch; the wrapper keeps the challenge off its 503 and 499.
func challengeOnUnauthorized(w http.ResponseWriter, wwwAuthenticate string) http.ResponseWriter {
	return &unauthorizedChallengeWriter{ResponseWriter: w, challenge: wwwAuthenticate}
}

type unauthorizedChallengeWriter struct {
	http.ResponseWriter
	challenge string
}

func (c *unauthorizedChallengeWriter) WriteHeader(code int) {
	if code == http.StatusUnauthorized {
		c.Header().Set("WWW-Authenticate", c.challenge)
	}
	c.ResponseWriter.WriteHeader(code)
}
