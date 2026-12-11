// Added by the mouse9527/multica fork: the owner's choices made close together on the to-do bar reach the agent in one message (M-794).

package handler

import (
	"strconv"
	"strings"

	"github.com/multica-ai/multica/server/internal/agentrouter"
)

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
