// Added by the mouse9527/multica fork: undoing a choice on an owner to-do card before it reaches the agent (M-741).

package handler

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/testutil"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// heldHandOvers holds the decision hand-overs the handler scheduled, so a
// test runs them when it chooses instead of after the real undo window.
type heldHandOvers struct {
	mu    sync.Mutex
	waits []time.Duration
	funcs []func()
}

// holdOwnerTodoHandOvers makes the handler hold every hand-over it schedules
// until the test runs them (runAll). The owner to-do flag helpers call it, so
// no hand-over outlives its test.
func holdOwnerTodoHandOvers(t *testing.T) *heldHandOvers {
	t.Helper()
	held := &heldHandOvers{}
	orig := ownerTodoAfter
	ownerTodoAfter = func(d time.Duration, f func()) {
		held.mu.Lock()
		defer held.mu.Unlock()
		held.waits = append(held.waits, d)
		held.funcs = append(held.funcs, f)
	}
	t.Cleanup(func() { ownerTodoAfter = orig })
	return held
}

// runAll runs the hand-overs held so far, as their timers would, and
// returns how many ran. Those they schedule again stay held.
func (h *heldHandOvers) runAll() int {
	h.mu.Lock()
	funcs := h.funcs
	h.funcs, h.waits = nil, nil
	h.mu.Unlock()
	for _, f := range funcs {
		f()
	}
	return len(funcs)
}

func (h *heldHandOvers) pending() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.funcs)
}

// settleOwnerTodo moves the owner's choice on the card back past the undo
// window, as if the window had passed.
func settleOwnerTodo(t *testing.T, todoID string) {
	t.Helper()
	dbfx.Exec(t, `UPDATE router_owner_todo SET decided_at = decided_at - interval '11 seconds' WHERE id = $1`, todoID)
}

// handOverOwnerTodo runs the hand-over of the card's settled choice, as the
// timer the decision scheduled would once the window passed. Moving the
// choice back (settleOwnerTodo) changes its time, so the hand-over the
// decision itself scheduled no longer matches it and stands aside.
func handOverOwnerTodo(t *testing.T, chatID, todoID string) {
	t.Helper()
	ctx := context.Background()
	var decidedAt time.Time
	if err := testPool.QueryRow(ctx, `SELECT decided_at FROM router_owner_todo WHERE id = $1`, todoID).Scan(&decidedAt); err != nil {
		t.Fatal(err)
	}
	chat, err := testHandler.Queries.GetChatSessionInWorkspace(ctx, db.GetChatSessionInWorkspaceParams{
		ID: parseUUID(chatID), WorkspaceID: parseUUID(testWorkspaceID),
	})
	if err != nil {
		t.Fatal(err)
	}
	held := holdOwnerTodoHandOvers(t)
	testHandler.afterOwnerTodoSettles(chat, todoID, decidedAt, 0)
	held.runAll()
}

