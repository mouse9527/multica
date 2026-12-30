// Added by the mouse9527/multica fork: the fork's own sign-ins, password and
// OpenID Connect, ask for the same second factor as upstream's email code and
// Google sign-ins.

package handler

import (
	"log/slog"
	"net/http"

	"github.com/multica-ai/multica/server/internal/auth"
	"github.com/multica-ai/multica/server/internal/logger"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// First factors only the fork has.
const (
	forkFirstFactorPassword = "password"
	forkFirstFactorOIDC     = "oidc"
)

// requireSecondFactorForForkLogin is requireSecondFactorForLogin for the
// fork's sign-ins. Call it right before issueJWT; true means the response is
// written and the caller must return.
//
// Deleted and disabled accounts are left to issueJWT, which refuses them with
// the answer each sign-in already gives.
//
// auth_login_challenge.first_factor only accepts upstream's two values, and
// nothing decides on it, so the challenge is stored as an email one instead of
// changing upstream's constraint. The log line below has the real factor.
func (h *Handler) requireSecondFactorForForkLogin(w http.ResponseWriter, r *http.Request, user db.User, firstFactor string) bool {
	if user.DeletedAt.Valid || auth.IsTemporarilyDisabledUser(uuidToString(user.ID), user.Email) {
		return false
	}
	if !h.requireSecondFactorForLogin(w, r, user, firstFactorEmail) {
		return false
	}
	slog.Info("fork sign-in stopped at two-step verification", append(logger.RequestAttrs(r), "user_id", uuidToString(user.ID), "first_factor", firstFactor)...)
	return true
}
