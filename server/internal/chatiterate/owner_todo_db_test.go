// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), a choice the owner can undo for a few seconds (M-741).

package chatiterate

import (
	"errors"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/util"
)

func (e *env) todoChat(chat string) agentrouter.OwnerTodoChat {
	return agentrouter.OwnerTodoChat{WorkspaceID: e.ws, ChatSessionID: chat, AgentID: e.agent, OwnerUserID: e.user}
}

// settleTodo moves the owner's choice on the card back past the undo window
// (M-741), so the agent can act on it and acknowledge it.
func (e *env) settleTodo(id string) {
	e.t.Helper()
	e.fx.Exec(e.t, `UPDATE router_owner_todo SET decided_at = decided_at - interval '11 seconds' WHERE id = $1`, id)
}

func (e *env) addTodo(chat, title string) agentrouter.OwnerTodo {
	e.t.Helper()
	t, err := agentrouter.NewStore(pool, pool).AddOwnerTodo(e.ctx, e.todoChat(chat), "", agentrouter.OwnerTodoInput{
		Title:   &title,
		Options: []agentrouter.OwnerTodoOption{{Key: "A", Label: "Yes"}, {Key: "B", Label: "No"}},
	})
	if err != nil {
		e.t.Fatalf("add to-do: %v", err)
	}
	return t
}

// The owner's to-do book follows the chat into the new chat: open items and
// decisions the agent has not acknowledged yet are there, the new chat's
// agent reads and acknowledges them, and the archived chat's cards can no
// longer be decided.
func TestIterateCarriesTheOwnerTodoBook(t *testing.T) {
	e := newEnv(t)
	store := agentrouter.NewStore(pool, pool)
	old := e.chat()
	e.message(old, "user", "hello")
	e.superAgent(old)
	open := e.addTodo(old, "Still open")
	decided := e.addTodo(old, "Decided, not acknowledged")
	if _, err := store.DecideOwnerTodo(e.ctx, e.todoChat(old), decided.ID, "B", 1); err != nil {
		t.Fatal(err)
	}
	e.settleTodo(decided.ID)

	res, err := e.iterate(old)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	if res.OwnerTodos != 2 {
		t.Fatalf("moved %d to-dos, want 2", res.OwnerTodos)
	}
	newChat := util.UUIDToString(res.New.ID)

	list, err := store.ListOwnerTodos(e.ctx, e.ws, newChat, false)
	if err != nil || len(list) != 2 || list[0].ID != open.ID || list[1].ID != decided.ID ||
		list[0].Status != agentrouter.TodoOpen || list[1].Status != agentrouter.TodoDecided {
		t.Fatalf("new chat's book = %+v (%v), want the open item then the decision", list, err)
	}
	if left, _ := store.ListOwnerTodos(e.ctx, e.ws, old, true); len(left) != 0 {
		t.Fatalf("the archived chat keeps %d items", len(left))
	}
	// The archived chat takes no choice at all: the owner is told the chat
	// is archived and the book lives in the chat that continues it, before
	// the card is even looked up.
	if _, err := store.DecideOwnerTodo(e.ctx, e.todoChat(old), open.ID, "A", 1); !errors.Is(err, agentrouter.ErrTodoChatInactive) {
		t.Fatalf("choice on the archived chat's card: %v, want ErrTodoChatInactive", err)
	}
	if _, err := store.AddOwnerTodo(e.ctx, e.todoChat(old), "", agentrouter.OwnerTodoInput{
		Title: &open.Title, Options: open.Options,
	}); !errors.Is(err, agentrouter.ErrTodoChatInactive) {
		t.Fatalf("write into the archived chat: %v, want ErrTodoChatInactive", err)
	}
	if acked, err := store.AckOwnerTodo(e.ctx, e.todoChat(newChat), decided.ID); err != nil || acked.Status != agentrouter.TodoAcked {
		t.Fatalf("ack in the new chat = %+v (%v)", acked, err)
	}
	if _, err := store.DecideOwnerTodo(e.ctx, e.todoChat(newChat), open.ID, "A", 1); err != nil {
		t.Fatalf("choice in the new chat: %v", err)
	}

	// A second iteration carries the book again.
	res2, err := e.iterate(newChat)
	if err != nil {
		t.Fatalf("second iterate: %v", err)
	}
	third := util.UUIDToString(res2.New.ID)
	if got, _ := store.ListOwnerTodos(e.ctx, e.ws, third, true); len(got) != 2 {
		t.Fatalf("after the second iteration the book has %d items, want 2", len(got))
	}
}

