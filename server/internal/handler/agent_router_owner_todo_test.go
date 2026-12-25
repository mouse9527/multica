// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700).

package handler

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/chatiterate"
	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/internal/util"
	"github.com/multica-ai/multica/server/pkg/featureflag"
)

// withOwnerTodoFlags turns the Router chat flags on and owner_todo_v1 on or
// off, with an empty pilot (pilotOwnerTodos sets it).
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
	t.Setenv(featureflags.OwnerTodoChatsEnv, "")
	holdOwnerTodoHandOvers(t)
}

// pilotOwnerTodos lists these chats for the pilot.
func pilotOwnerTodos(t *testing.T, chats ...string) {
	t.Helper()
	t.Setenv(featureflags.OwnerTodoChatsEnv, strings.Join(chats, ","))
}

// superAgentChat is a new chat of agentID with a new subscription on a fresh
// issue tree bound to it, as `multica router subscribe --anchor-chat` makes.
func superAgentChat(t *testing.T, agentID string) (chat, subscription string) {
	t.Helper()
	ctx := context.Background()
	chat = dbfx.ChatSession(t, agentID)
	root := dbfx.Issue(t, "owner todo root")
	store := agentrouter.NewStore(testPool, testPool)
	types, _ := agentrouter.NormalizeEventTypes(nil)
	sub, err := store.Create(ctx, agentrouter.CreateParams{
		WorkspaceID: testWorkspaceID, AgentID: agentID, OwnerUserID: testUserID,
		ScopeType: agentrouter.ScopeIssueTree, ScopeID: root, EventTypes: types,
		CreatedByType: "member", CreatedByID: testUserID,
	})
	if err != nil {
		t.Fatal(err)
	}
	cleanupRouterChat(t, sub.ID)
	if _, err := store.Update(ctx, testWorkspaceID, sub.ID, agentrouter.UpdateParams{
		AnchorChatSessionID: &chat, Change: agentrouter.Change{ActorType: "system"},
	}); err != nil {
		t.Fatalf("bind chat: %v", err)
	}
	return chat, sub.ID
}

