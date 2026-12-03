// Added by the mouse9527/multica fork (M-244): tells "this token does not
// exist" apart from "we could not look it up right now" in DaemonAuth.
//
// Auth's mat_ and mul_ branches draw the same line upstream (multica-ai/multica
// #9999, #11964), which replaced the fork's M-237 helper in the 2026-12-03
// sync (M-459). Upstream DaemonAuth still answers 401 for every lookup error,
// so this helper stays.

package middleware

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// errAuthBackendUnavailable is the 503 body DaemonAuth (and the cross-workspace
// read hook) returns when a lookup failed for a reason other than the token
// not existing.
const errAuthBackendUnavailable = "auth backend unavailable"

// rejectDaemonTokenLookupError writes the response for a failed token lookup
// in the mdt_ and mul_ branches of DaemonAuth.
//
// Only pgx.ErrNoRows means the token is unknown (or expired; both queries
// filter on expires_at, and the PAT query on revoked too) and earns a 401
// with the branch's existing body. A request the client itself cancelled gets
// 499, as the mul_ branch already did. Any other error — the database
// unreachable, a timeout — says nothing about the token, so it gets a 503
// the daemon retries like any other 5xx instead of reading it as "your
// credential was rejected".
//
// kind names the token in log lines ("daemon token", "PAT"). The 401 keeps
// its original log line; the 503 logs a separate one so a grep for
// "daemon_auth: invalid" does not mix the two cases.
func rejectDaemonTokenLookupError(w http.ResponseWriter, r *http.Request, kind, unauthorizedMsg string, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		slog.Warn("daemon_auth: invalid "+kind, "path", r.URL.Path, "error", err)
		writeError(w, http.StatusUnauthorized, unauthorizedMsg)
		return
	}
	if r.Context().Err() == context.Canceled && errors.Is(err, context.Canceled) {
		w.WriteHeader(StatusClientClosedRequest)
		return
	}
	slog.Warn("daemon_auth: "+kind+" lookup unavailable", "path", r.URL.Path, "error", err)
	writeError(w, http.StatusServiceUnavailable, errAuthBackendUnavailable)
}
