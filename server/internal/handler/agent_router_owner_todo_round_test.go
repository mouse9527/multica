// Added by the mouse9527/multica fork: the owner's choices made close together on the to-do bar reach the agent in one message (M-794).

package handler

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/testutil"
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

// settleOwnerTodoRound moves every choice of the chat's round started at at
// back past the undo window together, as if the round's window had passed,
// and returns the round's new start.
func settleOwnerTodoRound(t *testing.T, chatID string, at time.Time) time.Time {
	t.Helper()
	dbfx.Exec(t, `UPDATE router_owner_todo SET decided_at = decided_at - interval '11 seconds' WHERE chat_session_id = $1 AND decided_at = $2`, chatID, at)
	return at.Add(-11 * time.Second)
}

// ownerTodoRoundFixture is a Super Agent chat with the book, a run of it and
// the owner's choices on its cards through the API.
type ownerTodoRoundFixture struct {
	t    *testing.T
	f    routerFixture
	chat string
	run  string
	held *heldHandOvers
}

func newOwnerTodoRoundFixture(t *testing.T) *ownerTodoRoundFixture {
	f := newRouterFixture(t)
	withOwnerTodoFlags(t, true)
	held := holdOwnerTodoHandOvers(t)
	chat, _ := superAgentChat(t, f.agentA)
	pilotOwnerTodos(t, chat)
	cleanupOwnerTodos(t, chat)
	return &ownerTodoRoundFixture{t: t, f: f, chat: chat, run: chatRun(t, f, chat, testUserID), held: held}
}

func (x *ownerTodoRoundFixture) add(title string) agentrouter.OwnerTodo {
	x.t.Helper()
	var todo agentrouter.OwnerTodo
	routerCall(x.t, asAgent(newRequest("POST", "/api/router/todos", todoBody(title)), x.f.agentA, x.run)).Want(http.StatusCreated).JSON(&todo)
	return todo
}

func (x *ownerTodoRoundFixture) decide(todo agentrouter.OwnerTodo, key string) agentrouter.OwnerTodo {
	x.t.Helper()
	var res ownerTodoDecideResponse
	routerCall(x.t, newRequest("POST", "/api/router/chats/"+x.chat+"/todos/"+todo.ID+"/decide",
		map[string]any{"option_key": key, "revision": todo.Revision})).Want(http.StatusOK).JSON(&res)
	if res.Wake != ownerTodoWakeScheduled || res.Todo.DecidedAt == nil {
		x.t.Fatalf("decide %q = %+v", todo.Title, res)
	}
	return res.Todo
}

func (x *ownerTodoRoundFixture) undo(choice agentrouter.OwnerTodo, key string) *testutil.Response {
	x.t.Helper()
	body := undoBody(choice)
	if key != "" {
		body["option_key"] = key
	}
	return routerCall(x.t, newRequest("POST", "/api/router/chats/"+x.chat+"/todos/"+choice.ID+"/undo", body))
}

// messages are the decision messages of the chat bound to a turn, oldest first.
func (x *ownerTodoRoundFixture) messages() []string {
	x.t.Helper()
	rows, err := testPool.Query(context.Background(), `
		SELECT content FROM chat_message WHERE chat_session_id = $1 AND content LIKE $2 AND task_id IS NOT NULL ORDER BY created_at`,
		x.chat, agentrouter.OwnerTodoDecisionMessagePrefix+"%")
	if err != nil {
		x.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var content string
		if err := rows.Scan(&content); err != nil {
			x.t.Fatal(err)
		}
		out = append(out, content)
	}
	return out
}

func (x *ownerTodoRoundFixture) tasks() int {
	x.t.Helper()
	var n int
	if err := testPool.QueryRow(context.Background(), `SELECT count(*) FROM agent_task_queue WHERE chat_session_id = $1`, x.chat).Scan(&n); err != nil {
		x.t.Fatal(err)
	}
	return n
}

