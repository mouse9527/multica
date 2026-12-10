// Added by the mouse9527/multica fork: undoing a choice on an owner to-do card before it reaches the agent (M-741).

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/chatiterate"
	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/internal/util"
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

// undoBody names the choice on the card to take back.
func undoBody(todo agentrouter.OwnerTodo) map[string]any {
	at := ""
	if todo.DecidedAt != nil {
		at = todo.DecidedAt.Format(time.RFC3339Nano)
	}
	return map[string]any{"decided_at": at}
}

// sweepOwnerTodo runs the hand-over sweep for this card only: the sweep reads
// every workspace, and other packages' cards in the shared database are not
// this test's to hand over.
func sweepOwnerTodo(t *testing.T, todoID string) bool {
	t.Helper()
	ctx := context.Background()
	page, err := testHandler.routerStore().ListOwnerTodoHandOvers(ctx, agentrouter.OwnerTodoHandOverQuery{
		Within: ownerTodoSweepWithin, Limit: 10000, WorkspaceID: testWorkspaceID,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range page.Due {
		if d.TodoID == todoID {
			if err := testHandler.handOverOwnerTodoDue(ctx, d); err != nil {
				t.Fatal(err)
			}
			return true
		}
	}
	return false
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
	undo := func(choice agentrouter.OwnerTodo) *testutil.Response {
		t.Helper()
		return routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/undo", undoBody(choice)))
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

	// An agent run cannot undo the owner's choice, nor acknowledge it while
	// the owner can.
	routerCall(t, asAgent(newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/undo", undoBody(first.Todo)), f.agentA, run)).Want(http.StatusForbidden)
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+todo.ID+"/ack", nil), f.agentA, run)).Want(http.StatusConflict)
	// An undo names the choice it takes back.
	routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/undo", nil)).Want(http.StatusBadRequest)
	var undone struct {
		Todo agentrouter.OwnerTodo `json:"todo"`
	}
	undo(first.Todo).Want(http.StatusOK).JSON(&undone)
	if undone.Todo.Status != agentrouter.TodoOpen || undone.Todo.ChosenKey != nil || undone.Todo.DecidedAt != nil ||
		undone.Todo.Revision != todo.Revision || undone.Todo.UndoLeftMs != 0 {
		t.Fatalf("undone = %+v, want the card open at its revision", undone.Todo)
	}
	undo(first.Todo).Want(http.StatusConflict)
	if seen := agentSees(); seen.Status != agentrouter.TodoOpen {
		t.Fatalf("agent's view after the undo = %+v", seen)
	}
	held.runAll()
	if n := ownerTodoDecisionMessages(t, chat); n != 0 {
		t.Fatalf("%d decision message(s) after the undo, want none", n)
	}

	// The owner chooses again. A late undo of the first choice, from a tab
	// that still showed it, leaves the second one alone.
	second := decide("B")
	if second.Wake != ownerTodoWakeScheduled {
		t.Fatalf("second decide = %+v", second)
	}
	undo(first.Todo).Want(http.StatusConflict)
	if seen := agentSees(); seen.Status != agentrouter.TodoSettling {
		t.Fatalf("agent's view after a late undo of the first choice = %+v, want the second still settling", seen)
	}
	// It settles.
	settleOwnerTodo(t, todo.ID)
	undo(second.Todo).Want(http.StatusConflict)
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
	// Handed over again (another server, a late timer), it writes nothing
	// more, and the sweep no longer lists it.
	handOverOwnerTodo(t, chat, todo.ID)
	if n := ownerTodoDecisionMessages(t, chat); n != 1 {
		t.Fatalf("%d decision message(s) after a second hand-over, want 1", n)
	}
	if sweepOwnerTodo(t, todo.ID) {
		t.Fatal("the sweep lists a choice whose decision message is in the chat")
	}
}

// A server that stopped inside the undo window never ran the hand-over it
// scheduled: the sweep hands the settled choice over, once, and leaves an
// undone one alone.
func TestOwnerTodoHandOverSweep(t *testing.T) {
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
	add := func(title string) agentrouter.OwnerTodo {
		t.Helper()
		var todo agentrouter.OwnerTodo
		routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody(title)), f.agentA, run)).Want(http.StatusCreated).JSON(&todo)
		return todo
	}
	decide := func(todo agentrouter.OwnerTodo) agentrouter.OwnerTodo {
		t.Helper()
		var res ownerTodoDecideResponse
		routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/decide",
			map[string]any{"option_key": "A", "revision": todo.Revision})).Want(http.StatusOK).JSON(&res)
		return res.Todo
	}

	kept, taken := add("Merge the release PR?"), add("Rename the flag?")
	decide(kept)
	routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+taken.ID+"/undo", undoBody(decide(taken)))).Want(http.StatusOK)
	// The server stops: its timers never run.
	held.funcs, held.waits = nil, nil
	if sweepOwnerTodo(t, kept.ID) {
		t.Fatal("the sweep hands over a choice the owner can still undo")
	}
	settleOwnerTodo(t, kept.ID)
	if !sweepOwnerTodo(t, kept.ID) {
		t.Fatal("the sweep does not list the settled choice")
	}
	if n := ownerTodoDecisionMessages(t, chat); n != 1 {
		t.Fatalf("%d decision message(s) after the sweep, want 1", n)
	}
	if sweepOwnerTodo(t, kept.ID) || sweepOwnerTodo(t, taken.ID) {
		t.Fatal("the sweep lists a choice already handed over, or one undone")
	}
	if n := ownerTodoDecisionMessages(t, chat); n != 1 {
		t.Fatalf("%d decision message(s) after a second pass, want 1", n)
	}

	// The chat is iterated before the agent acknowledged the choice: the card
	// moves to the new chat, the message it was handed over in stays in the
	// old one, and the choice is not handed over again.
	ctx := context.Background()
	dbfx.Exec(t, `UPDATE agent_task_queue SET status = 'completed' WHERE chat_session_id = $1`, chat)
	res, err := testHandler.chatIterate().Iterate(ctx, chatiterate.Input{
		WorkspaceID: util.MustParseUUID(testWorkspaceID), ChatSessionID: util.MustParseUUID(chat),
		Trigger: chatiterate.TriggerManual, ActorUserID: testUserID,
	})
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	next := util.UUIDToString(res.New.ID)
	cleanupOwnerTodos(t, next)
	t.Cleanup(func() { dbfx.Exec(t, `DELETE FROM chat_session WHERE id = $1`, next) })
	if got, err := testHandler.routerStore().GetOwnerTodo(ctx, testWorkspaceID, next, kept.ID); err != nil || got.Status != agentrouter.TodoDecided {
		t.Fatalf("the decided card in the new chat = %+v (%v)", got, err)
	}
	testHandler.sweepOwnerTodoHandOvers(ctx, testWorkspaceID)
	if n := ownerTodoDecisionMessages(t, next); n != 0 {
		t.Fatalf("%d decision message(s) in the new chat, want 0: the choice was handed over before the iteration", n)
	}

	// The owner then deletes the old chat, its message and its submission
	// receipts with it: the choice still is not handed over again.
	w := httptest.NewRecorder()
	testHandler.DeleteChatSession(w, withChatTestWorkspaceCtx(t,
		withURLParams(newRequest(http.MethodDelete, "/api/chat/sessions/"+chat, nil), "sessionId", chat)))
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete the old chat: %d %s", w.Code, w.Body.String())
	}
	if n := ownerTodoDecisionMessages(t, chat); n != 0 {
		t.Fatalf("%d decision message(s) left in the deleted chat", n)
	}
	if sweepOwnerTodo(t, kept.ID) {
		t.Fatal("the sweep lists a choice handed over in a chat deleted since")
	}
	testHandler.sweepOwnerTodoHandOvers(ctx, testWorkspaceID)
	if n := ownerTodoDecisionMessages(t, next); n != 0 {
		t.Fatalf("%d decision message(s) in the new chat after the old one was deleted, want 0", n)
	}
}

