// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700).

package handler

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/pkg/featureflag"
)

// withOwnerTodoFlags turns the Router chat flags on and owner_todo_v1 on or
// off, with no pilot list.
func withOwnerTodoFlags(t *testing.T, on bool) {
	t.Helper()
	provider := featureflag.NewStaticProvider()
	for _, key := range []string{featureflags.RouterV1, featureflags.RouterDispatch, featureflags.RouterChat} {
		provider.Set(key, featureflag.Rule{Default: true})
	}
	provider.Set(featureflags.OwnerTodoV1, featureflag.Rule{Default: on})
	orig := testHandler.FeatureFlags
	testHandler.FeatureFlags = featureflag.NewService(provider)
	t.Cleanup(func() { testHandler.FeatureFlags = orig })
	t.Setenv(featureflags.OwnerTodoAgentsEnv, "")
}

func cleanupOwnerTodos(t *testing.T, chats ...string) {
	t.Cleanup(func() {
		for _, chat := range chats {
			dbfx.Exec(t, `DELETE FROM router_owner_todo WHERE chat_session_id = $1`, chat)
			dbfx.Exec(t, `DELETE FROM chat_message WHERE chat_session_id = $1`, chat)
			dbfx.Exec(t, `DELETE FROM agent_task_queue WHERE chat_session_id = $1`, chat)
		}
	})
}

func todoBody(title string) map[string]any {
	return map[string]any{
		"title": title,
		"why":   "the release waits on it",
		"options": []map[string]string{
			{"key": "A", "label": "Merge now", "consequence": "ships today"},
			{"key": "B", "label": "Wait", "consequence": "ships next week"},
		},
		"recommendation": "A",
		"not_covered":    "deploying",
		"scope":          "HEAD abc123",
	}
}

type todoList struct {
	Enabled bool                    `json:"enabled"`
	Todos   []agentrouter.OwnerTodo `json:"todos"`
}

func TestOwnerTodoAPIIsNotFoundWithFlagOff(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	withOwnerTodoFlags(t, false)
	chat := dbfx.ChatSession(t, f.agentA)
	run := chatRun(t, f, chat, testUserID)
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/todos", nil)).Want(http.StatusNotFound)
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("x")), f.agentA, run)).Want(http.StatusNotFound)
	routerCall(t, asAgent(newRequest("GET", "/api/router/todos", nil), f.agentA, run)).Want(http.StatusNotFound)
}

