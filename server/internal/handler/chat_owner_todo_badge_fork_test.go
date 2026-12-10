// Added by the mouse9527/multica fork: open owner to-do cards keep a chat's badge lit (M-733).

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/multica-ai/multica/server/internal/agentrouter"
)

// listedOwnerTodoOpen lists the owner's chats and returns, for each chat
// asked about, its owner_todo_open and whether the field was sent at all.
func listedOwnerTodoOpen(t *testing.T, chats ...string) (map[string]int, map[string]bool) {
	t.Helper()
	req := withChatTestWorkspaceCtx(t, newRequest("GET", "/api/chat/sessions?status=all", nil))
	w := httptest.NewRecorder()
	testHandler.ListChatSessions(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("ListChatSessions: %d %s", w.Code, w.Body.String())
	}
	var rows []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	counts, present := map[string]int{}, map[string]bool{}
	for _, chat := range chats {
		found := false
		for _, row := range rows {
			if row["id"] != chat {
				continue
			}
			found = true
			if v, ok := row["owner_todo_open"]; ok {
				present[chat] = true
				counts[chat] = int(v.(float64))
			}
		}
		if !found {
			t.Fatalf("chat %s is not in the list", chat)
		}
	}
	return counts, present
}

// On the book's rules the chat list carries each chat's open cards: a
// decision or a withdrawal takes one off at once, a decided card waiting for
// the agent's ack does not count, and a chat without open cards sends no
// field. An archived chat keeps its count, so a restore elsewhere shows it
// without reading the list again (the clients ignore it while archived).
// With owner_todo_all off the field is never sent, so the list is what
// upstream returns.
func TestChatListCountsOpenOwnerTodos(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	withOwnerTodoAll(t, true)
	chat, _ := superAgentChat(t, f.agentA)
	plain := dbfx.ChatSession(t, f.agentA)
	// The chat list shows a chat once it was created explicitly or has a
	// message; the fixtures insert neither, so mark them as a chat the owner
	// opened, as every Super Agent chat in the list is.
	dbfx.Exec(t, `UPDATE chat_session SET explicitly_created_at = now() WHERE id = ANY($1::uuid[])`, []string{chat, plain})
	cleanupOwnerTodos(t, chat, plain)
	cleanupOwnerTodoDetails(t, chat, plain)
	run := chatRun(t, f, chat, testUserID)

	var first, second, third agentrouter.OwnerTodo
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("Merge?")), f.agentA, run)).Want(http.StatusCreated).JSON(&first)
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("Deploy?")), f.agentA, run)).Want(http.StatusCreated).JSON(&second)
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos", todoBody("Announce?")), f.agentA, run)).Want(http.StatusCreated).JSON(&third)

	counts, present := listedOwnerTodoOpen(t, chat, plain)
	if counts[chat] != 3 {
		t.Fatalf("three open cards: owner_todo_open = %d", counts[chat])
	}
	if present[plain] {
		t.Fatal("a chat without cards sends owner_todo_open")
	}

	// The owner decides one: decided, not yet acked, no longer counts.
	routerCall(t, newRequest("POST", "/api/router/chats/"+chat+"/todos/"+first.ID+"/decide",
		map[string]any{"option_key": "A", "revision": 1})).Want(http.StatusOK)
	if counts, _ = listedOwnerTodoOpen(t, chat); counts[chat] != 2 {
		t.Fatalf("after a decision: owner_todo_open = %d, want 2", counts[chat])
	}
	// The agent withdraws one.
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+second.ID+"/withdraw", nil), f.agentA, run)).Want(http.StatusOK)
	if counts, _ = listedOwnerTodoOpen(t, chat); counts[chat] != 1 {
		t.Fatalf("after a withdrawal: owner_todo_open = %d, want 1", counts[chat])
	}

	// With owner_todo_all off nothing is sent, the open card notwithstanding.
	withOwnerTodoAll(t, false)
	if _, present = listedOwnerTodoOpen(t, chat); present[chat] {
		t.Fatal("owner_todo_open is sent with owner_todo_all off")
	}
	withOwnerTodoAll(t, true)

	// An archived chat keeps its count in the list.
	dbfx.Exec(t, `UPDATE chat_session SET status = 'archived' WHERE id = $1`, chat)
	if counts, _ = listedOwnerTodoOpen(t, chat); counts[chat] != 1 {
		t.Fatalf("archived chat: owner_todo_open = %d, want 1", counts[chat])
	}
	dbfx.Exec(t, `UPDATE chat_session SET status = 'active' WHERE id = $1`, chat)

	// The last open card withdrawn: the field goes and the badge is the
	// unread count again.
	routerCall(t, asAgent(newRequest("POST", "/api/router/todos/"+third.ID+"/withdraw", nil), f.agentA, run)).Want(http.StatusOK)
	if _, present = listedOwnerTodoOpen(t, chat); present[chat] {
		t.Fatal("a chat without open cards sends owner_todo_open")
	}
}
