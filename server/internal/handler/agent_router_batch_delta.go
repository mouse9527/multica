// Added by the mouse9527/multica fork: chat batches without what the session already has (M-1113).

package handler

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/pkg/agent"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

// refusedResumeGetsWholeInput reports whether a turn on this runtime gets
// chat_message when its session refuses the resume. For most runtimes the
// daemon starts the turn over with the whole input. The codex and hermes
// adapters open a new thread themselves and send it the prompt they have, which
// has the whole input only on a daemon that says so.
func refusedResumeGetsWholeInput(r *http.Request, provider string) bool {
	if requestHasClientCapability(r, protocol.DaemonCapabilityFreshThreadWholeInputV1) {
		return true
	}
	family, known := agent.RuntimeProtocolFamily(provider)
	return known && family != "codex" && family != "hermes"
}

// forkResumedBatchClaim runs in a chat claim once it is settled whether the
// turn resumes a session, and before forkOwnerTodoCounts: it needs the batch as
// it is stored, and the counts then go ahead of both forms. A Super Agent batch that does gets a short form
// in ChatResumeMessage (agentrouter.ResumedChatBatch); ChatMessage stays whole
// for the daemon to use when the resume fails, and a daemon that would not gets
// no short form. A failed check leaves the turn with the whole batch.
func (h *Handler) forkResumedBatchClaim(r *http.Request, task *db.AgentTaskQueue, provider string, resp *AgentTaskResponse) {
	ctx := r.Context()
	if resp.PriorSessionID == "" || resp.PriorSessionResumeUnavailable || resp.ChatResumeMessage != nil ||
		!strings.HasPrefix(resp.ChatMessage, agentrouter.RouterBatchLabel) || !refusedResumeGetsWholeInput(r, provider) ||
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
