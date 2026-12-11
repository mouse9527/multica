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

// mountRouterExclusions registers the excluded trees of a subscription.
// Members change them under the subscription's own rules
// (canChangeRouterSubscription); an agent only on its own subscriptions
// (canChangeRouterExclusions).
func (h *Handler) mountRouterExclusions(r chi.Router) {
	r.Get("/subscriptions/{id}/exclusions", h.ListRouterExclusions)
	r.Post("/subscriptions/{id}/exclusions", h.AddRouterExclusion)
	r.Delete("/subscriptions/{id}/exclusions/{issue}", h.RemoveRouterExclusion)
}

// canChangeRouterExclusions is canChangeRouterSubscription, except that an
// agent changes the excluded trees of its own subscriptions only, even in a
// run whose member could change the other agent's: two Super Agents settle
// an overlap by each applying the same rule to its own side, and neither
// changes the other's scope.
func (h *Handler) canChangeRouterExclusions(w http.ResponseWriter, r *http.Request, sub agentrouter.Subscription) (agentrouter.Change, bool) {
	change, ok := h.canChangeRouterSubscription(w, r, sub)
	if !ok {
		return change, false
	}
	if change.ActorType == "agent" && change.ActorID != sub.AgentID {
		writeError(w, http.StatusForbidden, "an agent can exclude issues only from its own subscriptions; "+
			"when the overlap rule says the other side drops an issue, that side excludes it in its own batch")
		return change, false
	}
	return change, true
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
	change, ok := h.canChangeRouterExclusions(w, r, sub)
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
	change, ok := h.canChangeRouterExclusions(w, r, sub)
	if !ok {
		return
	}
	ref := strings.TrimSpace(chi.URLParam(r, "issue"))
	var issueID string
	if id, err := util.ParseUUID(ref); err == nil {
		issueID = uuidToString(id)
	} else {
		issue, ok := h.loadIssueForUser(w, r, ref)
		if !ok {
			return
		}
		issueID = uuidToString(issue.ID)
	}
	if err := h.routerStore().RemoveExclusion(r.Context(), sub, issueID, change); err != nil {
		h.routerExclusionFail(w, r, err)
		return
	}
	h.publishRouterSubscriptionChanged(sub.WorkspaceID, sub.ID, routerChangeUpdated, change.ActorType, change.ActorID)
	w.WriteHeader(http.StatusNoContent)
}
