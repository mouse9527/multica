// Added by the mouse9527/multica fork: the owner's to-do book in every Super Agent chat, approval cards and recorded choices (M-714).

package handler

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/pkg/featureflag"
)

// withOwnerTodoAll turns the book on with owner_todo_all on or off and an
// empty pilot.
func withOwnerTodoAll(t *testing.T, all bool) {
	t.Helper()
	provider := featureflag.NewStaticProvider()
	for _, key := range []string{featureflags.RouterV1, featureflags.RouterDispatch, featureflags.RouterChat, featureflags.OwnerTodoV1} {
		provider.Set(key, featureflag.Rule{Default: true})
	}
	provider.Set(featureflags.OwnerTodoAll, featureflag.Rule{Default: all})
	orig := testHandler.FeatureFlags
	testHandler.FeatureFlags = featureflag.NewService(provider)
	t.Cleanup(func() { testHandler.FeatureFlags = orig })
	t.Setenv(featureflags.OwnerTodoChatsEnv, "")
	holdOwnerTodoHandOvers(t)
}

// cleanupOwnerTodoDetails removes the detail rows of the chats' items. Register
// it after cleanupOwnerTodos: cleanups run last first, so the details go
// while their items are still there to name them.
func cleanupOwnerTodoDetails(t *testing.T, chats ...string) {
	t.Cleanup(func() {
		dbfx.Exec(t, `DELETE FROM router_owner_todo_detail WHERE todo_id IN (
			SELECT id FROM router_owner_todo WHERE chat_session_id = ANY($1::uuid[]))`, chats)
	})
}

// With owner_todo_all every Super Agent chat has the book without a pilot
// list, and a chat without a subscription does not; turning it off takes
// the chats back out.
func TestOwnerTodoAllGivesEverySuperAgentChatTheBook(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	withOwnerTodoAll(t, true)
	chat, _ := superAgentChat(t, f.agentA)
	plain := dbfx.ChatSession(t, f.agentA)
	cleanupOwnerTodos(t, chat, plain)
	cleanupOwnerTodoDetails(t, chat, plain)
	run := chatRun(t, f, chat, testUserID)
	plainRun := chatRun(t, f, plain, testUserID)

	var list todoList
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/todos", nil)).Want(http.StatusOK).JSON(&list)
	if !list.Enabled || !list.BookRules {
		t.Fatalf("a Super Agent chat with owner_todo_all on: enabled %v, book rules %v", list.Enabled, list.BookRules)
	}
	// The client numbers the bar by places only on a server that says so (M-746).
	if !list.PlaceNumbers {
		t.Fatal("the book does not say its cards are numbered by their place")
	}
	routerCall(t, newRequest("GET", "/api/router/chats/"+plain+"/todos", nil)).Want(http.StatusOK).JSON(&list)
	if list.Enabled {
		t.Fatal("a chat without a subscription has the book")
	}
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("Merge?")), f.agentA, run)).Want(http.StatusCreated)
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("Merge?")), f.agentA, plainRun)).Want(http.StatusNotFound)

	withOwnerTodoAll(t, false)
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/todos", nil)).Want(http.StatusOK).JSON(&list)
	if list.Enabled {
		t.Fatal("with owner_todo_all off a chat outside the pilot keeps the book")
	}
}

// Turning owner_todo_all off puts a pilot chat back as it was in the pilot:
// it keeps the book, its bar is not on the book's rules (hidden while empty,
// no numbers), and its agent records no typed choice.
func TestOwnerTodoAllOffKeepsThePilotAsItWas(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	withOwnerTodoAll(t, false)
	chat, _ := superAgentChat(t, f.agentA)
	pilotOwnerTodos(t, chat)
	cleanupOwnerTodos(t, chat)
	cleanupOwnerTodoDetails(t, chat)
	run := chatRun(t, f, chat, testUserID)

	var card agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("Merge?")), f.agentA, run)).Want(http.StatusCreated).JSON(&card)
	var list todoList
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/todos", nil)).Want(http.StatusOK).JSON(&list)
	if !list.Enabled || list.BookRules {
		t.Fatalf("pilot chat with owner_todo_all off: enabled %v, book rules %v", list.Enabled, list.BookRules)
	}
	view := map[string]any{"submission_id": uuid.NewString(), "content": "1B", "cards": []map[string]any{{"id": card.ID, "number": 1, "revision": 1, "keys": []string{"A", "B"}, "confirmed": true}}}
	dbfx.Insert(t, "chat_message", testutil.Cols{"chat_session_id": chat, "role": "user", "content": "1B", "message_kind": "message"})
	record := map[string]any{"option_key": "B", "revision": 1}
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+card.ID+"/record", record), f.agentA, run)).Want(http.StatusNotFound)
	routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/view", view)).Want(http.StatusNotFound)
	routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/view/places", view)).Want(http.StatusNotFound)

	withOwnerTodoAll(t, true)
	pilotOwnerTodos(t, chat)
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/todos", nil)).Want(http.StatusOK).JSON(&list)
	if !list.Enabled || !list.BookRules {
		t.Fatalf("pilot chat with owner_todo_all on: enabled %v, book rules %v", list.Enabled, list.BookRules)
	}
}

