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
	// The owner's words (M-795) go in the choice's own line, worded as for a
	// single choice; a line break in them is escaped, so every choice stays
	// on one line.
	note, other, answer := "周末再做\n第二行", agentrouter.OwnerTodoOtherKey, "先只发 staging"
	merge.OwnerNote = &note
	deploy.ChosenKey, deploy.OwnerNote = &other, &answer
	got := ownerTodoDecisionsMessage([]agentrouter.OwnerTodo{merge, deploy})
	lines := strings.Split(got, "\n")
	if len(lines) != 3 || lines[1] != "- "+strings.TrimPrefix(ownerTodoDecisionMessage(merge), agentrouter.OwnerTodoDecisionMessagePrefix) ||
		lines[2] != "- "+strings.TrimPrefix(ownerTodoDecisionMessage(deploy), agentrouter.OwnerTodoDecisionMessagePrefix) ||
		!strings.Contains(lines[1], `, note "周末再做\n第二行" (to-do `) || !strings.Contains(lines[2], `→ own answer "先只发 staging" (to-do `) {
		t.Fatalf("choices with the owner's words = %q", got)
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

// ownerTodoRoundAt reads the start of the round of the choice the card
// holds: its row in router_owner_todo_round, or its own decided_at.
func ownerTodoRoundAt(t *testing.T, todoID string) time.Time {
	t.Helper()
	var at time.Time
	if err := testPool.QueryRow(context.Background(), `
		SELECT COALESCE((SELECT ro.round_at FROM router_owner_todo_round ro WHERE ro.todo_id = t.id AND ro.decided_at = t.decided_at), t.decided_at)
		FROM router_owner_todo t WHERE t.id = $1 AND t.decided_at IS NOT NULL`, todoID).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at
}

// shiftOwnerTodoRound moves every choice of the chat's round started at at,
// and the round's start, back by d together, and returns the round's new
// start.
func shiftOwnerTodoRound(t *testing.T, chatID string, at time.Time, d time.Duration) time.Time {
	t.Helper()
	tag, err := testPool.Exec(context.Background(), `
		WITH due AS (
			SELECT t.id, t.decided_at FROM router_owner_todo t
			WHERE t.chat_session_id = $1 AND t.status = 'decided'
			  AND COALESCE((SELECT ro.round_at FROM router_owner_todo_round ro WHERE ro.todo_id = t.id AND ro.decided_at = t.decided_at), t.decided_at) = $2
		), rounds AS (
			UPDATE router_owner_todo_round ro SET decided_at = ro.decided_at - $3 * interval '1 microsecond', round_at = ro.round_at - $3 * interval '1 microsecond'
			FROM due WHERE ro.todo_id = due.id AND ro.decided_at = due.decided_at
		)
		UPDATE router_owner_todo t SET decided_at = t.decided_at - $3 * interval '1 microsecond' FROM due WHERE t.id = due.id`,
		chatID, at, d.Microseconds())
	if err != nil || tag.RowsAffected() == 0 {
		t.Fatalf("no choice of the round started at %v (%v)", at, err)
	}
	return at.Add(-d)
}

// settleOwnerTodoRound moves the chat's round started at at back past the
// undo window, as if the window had passed, and returns its new start.
func settleOwnerTodoRound(t *testing.T, chatID string, at time.Time) time.Time {
	t.Helper()
	return shiftOwnerTodoRound(t, chatID, at, 11*time.Second)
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

func (x *ownerTodoRoundFixture) undo(choice agentrouter.OwnerTodo) *testutil.Response {
	x.t.Helper()
	return routerCall(x.t, newRequest("POST", "/api/router/chats/"+x.chat+"/todos/"+choice.ID+"/undo", undoBody(choice)))
}

// read is the card as the store reads it.
func (x *ownerTodoRoundFixture) read(id string) agentrouter.OwnerTodo {
	x.t.Helper()
	todo, err := testHandler.routerStore().GetOwnerTodo(context.Background(), testWorkspaceID, x.chat, id)
	if err != nil {
		x.t.Fatal(err)
	}
	return todo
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
// later choice joins the first's round: it keeps a decided_at of its own and
// the round's start next to it, so it can be undone only until ten seconds
// after the first, and the round reaches the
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
	if got := ownerTodoRoundAt(t, merge.ID); !got.Equal(roundAt) {
		t.Fatalf("the round's first choice decided at %v, its round starts at %v", roundAt, got)
	}
	for _, joined := range []agentrouter.OwnerTodo{second, third} {
		if joined.DecidedAt.Equal(roundAt) || !ownerTodoRoundAt(t, joined.ID).Equal(roundAt) {
			t.Fatalf("%q decided at %v, want its own time in the round started at %v", joined.Title, joined.DecidedAt, roundAt)
		}
		// Its undo ends with the round's window, not ten seconds after it.
		if !joined.Settling() || joined.UndoLeftMs > first.UndoLeftMs {
			t.Fatalf("%q can be undone for %d ms, the round's first for %d ms", joined.Title, joined.UndoLeftMs, first.UndoLeftMs)
		}
	}
	x.undo(third).Want(http.StatusOK)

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
	if !ownerTodoRoundAt(t, later.ID).Equal(*next.DecidedAt) || next.UndoLeftMs <= 0 {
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
// the first card marked and claims only the second. Its message differs from
// the one the round's submission holds, so the chat refuses it; the second
// card is in that message, and is marked with it. No second message is
// written.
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
	both := []agentrouter.OwnerTodo{x.read(a.ID), x.read(b.ID)}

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
	if got := x.messages(); len(got) != 1 || sent == "" || ownerTodoMark(t, b.ID) != agentrouter.OwnerTodoHandOverSubmission(b.ID, x.chat, *both[1].DecidedAt) {
		t.Fatalf("after the first hand-over: messages %q, marks %q and %q", got, sent, ownerTodoMark(t, b.ID))
	}

	// The second hand-over, with what it read before the first sent.
	if wake := testHandler.sendOwnerTodoDecisions(ctx, ownerTodoChatRow(t, x.chat), roundAt, both); wake != ownerTodoWakeSent {
		t.Fatalf("second hand-over = %s", wake)
	}
	if got := x.messages(); len(got) != 1 {
		t.Fatalf("decision messages after the second hand-over = %q, want one", got)
	}
	if mark := ownerTodoMark(t, b.ID); mark != sent {
		t.Fatalf("second card marked %q, want the round's message %s", mark, sent)
	}
}

// A hand-over of a round claims a card the round's message does not hold
// (that message went out for the cards another hand-over claimed): the card
// goes in a message of its own, and a hand-over that repeats it, after a
// server stopped before marking it, writes nothing more.
func TestOwnerTodoRoundCardLeftOutGoesAloneOnce(t *testing.T) {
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
	both := []agentrouter.OwnerTodo{x.read(a.ID), x.read(b.ID)}

	if wake := testHandler.sendOwnerTodoDecisions(ctx, ownerTodoChatRow(t, x.chat), roundAt, both[:1]); wake != ownerTodoWakeSent {
		t.Fatalf("hand-over of the first card = %s", wake)
	}
	orig := ownerTodoMarkHandedOver
	t.Cleanup(func() { ownerTodoMarkHandedOver = orig })
	ownerTodoMarkHandedOver = func(*agentrouter.Store, context.Context, string, string, string, string) error {
		return context.DeadlineExceeded
	}
	if wake := testHandler.sendOwnerTodoDecisions(ctx, ownerTodoChatRow(t, x.chat), roundAt, both); wake != ownerTodoWakeSent {
		t.Fatalf("hand-over of both = %s", wake)
	}
	ownerTodoMarkHandedOver = orig
	if wake := testHandler.sendOwnerTodoDecisions(ctx, ownerTodoChatRow(t, x.chat), roundAt, both); wake != ownerTodoWakeSent {
		t.Fatalf("hand-over repeated = %s", wake)
	}
	got := x.messages()
	if len(got) != 2 || !strings.Contains(got[0], "(to-do "+a.ID+", revision ") || strings.Contains(got[0], b.ID) ||
		!strings.Contains(got[1], "(to-do "+b.ID+", revision ") || strings.Contains(got[1], a.ID) {
		t.Fatalf("decision messages = %q, want one per card", got)
	}
	if ma, mb := ownerTodoMark(t, a.ID), ownerTodoMark(t, b.ID); ma == "" || mb == "" || ma == mb ||
		mb == agentrouter.OwnerTodoHandOverSubmission(b.ID, x.chat, *both[1].DecidedAt) {
		t.Fatalf("marks %q and %q, want each card's own message", ma, mb)
	}
}

// A card undone and chosen again within its round, the same option or
// another, gets a decided_at of its own: an undo from a tab that still shows
// the earlier choice is refused and leaves the new one alone.
func TestOwnerTodoRoundChoiceMadeAgain(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	x := newOwnerTodoRoundFixture(t)
	a, b := x.add("Merge the release PR?"), x.add("Rename the flag?")
	roundAt := *x.decide(a, "A").DecidedAt
	firstB := x.decide(b, "A")
	x.undo(firstB).Want(http.StatusOK)
	for _, key := range []string{"A", "B"} {
		again := x.decide(x.read(b.ID), key)
		if again.DecidedAt.Equal(*firstB.DecidedAt) || !ownerTodoRoundAt(t, b.ID).Equal(roundAt) {
			t.Fatalf("option %s chosen again decided at %v, the first at %v, want its own time in the round started at %v",
				key, again.DecidedAt, firstB.DecidedAt, roundAt)
		}
		x.undo(firstB).Want(http.StatusConflict)
		if got := x.read(b.ID); got.ChosenKey == nil || *got.ChosenKey != key || !got.Settling() {
			t.Fatalf("card after a late undo of the first choice = %+v, want %s still settling", got, key)
		}
		x.undo(again).Want(http.StatusOK)
		firstB = again
	}
}

// A card undone in the last moment of its round and chosen again once the
// round is over starts the next round: a late undo of the first choice is
// refused and leaves the new one alone, and the first round goes out without
// the card.
func TestOwnerTodoRoundChoiceMadeAgainAtTheWindowsEnd(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	x := newOwnerTodoRoundFixture(t)
	a, b := x.add("Merge the release PR?"), x.add("Rename the flag?")
	// The round has 1.5 s left.
	roundAt := shiftOwnerTodoRound(t, x.chat, *x.decide(a, "A").DecidedAt, 8500*time.Millisecond)
	firstB := x.decide(b, "A")
	if !ownerTodoRoundAt(t, b.ID).Equal(roundAt) || firstB.UndoLeftMs > 1500 {
		t.Fatalf("the choice in the round's last moment = %+v, want it in the round, with at most 1.5 s to undo", firstB)
	}
	x.undo(firstB).Want(http.StatusOK)
	time.Sleep(1600 * time.Millisecond)
	again := x.decide(x.read(b.ID), "A")
	if again.DecidedAt.Equal(*firstB.DecidedAt) || !ownerTodoRoundAt(t, b.ID).Equal(*again.DecidedAt) || again.UndoLeftMs <= 9000 {
		t.Fatalf("the choice made again after the round = %+v, want a round of its own", again)
	}
	x.undo(firstB).Want(http.StatusConflict)
	if got := x.read(b.ID); got.ChosenKey == nil || *got.ChosenKey != "A" || !got.Settling() || !got.DecidedAt.Equal(*again.DecidedAt) {
		t.Fatalf("card after a late undo of the first choice = %+v, want the new choice settling", got)
	}
	x.held.funcs, x.held.waits = nil, nil
	handOverOwnerTodo(t, x.chat, a.ID)
	if got := x.messages(); len(got) != 1 || !strings.Contains(got[0], "(to-do "+a.ID+", revision ") || strings.Contains(got[0], b.ID) {
		t.Fatalf("decision messages once the first round settled = %q, want the first card alone", got)
	}
}

// A choice made before rounds came in (no round recorded for it) is a round
// of its own that started when it was made, whatever its decided_at reads:
// its undo window is as long as it was. A choice made while it can still be
// undone joins it.
func TestOwnerTodoChoiceFromBeforeRoundsKeepsItsWindow(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	x := newOwnerTodoRoundFixture(t)
	a, b := x.add("Merge the release PR?"), x.add("Rename the flag?")
	x.decide(a, "A")
	// As an older server wrote it: 2 to 3 s ago, with no round, ending in
	// 9999 microseconds.
	dbfx.Exec(t, `DELETE FROM router_owner_todo_round WHERE todo_id = $1`, a.ID)
	dbfx.Exec(t, `UPDATE router_owner_todo SET decided_at = date_trunc('second', clock_timestamp()) - interval '2 seconds' + interval '9999 microseconds' WHERE id = $1`, a.ID)
	old := x.read(a.ID)
	if !old.Settling() || old.UndoLeftMs <= 6000 || old.UndoLeftMs > 8100 {
		t.Fatalf("the older choice can be undone for %d ms, want its own 7 to 8 s", old.UndoLeftMs)
	}
	joined := x.decide(b, "B")
	if !ownerTodoRoundAt(t, b.ID).Equal(*old.DecidedAt) || joined.UndoLeftMs > old.UndoLeftMs {
		t.Fatalf("the choice made meanwhile = %+v, want it in the older choice's round", joined)
	}
	if n := x.held.runAll(); n != 2 || len(x.messages()) != 0 {
		t.Fatalf("ran %d hand-over(s), messages %q; want the round still open", n, x.messages())
	}
	x.undo(old).Want(http.StatusOK)
}

// Every choice of a round undone: nothing reaches the agent.
func TestOwnerTodoRoundAllUndoneSendsNothing(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	x := newOwnerTodoRoundFixture(t)
	a, b := x.add("Merge the release PR?"), x.add("Rename the flag?")
	for _, choice := range []agentrouter.OwnerTodo{x.decide(a, "A"), x.decide(b, "A")} {
		x.undo(choice).Want(http.StatusOK)
	}
	// The timers the choices scheduled run, as they would once the window
	// ended, and so does the sweep.
	x.held.runAll()
	testHandler.sweepOwnerTodoHandOvers(context.Background(), testWorkspaceID)
	if n := ownerTodoDecisionMessages(t, x.chat); n != 0 {
		t.Fatalf("%d decision message(s) with every choice of the round undone, want none", n)
	}
}
