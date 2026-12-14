// Added by the mouse9527/multica fork: generic OpenID Connect web sign-in
// (M-881). The protocol lives in internal/oidcauth; this file is the HTTP
// surface and maps the verified email to an account.

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/multica-ai/multica/server/internal/analytics"
	"github.com/multica-ai/multica/server/internal/auth"
	"github.com/multica-ai/multica/server/internal/logger"
	obsmetrics "github.com/multica-ai/multica/server/internal/metrics"
	"github.com/multica-ai/multica/server/internal/oidcauth"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// Error codes of the exchange endpoint, for the UI to translate. Account
// policy failures reuse the Google login codes (account_disabled,
// signup_prohibited, email_not_allowed, oauth_code_invalid).
const (
	oidcCodeStateInvalid    = "oidc_state_invalid"
	oidcCodeEmailUnverified = "oidc_email_unverified"
)

const (
	maxOIDCExchangeBytes = 8 << 10
	oidcDiscoveryTimeout = 10 * time.Second
)

type OIDCExchangeRequest struct {
	Code  string `json:"code"`
	State string `json:"state"`
}

// MountOIDCAuth registers GET /auth/oidc/start and POST /auth/oidc/exchange
// when MULTICA_OIDC_ENABLED is on and the provider answers discovery, and
// nothing otherwise. An incomplete configuration or a failed discovery is
// logged and leaves the feature off; the server starts either way.
// exchangeRL is the rate limit of the other sign-in endpoints.
func (h *Handler) MountOIDCAuth(r chi.Router, exchangeRL func(http.Handler) http.Handler) {
	cfg, enabled, err := oidcauth.ConfigFromEnv(os.Getenv)
	if !enabled {
		return
	}
	if err != nil {
		slog.Error("OIDC login disabled: invalid configuration", "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), oidcDiscoveryTimeout)
	defer cancel()
	provider, err := oidcauth.New(ctx, cfg, auth.JWTSecret(), nil)
	if err != nil {
		slog.Error("OIDC login disabled: provider discovery failed", "issuer", cfg.Issuer, "error", err)
		return
	}
	h.mountOIDCAuth(r, provider, exchangeRL)
	slog.Info("OIDC login enabled", "issuer", cfg.Issuer)
}

// mountOIDCAuth registers the routes on provider. h.OIDCAuth only tells
// /api/config that they exist.
func (h *Handler) mountOIDCAuth(r chi.Router, provider *oidcauth.Provider, exchangeRL func(http.Handler) http.Handler) {
	h.OIDCAuth = provider
	r.Get("/auth/oidc/start", func(w http.ResponseWriter, r *http.Request) {
		h.oidcStart(w, r, provider)
	})
	r.With(exchangeRL).Post("/auth/oidc/exchange", func(w http.ResponseWriter, r *http.Request) {
		h.oidcExchange(w, r, provider)
	})
}

// oidcStart opens a login transaction and sends the browser to the provider.
func (h *Handler) oidcStart(w http.ResponseWriter, r *http.Request, provider *oidcauth.Provider) {
	authURL, err := provider.Begin(w)
	if err != nil {
		slog.Error("OIDC login: failed to start", append(logger.RequestAttrs(r), "error", err)...)
		writeError(w, http.StatusInternalServerError, "failed to start sign-in")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, authURL, http.StatusFound)
}

// oidcExchange finishes the login the /login/oidc page posts back: it
// verifies the provider's answer, then signs in like the Google login does,
// through findOrCreateUser and its signup and access rules.
func (h *Handler) oidcExchange(w http.ResponseWriter, r *http.Request, provider *oidcauth.Provider) {
	var req OIDCExchangeRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxOIDCExchangeBytes)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Code == "" || req.State == "" {
		writeError(w, http.StatusBadRequest, "code and state are required")
		return
	}

	identity, err := provider.Finish(r.Context(), w, r, req.Code, req.State)
	switch {
	case errors.Is(err, oidcauth.ErrInvalidTransaction):
		writeErrorCode(w, http.StatusBadRequest, oidcCodeStateInvalid, "the sign-in expired or did not match; start again")
		return
	case errors.Is(err, oidcauth.ErrCodeRejected):
		writeErrorCode(w, http.StatusBadRequest, googleLoginCodeInvalidOAuthCode, "the identity provider rejected the sign-in code")
		return
	case errors.Is(err, oidcauth.ErrEmailNotVerified):
		writeErrorCode(w, http.StatusForbidden, oidcCodeEmailUnverified, "the identity provider did not confirm a verified email address")
		return
	case err != nil:
		slog.Error("OIDC login failed", append(logger.RequestAttrs(r), "error", err)...)
		writeError(w, http.StatusBadGateway, "sign-in with the identity provider failed")
		return
	}

	email := identity.Email
	if auth.IsTemporarilyDisabledUserEmail(email) {
		writeErrorCode(w, http.StatusForbidden, googleLoginCodeAccountDisabled, auth.TemporarilyDisabledUserError)
		return
	}
	user, isNew, err := h.findOrCreateUser(r.Context(), email)
	if err != nil {
		if writeGoogleLoginActionableError(w, err) {
			return
		}
		slog.Warn("OIDC login: user lookup or creation failed", append(logger.RequestAttrs(r), "error", err, "email", email)...)
		writeError(w, http.StatusInternalServerError, "failed to create user")
		return
	}
	if isNew {
		evt := analytics.Signup(uuidToString(user.ID), user.Email, signupSourceFromRequest(r))
		evt.Properties["auth_method"] = "oidc"
		obsmetrics.RecordEvent(h.Analytics, h.Metrics, evt)
		// A new account is named after the email's local part; the
		// provider's display name is better when it sent one.
		if identity.Name != "" && user.Name == strings.Split(email, "@")[0] {
			updated, err := h.Queries.UpdateUser(r.Context(), db.UpdateUserParams{
				ID:        user.ID,
				Name:      identity.Name,
				AvatarUrl: user.AvatarUrl,
			})
			if err == nil {
				user = updated
			}
		}
	}

	tokenString, err := h.issueJWT(user)
	if err != nil {
		if writeGoogleLoginActionableError(w, err) {
			return
		}
		slog.Warn("OIDC login failed", append(logger.RequestAttrs(r), "error", err, "email", email)...)
		writeError(w, http.StatusInternalServerError, "failed to generate token")
		return
	}
	if err := auth.SetAuthCookies(w, tokenString); err != nil {
		slog.Warn("failed to set auth cookies", "error", err)
	}
	if h.CFSigner != nil {
		for _, cookie := range h.CFSigner.SignedCookies(time.Now().Add(auth.AuthTokenTTL())) {
			http.SetCookie(w, cookie)
		}
	}

	slog.Info("user logged in via OIDC", append(logger.RequestAttrs(r), "user_id", uuidToString(user.ID), "issuer", identity.Issuer)...)
	writeJSON(w, http.StatusOK, LoginResponse{
		Token: tokenString,
		User:  h.userToResponse(user),
	})
}