func cleanupOwnerTodos(t *testing.T, chats ...string) {
	t.Cleanup(func() {
		for _, chat := range chats {
			dbfx.Exec(t, `DELETE FROM router_owner_todo_note WHERE todo_id IN (SELECT id FROM router_owner_todo WHERE chat_session_id = $1)`, chat)
			dbfx.Exec(t, `DELETE FROM router_owner_todo WHERE chat_session_id = $1`, chat)
			dbfx.Exec(t, `DELETE FROM router_owner_todo_pilot WHERE chat_session_id = $1`, chat)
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

// todoList is the owner's list; PlaceNumbers says cards are numbered by
// their place (M-746).
type todoList struct {
	Enabled      bool                    `json:"enabled"`
	BookRules    bool                    `json:"book_rules"`
	ChatActive   bool                    `json:"chat_active"`
	PlaceNumbers bool                    `json:"place_numbers"`
	Todos        []agentrouter.OwnerTodo `json:"todos"`
}

func TestOwnerTodoAPIIsNotFoundWithFlagOff(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	withOwnerTodoFlags(t, false)
	chat, _ := superAgentChat(t, f.agentA)
	pilotOwnerTodos(t, chat)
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
	chat, _ := superAgentChat(t, f.agentA)
	other, _ := superAgentChat(t, f.agentA)
	pilotOwnerTodos(t, chat, other)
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
	if !list.Enabled || !list.ChatActive || len(list.Todos) != 1 || list.Todos[0].ID != todo.ID {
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
	if decided.Todo.Status != agentrouter.TodoDecided || decided.Todo.ChosenKey == nil || *decided.Todo.ChosenKey != "B" ||
		decided.Wake != ownerTodoWakeScheduled || !decided.Todo.Settling() {
		t.Fatalf("decide = %+v", decided)
	}
	routerCall(t, decide(chat, 2)).Want(http.StatusConflict)
	if n := ownerTodoDecisionMessages(t, chat); n != 0 {
		t.Fatalf("%d decision message(s) while the owner can still undo, want none", n)
	}

	// The decision reaches the agent once it settled, as the owner's
	// message, bound to a turn.
	settleOwnerTodo(t, todo.ID)
	handOverOwnerTodo(t, chat, todo.ID)
	var content, role string
	var hasTask bool
	if err := testPool.QueryRow(context.Background(), `
		SELECT content, role, task_id IS NOT NULL FROM chat_message WHERE chat_session_id = $1 ORDER BY created_at DESC LIMIT 1`, chat).Scan(&content, &role, &hasTask); err != nil {
		t.Fatal(err)
	}
	if role != "user" || !hasTask || !strings.Contains(content, `"Merge the release PR now?" → option "B": "Wait"`) ||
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
	chat, _ := superAgentChat(t, f.agentA)
	pilotOwnerTodos(t, chat)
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
	settleOwnerTodo(t, todo.ID)

	var list struct {
		Todos []agentrouter.OwnerTodo `json:"todos"`
	}
	routerCall(t, asAgent(newRequest("GET", "/api/router/todos", nil), f.agentA, run)).Want(http.StatusOK).JSON(&list)
	if len(list.Todos) != 1 || list.Todos[0].Status != agentrouter.TodoDecided {
		t.Fatalf("agent's list = %+v", list.Todos)
	}
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+todo.ID+"/ack", nil), f.agentA, run)).Want(http.StatusOK)
}

// The pilot is the listed Super Agent chat: the same agent's other Super
// Agent chat and its ordinary chat stay outside it, also after the pilot
// chat's subscription is rebound to the other chat, and with no chat listed
// no chat has the book.
func TestOwnerTodoPilotIsOneChat(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	withOwnerTodoFlags(t, true)
	chat, sub := superAgentChat(t, f.agentA)
	other, _ := superAgentChat(t, f.agentA)
	plain := dbfx.ChatSession(t, f.agentA)
	cleanupOwnerTodos(t, chat, other, plain)
	pilotOwnerTodos(t, chat)

	enabled := func(chatID string) bool {
		var list todoList
		routerCall(t, newRequest("GET", "/api/router/chats/"+chatID+"/todos", nil)).Want(http.StatusOK).JSON(&list)
		return list.Enabled
	}
	if !enabled(chat) {
		t.Fatal("the pilot chat has no book")
	}
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("in the pilot")), f.agentA, chatRun(t, f, chat, testUserID))).
		Want(http.StatusCreated)
	for name, c := range map[string]string{"the agent's other Super Agent chat": other, "the agent's ordinary chat": plain} {
		if enabled(c) {
			t.Errorf("%s has the book", name)
		}
		routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("x")), f.agentA, chatRun(t, f, c, testUserID))).
			Want(http.StatusNotFound)
	}

	if _, err := agentrouter.NewStore(testPool, testPool).Update(context.Background(), testWorkspaceID, sub, agentrouter.UpdateParams{
		AnchorChatSessionID: &other, Change: agentrouter.Change{ActorType: "system"},
	}); err != nil {
		t.Fatalf("rebind the pilot chat's subscription: %v", err)
	}
	if !enabled(chat) || enabled(other) {
		t.Fatalf("after rebinding the subscription: pilot chat has the book = %v, other chat = %v", enabled(chat), enabled(other))
	}
	var list todoList
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/todos", nil)).Want(http.StatusOK).JSON(&list)
	if len(list.Todos) != 1 {
		t.Fatalf("after rebinding the subscription the pilot chat's book = %+v, want its item", list.Todos)
	}

	pilotOwnerTodos(t)
	if enabled(chat) {
		t.Fatal("with no chat listed the chat still has the book")
	}
}

