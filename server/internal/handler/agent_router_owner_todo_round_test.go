// Added by the mouse9527/multica fork: the owner's choices made close together on the to-do bar reach the agent in one message (M-794).

package handler

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

func TestOwnerTodoDecisionsMessage(t *testing.T) {
	b, a := "B", "A"
	merge := agentrouter.OwnerTodo{
		ID: "0190f0aa-0000-7000-8000-000000000001", Title: " Merge? ", Revision: 3, ChosenKey: &b,
		Options: []agentrouter.OwnerTodoOption{{Key: "A", Label: "Yes"}, {Key: "B", Label: "No, wait"}},
	}
	deploy := agentrouter.OwnerTodo{
		ID: "0190f0aa-0000-7000-8000-000000000002", Title: `从预发 → 生产 "now"`, Revision: 1, ChosenKey: &a,
		Options: []agentrouter.OwnerTodoOption{{Key: "A"}, {Key: "B", Label: "Later"}},
	}
	// One choice reads as it always did.
	if got, want := ownerTodoDecisionsMessage([]agentrouter.OwnerTodo{merge}), ownerTodoDecisionMessage(merge); got != want {
		t.Fatalf("one choice = %q, want %q", got, want)
	}
	want := "Decided in the to-do book: 2 to-dos at once.\n" +
		`- to-do "Merge?" → option "B": "No, wait" (to-do 0190f0aa-0000-7000-8000-000000000001, revision 3). ` +
		"Act on it, then run `multica todo ack 0190f0aa-0000-7000-8000-000000000001`.\n" +
		`- to-do "从预发 → 生产 \"now\"" → option "A" (to-do 0190f0aa-0000-7000-8000-000000000002, revision 1). ` +
		"Act on it, then run `multica todo ack 0190f0aa-0000-7000-8000-000000000002`."
	if got := ownerTodoDecisionsMessage([]agentrouter.OwnerTodo{merge, deploy}); got != want {
		t.Fatalf("two choices = %q\nwant         %q", got, want)
	}
}

// moveOwnerTodoChoiceBack moves the owner's choice on the card back by d, as
// if d had passed since it was made.
func moveOwnerTodoChoiceBack(t *testing.T, todoID string, d time.Duration) {
	t.Helper()
	dbfx.Exec(t, `UPDATE router_owner_todo SET decided_at = decided_at - make_interval(secs => $2::float8) WHERE id = $1`, todoID, d.Seconds())
}

// ownerTodoChatRow loads the chat as the hand-over reads it.
func ownerTodoChatRow(t *testing.T, chatID string) db.ChatSession {
	t.Helper()
	chat, err := testHandler.Queries.GetChatSessionInWorkspace(context.Background(), db.GetChatSessionInWorkspaceParams{
		ID: parseUUID(chatID), WorkspaceID: parseUUID(testWorkspaceID),
	})
	if err != nil {
		t.Fatal(err)
	}
	return chat
}

// ownerTodoDecidedAt reads the time of the owner's choice on the card.
func ownerTodoDecidedAt(t *testing.T, todoID string) time.Time {
	t.Helper()
	var at time.Time
	if err := testPool.QueryRow(context.Background(), `SELECT decided_at FROM router_owner_todo WHERE id = $1`, todoID).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at
}