// Approval cards through the API: a merge or deploy approval needs its issue
// and HEAD, and both show in the owner's list.
func TestOwnerTodoApprovalCardAPI(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	withOwnerTodoAll(t, true)
	chat, _ := superAgentChat(t, f.agentA)
	cleanupOwnerTodos(t, chat)
	cleanupOwnerTodoDetails(t, chat)
	run := chatRun(t, f, chat, testUserID)

	body := todoBody("Merge M-12?")
	body["kind"] = "merge"
	body["issue"] = f.root
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", body), f.agentA, run)).Want(http.StatusBadRequest)
	body["head"] = "3F2A9C1"
	var card agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", body), f.agentA, run)).Want(http.StatusCreated).JSON(&card)
	if card.Kind != agentrouter.TodoKindMerge || card.Head == nil || *card.Head != "3f2a9c1" {
		t.Fatalf("merge approval = kind %q head %v", card.Kind, card.Head)
	}
	deploy := todoBody("Deploy M-12?")
	deploy["kind"] = "deploy"
	deploy["issue"] = f.root
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", deploy), f.agentA, run)).Want(http.StatusBadRequest)
	var moved agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("PATCH", "/api/router/todos/"+card.ID, map[string]any{"head": "4b5c6d7", "revision": 1}), f.agentA, run)).
		Want(http.StatusOK).JSON(&moved)
	if moved.Revision != 2 || moved.Head == nil || *moved.Head != "4b5c6d7" {
		t.Fatalf("after a new HEAD = revision %d head %v", moved.Revision, moved.Head)
	}
	var list todoList
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/todos", nil)).Want(http.StatusOK).JSON(&list)
	if len(list.Todos) != 1 || list.Todos[0].Kind != agentrouter.TodoKindMerge || list.Todos[0].Head == nil || *list.Todos[0].Head != "4b5c6d7" {
		t.Fatalf("owner's list = %+v", list.Todos)
	}
	// A typed approval is recorded like any card (M-732), and only from the
	// owner's answer: with none, nothing is.
	var refused struct {
		Error string `json:"error"`
	}
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+card.ID+"/record", map[string]any{"option_key": "A", "revision": 2}), f.agentA, run)).
		Want(http.StatusConflict).JSON(&refused)
	if !strings.Contains(refused.Error, "no message the owner wrote") {
		t.Fatalf("typed approval without an answer = %q", refused.Error)
	}
}

// cleanupOwnerTodoViews removes the to-do views of the chats' messages.
func cleanupOwnerTodoViews(t *testing.T, chats ...string) {
	t.Cleanup(func() {
		dbfx.Exec(t, `DELETE FROM router_owner_todo_view WHERE chat_session_id = ANY($1::uuid[])`, chats)
		dbfx.Exec(t, `DELETE FROM chat_submission_receipt WHERE chat_session_id = ANY($1::uuid[])`, chats)
	})
}