// The pilot moves with the book. The pilot chat is iterated while the book
// is off; switched back on, the new chat shows both items, its agent acks
// the decision and the owner decides the open one. The old chat, restored
// from the archive, has no book: its agent cannot write one, so the pilot
// never has two.
func TestOwnerTodoPilotSurvivesAnIterationWhileOff(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	ctx := context.Background()
	f := newRouterFixture(t)
	withOwnerTodoFlags(t, true)
	chat, _ := superAgentChat(t, f.agentA)
	pilotOwnerTodos(t, chat)
	cleanupOwnerTodos(t, chat)
	dbfx.Exec(t, `INSERT INTO chat_message (chat_session_id, role, content) VALUES ($1, 'user', 'where were we')`, chat)
	var open, decided agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("Still open")), f.agentA, chatRun(t, f, chat, testUserID))).
		Want(http.StatusCreated).JSON(&open)
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("Decided, not acked")), f.agentA, chatRun(t, f, chat, testUserID))).
		Want(http.StatusCreated).JSON(&decided)
	if _, err := agentrouter.NewStore(testPool, testPool).DecideOwnerTodo(ctx, agentrouter.OwnerTodoChat{
		WorkspaceID: testWorkspaceID, ChatSessionID: chat, AgentID: f.agentA, OwnerUserID: testUserID,
	}, decided.ID, "A", 1); err != nil {
		t.Fatal(err)
	}
	settleOwnerTodo(t, decided.ID)
	dbfx.Exec(t, `UPDATE agent_task_queue SET status = 'completed' WHERE chat_session_id = $1`, chat)

	// Off, with the pilot list kept as it was.
	withOwnerTodoFlags(t, false)
	pilotOwnerTodos(t, chat)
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
	routerCall(t, newRequest("GET", "/api/router/chats/"+next+"/todos", nil)).Want(http.StatusNotFound)

	withOwnerTodoFlags(t, true)
	pilotOwnerTodos(t, chat)
	var list todoList
	routerCall(t, newRequest("GET", "/api/router/chats/"+next+"/todos", nil)).Want(http.StatusOK).JSON(&list)
	if !list.Enabled || len(list.Todos) != 2 {
		t.Fatalf("new chat's book after turning it back on = %+v, want both items", list)
	}
	run := chatRun(t, f, next, testUserID)
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+decided.ID+"/ack", nil), f.agentA, run)).Want(http.StatusOK)
	var decision struct {
		Todo agentrouter.OwnerTodo `json:"todo"`
	}
	routerCall(t, newRequest("POST", "/api/router/chats/"+next+"/todos/"+open.ID+"/decide", map[string]any{"option_key": "B", "revision": 1})).
		Want(http.StatusOK).JSON(&decision)
	if decision.Todo.Status != agentrouter.TodoDecided {
		t.Fatalf("decision in the new chat = %+v", decision.Todo)
	}

	// The old chat is restored from the archive.
	dbfx.Exec(t, `UPDATE chat_session SET status = 'active' WHERE id = $1`, chat)
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/todos", nil)).Want(http.StatusOK).JSON(&list)
	if list.Enabled {
		t.Fatal("the restored old chat has a book next to the new chat's")
	}
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("second book")), f.agentA, chatRun(t, f, chat, testUserID))).
		Want(http.StatusNotFound)
	routerCall(t, newRequest("GET", "/api/router/chats/"+next+"/todos", nil)).Want(http.StatusOK).JSON(&list)
	if !list.Enabled {
		t.Fatal("the new chat lost its book when the old chat was restored")
	}
}

