// Added by the mouse9527/multica fork: the owner's to-do counts travel in the turn's message, not in the agent's instructions (M-1112).

package handler

import (
	"context"
	"log/slog"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// forkOwnerTodoCounts puts how the chat's to-do book stands ahead of a claimed
// chat turn's input. The counts change from turn to turn, and the daemon
// writes the instructions to a file (CLAUDE.md) that Claude Code sends again
// in full whenever it changed, so they must not be in the instructions. Only
// the claim response carries the line: the stored chat message, which the
// owner sees, stays as it was written.
//
// It runs last in the chat claim: an iteration at the claim moves the turn and
// the book to a new chat, and task.ChatSessionID then names that chat. A chat
// without the book gets nothing; so does a failed read, which must not cost
// the turn.
func (h *Handler) forkOwnerTodoCounts(ctx context.Context, task *db.AgentTaskQueue, agent db.Agent, resp *AgentTaskResponse) {
	if !h.ownerTodoBookOfTask(ctx, task, agent).has {
		return
	}
	open, decided, settling, err := h.routerStore().OwnerTodoCounts(ctx, uuidToString(agent.WorkspaceID), uuidToString(task.ChatSessionID))
	if err != nil {
		slog.Warn("owner to-do: counts read failed; claiming without them",
			"task_id", uuidToString(task.ID), "chat_session_id", uuidToString(task.ChatSessionID), "error", err)
		return
	}
	prependTurnLine(resp, agentrouter.OwnerTodoCountsLine(open, decided, settling))
}

// prependTurnLine puts line ahead of everything the daemon may render as this
// turn's input. ChatResumeMessage replaces ChatMessage when a retry resumes
// its session, and the daemon expects both to open with the same text.
func prependTurnLine(resp *AgentTaskResponse, line string) {
	ahead := func(input string) string {
		if input == "" {
			return line
		}
		return line + "\n\n---\n\n" + input
	}
	// The thread name of an untitled chat is its input. The daemon tells the
	// two apart by comparing them, to keep message text off its health page.
	untitled := resp.ThreadName != "" && resp.ThreadName == resp.ChatMessage
	resp.ChatMessage = ahead(resp.ChatMessage)
	if untitled {
		resp.ThreadName = resp.ChatMessage
	}
	if resp.ChatResumeMessage != nil {
		resume := ahead(*resp.ChatResumeMessage)
		resp.ChatResumeMessage = &resume
	}
}