// The owner chooses on several cards within ten seconds of the first. Each
// later choice joins the first's round: it shares its decided_at, so it can
// be undone only until ten seconds after the first, and the round reaches the
// agent then, in one message that starts one turn and names every to-do with
// its option, revision and ack command. A choice undone meanwhile stays out.
// A choice made after the round's window starts the next round: when both
// rounds are due at once (the server restarted, the sweep runs late), each
// still goes in its own message. The timers of the round's choices, and the
// sweep, write nothing more.
func TestOwnerTodoChoicesMadeTogetherReachTheAgentInOneMessage(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	x := newOwnerTodoRoundFixture(t)
	ctx := context.Background()

	merge, rename, undone, later := x.add("Merge the release PR?"), x.add("Rename the flag?"), x.add("Drop the old table?"), x.add("Bump the version?")
	first := x.decide(merge, "A")
	second := x.decide(rename, "B")
	third := x.decide(undone, "A")
	roundAt := *first.DecidedAt
	for _, joined := range []agentrouter.OwnerTodo{second, third} {
		if !joined.DecidedAt.Equal(roundAt) {
			t.Fatalf("%q decided at %v, want the round's start %v", joined.Title, joined.DecidedAt, roundAt)
		}
		// Its undo ends with the round's window, not ten seconds after it.
		if !joined.Settling() || joined.UndoLeftMs > first.UndoLeftMs {
			t.Fatalf("%q can be undone for %d ms, the round's first for %d ms", joined.Title, joined.UndoLeftMs, first.UndoLeftMs)
		}
	}
	x.undo(third, "A").Want(http.StatusOK)

	// The timers the choices scheduled run early: the round is still open,
	// nothing is sent, and the two still chosen wait for the rest.
	if n := x.held.runAll(); n != 3 || x.held.pending() != 2 {
		t.Fatalf("ran %d hand-over(s), %d pending after; want 3 and 2", n, x.held.pending())
	}
	if got := x.messages(); len(got) != 0 {
		t.Fatalf("decision messages while the round is open = %q, want none", got)
	}
	x.held.funcs, x.held.waits = nil, nil

	// The round's window ends. A choice made now starts the next round.
	roundAt = settleOwnerTodoRound(t, x.chat, roundAt)
	next := x.decide(later, "A")
	if next.DecidedAt.Equal(roundAt) || next.UndoLeftMs <= 0 {
		t.Fatalf("the choice after the round = %+v, want a round of its own", next)
	}
	// Both rounds are due when the hand-over runs.
	settleOwnerTodoRound(t, x.chat, *next.DecidedAt)
	x.held.funcs, x.held.waits = nil, nil

	before := x.tasks()
	handOverOwnerTodo(t, x.chat, rename.ID)
	got := x.messages()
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
		t.Errorf("round message names the undone choice or the next round's:\n%s", round)
	}
	if after := x.tasks(); after-before > 1 {
		t.Fatalf("the round started %d turns, want at most one", after-before)
	}

	// Every other hand-over of the round writes nothing more; the sweep
	// sends the next round alone, worded as a single choice always was.
	handOverOwnerTodo(t, x.chat, merge.ID)
	testHandler.sweepOwnerTodoHandOvers(ctx, testWorkspaceID)
	testHandler.sweepOwnerTodoHandOvers(ctx, testWorkspaceID)
	got = x.messages()
	if len(got) != 2 || got[0] != round || !strings.HasPrefix(got[1], agentrouter.OwnerTodoDecisionMessagePrefix+`to-do "Bump the version?" → option "A"`) ||
		!strings.Contains(got[1], "(to-do "+later.ID+", revision 1)") {
		t.Fatalf("decision messages after the sweep = %q", got)
	}

	// The agent acknowledges each to-do on its own; the undone one is open.
	for _, todo := range []agentrouter.OwnerTodo{merge, rename, later} {
		routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+todo.ID+"/ack", nil), x.f.agentA, x.run)).Want(http.StatusOK)
	}
	if got, err := testHandler.routerStore().GetOwnerTodo(ctx, testWorkspaceID, x.chat, undone.ID); err != nil || got.Status != agentrouter.TodoOpen {
		t.Fatalf("the undone card = %+v (%v), want open", got, err)
	}
}