// An archived chat offers no choice: the list says so, and a choice on one
// of its open cards is refused and leaves the card open.
func TestOwnerTodoArchivedChatTakesNoDecision(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	withOwnerTodoFlags(t, true)
	chat, _ := superAgentChat(t, f.agentA)
	pilotOwnerTodos(t, chat)
	cleanupOwnerTodos(t, chat)
	var todo agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("Before archiving")), f.agentA, chatRun(t, f, chat, testUserID))).
		Want(http.StatusCreated).JSON(&todo)

	dbfx.Exec(t, `UPDATE chat_session SET status = 'archived' WHERE id = $1`, chat)
	var list todoList
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/todos", nil)).Want(http.StatusOK).JSON(&list)
	if !list.Enabled || list.ChatActive || len(list.Todos) != 1 {
		t.Fatalf("archived chat's list = %+v, want the book with chat_active false", list)
	}
	routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/decide", map[string]any{"option_key": "A", "revision": 1})).
		Want(http.StatusConflict)
	got, err := agentrouter.NewStore(testPool, testPool).GetOwnerTodo(context.Background(), testWorkspaceID, chat, todo.ID)
	if err != nil || got.Status != agentrouter.TodoOpen {
		t.Fatalf("after the refused choice the card = %+v (%v), want it open", got, err)
	}
}

// Every turn of a chat with the book is told how many items are open and how
// many decisions are new, so a decision whose message never started a turn
// is still read on the next one. Without the flag, or outside the pilot,
// neither the instructions nor the message mention the book.
func TestOwnerTodoTurnNote(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	ctx := context.Background()
	withOwnerTodoFlags(t, true)
	rc := newRouterChat(t, ctx)
	cleanupOwnerTodos(t, rc.sessionID)
	pilotOwnerTodos(t, rc.sessionID)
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
	settleOwnerTodo(t, decided.ID)

	sendDirectChat(t, ctx, rc.agentID, rc.sessionID, "anything new?")
	turn := claimChatTurn(t, rc.runtimeID)
	for _, want := range []string{"## Owner to-dos", "`multica todo ack <id>`", superAgentNoteMarker} {
		if !strings.Contains(turn.Agent.Instructions, want) {
			t.Errorf("instructions lack %q:\n%s", want, turn.Agent.Instructions)
		}
	}
	if want := agentrouter.OwnerTodoCountsLine(1, 1, 0) + "\n\n---\n\nanything new?"; turn.ChatMessage != want {
		t.Errorf("turn message = %q, want %q", turn.ChatMessage, want)
	}

	for name, setup := range map[string]func(){
		"flag off": func() { withOwnerTodoFlags(t, false) },
		"outside the pilot": func() {
			withOwnerTodoFlags(t, true)
			pilotOwnerTodos(t, "00000000-0000-0000-0000-000000000001")
		},
	} {
		setup()
		dbfx.Exec(t, `UPDATE agent_task_queue SET status = 'completed', completed_at = now() WHERE chat_session_id = $1 AND status IN ('queued', 'dispatched', 'running')`, rc.sessionID)
		sendDirectChat(t, ctx, rc.agentID, rc.sessionID, "and now?")
		turn := claimChatTurn(t, rc.runtimeID)
		if strings.Contains(turn.Agent.Instructions, "## Owner to-dos") {
			t.Errorf("%s: instructions still carry the to-do section:\n%s", name, turn.Agent.Instructions)
		}
		if turn.ChatMessage != "and now?" {
			t.Errorf("%s: turn message = %q, want the owner's words only", name, turn.ChatMessage)
		}
	}
}

