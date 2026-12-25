// Added by the mouse9527/multica fork: chat batches without what the session already has (M-1113).

package handler

import (
	"context"
	"log/slog"
	"strings"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/featureflags"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// forkResumedBatchClaim runs last in a chat claim, once it is settled whether
// the turn resumes a session. A Super Agent batch that does gets a short form
// in ChatResumeMessage (agentrouter.ResumedChatBatch); ChatMessage stays whole
// for the daemon to use when the resume fails. A failed check leaves the turn
// with the whole batch.
func (h *Handler) forkResumedBatchClaim(ctx context.Context, task *db.AgentTaskQueue, resp *AgentTaskResponse) {
	if resp.PriorSessionID == "" || resp.PriorSessionResumeUnavailable || resp.ChatResumeMessage != nil ||
		!strings.HasPrefix(resp.ChatMessage, agentrouter.RouterBatchLabel) ||
		!featureflags.RouterChatEnabled(ctx, h.FeatureFlags) || !h.FeatureFlags.IsEnabled(ctx, agentrouter.FlagBatchDelta, false) {
		return
	}
	slim, ok, err := h.routerStore().ResumedChatBatch(ctx, uuidToString(task.ChatSessionID), uuidToString(task.ID), resp.PriorSessionID, resp.ChatMessage)
	if err != nil {
		slog.Warn("router: shortening a resumed batch failed; delivering it whole",
			"task_id", uuidToString(task.ID), "chat_session_id", uuidToString(task.ChatSessionID), "error", err)
		return
	}
	if !ok {
		return
	}
	resp.ChatResumeMessage = &slim
	slog.Info("router: resumed batch shortened", "task_id", uuidToString(task.ID),
		"chat_session_id", uuidToString(task.ChatSessionID), "bytes", len(resp.ChatMessage), "resumed_bytes", len(slim))
}
