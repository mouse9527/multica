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

// mountRouterExclusions registers the excluded trees of a subscription and
// the requests between Super Agents to drop a shared tree. Exclusions are
// changed under the subscription's own rules (canChangeRouterSubscription),
// so a Super Agent may exclude from its own subscription, and from another
// agent's only on the authority of the member who started its run. To have
// the other side drop a tree, it asks: the asked Super Agent excludes the
// tree from its own subscription or declines.
func (h *Handler) mountRouterExclusions(r chi.Router) {
	r.Get("/subscriptions/{id}/exclusions", h.ListRouterExclusions)
	r.Post("/subscriptions/{id}/exclusions", h.AddRouterExclusion)
	r.Delete("/subscriptions/{id}/exclusions/{issue}", h.RemoveRouterExclusion)
	r.Post("/subscriptions/{id}/exclusion-requests", h.RequestRouterExclusion)
	r.Post("/subscriptions/{id}/exclusion-requests/decline", h.DeclineRouterExclusionRequest)
}

func (h *Handler) routerExclusionFail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, agentrouter.ErrExclusionNotFound) || errors.Is(err, agentrouter.ErrExclusionRequestNotFound) {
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

type RequestRouterExclusionRequest struct {
	// Issue is the root of the shared tree: a key (M-12) or UUID.
	Issue string `json:"issue"`
	// FromSubscriptionID is the asking Super Agent's subscription.
	FromSubscriptionID string `json:"from_subscription_id"`
	Reason             string `json:"reason"`
}

// RequestRouterExclusion asks subscription {id} to drop a tree it shares
// with from_subscription_id. The caller needs the right to change the
// asking subscription, not the asked one: the request changes no scope.
// Dispatch delivers it to the asked chat. Answers 201 with the request.
func (h *Handler) RequestRouterExclusion(w http.ResponseWriter, r *http.Request) {
	target, ok := h.loadRouterSubscription(w, r)
	if !ok {
		return
	}
	var req RequestRouterExclusionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	ref := strings.TrimSpace(req.Issue)
	if ref == "" {
		writeError(w, http.StatusBadRequest, "issue is required")
		return
	}
	fromID, ok := parseUUIDOrBadRequest(w, strings.TrimSpace(req.FromSubscriptionID), "from_subscription_id")
	if !ok {
		return
	}
	from, err := h.routerStore().Get(r.Context(), target.WorkspaceID, uuidToString(fromID))
	if err != nil {
		h.routerFail(w, r, err)
		return
	}
	change, ok := h.canChangeRouterSubscription(w, r, from)
	if !ok {
		return
	}
	issue, ok := h.loadIssueForUser(w, r, ref)
	if !ok {
		return
	}
	out, err := h.routerStore().RequestExclusion(r.Context(), target, from, agentrouter.AddExclusionParams{
		IssueID:    uuidToString(issue.ID),
		Identifier: fmt.Sprintf("%s-%d", h.getIssuePrefix(r.Context(), issue.WorkspaceID), issue.Number),
		Reason:     req.Reason,
		Change:     change,
	})
	if err != nil {
		h.routerFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

type DeclineRouterExclusionRequestRequest struct {
	// Issue is the root of the tree the subscription was asked to drop: a
	// key, or the UUID the batch gave for a root the reader cannot see.
	Issue string `json:"issue"`
	// FromSubscriptionID names the asking subscription; empty declines
	// every request on that tree.
	FromSubscriptionID string `json:"from_subscription_id"`
}

// DeclineRouterExclusionRequest records that subscription {id} keeps a tree
// it was asked to drop; each decline is delivered back to the asking chat.
// Only who may change the subscription can decline for it. A UUID names the
// request's root without reading the issue: declining touches only the
// subscription's own request rows, and a root the reader cannot see can
// only be declined. Answers 200 with the requests it answered.
func (h *Handler) DeclineRouterExclusionRequest(w http.ResponseWriter, r *http.Request) {
	target, ok := h.loadRouterSubscription(w, r)
	if !ok {
		return
	}
	var req DeclineRouterExclusionRequestRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	ref := strings.TrimSpace(req.Issue)
	if ref == "" {
		writeError(w, http.StatusBadRequest, "issue is required")
		return
	}
	from := strings.TrimSpace(req.FromSubscriptionID)
	if from != "" {
		id, ok := parseUUIDOrBadRequest(w, from, "from_subscription_id")
		if !ok {
			return
		}
		from = uuidToString(id)
	}
	if _, ok := h.canChangeRouterSubscription(w, r, target); !ok {
		return
	}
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
	out, err := h.routerStore().DeclineExclusionRequest(r.Context(), target, issueID, from)
	if err != nil {
		h.routerExclusionFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": out})
}
