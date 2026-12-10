// Added by the mouse9527/multica fork: open owner to-do cards keep a chat's badge lit (M-733).

package handler

import (
	"context"
	"log/slog"

	"github.com/multica-ai/multica/server/internal/agentrouter"
)

// hydrateChatSessionOwnerTodos fills OwnerTodoOpen on the listed chats: the
// number of cards in the chat's to-do book still waiting for the owner's
// choice. The clients show that number as the chat's badge while it is above
// zero, whatever has been read, so an open decision does not disappear when
// the chat is opened. Only chats on the book's rules (owner_todo_all) get it;
// with the flag off the field is omitted and the list is what upstream
// returns.
//
// Archived chats get it too, and the clients ignore it while the chat is
// archived. Restoring the chat elsewhere only patches its status in the
// cached list (chat:session_updated), so the count must already be there: a
// list read on restore could reach a replica that has not replayed the
// restore yet and put the row back as archived.
//
// A failed read leaves the field out and is logged: the badge then falls back
// to the unread count, which is better than failing the whole chat list.
func (h *Handler) hydrateChatSessionOwnerTodos(ctx context.Context, workspaceID string, sessions []ChatSessionResponse) {
	if len(sessions) == 0 || h.DB == nil {
		return
	}
	if !agentrouter.OwnerTodoBadgeApplies(agentrouter.OwnerTodoScopeFromFlags(ctx, h.FeatureFlags)) {
		return
	}
	ids := make([]string, 0, len(sessions))
	for _, s := range sessions {
		ids = append(ids, s.ID)
	}
	counts, err := agentrouter.OpenOwnerTodoCounts(ctx, h.routerStore().DB, workspaceID, ids)
	if err != nil {
		slog.Warn("owner to-do: count open cards for the chat list failed", "workspace_id", workspaceID, "error", err)
		return
	}
	for i := range sessions {
		sessions[i].OwnerTodoOpen = counts[sessions[i].ID]
	}
}