func TestOwnerTodoDecisionMessage(t *testing.T) {
	key := "B"
	todo := agentrouter.OwnerTodo{
		ID: "0190f0aa-0000-7000-8000-000000000001", Title: " Merge? ", Revision: 3, ChosenKey: &key,
		Options: []agentrouter.OwnerTodoOption{{Key: "A", Label: "Yes"}, {Key: "B", Label: "No, wait"}},
	}
	ack := " (to-do 0190f0aa-0000-7000-8000-000000000001, revision 3). Act on it, then run `multica todo ack 0190f0aa-0000-7000-8000-000000000001`."
	for _, c := range []struct {
		name   string
		number int
		title  string
		label  string
		want   string
	}{
		{"a to-do without a number", 0, " Merge? ", "No, wait", `Decided in the to-do book: to-do "Merge?" → option "B": "No, wait"` + ack},
		// The number on the to-do bar stays out of the message (M-746).
		{"a numbered to-do", 3, " Merge? ", "No, wait", `Decided in the to-do book: to-do "Merge?" → option "B": "No, wait"` + ack},
		{"an option without a label", 3, "Merge?", "", `Decided in the to-do book: to-do "Merge?" → option "B"` + ack},
		// Arrows, quotes and markup in the title or label stay inside their
		// JSON strings, so the owner's chat reads each field whole (M-732).
		{"arrows and quotes", 3, `从预发 → 生产 "now" <b>`, "从预发 → 生产", `Decided in the to-do book: to-do "从预发 → 生产 \"now\" <b>" → option "B": "从预发 → 生产"` + ack},
	} {
		todo.Number, todo.Title = c.number, c.title
		todo.Options[1].Label = c.label
		if got := ownerTodoDecisionMessage(todo); got != c.want {
			t.Errorf("%s: message = %q\nwant      %q", c.name, got, c.want)
		}
	}
}

// What the owner wrote with the choice (M-795) is in the message as a JSON
// string, with an instruction to keep it: a note to the option, or the
// owner's own answer instead of one. packages/core/router/owner-todo-message.test.ts
// reads these same messages.
func TestOwnerTodoDecisionMessageCarriesTheOwnersWords(t *testing.T) {
	const id = "0190f0aa-0000-7000-8000-000000000001"
	ack := ", then run `multica todo ack " + id + "`."
	note := `周末再做 → "prod"` + "\n第二行"
	key := "B"
	todo := agentrouter.OwnerTodo{
		ID: id, Title: "Merge?", Revision: 3, ChosenKey: &key, OwnerNote: &note,
		Options: []agentrouter.OwnerTodoOption{{Key: "A", Label: "Yes"}, {Key: "B", Label: "No, wait"}},
	}
	want := `Decided in the to-do book: to-do "Merge?" → option "B": "No, wait", note "周末再做 → \"prod\"\n第二行" (to-do ` + id + `, revision 3). ` +
		"Act on it and keep the owner's note word for word in the decision you record" + ack
	if got := ownerTodoDecisionMessage(todo); got != want {
		t.Errorf("note: message = %q\nwant      %q", got, want)
	}

	other := agentrouter.OwnerTodoOtherKey
	answer := "先只发 staging"
	todo.ChosenKey, todo.OwnerNote = &other, &answer
	want = `Decided in the to-do book: to-do "Merge?" → own answer "先只发 staging" (to-do ` + id + `, revision 3). ` +
		"Act on what the owner wrote, asking them in the chat first if it is unclear, and keep their answer word for word in the decision you record" + ack
	if got := ownerTodoDecisionMessage(todo); got != want {
		t.Errorf("own answer: message = %q\nwant      %q", got, want)
	}

	// The owner's words go as written: an indented first line and a closing
	// line break stay.
	indented := "    replicas: 2\n"
	todo.ChosenKey, todo.OwnerNote = &key, &indented
	if got := ownerTodoDecisionMessage(todo); !strings.Contains(got, `, note "    replicas: 2\n" (to-do `) {
		t.Errorf("indented note: message = %q", got)
	}

	// An empty note is no note: the message is as before.
	empty := "  "
	todo.ChosenKey, todo.OwnerNote = &key, &empty
	want = `Decided in the to-do book: to-do "Merge?" → option "B": "No, wait" (to-do ` + id + `, revision 3). Act on it` + ack
	if got := ownerTodoDecisionMessage(todo); got != want {
		t.Errorf("empty note: message = %q\nwant      %q", got, want)
	}
}