// The agent writes a card from its chat run; the owner sees it in the chat,
// a choice on an old revision is refused, the current one lands once and is
// written into the chat as the owner's message, and the agent acknowledges
// it.
func TestOwnerTodoAgentWritesOwnerDecides(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	withOwnerTodoFlags(t, true)
	chat := dbfx.ChatSession(t, f.agentA)
	other := dbfx.ChatSession(t, f.agentA)
	cleanupOwnerTodos(t, chat, other)
	run := chatRun(t, f, chat, testUserID)
	otherRun := chatRun(t, f, other, testUserID)

	body := todoBody("Merge the release PR?")
	body["issue"] = f.root
	var todo agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", body), f.agentA, run)).Want(http.StatusCreated).JSON(&todo)
	if todo.Status != agentrouter.TodoOpen || todo.ChatSessionID != chat || todo.OwnerUserID != testUserID || todo.IssueID == nil || *todo.IssueID != f.root {
		t.Fatalf("added = %+v", todo)
	}

	var list todoList
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/todos", nil)).Want(http.StatusOK).JSON(&list)
	if !list.Enabled || len(list.Todos) != 1 || list.Todos[0].ID != todo.ID {
		t.Fatalf("owner's list = %+v", list)
	}

	// Runs elsewhere cannot reach it: another chat's run, another agent,
	// an issue run, and a member outside a run.
	routerCall(t, asAgent(newRequest("GET", "/api/router/todos/"+todo.ID, nil), f.agentA, otherRun)).Want(http.StatusNotFound)
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+todo.ID+"/withdraw", nil), f.agentA, otherRun)).Want(http.StatusNotFound)
	routerCall(t, asAgent(newRequest("GET", "/api/router/todos", nil), f.agentB, run)).Want(http.StatusBadRequest)
	routerCall(t, asAgent(newRequest("GET", "/api/router/todos", nil), f.agentA, f.taskA)).Want(http.StatusBadRequest)
	routerCall(t, newRequest("GET", "/api/router/todos", nil)).Want(http.StatusBadRequest)
	// An agent never opens the owner's side, nor decides.
	routerCall(t, asAgent(newRequest("GET", "/api/router/chats/"+chat+"/todos", nil), f.agentA, run)).Want(http.StatusForbidden)
	routerCall(t, asAgent(newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/decide",
		map[string]any{"option_key": "A", "revision": 1}), f.agentA, run)).Want(http.StatusForbidden)

	// The agent changes the card; the owner's choice on revision 1 is refused.
	var updated agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("PATCH", "/api/router/todos/"+todo.ID, map[string]any{"title": "Merge the release PR now?", "revision": 1}), f.agentA, run)).
		Want(http.StatusOK).JSON(&updated)
	if updated.Revision != 2 {
		t.Fatalf("updated revision = %d, want 2", updated.Revision)
	}
	decide := func(chatID string, rev int) *http.Request {
		return newRequest("POST", "/api/router/chats/"+chatID+"/todos/"+todo.ID+"/decide", map[string]any{"option_key": "B", "revision": rev})
	}
	routerCall(t, decide(chat, 1)).Want(http.StatusConflict)
	// Through another chat of the same agent and owner it does not exist.
	routerCall(t, decide(other, 2)).Want(http.StatusNotFound)

	var decided struct {
		Todo agentrouter.OwnerTodo `json:"todo"`
		Wake string                `json:"wake"`
	}
	routerCall(t, decide(chat, 2)).Want(http.StatusOK).JSON(&decided)
	if decided.Todo.Status != agentrouter.TodoDecided || decided.Todo.ChosenKey == nil || *decided.Todo.ChosenKey != "B" || decided.Wake != ownerTodoWakeSent {
		t.Fatalf("decide = %+v", decided)
	}
	routerCall(t, decide(chat, 2)).Want(http.StatusConflict)

	// The decision reaches the agent as the owner's message, bound to a turn.
	var content, role string
	var hasTask bool
	if err := testPool.QueryRow(context.Background(), `
		SELECT content, role, task_id IS NOT NULL FROM chat_message WHERE chat_session_id = $1 ORDER BY created_at DESC LIMIT 1`, chat).Scan(&content, &role, &hasTask); err != nil {
		t.Fatal(err)
	}
	if role != "user" || !hasTask || !strings.Contains(content, "Decided in the to-do book: Merge the release PR now? → B: Wait") ||
		!strings.Contains(content, "multica todo ack "+todo.ID) {
		t.Fatalf("decision message = %q (%s, task %v)", content, role, hasTask)
	}

	var acked agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+todo.ID+"/ack", nil), f.agentA, run)).Want(http.StatusOK).JSON(&acked)
	if acked.Status != agentrouter.TodoAcked {
		t.Fatalf("ack = %+v", acked)
	}
}

// A decision whose message cannot start a turn (the agent is archived) is
// still recorded; the agent reads it with the book.
func TestOwnerTodoDecisionStaysWhenTheWakeIsSkipped(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	withOwnerTodoFlags(t, true)
	chat := dbfx.ChatSession(t, f.agentA)
	cleanupOwnerTodos(t, chat)
	run := chatRun(t, f, chat, testUserID)
	var todo agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("Wake skipped")), f.agentA, run)).Want(http.StatusCreated).JSON(&todo)

	dbfx.Exec(t, `UPDATE agent SET archived_at = now() WHERE id = $1`, f.agentA)
	t.Cleanup(func() { dbfx.Exec(t, `UPDATE agent SET archived_at = NULL WHERE id = $1`, f.agentA) })
	var decided struct {
		Todo agentrouter.OwnerTodo `json:"todo"`
		Wake string                `json:"wake"`
	}
	routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/decide", map[string]any{"option_key": "A", "revision": 1})).
		Want(http.StatusOK).JSON(&decided)
	if decided.Wake != ownerTodoWakeSkipped || decided.Todo.Status != agentrouter.TodoDecided {
		t.Fatalf("decide with the agent archived = %+v", decided)
	}
	dbfx.Exec(t, `UPDATE agent SET archived_at = NULL WHERE id = $1`, f.agentA)

	var list struct {
		Todos []agentrouter.OwnerTodo `json:"todos"`
	}
	routerCall(t, asAgent(newRequest("GET", "/api/router/todos", nil), f.agentA, run)).Want(http.StatusOK).JSON(&list)
	if len(list.Todos) != 1 || list.Todos[0].Status != agentrouter.TodoDecided {
		t.Fatalf("agent's list = %+v", list.Todos)
	}
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+todo.ID+"/ack", nil), f.agentA, run)).Want(http.StatusOK)
}

