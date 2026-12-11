// Added by the mouse9527/multica fork: the owner's choices made close together on the to-do bar reach the agent in one message (M-794).

package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/service"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// ownerTodoRoundSendTries bounds how many times one hand-over sends what is
// left of a round after another hand-over's message took part of it
// (sendOwnerTodoDecisions); the sweep picks up anything still left.
const ownerTodoRoundSendTries = 3

// ownerTodoDecisionsMessage is the owner's message that hands a round of
// choices to the agent (agentrouter.Store.OwnerTodoHandOverRound). One choice
// is worded as before (ownerTodoDecisionMessage). Several are one message, a
// line per choice under a line that counts them, each line worded as a single
// choice is after the prefix, so the agent reads every to-do's id, option and
// revision and acknowledges each on its own:
//
//	Decided in the to-do book: 2 to-dos at once.
//	- to-do "Merge?" → option "B": "No, wait" (to-do <id>, revision 3). Act on it, then run `multica todo ack <id>`.
//	- to-do "Deploy?" → option "A" (to-do <id>, revision 1). Act on it, then run `multica todo ack <id>`.
//
// packages/core/router/owner-todo-message.ts reads this exact form for the
// owner's chat: keep the two in step.
func ownerTodoDecisionsMessage(todos []agentrouter.OwnerTodo) string {
	if len(todos) == 1 {
		return ownerTodoDecisionMessage(todos[0])
	}
	var b strings.Builder
	b.WriteString(agentrouter.OwnerTodoDecisionMessagePrefix)
	b.WriteString(strconv.Itoa(len(todos)))
	b.WriteString(" to-dos at once.")
	for _, todo := range todos {
		b.WriteString("\n- ")
		b.WriteString(ownerTodoDecisionLine(todo))
	}
	return b.String()
}

// ownerTodoRoundMessage is the message the chat accepted under submission,
// whatever it held: its id and content. A hand-over reads it when its own
// message for the round differs from the one already sent (the receipt
// refuses a second payload under one submission), to mark the cards it holds.
func (h *Handler) ownerTodoRoundMessage(ctx context.Context, chat db.ChatSession, submission string) (string, string, error) {
	receipt, err := h.Queries.GetChatSubmissionReceipt(ctx, db.GetChatSubmissionReceiptParams{
		ChatSessionID: chat.ID, WorkspaceID: chat.WorkspaceID, InitiatorUserID: chat.CreatorID,
		ActorType: "member", ActorID: chat.CreatorID, SubmissionID: parseUUID(submission),
	})
	if err != nil {
		return "", "", fmt.Errorf("read the round's submission receipt: %w", err)
	}
	var accepted service.ChatSubmissionResponse
	if err := json.Unmarshal(receipt.Response, &accepted); err != nil {
		return "", "", fmt.Errorf("decode the round's submission receipt: %w", err)
	}
	msg, err := h.Queries.GetChatMessage(ctx, parseUUID(accepted.MessageID))
	if err != nil {
		return "", "", fmt.Errorf("read the round's decision message: %w", err)
	}
	if msg.ChatSessionID != chat.ID || !strings.HasPrefix(msg.Content, agentrouter.OwnerTodoDecisionMessagePrefix) {
		return "", "", fmt.Errorf("the round's submission names message %s, not a decision message of the chat", accepted.MessageID)
	}
	return accepted.MessageID, msg.Content, nil
}