// Two hand-overs of one round both read its two choices. The first sends
// them and marks only the first card before it stops; the second then finds
// the first card marked and claims only the second. It sends under the
// round's submission, not one of its own, so no second message is written,
// and the second card is marked with the round's message.
func TestOwnerTodoRoundHandedOverTwiceAtOnceSendsOneMessage(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	x := newOwnerTodoRoundFixture(t)
	ctx := context.Background()
	a, b := x.add("Merge the release PR?"), x.add("Rename the flag?")
	roundAt := *x.decide(a, "A").DecidedAt
	x.decide(b, "B")
	x.held.funcs, x.held.waits = nil, nil
	roundAt = settleOwnerTodoRound(t, x.chat, roundAt)
	read := func(id string) agentrouter.OwnerTodo {
		t.Helper()
		todo, err := testHandler.routerStore().GetOwnerTodo(ctx, testWorkspaceID, x.chat, id)
		if err != nil || todo.DecidedAt == nil || !todo.DecidedAt.Equal(roundAt) {
			t.Fatalf("card = %+v (%v), want decided at the round's start", todo, err)
		}
		return todo
	}
	both := []agentrouter.OwnerTodo{read(a.ID), read(b.ID)}

	orig := ownerTodoMarkHandedOver
	t.Cleanup(func() { ownerTodoMarkHandedOver = orig })
	ownerTodoMarkHandedOver = func(s *agentrouter.Store, ctx context.Context, workspaceID, id, claim, messageID string) error {
		if id == b.ID {
			return context.DeadlineExceeded
		}
		return orig(s, ctx, workspaceID, id, claim, messageID)
	}
	if wake := testHandler.sendOwnerTodoDecisions(ctx, ownerTodoChatRow(t, x.chat), roundAt, both); wake != ownerTodoWakeSent {
		t.Fatalf("first hand-over = %s", wake)
	}
	ownerTodoMarkHandedOver = orig
	sent := ownerTodoMark(t, a.ID)
	if got := x.messages(); len(got) != 1 || sent == "" || ownerTodoMark(t, b.ID) != agentrouter.OwnerTodoHandOverSubmission(b.ID, x.chat, roundAt) {
		t.Fatalf("after the first hand-over: messages %q, marks %q and %q", got, sent, ownerTodoMark(t, b.ID))
	}

	// The second hand-over, with what it read before the first sent.
	testHandler.sendOwnerTodoDecisions(ctx, ownerTodoChatRow(t, x.chat), roundAt, both)
	if got := x.messages(); len(got) != 1 {
		t.Fatalf("decision messages after the second hand-over = %q, want one", got)
	}
	if mark := ownerTodoMark(t, b.ID); mark != sent {
		t.Fatalf("second card marked %q, want the round's message %s", mark, sent)
	}
}

// A choice of a round undone and made again within the round shares the
// round's decided_at with the first; an undo from a tab that still shows the
// first choice names its option and leaves the second alone.
func TestOwnerTodoRoundChoiceMadeAgain(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	x := newOwnerTodoRoundFixture(t)
	a, b := x.add("Merge the release PR?"), x.add("Rename the flag?")
	x.decide(a, "A")
	firstB := x.decide(b, "A")
	x.undo(firstB, "A").Want(http.StatusOK)
	againB := x.decide(b, "B")
	if !againB.DecidedAt.Equal(*firstB.DecidedAt) {
		t.Fatalf("the choice made again decided at %v, want the round's start %v", againB.DecidedAt, firstB.DecidedAt)
	}
	x.undo(firstB, "A").Want(http.StatusConflict)
	if got, err := testHandler.routerStore().GetOwnerTodo(context.Background(), testWorkspaceID, x.chat, b.ID); err != nil ||
		got.ChosenKey == nil || *got.ChosenKey != "B" || !got.Settling() {
		t.Fatalf("card after a late undo of the first choice = %+v (%v), want B still settling", got, err)
	}
	x.undo(againB, "B").Want(http.StatusOK)
}

// Every choice of a round undone: nothing reaches the agent.
func TestOwnerTodoRoundAllUndoneSendsNothing(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	x := newOwnerTodoRoundFixture(t)
	a, b := x.add("Merge the release PR?"), x.add("Rename the flag?")
	for _, choice := range []agentrouter.OwnerTodo{x.decide(a, "A"), x.decide(b, "A")} {
		x.undo(choice, "A").Want(http.StatusOK)
	}
	// The timers the choices scheduled run, as they would once the window
	// ended, and so does the sweep.
	x.held.runAll()
	testHandler.sweepOwnerTodoHandOvers(context.Background(), testWorkspaceID)
	if n := ownerTodoDecisionMessages(t, x.chat); n != 0 {
		t.Fatalf("%d decision message(s) with every choice of the round undone, want none", n)
	}
}