// Outside the pilot list the bar is disabled and runs cannot reach a book.
func TestOwnerTodoPilotList(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	withOwnerTodoFlags(t, true)
	t.Setenv(featureflags.OwnerTodoAgentsEnv, f.agentB)
	chat := dbfx.ChatSession(t, f.agentA)
	cleanupOwnerTodos(t, chat)
	run := chatRun(t, f, chat, testUserID)
	var list todoList
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/todos", nil)).Want(http.StatusOK).JSON(&list)
	if list.Enabled || len(list.Todos) != 0 {
		t.Fatalf("outside the pilot: %+v", list)
	}
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("x")), f.agentA, run)).Want(http.StatusNotFound)
}

// Every turn of a chat with the book is told how many items are open and how
// many decisions are new, so a decision whose message never started a turn
// is still read on the next one. Without the flag, or outside the pilot, the
// instructions are as before.
func TestOwnerTodoTurnNote(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	ctx := context.Background()
	withOwnerTodoFlags(t, true)
	rc := newRouterChat(t, ctx)
	cleanupOwnerTodos(t, rc.sessionID)
	store := agentrouter.NewStore(testPool, testPool)
	todoChat := agentrouter.OwnerTodoChat{WorkspaceID: testWorkspaceID, ChatSessionID: rc.sessionID, AgentID: rc.agentID, OwnerUserID: testUserID}
	title := "Decided without a message"
	in := agentrouter.OwnerTodoInput{Title: &title, Options: []agentrouter.OwnerTodoOption{{Key: "A", Label: "Yes"}, {Key: "B", Label: "No"}}}
	decided, err := store.AddOwnerTodo(ctx, todoChat, "", in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddOwnerTodo(ctx, todoChat, "", in); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DecideOwnerTodo(ctx, todoChat, decided.ID, "A", 1); err != nil {
		t.Fatal(err)
	}

	sendDirectChat(t, ctx, rc.agentID, rc.sessionID, "anything new?")
	got := claimAndDecodeAgent(t, rc.runtimeID).Instructions
	for _, want := range []string{
		"## Owner to-dos",
		"This chat's to-do book has 1 open item(s) and 1 new decision(s) from the owner.",
		"`multica todo ack <id>`",
		superAgentNoteMarker,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("instructions lack %q:\n%s", want, got)
		}
	}

	for name, setup := range map[string]func(){
		"flag off": func() { withOwnerTodoFlags(t, false) },
		"outside the pilot": func() {
			withOwnerTodoFlags(t, true)
			t.Setenv(featureflags.OwnerTodoAgentsEnv, "00000000-0000-0000-0000-000000000001")
		},
	} {
		setup()
		dbfx.Exec(t, `UPDATE agent_task_queue SET status = 'completed', completed_at = now() WHERE chat_session_id = $1 AND status IN ('queued', 'dispatched', 'running')`, rc.sessionID)
		sendDirectChat(t, ctx, rc.agentID, rc.sessionID, "and now?")
		if got := claimAndDecodeAgent(t, rc.runtimeID).Instructions; strings.Contains(got, "## Owner to-dos") {
			t.Errorf("%s: instructions still carry the to-do line:\n%s", name, got)
		}
	}
}

func TestOwnerTodoDecisionMessage(t *testing.T) {
	key := "B"
	todo := agentrouter.OwnerTodo{
		ID: "0190f0aa-0000-7000-8000-000000000001", Title: " Merge? ", Revision: 3, ChosenKey: &key,
		Options: []agentrouter.OwnerTodoOption{{Key: "A", Label: "Yes"}, {Key: "B", Label: "No, wait"}},
	}
	want := "Decided in the to-do book: Merge? → B: No, wait (to-do 0190f0aa-0000-7000-8000-000000000001, revision 3). " +
		"Act on it, then run `multica todo ack 0190f0aa-0000-7000-8000-000000000001`."
	if got := ownerTodoDecisionMessage(todo); got != want {
		t.Fatalf("message = %q\nwant      %q", got, want)
	}
}