// ownerTodoDecisionMessagesFor counts the decision messages for one card in
// the chat.
func ownerTodoDecisionMessagesFor(t *testing.T, chatID, todoID string) int {
	t.Helper()
	var n int
	if err := testPool.QueryRow(context.Background(), `
		SELECT count(*) FROM chat_message WHERE chat_session_id = $1 AND content LIKE $2 AND strpos(content, $3) > 0`,
		chatID, agentrouter.OwnerTodoDecisionMessagePrefix+"%", "(to-do "+todoID+", revision ").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ownerTodoMark reads what the card's detail row holds as owner_message_id:
// the hand-over's claim, the message it sent, or "".
func ownerTodoMark(t *testing.T, todoID string) string {
	t.Helper()
	var mark string
	if err := testPool.QueryRow(context.Background(), `
		SELECT COALESCE((SELECT owner_message_id::text FROM router_owner_todo_detail WHERE todo_id = $1), '')`, todoID).Scan(&mark); err != nil {
		t.Fatal(err)
	}
	return mark
}

// The hand-over claims the card before it sends, so a server that fails to
// mark the message sent, or stops between its writes, never sends a choice
// twice, even once the chat is iterated and the old chat deleted with the
// message and its submission receipt:
//
//   - the mark fails after the send: the claim alone keeps the message to one;
//   - the server stops after the claim, before the send: the sweep sends it,
//     once, in the chat it was claimed for, and marks it;
//   - the server stops after the claim and the chat is iterated before the
//     sweep runs: nothing is sent into the new chat (the agent reads the
//     choice on its next turn), rather than risk a second message.
//
// A claim that cannot be written sends nothing; the sweep tries again.
func TestOwnerTodoHandOverClaimedBeforeTheSend(t *testing.T) {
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
	ctx := context.Background()
	decide := func(title string) (agentrouter.OwnerTodo, time.Time) {
		t.Helper()
		var todo agentrouter.OwnerTodo
		routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody(title)), f.agentA, run)).Want(http.StatusCreated).JSON(&todo)
		routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/decide",
			map[string]any{"option_key": "A", "revision": todo.Revision})).Want(http.StatusOK)
		// The server stops inside the window: its timer never runs.
		held.funcs, held.waits = nil, nil
		settleOwnerTodo(t, todo.ID)
		var at time.Time
		if err := testPool.QueryRow(ctx, `SELECT decided_at FROM router_owner_todo WHERE id = $1`, todo.ID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return todo, at
	}
	claimed := func(todo agentrouter.OwnerTodo, at time.Time) string {
		return agentrouter.OwnerTodoHandOverSubmission(todo.ID, chat, at)
	}

	// The claim cannot be written: nothing is sent, and the sweep tries again.
	unclaimed, unclaimedAt := decide("Claim fails")
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := testHandler.routerStore().ClaimOwnerTodoHandOver(cancelled, testWorkspaceID, chat, unclaimed.ID, unclaimedAt); err == nil {
		t.Fatal("a claim on a cancelled context succeeded")
	}
	if n := ownerTodoDecisionMessagesFor(t, chat, unclaimed.ID); n != 0 || ownerTodoMark(t, unclaimed.ID) != "" {
		t.Fatalf("%d message(s), mark %q after a failed claim, want none", n, ownerTodoMark(t, unclaimed.ID))
	}
	if !sweepOwnerTodo(t, unclaimed.ID) || ownerTodoDecisionMessagesFor(t, chat, unclaimed.ID) != 1 {
		t.Fatal("the sweep does not send a choice whose claim failed")
	}

	// The mark fails after the message was sent.
	orig := ownerTodoMarkHandedOver
	t.Cleanup(func() { ownerTodoMarkHandedOver = orig })
	ownerTodoMarkHandedOver = func(*agentrouter.Store, context.Context, string, string, string, string) error {
		return context.DeadlineExceeded
	}
	unmarked, unmarkedAt := decide("Mark fails")
	handOverOwnerTodo(t, chat, unmarked.ID)
	ownerTodoMarkHandedOver = orig
	if n := ownerTodoDecisionMessagesFor(t, chat, unmarked.ID); n != 1 {
		t.Fatalf("%d decision message(s) when the mark failed, want 1", n)
	}
	if mark := ownerTodoMark(t, unmarked.ID); mark != claimed(unmarked, unmarkedAt) {
		t.Fatalf("mark %q when the mark failed, want the claim %s", mark, claimed(unmarked, unmarkedAt))
	}

	// The server stops between the claim and the send: the sweep sends it,
	// once, and marks it.
	stopped, stoppedAt := decide("Stops after the claim")
	if got, err := testHandler.routerStore().ClaimOwnerTodoHandOver(ctx, testWorkspaceID, chat, stopped.ID, stoppedAt); err != nil || got != claimed(stopped, stoppedAt) {
		t.Fatalf("claim = %q (%v)", got, err)
	}
	if !sweepOwnerTodo(t, stopped.ID) {
		t.Fatal("the sweep does not list a choice claimed and never sent")
	}
	if n := ownerTodoDecisionMessagesFor(t, chat, stopped.ID); n != 1 {
		t.Fatalf("%d decision message(s) after the sweep, want 1", n)
	}
	if mark := ownerTodoMark(t, stopped.ID); mark == "" || mark == claimed(stopped, stoppedAt) {
		t.Fatalf("mark %q after the sweep sent it, want the message", mark)
	}
	if sweepOwnerTodo(t, stopped.ID) {
		t.Fatal("the sweep lists a choice marked sent")
	}

	// The server stops between the claim and the send, and the chat is
	// iterated before the sweep runs.
	lost, lostAt := decide("Stops after the claim, chat iterated")
	if got, err := testHandler.routerStore().ClaimOwnerTodoHandOver(ctx, testWorkspaceID, chat, lost.ID, lostAt); err != nil || got == "" {
		t.Fatalf("claim = %q (%v)", got, err)
	}

	// The chat is iterated, then the old chat deleted with its messages and
	// submission receipts.
	dbfx.Exec(t, `UPDATE agent_task_queue SET status = 'completed' WHERE chat_session_id = $1`, chat)
	res, err := testHandler.chatIterate().Iterate(ctx, chatiterate.Input{
		WorkspaceID: util.MustParseUUID(testWorkspaceID), ChatSessionID: util.MustParseUUID(chat),
		Trigger: chatiterate.TriggerManual, ActorUserID: testUserID,
	})
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	next := util.UUIDToString(res.New.ID)
	cleanupOwnerTodos(t, next)
	t.Cleanup(func() { dbfx.Exec(t, `DELETE FROM chat_session WHERE id = $1`, next) })
	w := httptest.NewRecorder()
	testHandler.DeleteChatSession(w, withChatTestWorkspaceCtx(t,
		withURLParams(newRequest(http.MethodDelete, "/api/chat/sessions/"+chat, nil), "sessionId", chat)))
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete the old chat: %d %s", w.Code, w.Body.String())
	}
	for _, todo := range []agentrouter.OwnerTodo{unclaimed, unmarked, stopped, lost} {
		if got, err := testHandler.routerStore().GetOwnerTodo(ctx, testWorkspaceID, next, todo.ID); err != nil || got.Status != agentrouter.TodoDecided {
			t.Fatalf("the decided card in the new chat = %+v (%v)", got, err)
		}
		if sweepOwnerTodo(t, todo.ID) {
			t.Fatalf("the sweep lists %q after the old chat was deleted", todo.Title)
		}
	}
	testHandler.sweepOwnerTodoHandOvers(ctx, testWorkspaceID)
	if n := ownerTodoDecisionMessages(t, next); n != 0 {
		t.Fatalf("%d decision message(s) in the new chat, want 0", n)
	}
}