// The agent records a choice the owner typed in the chat: refused while the
// owner's message was sent without a record of their to-do bar, or says more
// than a plain choice, then decided as the owner's choice, marked as recorded
// in the owner's list. Only the owner reports the bar, and only a chat run
// records.
func TestOwnerTodoRecordChoiceAPI(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	withOwnerTodoAll(t, true)
	chat, _ := superAgentChat(t, f.agentA)
	cleanupOwnerTodos(t, chat)
	cleanupOwnerTodoDetails(t, chat)
	cleanupOwnerTodoViews(t, chat)
	run := chatRun(t, f, chat, testUserID)

	var card agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("Deploy the fix?")), f.agentA, run)).Want(http.StatusCreated).JSON(&card)
	if card.Number != 1 {
		t.Fatalf("first card number = %d, want 1", card.Number)
	}
	record := map[string]any{"option_key": "B", "revision": 1}
	path := "/api/router/todos/" + card.ID + "/record"
	viewPath := "/api/router/chats/" + chat + "/todos/view"
	// A client reporting place numbers posts here (M-746); the server reads
	// both reports the same way, by the numbers the client reported.
	placesPath := viewPath + "/places"
	bar := []map[string]any{{"id": card.ID, "number": 1, "revision": 1, "keys": []string{"A", "B"}, "confirmed": true}}
	owner := func(content string) string {
		return dbfx.Insert(t, "chat_message", testutil.Cols{"chat_session_id": chat, "role": "user", "content": content, "message_kind": "message"})
	}
	// The owner's client reports the bar under a submission id, then sends
	// the message with it (the send stores the id in its receipt).
	ownerSeeingAt := func(at, content string, bar []map[string]any) {
		sub := uuid.NewString()
		routerCall(t, newRequest("POST", at, map[string]any{"submission_id": sub, "content": content, "cards": bar})).Want(http.StatusNoContent)
		msg := owner(content)
		dbfx.Exec(t, `
			INSERT INTO chat_submission_receipt (chat_session_id, workspace_id, initiator_user_id, actor_type, actor_id, submission_id, request_fingerprint, response)
			VALUES ($1, $2, $3, 'member', $3, $4, convert_to('test', 'UTF8'), jsonb_build_object('message_id', $5::text))`,
			chat, testWorkspaceID, testUserID, sub, msg)
	}
	ownerSeeingBar := func(content string, bar []map[string]any) { ownerSeeingAt(viewPath, content, bar) }
	ownerSeeing := func(content string) { ownerSeeingBar(content, bar) }

	routerCall(t, asAgent(newRequest("POST", path, record), f.agentA, run)).Want(http.StatusConflict)
	owner("选 B")
	routerCall(t, asAgent(newRequest("POST", path, record), f.agentA, run)).Want(http.StatusConflict)
	// Only the owner reports what their bar showed.
	routerCall(t, asAgent(newRequest("POST", viewPath, map[string]any{"submission_id": uuid.NewString(), "content": "选 B", "cards": bar}), f.agentA, run)).Want(http.StatusForbidden)
	routerCall(t, asAgent(newRequest("POST", placesPath, map[string]any{"submission_id": uuid.NewString(), "content": "选 B", "cards": bar}), f.agentA, run)).Want(http.StatusForbidden)
	ownerSeeing("别执行 1A")
	routerCall(t, asAgent(newRequest("POST", path, record), f.agentA, run)).Want(http.StatusConflict)
	ownerSeeing("选 B")
	routerCall(t, asAgent(newRequest("POST", path, map[string]any{"option_key": "B", "revision": 2}), f.agentA, run)).Want(http.StatusConflict)
	routerCall(t, newRequest("POST", path, record)).Want(http.StatusBadRequest)

	var got agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("POST", path, record), f.agentA, run)).Want(http.StatusOK).JSON(&got)
	if got.Status != agentrouter.TodoDecided || got.DecidedVia == nil || *got.DecidedVia != agentrouter.TodoDecidedByAgent ||
		got.OwnerWords == nil || *got.OwnerWords != "选 B" || got.DecidedBy == nil || *got.DecidedBy != testUserID {
		t.Fatalf("recorded = %+v", got)
	}
	var list todoList
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/todos", nil)).Want(http.StatusOK).JSON(&list)
	if len(list.Todos) != 1 || list.Todos[0].DecidedVia == nil || *list.Todos[0].DecidedVia != agentrouter.TodoDecidedByAgent {
		t.Fatalf("owner's list = %+v", list.Todos)
	}
	// A recorded choice settles at once: the turn that recorded it read the
	// owner's message, so it cannot be undone and the agent sees it decided.
	if list.Todos[0].UndoLeftMs != 0 {
		t.Fatalf("recorded choice has %d ms to undo, want 0", list.Todos[0].UndoLeftMs)
	}
	routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+card.ID+"/undo", undoBody(list.Todos[0]))).Want(http.StatusConflict)
	var seen agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("GET", "/api/router/todos/"+card.ID, nil), f.agentA, run)).Want(http.StatusOK).JSON(&seen)
	if seen.Status != agentrouter.TodoDecided || seen.ChosenKey == nil || *seen.ChosenKey != "B" {
		t.Fatalf("agent's view of a recorded choice = %+v", seen)
	}
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+card.ID+"/ack", nil), f.agentA, run)).Want(http.StatusOK)

	// A card the agent changed before the owner began writing, unchanged on
	// their bar until the send: recorded at its current revision, with no
	// second confirmation (M-732). Each card here is the only open one, first
	// on the bar (M-746).
	var changed agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("Rename the flag?")), f.agentA, run)).Want(http.StatusCreated).JSON(&changed)
	routerCall(t, asAgent(newRequest("PATCH", "/api/router/todos/"+changed.ID, map[string]any{"scope": "only the web flag", "revision": 1}), f.agentA, run)).
		Want(http.StatusOK).JSON(&changed)
	if changed.Revision != 2 {
		t.Fatalf("changed card revision = %d, want 2", changed.Revision)
	}
	ownerSeeingBar("1A", []map[string]any{{"id": changed.ID, "number": 1, "revision": 2, "keys": []string{"A", "B"}, "confirmed": true}})
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+changed.ID+"/record", map[string]any{"option_key": "A", "revision": 2}), f.agentA, run)).
		Want(http.StatusOK).JSON(&got)
	if got.Status != agentrouter.TodoDecided || got.ChosenRevision == nil || *got.ChosenRevision != 2 || got.DecidedVia == nil || *got.DecidedVia != agentrouter.TodoDecidedByAgent {
		t.Fatalf("recorded changed card = %+v", got)
	}

	// A merge approval typed as a plain choice is recorded too, at the HEAD
	// the bar showed; one whose HEAD changed while the owner wrote is not.
	merge := todoBody("Merge M-12?")
	merge["kind"], merge["issue"], merge["head"] = "merge", f.root, "3f2a9c1"
	var approval agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", merge), f.agentA, run)).Want(http.StatusCreated).JSON(&approval)
	approvalPath := "/api/router/todos/" + approval.ID + "/record"
	ownerSeeingBar("1A", []map[string]any{{"id": approval.ID, "number": 1, "revision": 1, "keys": []string{"A", "B"}, "confirmed": false}})
	routerCall(t, asAgent(newRequest("POST", approvalPath, map[string]any{"option_key": "A", "revision": 1}), f.agentA, run)).Want(http.StatusConflict)
	ownerSeeingBar("别执行 1A", []map[string]any{{"id": approval.ID, "number": 1, "revision": 1, "keys": []string{"A", "B"}, "confirmed": true}})
	routerCall(t, asAgent(newRequest("POST", approvalPath, map[string]any{"option_key": "A", "revision": 1}), f.agentA, run)).Want(http.StatusConflict)
	ownerSeeingAt(placesPath, "1A", []map[string]any{{"id": approval.ID, "number": 1, "revision": 1, "keys": []string{"A", "B"}, "confirmed": true}})
	routerCall(t, asAgent(newRequest("POST", approvalPath, map[string]any{"option_key": "A", "revision": 1}), f.agentA, run)).
		Want(http.StatusOK).JSON(&got)
	if got.Status != agentrouter.TodoDecided || got.Kind != agentrouter.TodoKindMerge || got.Head == nil || *got.Head != "3f2a9c1" ||
		got.DecidedVia == nil || *got.DecidedVia != agentrouter.TodoDecidedByAgent || got.OwnerWords == nil || *got.OwnerWords != "1A" {
		t.Fatalf("recorded merge approval = %+v", got)
	}
}

