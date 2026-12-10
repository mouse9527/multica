// Added by the mouse9527/multica fork: undoing a choice on an owner to-do card before it reaches the agent (M-741).

package agentrouter

import (
	"errors"
	"testing"
	"time"
)

// settle moves the owner's choice on the card back past the undo window, as
// if the window had passed, and returns its time as it now stands.
func (e *env) settle(id string) time.Time {
	e.t.Helper()
	e.fx.Exec(e.t, `UPDATE router_owner_todo SET decided_at = decided_at - interval '11 seconds' WHERE id = $1`, id)
	var at time.Time
	if err := pool.QueryRow(e.ctx, `SELECT decided_at FROM router_owner_todo WHERE id = $1`, id).Scan(&at); err != nil {
		e.t.Fatal(err)
	}
	return at
}

// A choice on the card settles OwnerTodoUndoWindow after it was made: until
// then the owner can undo it, the agent's view hides it, the counts call it
// settling, and the read that hands it over says how long to wait.
func TestOwnerTodoUndoWindow(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	todo := e.addTodo(chat, "Merge the release PR?")

	chosen, err := e.store.DecideOwnerTodo(e.ctx, chat, todo.ID, "A", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !chosen.Settling() || chosen.UndoLeftMs > OwnerTodoUndoWindow.Milliseconds() || chosen.DecidedAt == nil {
		t.Fatalf("decided = %+v, want it settling", chosen)
	}
	if seen := chosen.ForAgent(); seen.Status != TodoSettling || seen.ChosenKey != nil || seen.ChosenRevision != nil || seen.DecidedAt != nil || seen.DecidedVia != nil {
		t.Fatalf("agent's view = %+v", seen)
	}
	if open, decided, settling, err := e.store.OwnerTodoCounts(e.ctx, chat.WorkspaceID, chat.ChatSessionID); err != nil || open != 0 || decided != 0 || settling != 1 {
		t.Fatalf("counts = %d open, %d decided, %d settling (%v)", open, decided, settling, err)
	}
	if _, wait, err := e.store.SettleOwnerTodoDecision(e.ctx, chat, todo.ID, *chosen.DecidedAt); err != nil || wait <= 0 || wait > OwnerTodoUndoWindow {
		t.Fatalf("settle while settling: wait %v (%v)", wait, err)
	}

	// Only the owner, in the card's chat.
	other := chat
	other.OwnerUserID = e.fx.User(t, "someone else", "someone-"+todo.ID+"@example.test")
	if _, err := e.store.UndoOwnerTodoDecision(e.ctx, other, todo.ID); !errors.Is(err, ErrTodoNotFound) {
		t.Fatalf("another user's undo: %v, want ErrTodoNotFound", err)
	}
	elsewhere := e.todoChat(e.agentA)
	if _, err := e.store.UndoOwnerTodoDecision(e.ctx, elsewhere, todo.ID); !errors.Is(err, ErrTodoNotFound) {
		t.Fatalf("undo through another chat: %v, want ErrTodoNotFound", err)
	}

	undone, err := e.store.UndoOwnerTodoDecision(e.ctx, chat, todo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if undone.Status != TodoOpen || undone.ChosenKey != nil || undone.ChosenRevision != nil || undone.DecidedBy != nil || undone.DecidedAt != nil ||
		undone.Revision != 1 || undone.UndoLeftMs != 0 {
		t.Fatalf("undone = %+v, want open at revision 1 with no choice", undone)
	}
	if _, err := e.store.UndoOwnerTodoDecision(e.ctx, chat, todo.ID); !errors.Is(err, ErrTodoUndoClosed) {
		t.Fatalf("undoing an open card: %v, want ErrTodoUndoClosed", err)
	}
	if _, _, err := e.store.SettleOwnerTodoDecision(e.ctx, chat, todo.ID, *chosen.DecidedAt); !errors.Is(err, ErrTodoUndoClosed) {
		t.Fatalf("settle after the undo: %v, want ErrTodoUndoClosed", err)
	}

	// Chosen again, on the same revision: the earlier choice's hand-over
	// does not take the new one.
	again, err := e.store.DecideOwnerTodo(e.ctx, chat, todo.ID, "B", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.SettleOwnerTodoDecision(e.ctx, chat, todo.ID, *chosen.DecidedAt); !errors.Is(err, ErrTodoUndoClosed) {
		t.Fatalf("the first choice's hand-over after a second choice: %v, want ErrTodoUndoClosed", err)
	}
	if again.DecidedAt == nil || again.DecidedAt.Equal(*chosen.DecidedAt) {
		t.Fatalf("second choice decided at %v, first at %v", again.DecidedAt, chosen.DecidedAt)
	}

	// Once the window passed it is a decision: no undo, the agent sees it,
	// and the hand-over takes it.
	at := e.settle(todo.ID)
	if _, err := e.store.UndoOwnerTodoDecision(e.ctx, chat, todo.ID); !errors.Is(err, ErrTodoUndoClosed) {
		t.Fatalf("undo once settled: %v, want ErrTodoUndoClosed", err)
	}
	if open, decided, settling, err := e.store.OwnerTodoCounts(e.ctx, chat.WorkspaceID, chat.ChatSessionID); err != nil || open != 0 || decided != 1 || settling != 0 {
		t.Fatalf("counts once settled = %d open, %d decided, %d settling (%v)", open, decided, settling, err)
	}
	settled, wait, err := e.store.SettleOwnerTodoDecision(e.ctx, chat, todo.ID, at)
	if err != nil || wait != 0 || settled.Settling() || settled.ChosenKey == nil || *settled.ChosenKey != "B" {
		t.Fatalf("settled = %+v, wait %v (%v)", settled, wait, err)
	}
	if seen := settled.ForAgent(); seen.Status != TodoDecided || seen.ChosenKey == nil {
		t.Fatalf("agent's view once settled = %+v", seen)
	}

	// Acknowledged within the window: no undo, nothing to hand over.
	acked := e.addTodo(chat, "Rename the flag?")
	decided, err := e.store.DecideOwnerTodo(e.ctx, chat, acked.ID, "A", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.AckOwnerTodo(e.ctx, chat, acked.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.UndoOwnerTodoDecision(e.ctx, chat, acked.ID); !errors.Is(err, ErrTodoUndoClosed) {
		t.Fatalf("undo once acknowledged: %v, want ErrTodoUndoClosed", err)
	}
	if _, _, err := e.store.SettleOwnerTodoDecision(e.ctx, chat, acked.ID, *decided.DecidedAt); !errors.Is(err, ErrTodoUndoClosed) {
		t.Fatalf("settle once acknowledged: %v, want ErrTodoUndoClosed", err)
	}

	// An archived chat takes no undo.
	archived := e.addTodo(chat, "Deploy?")
	if _, err := e.store.DecideOwnerTodo(e.ctx, chat, archived.ID, "A", 1); err != nil {
		t.Fatal(err)
	}
	e.fx.Exec(t, `UPDATE chat_session SET status = 'archived' WHERE id = $1`, chat.ChatSessionID)
	if _, err := e.store.UndoOwnerTodoDecision(e.ctx, chat, archived.ID); !errors.Is(err, ErrTodoChatInactive) {
		t.Fatalf("undo in an archived chat: %v, want ErrTodoChatInactive", err)
	}
}
