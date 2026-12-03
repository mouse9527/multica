// Added by the mouse9527/multica fork: lets password management (M-41) tell
// a login session from the other credentials Auth accepts.

package middleware

import (
	"net/http"
	"strings"
)

// AuthenticatedBySession reports whether the credential Auth used for r is a
// login session JWT. It looks at the same token Auth does (the Authorization
// header first, else the auth cookie), so a personal access token or task token
// is recognised wherever it was sent, cookie included. Call it
// only behind Auth, which has already validated the token. It says nothing
// about how a session JWT was obtained: POST /api/cli-token, for one, issues
// session JWTs to personal access token holders.
func AuthenticatedBySession(r *http.Request) bool {
	token, _ := extractToken(r)
	if token == "" {
		return false
	}
	// mcn_ cloud tokens were retired upstream (multica-ai/multica#11872); one
	// would fail the JWT-shape check below anyway.
	for _, prefix := range []string{"mul_", "mat_"} {
		if strings.HasPrefix(token, prefix) {
			return false
		}
	}
	// Auth treats every other token as a JWT and rejects it unless it
	// verifies; requiring the JWT shape keeps any future credential kind out
	// until it is classified here.
	return strings.Count(token, ".") == 2
}
