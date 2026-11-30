// Added by the mouse9527/multica fork: a Super Agent chat's working panel (M-356).

package handler

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/multica-ai/multica/server/internal/featureflags"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// mountRouterChatWorking registers the panel's two reads. Both answer 404
// while router_chat_working (or anything it needs) is off.
func (h *Handler) mountRouterChatWorking(r chi.Router) {
	r.Get("/chats/{chatId}/working", h.GetRouterChatWorking)
	r.Get("/chats/{chatId}/scope-issues", h.GetRouterChatScopeIssues)
}

// GetRouterChatWorking lists the issues in a Super Agent chat's scopes that
// an agent is working on, with the runs on each.
func (h *Handler) GetRouterChatWorking(w http.ResponseWriter, r *http.Request) {
	workspaceID, chatID, hidden, ok := h.routerChatWorkingRequest(w, r)
	if !ok {
		return
	}
	issues, err := h.routerStore().ChatWorking(r.Context(), workspaceID, chatID, hidden)
	if err != nil {
		h.routerFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chat_session_id": chatID, "issues": issues})
}

// GetRouterChatScopeIssues lists the ids of the issues in a Super Agent
// chat's scopes, which the client uses to pick the run events that concern
// the chat.
func (h *Handler) GetRouterChatScopeIssues(w http.ResponseWriter, r *http.Request) {
	workspaceID, chatID, hidden, ok := h.routerChatWorkingRequest(w, r)
	if !ok {
		return
	}
	ids, err := h.routerStore().ChatScopeIssueIDs(r.Context(), workspaceID, chatID, hidden)
	if err != nil {
		h.routerFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chat_session_id": chatID, "issue_ids": ids})
}

// routerChatWorkingRequest checks the flag and that the caller started the
// chat: a Super Agent answers to its chat's creator, so no one else reads
// what it covers. A chat of someone else's answers 404, as an unknown one.
// It returns the projects the caller cannot see.
func (h *Handler) routerChatWorkingRequest(w http.ResponseWriter, r *http.Request) (workspaceID, chatID string, hidden []string, ok bool) {
	if !featureflags.RouterChatWorkingEnabled(r.Context(), h.FeatureFlags) {
		writeError(w, http.StatusNotFound, "not found")
		return "", "", nil, false
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return "", "", nil, false
	}
	workspaceID = h.resolveWorkspaceID(r)
	if workspaceID == "" {
		writeError(w, http.StatusBadRequest, "workspace_id is required")
		return "", "", nil, false
	}
	id, ok := parseUUIDOrBadRequest(w, chi.URLParam(r, "chatId"), "chat id")
	if !ok {
		return "", "", nil, false
	}
	chat, err := h.Queries.GetChatSessionInWorkspace(r.Context(), db.GetChatSessionInWorkspaceParams{
		ID: id, WorkspaceID: parseUUID(workspaceID),
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		h.routerFail(w, r, err)
		return "", "", nil, false
	}
	if err != nil || uuidToString(chat.CreatorID) != userID {
		writeError(w, http.StatusNotFound, "chat session not found")
		return "", "", nil, false
	}
	hidden, ok = h.routerHiddenProjects(w, r, workspaceID)
	if !ok {
		return "", "", nil, false
	}
	return workspaceID, uuidToString(chat.ID), hidden, true
}
