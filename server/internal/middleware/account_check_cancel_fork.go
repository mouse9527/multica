// Added by the mouse9527/multica fork (M-644).

package middleware

import (
	"context"
	"errors"
	"net/http"
)

// writeClientClosedIfCancelled answers 499 and returns true when err comes
// from the client cancelling the request. rejectDeniedUser runs after a
// credential is already verified (a task token, PAT or daemon token found in
// the database, or a JWT); its account-state and allowlist lookups can still
// read the database, and a client that goes away during that read gets the
// same 499 as during the token lookup itself (M-244), not a 503 that reads as
// the server failing.
func writeClientClosedIfCancelled(w http.ResponseWriter, r *http.Request, err error) bool {
	if r.Context().Err() == context.Canceled && errors.Is(err, context.Canceled) {
		w.WriteHeader(StatusClientClosedRequest)
		return true
	}
	return false
}