// A sweep pass reads every choice due, page by page: choices that cannot be
// handed over (here, in a chat that lost the book) do not keep a later one
// from its turn however many there are.
func TestOwnerTodoHandOverSweepPassesBlockedChoices(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	withOwnerTodoFlags(t, true)
	held := holdOwnerTodoHandOvers(t)
	orig := ownerTodoSweepBatch
	ownerTodoSweepBatch = 1
	t.Cleanup(func() { ownerTodoSweepBatch = orig })
	blocked, _ := superAgentChat(t, f.agentA)
	open, _ := superAgentChat(t, f.agentA)
	pilotOwnerTodos(t, blocked, open)
	cleanupOwnerTodos(t, blocked)
	cleanupOwnerTodos(t, open)
	decideIn := func(chat, title string) agentrouter.OwnerTodo {
		t.Helper()
		var todo agentrouter.OwnerTodo
		routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody(title)), f.agentA, chatRun(t, f, chat, testUserID))).
			Want(http.StatusCreated).JSON(&todo)
		routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/decide",
			map[string]any{"option_key": "A", "revision": todo.Revision})).Want(http.StatusOK)
		dbfx.Exec(t, `UPDATE agent_task_queue SET status = 'completed' WHERE chat_session_id = $1`, chat)
		return todo
	}
	// Two choices in the chat that loses the book come first.
	first, second := decideIn(blocked, "Blocked one"), decideIn(blocked, "Blocked two")
	last := decideIn(open, "Deliverable")
	held.funcs, held.waits = nil, nil
	settleOwnerTodo(t, first.ID)
	settleOwnerTodo(t, second.ID)
	settleOwnerTodo(t, last.ID)
	pilotOwnerTodos(t, open)

	testHandler.sweepOwnerTodoHandOvers(context.Background(), testWorkspaceID)
	if n := ownerTodoDecisionMessages(t, open); n != 1 {
		t.Fatalf("%d decision message(s) for the choice behind two blocked ones, want 1", n)
	}
	if n := ownerTodoDecisionMessages(t, blocked); n != 0 {
		t.Fatalf("%d decision message(s) in the chat without the book, want 0", n)
	}
}

// A choice the agent acknowledged can no longer be undone.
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
	// The agent cannot acknowledge it while the owner can undo it.
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+todo.ID+"/ack", nil), f.agentA, run)).Want(http.StatusConflict)
	settleOwnerTodo(t, todo.ID)
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+todo.ID+"/ack", nil), f.agentA, run)).Want(http.StatusOK)
	var acked agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("GET", "/api/router/todos/"+todo.ID, nil), f.agentA, run)).Want(http.StatusOK).JSON(&acked)
	routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/undo", undoBody(acked))).Want(http.StatusConflict)
}
