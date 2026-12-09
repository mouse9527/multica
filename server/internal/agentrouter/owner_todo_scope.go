// Added by the mouse9527/multica fork: which chats have the owner's to-do book, the pilot (M-700) or every Super Agent chat (M-714).

package agentrouter

import (
	"context"

	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/pkg/featureflag"
)

// OwnerTodoScope says which chats have the owner's to-do book, and which of
// them run on the book's rules (ChatHasOwnerTodoRules): decisions go into the
// book only, replies end without the numbered 「需要你处理」 list, the to-do bar
// shows even while empty and numbers the cards, and the agent records the
// choices the owner types (chat_turn.go, dispatch.go). A chat that has the
// book without its rules is a pilot chat (M-700) while All is off: it keeps
// the pilot's rules, so turning All off puts every chat back as it was.
type OwnerTodoScope struct {
	// All gives the book to every Super Agent chat: a chat at least one
	// Router subscription is bound to. A chat iteration moves the bindings
	// and the book to the new chat, so the new chat has it too. A chat whose
	// book still has open or undecided items keeps it after its last
	// subscription is unbound, so no decision is stranded.
	All bool
	// Pilot lists the chats of the pilot (featureflags.OwnerTodoChatsEnv);
	// they have the book whatever All says, as ChatInOwnerTodoPilot reads it,
	// and its rules only with All on.
	Pilot []string
}

// None reports whether no chat has the book.
func (sc OwnerTodoScope) None() bool { return !sc.All && len(sc.Pilot) == 0 }

// OwnerTodoScopeFromFlags is the scope the flags give: nothing while
// owner_todo_v1 is off, every Super Agent chat with owner_todo_all on, and
// the pilot's chats either way.
func OwnerTodoScopeFromFlags(ctx context.Context, flags *featureflag.Service) OwnerTodoScope {
	return OwnerTodoScope{
		All:   featureflags.OwnerTodoAllEnabled(ctx, flags),
		Pilot: featureflags.OwnerTodoPilotChats(ctx, flags),
	}
}

// ChatHasOwnerTodoBook reports whether the chat has the book in scope. A
// pilot has one holder: a listed chat that was never iterated, or the chat a
// listed chat's pilot moved to (CarryOwnerTodoPilot), so a listed chat
// restored from the archive after its iteration is outside the pilot.
func ChatHasOwnerTodoBook(ctx context.Context, q Querier, workspaceID, chatSessionID string, scope OwnerTodoScope) (bool, error) {
	if scope.None() {
		return false, nil
	}
	pilot := scope.Pilot
	if pilot == nil {
		// A nil slice is sent as NULL, and "= ANY(NULL)" would make the
		// whole answer NULL.
		pilot = []string{}
	}
	var in bool
	err := q.QueryRow(ctx, `
		SELECT ($3::bool AND (
			EXISTS (SELECT 1 FROM router_chat_anchor WHERE workspace_id = $1::uuid AND chat_session_id = $2::uuid)
			OR EXISTS (SELECT 1 FROM router_owner_todo
			           WHERE workspace_id = $1::uuid AND chat_session_id = $2::uuid AND status IN ('open', 'decided'))
		)) OR EXISTS (
			SELECT 1 FROM router_owner_todo_pilot
			WHERE workspace_id = $1::uuid AND chat_session_id = $2::uuid AND pilot_chat_session_id = ANY($4::uuid[])
		) OR ($2::uuid = ANY($4::uuid[]) AND NOT EXISTS (
			SELECT 1 FROM router_owner_todo_pilot WHERE workspace_id = $1::uuid AND pilot_chat_session_id = $2::uuid
		))`,
		workspaceID, chatSessionID, scope.All, pilot).Scan(&in)
	return in, err
}

// ChatHasOwnerTodoRules reports whether the chat runs on the book's rules:
// owner_todo_all is on and the chat has the book. With it off no chat does,
// and a pilot chat keeps the book with the pilot's rules.
func ChatHasOwnerTodoRules(ctx context.Context, q Querier, workspaceID, chatSessionID string, scope OwnerTodoScope) (bool, error) {
	if !scope.All {
		return false, nil
	}
	return ChatHasOwnerTodoBook(ctx, q, workspaceID, chatSessionID, scope)
}