// The owner chooses on several cards within ten seconds of the first: once
// the last of them can no longer be undone, they reach the agent in one
// message, which starts one turn and names every to-do with its option,
// revision and ack command. A choice undone meanwhile stays out; one made
// after the round goes out on its own, as a single choice always did. The
// timers of every choice of the round, and the sweep, write nothing more.
func TestOwnerTodoChoicesMadeTogetherReachTheAgentInOneMessage(t *testing.T) {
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
	add := func(title string) agentrouter.OwnerTodo {
		t.Helper()
		var todo agentrouter.OwnerTodo
		routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody(title)), f.agentA, run)).Want(http.StatusCreated).JSON(&todo)
		return todo
	}
	decide := func(todo agentrouter.OwnerTodo, key string) {
		t.Helper()
		var res ownerTodoDecideResponse
		routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/decide",
			map[string]any{"option_key": key, "revision": todo.Revision})).Want(http.StatusOK).JSON(&res)
		if res.Wake != ownerTodoWakeScheduled {
			t.Fatalf("decide %q = %+v", todo.Title, res)
		}
	}
	decisionMessages := func() []string {
		t.Helper()
		rows, err := testPool.Query(ctx, `
			SELECT content FROM chat_message WHERE chat_session_id = $1 AND content LIKE $2 AND task_id IS NOT NULL ORDER BY created_at`,
			chat, agentrouter.OwnerTodoDecisionMessagePrefix+"%")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var content string
			if err := rows.Scan(&content); err != nil {
				t.Fatal(err)
			}
			out = append(out, content)
		}
		return out
	}
	tasks := func() int {
		t.Helper()
		var n int
		if err := testPool.QueryRow(ctx, `SELECT count(*) FROM agent_task_queue WHERE chat_session_id = $1`, chat).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	merge, rename, undone, later := add("Merge the release PR?"), add("Rename the flag?"), add("Drop the old table?"), add("Bump the version?")
	decide(merge, "A")
	decide(rename, "B")
	decide(undone, "A")
	decide(later, "A")
	// The server's own timers ran with the choices' first times; the test
	// moves the choices instead and runs the hand-overs itself.
	held.funcs, held.waits = nil, nil

	// The first choice settled; the second was made 6 seconds after it and
	// can still be undone for 5 seconds; the third, 8 seconds after the
	// first, is undone; the fourth came 11 seconds after the first, after the
	// round.
	moveOwnerTodoChoiceBack(t, merge.ID, 11*time.Second)
	moveOwnerTodoChoiceBack(t, rename.ID, 5*time.Second)
	moveOwnerTodoChoiceBack(t, undone.ID, 3*time.Second)
	routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+undone.ID+"/undo",
		map[string]any{"decided_at": ownerTodoDecidedAt(t, undone.ID).Format(time.RFC3339Nano)})).Want(http.StatusOK)

	// The first choice's hand-over waits for the second instead of sending
	// the first alone.
	handOver := holdOwnerTodoHandOvers(t)
	testHandler.afterOwnerTodoSettles(ownerTodoChatRow(t, chat), merge.ID, ownerTodoDecidedAt(t, merge.ID), 0)
	if n := handOver.runAll(); n != 1 || handOver.pending() != 1 {
		t.Fatalf("ran %d hand-over(s), %d pending after; want 1 and 1 waiting for the second choice", n, handOver.pending())
	}
	if got := decisionMessages(); len(got) != 0 {
		t.Fatalf("decision messages while a choice of the round can be undone = %q, want none", got)
	}
	if handOver.waits[0] <= 0 || handOver.waits[0] > 5*time.Second {
		t.Fatalf("the hand-over waits %v, want the rest of the second choice's window", handOver.waits[0])
	}

	// The second choice settles: the round goes out as one message.
	moveOwnerTodoChoiceBack(t, rename.ID, 6*time.Second)
	before := tasks()
	handOver.funcs, handOver.waits = nil, nil
	handOverOwnerTodo(t, chat, merge.ID)
	got := decisionMessages()
	if len(got) != 1 {
		t.Fatalf("decision messages once the round settled = %q, want one", got)
	}
	round := got[0]
	if !strings.HasPrefix(round, agentrouter.OwnerTodoDecisionMessagePrefix+"2 to-dos at once.\n- ") {
		t.Fatalf("round message = %q", round)
	}
	for _, want := range []string{
		`"Merge the release PR?" → option "A": "Merge now" (to-do ` + merge.ID + `, revision 1)`,
		"multica todo ack " + merge.ID,
		`"Rename the flag?" → option "B": "Wait" (to-do ` + rename.ID + `, revision 1)`,
		"multica todo ack " + rename.ID,
	} {
		if !strings.Contains(round, want) {
			t.Errorf("round message lacks %q:\n%s", want, round)
		}
	}
	if strings.Contains(round, undone.ID) || strings.Contains(round, later.ID) {
		t.Errorf("round message names the undone choice or the later one:\n%s", round)
	}
	if after := tasks(); after-before > 1 {
		t.Fatalf("the round started %d turns, want at most one", after-before)
	}

	// Every other hand-over of the round's choices writes nothing more, and
	// the sweep no longer lists them.
	handOverOwnerTodo(t, chat, rename.ID)
	handOverOwnerTodo(t, chat, merge.ID)
	if sweepOwnerTodo(t, merge.ID) || sweepOwnerTodo(t, rename.ID) {
		t.Fatal("the sweep lists a choice handed over in the round")
	}
	if got := decisionMessages(); len(got) != 1 {
		t.Fatalf("decision messages after the round was handed over again = %d, want 1", len(got))
	}

	// The choice made after the round goes out on its own, worded as a
	// single choice always was.
	moveOwnerTodoChoiceBack(t, later.ID, 11*time.Second)
	handOverOwnerTodo(t, chat, later.ID)
	got = decisionMessages()
	if len(got) != 2 || !strings.HasPrefix(got[1], agentrouter.OwnerTodoDecisionMessagePrefix+`to-do "Bump the version?" → option "A"`) ||
		!strings.Contains(got[1], "(to-do "+later.ID+", revision 1)") {
		t.Fatalf("decision messages after the later choice settled = %q", got)
	}

	// The agent acknowledges each to-do of the round on its own; the undone
	// one is open again.
	for _, todo := range []agentrouter.OwnerTodo{merge, rename, later} {
		routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+todo.ID+"/ack", nil), f.agentA, run)).Want(http.StatusOK)
	}
	if got, err := testHandler.routerStore().GetOwnerTodo(ctx, testWorkspaceID, chat, undone.ID); err != nil || got.Status != agentrouter.TodoOpen {
		t.Fatalf("the undone card = %+v (%v), want open", got, err)
	}
}

// Every choice of a round undone: nothing reaches the agent.
func TestOwnerTodoRoundAllUndoneSendsNothing(t *testing.T) {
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
	var todos []agentrouter.OwnerTodo
	for _, title := range []string{"Merge the release PR?", "Rename the flag?"} {
		var todo agentrouter.OwnerTodo
		routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody(title)), f.agentA, run)).Want(http.StatusCreated).JSON(&todo)
		var res ownerTodoDecideResponse
		routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/decide",
			map[string]any{"option_key": "A", "revision": todo.Revision})).Want(http.StatusOK).JSON(&res)
		todos = append(todos, res.Todo)
	}
	for _, todo := range todos {
		routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/undo", undoBody(todo))).Want(http.StatusOK)
	}
	// The timers the choices scheduled run, as they would once their window
	// ended, and so does the sweep.
	held.runAll()
	testHandler.sweepOwnerTodoHandOvers(context.Background(), testWorkspaceID)
	if n := ownerTodoDecisionMessages(t, chat); n != 0 {
		t.Fatalf("%d decision message(s) with every choice of the round undone, want none", n)
	}
}