// A failed iteration leaves the book in the old chat.
func TestFailedIterationKeepsTheOwnerTodoBook(t *testing.T) {
	e := newEnv(t)
	old := e.chat()
	e.message(old, "user", "hello")
	todo := e.addTodo(old, "Stays")
	testHookBeforeCommit = func() error { return errors.New("injected failure") }
	t.Cleanup(func() { testHookBeforeCommit = nil })
	if _, err := e.iterate(old); err == nil || !strings.Contains(err.Error(), "injected failure") {
		t.Fatalf("iterate: %v, want the injected failure", err)
	}
	got, err := agentrouter.NewStore(pool, pool).GetOwnerTodo(e.ctx, e.ws, old, todo.ID)
	if err != nil || got.ChatSessionID != old {
		t.Fatalf("after a failed iteration the to-do = %+v (%v), want it in the old chat", got, err)
	}
}

// The pilot moves with the book through the listed chat's iterations: after
// the pilot chat's subscription was rebound elsewhere, after an iteration
// while the book was off (nothing read as listed), and the new chat holds it
// alone, so the listed chat restored from the archive is outside it. The same
// agent's other chat stays outside it, and iterating it carries nothing.
func TestIteratedChatInheritsTheOwnerTodoPilot(t *testing.T) {
	e := newEnv(t)
	store := agentrouter.NewStore(pool, pool)
	old := e.chat()
	e.message(old, "user", "hello")
	sub := e.superAgent(old)
	other := e.chat()
	e.message(other, "user", "hello")
	e.superAgent(other)
	pilot := []string{old}
	listed := pilot
	e.svc.OwnerTodoListedChats = func() []string { return listed }

	inPilot := func(chat string) bool {
		t.Helper()
		ok, err := store.ChatInOwnerTodoPilot(e.ctx, e.ws, chat, pilot)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	// The pilot chat's subscription moves to the other chat on its own.
	change := agentrouter.Change{ActorType: "member", ActorID: e.user, AuthorizedBy: e.user}
	if _, err := store.Update(e.ctx, e.ws, sub.ID, agentrouter.UpdateParams{AnchorChatSessionID: &other, Change: change}); err != nil {
		t.Fatalf("rebind: %v", err)
	}
	open := e.addTodo(old, "Open before iterating")
	decided := e.addTodo(old, "Decided before iterating")
	if _, err := store.DecideOwnerTodo(e.ctx, e.todoChat(old), decided.ID, "A", 1); err != nil {
		t.Fatal(err)
	}
	e.settleTodo(decided.ID)
	if !inPilot(old) || inPilot(other) {
		t.Fatalf("after the rebind: pilot chat in = %v, other chat in = %v", inPilot(old), inPilot(other))
	}

	res, err := e.iterate(old)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	next := util.UUIDToString(res.New.ID)
	if !res.OwnerTodoPilot || res.OwnerTodos != 2 || !inPilot(next) || inPilot(old) || inPilot(other) {
		t.Fatalf("after iterating: carried = %v, moved %d, new chat in = %v, old chat in = %v, other chat in = %v",
			res.OwnerTodoPilot, res.OwnerTodos, inPilot(next), inPilot(old), inPilot(other))
	}

	// The book is switched off, so nothing reads as listed, and the chat is
	// iterated again: book and pilot still move together.
	listed = nil
	res, err = e.iterate(next)
	if err != nil {
		t.Fatalf("iterate with the book off: %v", err)
	}
	third := util.UUIDToString(res.New.ID)
	listed = pilot
	if !res.OwnerTodoPilot || res.OwnerTodos != 2 || !inPilot(third) || inPilot(next) {
		t.Fatalf("after iterating with the book off: carried = %v, moved %d, third chat in = %v, second chat in = %v",
			res.OwnerTodoPilot, res.OwnerTodos, inPilot(third), inPilot(next))
	}
	book, err := store.ListOwnerTodos(e.ctx, e.ws, third, false)
	if err != nil || len(book) != 2 {
		t.Fatalf("third chat's book = %+v (%v), want both items", book, err)
	}
	if _, err := store.AckOwnerTodo(e.ctx, e.todoChat(third), decided.ID); err != nil {
		t.Fatalf("the third chat's agent cannot ack the decision: %v", err)
	}
	if _, err := store.DecideOwnerTodo(e.ctx, e.todoChat(third), open.ID, "B", 1); err != nil {
		t.Fatalf("the owner cannot decide in the third chat: %v", err)
	}

	// The listed chat is restored from the archive: it holds no pilot.
	e.fx.Exec(t, `UPDATE chat_session SET status = 'active' WHERE id = $1`, old)
	if inPilot(old) || !inPilot(third) {
		t.Fatalf("after restoring the listed chat: listed chat in = %v, third chat in = %v", inPilot(old), inPilot(third))
	}

	res, err = e.iterate(other)
	if err != nil {
		t.Fatalf("iterate the other chat: %v", err)
	}
	if res.OwnerTodoPilot || inPilot(util.UUIDToString(res.New.ID)) {
		t.Fatal("iterating a chat outside the pilot carried it")
	}
}
