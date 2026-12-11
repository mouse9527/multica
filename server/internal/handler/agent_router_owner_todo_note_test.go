// Added by the mouse9527/multica fork: the owner's own words with a choice in the to-do book (M-795).

package handler

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/agentrouter"
)

// decisionMessageFor returns the content of the card's decision message in
// the chat, or "" when there is none.
func decisionMessageFor(t *testing.T, chatID, todoID string) string {
	t.Helper()
	var content string
	err := testPool.QueryRow(context.Background(), `
		SELECT content FROM chat_message WHERE chat_session_id = $1 AND content LIKE $2 AND strpos(content, $3) > 0
		ORDER BY created_at DESC LIMIT 1`,
		chatID, agentrouter.OwnerTodoDecisionMessagePrefix+"%", "(to-do "+todoID+", revision ").Scan(&content)
	if err != nil {
		return ""
	}
	return content
}

// What the owner writes with a choice on the to-do bar reaches the agent
// word for word, in the decision message and in its reads of the book; an
// undo takes it back with the choice; "other" needs words; a choice without
// words is as before.
func TestOwnerTodoOwnersWordsReachTheAgent(t *testing.T) {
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
	decide := func(todo agentrouter.OwnerTodo, body map[string]any, status int) ownerTodoDecideResponse {
		t.Helper()
		body["revision"] = todo.Revision
		var res ownerTodoDecideResponse
		r := routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+todo.ID+"/decide", body)).Want(status)
		if status == http.StatusOK {
			r.JSON(&res)
		}
		return res
	}
	agentSees := func(todo agentrouter.OwnerTodo) agentrouter.OwnerTodo {
		t.Helper()
		var one agentrouter.OwnerTodo
		routerCall(t, asAgent(newRequest("GET", "/api/router/todos/"+todo.ID, nil), f.agentA, run)).Want(http.StatusOK).JSON(&one)
		return one
	}

	// A note to the option.
	noted := add("Merge the release PR?")
	res := decide(noted, map[string]any{"option_key": "A", "note": "选 A，但周末再做"}, http.StatusOK)
	if res.Todo.OwnerNote == nil || *res.Todo.OwnerNote != "选 A，但周末再做" {
		t.Fatalf("decide with a note = %+v", res.Todo)
	}
	if seen := agentSees(noted); seen.Status != agentrouter.TodoSettling || seen.OwnerNote != nil {
		t.Fatalf("agent's view while the owner can undo = %+v, want no note", seen)
	}
	settleOwnerTodo(t, noted.ID)
	handOverOwnerTodo(t, chat, noted.ID)
	msg := decisionMessageFor(t, chat, noted.ID)
	if !strings.Contains(msg, `→ option "A": "Merge now", note "选 A，但周末再做" (to-do `+noted.ID) ||
		!strings.Contains(msg, ownerTodoActNote+", then run `multica todo ack "+noted.ID+"`.") {
		t.Fatalf("decision message = %q", msg)
	}
	if seen := agentSees(noted); seen.Status != agentrouter.TodoDecided || seen.OwnerNote == nil || *seen.OwnerNote != "选 A，但周末再做" {
		t.Fatalf("agent's view once settled = %+v", seen)
	}

	// "Other" without words is refused, and the card stays open.
	other := add("Deploy the fix?")
	decide(other, map[string]any{"option_key": agentrouter.OwnerTodoOtherKey}, http.StatusBadRequest)
	decide(other, map[string]any{"option_key": agentrouter.OwnerTodoOtherKey, "note": "  "}, http.StatusBadRequest)
	if seen := agentSees(other); seen.Status != agentrouter.TodoOpen {
		t.Fatalf("after an empty own answer = %+v, want open", seen)
	}
	// With words, it is the owner's own answer.
	decide(other, map[string]any{"option_key": agentrouter.OwnerTodoOtherKey, "note": "先只发 staging"}, http.StatusOK)
	settleOwnerTodo(t, other.ID)
	handOverOwnerTodo(t, chat, other.ID)
	msg = decisionMessageFor(t, chat, other.ID)
	if !strings.Contains(msg, `→ own answer "先只发 staging" (to-do `+other.ID) || !strings.Contains(msg, ownerTodoActOther) {
		t.Fatalf("own answer message = %q", msg)
	}
	if seen := agentSees(other); seen.ChosenKey == nil || *seen.ChosenKey != agentrouter.OwnerTodoOtherKey || seen.OwnerNote == nil {
		t.Fatalf("agent's view of the own answer = %+v", seen)
	}

	// Undone, neither the choice nor the words go out.
	undone := add("Rotate the key?")
	res = decide(undone, map[string]any{"option_key": "B", "note": "不要动 prod"}, http.StatusOK)
	routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+undone.ID+"/undo", undoBody(res.Todo))).Want(http.StatusOK)
	held.runAll()
	if n := ownerTodoDecisionMessagesFor(t, chat, undone.ID); n != 0 {
		t.Fatalf("%d decision message(s) after the undo, want none", n)
	}
	if seen := agentSees(undone); seen.Status != agentrouter.TodoOpen || seen.OwnerNote != nil {
		t.Fatalf("agent's view after the undo = %+v", seen)
	}
	var notes int
	if err := testPool.QueryRow(context.Background(), `SELECT count(*) FROM router_owner_todo_note WHERE todo_id = $1`, undone.ID).Scan(&notes); err != nil || notes != 0 {
		t.Fatalf("%d note row(s) after the undo (%v)", notes, err)
	}

	// Without words, the message is as before.
	plain := add("Close the issue?")
	decide(plain, map[string]any{"option_key": "B"}, http.StatusOK)
	settleOwnerTodo(t, plain.ID)
	handOverOwnerTodo(t, chat, plain.ID)
	msg = decisionMessageFor(t, chat, plain.ID)
	if !strings.HasSuffix(msg, `→ option "B": "Wait" (to-do `+plain.ID+", revision 1). Act on it, then run `multica todo ack "+plain.ID+"`.") {
		t.Fatalf("plain decision message = %q", msg)
	}
	if seen := agentSees(plain); seen.OwnerNote != nil {
		t.Fatalf("agent's view of a plain choice = %+v", seen)
	}
}