// ownerTodoDecisionMessages counts the decision messages written into the chat.
func ownerTodoDecisionMessages(t *testing.T, chatID string) int {
	t.Helper()
	var n int
	if err := testPool.QueryRow(context.Background(), `
		SELECT count(*) FROM chat_message WHERE chat_session_id = $1 AND content LIKE $2`,
		chatID, agentrouter.OwnerTodoDecisionMessagePrefix+"%").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

type ownerTodoDecideResponse struct {
	Todo agentrouter.OwnerTodo `json:"todo"`
	Wake string                `json:"wake"`
}

// The owner takes a choice back within the window: the agent's reads never
// showed it, the card is open again, and no message reaches the agent. A
// second choice that settles can no longer be undone and reaches the agent
// once.
func TestOwnerTodoUndoWithinTheWindow(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	withOwnerTodoFlags(t, true)
	held := holdOwnerTodoHandOvers(t)
	chat, _ := superAgentChat(t, f.agentA)
	pilotOwnerTodos(t, chat)
	cleanupOwnerTodos(t, chat)
	run := chatRun(t, f, chat, testUserID)

	body := todoBody("Merge the release PR?")
	body["kind"] = "merge"
	body["issue"] = f.root
	body["head"] = "3f2a9c1"
	var todo agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", body), f.agentA, run)).Want(http.StatusCreated).JSON(&todo)

	decide := func(key string) ownerTodoDecideResponse {
		t.Helper()
		var res ownerTodoDecideResponse
		routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/decide",
			map[string]any{"option_key": key, "revision": todo.Revision})).Want(http.StatusOK).JSON(&res)
		return res
	}
	undo := func() *testutil.Response {
		t.Helper()
		return routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/undo", nil))
	}
	agentSees := func() agentrouter.OwnerTodo {
		t.Helper()
		var list struct {
			Todos []agentrouter.OwnerTodo `json:"todos"`
		}
		routerCall(t, asAgent(newRequest("GET", "/api/router/todos", nil), f.agentA, run)).Want(http.StatusOK).JSON(&list)
		var one agentrouter.OwnerTodo
		routerCall(t, asAgent(newRequest("GET", "/api/router/todos/"+todo.ID, nil), f.agentA, run)).Want(http.StatusOK).JSON(&one)
		if len(list.Todos) != 1 || list.Todos[0].Status != one.Status {
			t.Fatalf("agent's list = %+v, get = %+v", list.Todos, one)
		}
		return one
	}

	first := decide("A")
	if first.Wake != ownerTodoWakeScheduled || !first.Todo.Settling() || first.Todo.UndoLeftMs > agentrouter.OwnerTodoUndoWindow.Milliseconds() {
		t.Fatalf("decide = %+v", first)
	}
	if seen := agentSees(); seen.Status != agentrouter.TodoSettling || seen.ChosenKey != nil || seen.DecidedAt != nil || seen.DecidedVia != nil {
		t.Fatalf("agent's view while the owner can undo = %+v, want settling without the choice", seen)
	}
	// Run early, the hand-over finds the choice still settling and waits
	// the rest.
	if n := held.runAll(); n != 1 || held.pending() != 1 {
		t.Fatalf("ran %d hand-over(s), %d pending after; want 1 and 1", n, held.pending())
	}

	// An agent run cannot undo the owner's choice.
	routerCall(t, asAgent(newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/undo", nil), f.agentA, run)).Want(http.StatusForbidden)
	var undone struct {
		Todo agentrouter.OwnerTodo `json:"todo"`
	}
	undo().Want(http.StatusOK).JSON(&undone)
	if undone.Todo.Status != agentrouter.TodoOpen || undone.Todo.ChosenKey != nil || undone.Todo.DecidedAt != nil ||
		undone.Todo.Revision != todo.Revision || undone.Todo.UndoLeftMs != 0 {
		t.Fatalf("undone = %+v, want the card open at its revision", undone.Todo)
	}
	undo().Want(http.StatusConflict)
	if seen := agentSees(); seen.Status != agentrouter.TodoOpen {
		t.Fatalf("agent's view after the undo = %+v", seen)
	}
	held.runAll()
	if n := ownerTodoDecisionMessages(t, chat); n != 0 {
		t.Fatalf("%d decision message(s) after the undo, want none", n)
	}

	// The owner chooses again and lets it settle.
	if second := decide("B"); second.Wake != ownerTodoWakeScheduled {
		t.Fatalf("second decide = %+v", second)
	}
	settleOwnerTodo(t, todo.ID)
	undo().Want(http.StatusConflict)
	if seen := agentSees(); seen.Status != agentrouter.TodoDecided || seen.ChosenKey == nil || *seen.ChosenKey != "B" {
		t.Fatalf("agent's view once settled = %+v", seen)
	}
	handOverOwnerTodo(t, chat, todo.ID)
	// The hand-over the second choice scheduled stands aside: the choice it
	// was for moved (settleOwnerTodo), so the message is written once.
	held.runAll()
	if n := ownerTodoDecisionMessages(t, chat); n != 1 {
		t.Fatalf("%d decision message(s) once settled, want 1", n)
	}
}

// A choice the agent acknowledged within the window can no longer be
// undone.
func TestOwnerTodoUndoRefusedOnceAcknowledged(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	withOwnerTodoFlags(t, true)
	chat, _ := superAgentChat(t, f.agentA)
	pilotOwnerTodos(t, chat)
	cleanupOwnerTodos(t, chat)
	run := chatRun(t, f, chat, testUserID)
	var todo agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("Rename the flag?")), f.agentA, run)).Want(http.StatusCreated).JSON(&todo)
	routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/decide", map[string]any{"option_key": "A", "revision": 1})).
		Want(http.StatusOK)
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+todo.ID+"/ack", nil), f.agentA, run)).Want(http.StatusOK)
	routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/undo", nil)).Want(http.StatusConflict)
}
