// Added by the mouse9527/multica fork: issue trees left out of a Super Agent subscription (M-802).

package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/util"
)

// mountRouterExclusions registers the excluded trees of a subscription. They
// are changed under the subscription's own rules
// (canChangeRouterSubscription), so a Super Agent may exclude from its own
// subscription, and from another agent's on the authority of the member who
// started its run.
func (h *Handler) mountRouterExclusions(r chi.Router) {
	r.Get("/subscriptions/{id}/exclusions", h.ListRouterExclusions)
	r.Post("/subscriptions/{id}/exclusions", h.AddRouterExclusion)
	r.Delete("/subscriptions/{id}/exclusions/{issue}", h.RemoveRouterExclusion)
}

func (h *Handler) routerExclusionFail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, agentrouter.ErrExclusionNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	h.routerFail(w, r, err)
}

func (h *Handler) ListRouterExclusions(w http.ResponseWriter, r *http.Request) {
	sub, ok := h.loadRouterSubscription(w, r)
	if !ok {
		return
	}
	hidden, ok := h.routerHiddenProjects(w, r, sub.WorkspaceID)
	if !ok {
		return
	}
	out, err := h.routerStore().ListExclusions(r.Context(), sub.WorkspaceID, sub.ID, hidden)
	if err != nil {
		h.routerFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"subscription_id": sub.ID, "exclusions": out})
}

type AddRouterExclusionRequest struct {
	// Issue is the root of the tree to exclude: a key (M-12) or UUID.
	Issue  string `json:"issue"`
	Reason string `json:"reason"`
}

// AddRouterExclusion answers 201 with the new exclusion, or 200 with the
// existing one when the issue is already excluded.
func (h *Handler) AddRouterExclusion(w http.ResponseWriter, r *http.Request) {
	sub, ok := h.loadRouterSubscription(w, r)
	if !ok {
		return
	}
	var req AddRouterExclusionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	ref := strings.TrimSpace(req.Issue)
	if ref == "" {
		writeError(w, http.StatusBadRequest, "issue is required")
		return
	}
	change, ok := h.canChangeRouterSubscription(w, r, sub)
	if !ok {
		return
	}
	issue, ok := h.loadIssueForUser(w, r, ref)
	if !ok {
		return
	}
	identifier := fmt.Sprintf("%s-%d", h.getIssuePrefix(r.Context(), issue.WorkspaceID), issue.Number)
	x, created, err := h.routerStore().AddExclusion(r.Context(), sub, agentrouter.AddExclusionParams{
		IssueID:    uuidToString(issue.ID),
		Identifier: identifier,
		Reason:     req.Reason,
		Change:     change,
	})
	if err != nil {
		h.routerFail(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
		h.publishRouterSubscriptionChanged(sub.WorkspaceID, sub.ID, routerChangeUpdated, change.ActorType, change.ActorID)
	}
	writeJSON(w, status, x)
}

// RemoveRouterExclusion takes an excluded tree back into the scope. The
// {issue} param is a key or UUID; a UUID also works for an issue deleted
// since it was excluded.
func (h *Handler) RemoveRouterExclusion(w http.ResponseWriter, r *http.Request) {
	sub, ok := h.loadRouterSubscription(w, r)
	if !ok {
		return
	}
	change, ok := h.canChangeRouterSubscription(w, r, sub)
	if !ok {
		return
	}
	ref := strings.TrimSpace(chi.URLParam(r, "issue"))
	issueID, identifier := "", ref
	if id, err := util.ParseUUID(ref); err == nil {
		issueID = uuidToString(id)
	} else {
		issue, ok := h.loadIssueForUser(w, r, ref)
		if !ok {
			return
		}
		issueID = uuidToString(issue.ID)
		identifier = fmt.Sprintf("%s-%d", h.getIssuePrefix(r.Context(), issue.WorkspaceID), issue.Number)
	}
	if err := h.routerStore().RemoveExclusion(r.Context(), sub, issueID, identifier, change); err != nil {
		h.routerExclusionFail(w, r, err)
		return
	}
	h.publishRouterSubscriptionChanged(sub.WorkspaceID, sub.ID, routerChangeUpdated, change.ActorType, change.ActorID)
	w.WriteHeader(http.StatusNoContent)
}
