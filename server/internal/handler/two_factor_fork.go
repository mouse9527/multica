// Added by the mouse9527/multica fork: the fork's password sign-in asks for
// the same second factor as upstream's email code and Google sign-ins.
//
// OpenID Connect sign-ins deliberately do not: see oidcExchange.

package handler

import (
	"log/slog"
	"net/http"

	"github.com/multica-ai/multica/server/internal/auth"
	"github.com/multica-ai/multica/server/internal/logger"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// requireSecondFactorForPasswordLogin is requireSecondFactorForLogin for the
// password sign-in. Call it right before issueJWT; true means the response is
// written and the caller must return.
//
// Deleted and disabled accounts are left to issueJWT, which refuses them with
// the answer the sign-in already gives.
//
// auth_login_challenge.first_factor only accepts upstream's two values, and
// nothing decides on it, so the challenge is stored as an email one instead of
// changing upstream's constraint. The log line below has the real factor.
func (h *Handler) requireSecondFactorForPasswordLogin(w http.ResponseWriter, r *http.Request, user db.User) bool {
	if user.DeletedAt.Valid || auth.IsTemporarilyDisabledUser(uuidToString(user.ID), user.Email) {
		return false
	}
	if !h.requireSecondFactorForLogin(w, r, user, firstFactorEmail) {
		return false
	}
	slog.Info("fork sign-in stopped at two-step verification", append(logger.RequestAttrs(r), "user_id", uuidToString(user.ID), "first_factor", "password")...)
	return true
}
