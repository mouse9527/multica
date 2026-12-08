// Added by the mouse9527/multica fork: pending events in a Super Agent chat (M-659).

package handler

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/featureflags"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// mountRouterChatPending registers what a Super Agent chat has waiting to be
// sent and the request to send it now. Both answer 404 unless batches go into
// chats (router_dispatch and router_chat), and only to the chat's creator.
func (h *Handler) mountRouterChatPending(r chi.Router) {
	r.Get("/chats/{chatId}/pending", h.GetRouterChatPending)
	r.With(RequireHumanActor).Post("/chats/{chatId}/pending/send", h.SendRouterChatPending)
}

// GetRouterChatPending lists the events the chat will be sent in its next
// batches and when the first one is due.
func (h *Handler) GetRouterChatPending(w http.ResponseWriter, r *http.Request) {
	workspaceID, chatID, hidden, ok := h.routerChatPendingRequest(w, r)
	if !ok {
		return
	}
	pending, err := h.routerStore().ChatPending(r.Context(), workspaceID, chatID, hidden)
	if err != nil {
		h.routerFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, pending)
}

// SendRouterChatPending sends the chat's pending batches now, as ordinary
// batches. It answers with what it sent and what is pending afterwards: a
// batch the scheduler is sending at the same moment is sent once, by
// whichever gets there first, and one held back by the chat's previous batch
// turn stays pending (blocked).
func (h *Handler) SendRouterChatPending(w http.ResponseWriter, r *http.Request) {
	workspaceID, chatID, hidden, ok := h.routerChatPendingRequest(w, r)
	if !ok {
		return
	}
	res, err := agentrouter.SendChatNow(r.Context(), workspaceID, chatID)
	if errors.Is(err, agentrouter.ErrSendNowUnavailable) {
		writeError(w, http.StatusServiceUnavailable, "batches are not sent into chats on this server")
		return
	}
	if err != nil {
		h.routerFail(w, r, err)
		return
	}
	pending, err := h.routerStore().ChatPending(r.Context(), workspaceID, chatID, hidden)
	if err != nil {
		h.routerFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dispatched": res.Dispatched, "pending": pending})
}

// routerChatPendingRequest checks the flags and that the caller started the
// chat: a chat of someone else's answers 404, as an unknown one. It returns
// the projects the caller cannot see.
func (h *Handler) routerChatPendingRequest(w http.ResponseWriter, r *http.Request) (workspaceID, chatID string, hidden []string, ok bool) {
	ctx := r.Context()
	if !featureflags.RouterDispatchEnabled(ctx, h.FeatureFlags) || !featureflags.RouterChatEnabled(ctx, h.FeatureFlags) {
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
	chat, err := h.Queries.GetChatSessionInWorkspace(ctx, db.GetChatSessionInWorkspaceParams{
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
