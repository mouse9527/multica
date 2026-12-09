// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700).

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
	if _, err := store.DecideOwnerTodo(e.ctx, e.todoChat(old), open.ID, "A", 1); !errors.Is(err, agentrouter.ErrTodoNotFound) {
		t.Fatalf("choice on the archived chat's card: %v, want ErrTodoNotFound", err)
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

// The pilot is named by a subscription bound to the chat, so the new chat
// of an iteration is in the pilot and the archived one is not; another
// Super Agent chat of the same agent stays outside it throughout.
func TestIteratedChatInheritsTheOwnerTodoPilot(t *testing.T) {
	e := newEnv(t)
	store := agentrouter.NewStore(pool, pool)
	old := e.chat()
	e.message(old, "user", "hello")
	pilot := e.superAgent(old)
	other := e.chat()
	e.superAgent(other)
	subs := []string{pilot.ID}

	inPilot := func(chat string) bool {
		t.Helper()
		ok, err := store.ChatInOwnerTodoPilot(e.ctx, e.ws, chat, subs)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !inPilot(old) || inPilot(other) {
		t.Fatalf("before iterating: pilot chat in = %v, other chat in = %v", inPilot(old), inPilot(other))
	}
	res, err := e.iterate(old)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	newChat := util.UUIDToString(res.New.ID)
	if !inPilot(newChat) || inPilot(old) || inPilot(other) {
		t.Fatalf("after iterating: new chat in = %v, old chat in = %v, other chat in = %v",
			inPilot(newChat), inPilot(old), inPilot(other))
	}
	e.addTodo(newChat, "In the new chat")
}