// Through the real send path: the owner's client reports the bar under a
// submission id and then sends with it, so the report is in place when the
// message's turn is claimed and the turn records the owner's "1B" at once. A
// report whose send failed is not taken by the same text sent from another
// tab without one; the retry sends under its own id and is recorded.
func TestOwnerTodoReportIsReadyForTheTurn(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	ctx := context.Background()
	withOwnerTodoAll(t, true)
	rc := newRouterChat(t, ctx)
	cleanupOwnerTodos(t, rc.sessionID)
	cleanupOwnerTodoDetails(t, rc.sessionID)
	cleanupOwnerTodoViews(t, rc.sessionID)

	title, why := "Deploy the fix?", "the release waits on it"
	card, err := agentrouter.NewStore(testPool, testPool).AddOwnerTodo(ctx, agentrouter.OwnerTodoChat{
		WorkspaceID: testWorkspaceID, ChatSessionID: rc.sessionID, AgentID: rc.agentID, OwnerUserID: testUserID,
	}, "", agentrouter.OwnerTodoInput{Title: &title, Why: &why, Options: []agentrouter.OwnerTodoOption{
		{Key: "A", Label: "Deploy now"}, {Key: "B", Label: "Wait"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	report := func(submission string) {
		t.Helper()
		bar := []map[string]any{{"id": card.ID, "number": 1, "revision": 1, "keys": []string{"A", "B"}, "confirmed": true}}
		routerCall(t, newRequest("POST", "/api/router/chats/"+rc.sessionID+"/todos/view",
			map[string]any{"submission_id": submission, "content": "1B", "cards": bar})).Want(http.StatusNoContent)
	}
	record := func(run string, want int) *testutil.Response {
		t.Helper()
		return routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+card.ID+"/record",
			map[string]any{"option_key": "B", "revision": 1}), rc.agentID, run)).Want(want)
	}

	// Tab A reports, and its send fails: nothing is sent under its id.
	report(uuid.NewString())
	// Tab B sends the same text without a report: its turn records nothing.
	sentB := sendChatGuidance(t, rc.sessionID, map[string]any{"content": "1B"})
	claimAndDecodeAgent(t, rc.runtimeID)
	record(sentB.TaskID, http.StatusConflict)

	// Tab A retries under a new id: the report is in place for the turn.
	retry := uuid.NewString()
	report(retry)
	sendChatGuidance(t, rc.sessionID, map[string]any{"content": "1B", "submission_id": retry})
	var got agentrouter.OwnerTodo
	record(sentB.TaskID, http.StatusOK).JSON(&got)
	if got.Status != agentrouter.TodoDecided || got.ChosenKey == nil || *got.ChosenKey != "B" || got.OwnerWords == nil || *got.OwnerWords != "1B" {
		t.Fatalf("recorded = %+v", got)
	}
}

// A turn of a Super Agent chat with the book gets the book's rules and the
// to-do line, without the 「需要你处理」 list; with owner_todo_all off the same
// chat gets the earlier rules and no to-do line.
func TestOwnerTodoAllTurnRules(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	ctx := context.Background()
	withOwnerTodoAll(t, true)
	rc := newRouterChat(t, ctx)
	cleanupOwnerTodos(t, rc.sessionID)

	sendDirectChat(t, ctx, rc.agentID, rc.sessionID, "anything new?")
	got := claimAndDecodeAgent(t, rc.runtimeID).Instructions
	for _, want := range []string{
		superAgentNoteMarker,
		"This chat has the owner's to-do book",
		"`multica todo record <id>",
		"Do not end a reply with a 「需要你处理」",
		"## Owner to-dos",
		"This chat's to-do book has 0 open item(s) and 0 new decision(s) from the owner.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("instructions with the book lack %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "numbered from 1 in every reply") {
		t.Errorf("instructions with the book still ask for the numbered list:\n%s", got)
	}

	// The same chat in the pilot with owner_todo_all off: the to-do line as
	// in the pilot, and the earlier rules.
	withOwnerTodoAll(t, false)
	pilotOwnerTodos(t, rc.sessionID)
	dbfx.Exec(t, `UPDATE agent_task_queue SET status = 'completed', completed_at = now() WHERE chat_session_id = $1 AND status IN ('queued', 'dispatched', 'running')`, rc.sessionID)
	sendDirectChat(t, ctx, rc.agentID, rc.sessionID, "and in the pilot?")
	got = claimAndDecodeAgent(t, rc.runtimeID).Instructions
	if !strings.Contains(got, "## Owner to-dos") || !strings.Contains(got, "numbered from 1 in every reply") ||
		strings.Contains(got, "This chat has the owner's to-do book") || strings.Contains(got, "todo record") {
		t.Errorf("instructions of a pilot chat with owner_todo_all off:\n%s", got)
	}

	withOwnerTodoAll(t, false)
	dbfx.Exec(t, `UPDATE agent_task_queue SET status = 'completed', completed_at = now() WHERE chat_session_id = $1 AND status IN ('queued', 'dispatched', 'running')`, rc.sessionID)
	sendDirectChat(t, ctx, rc.agentID, rc.sessionID, "and now?")
	got = claimAndDecodeAgent(t, rc.runtimeID).Instructions
	if strings.Contains(got, "## Owner to-dos") || strings.Contains(got, "to-do book") || !strings.Contains(got, "numbered from 1 in every reply") {
		t.Errorf("instructions with owner_todo_all off:\n%s", got)
	}
}
