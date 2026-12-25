// Added by the mouse9527/multica fork: the owner's to-do counts travel in the turn's message, not in the agent's instructions (M-1112).

package handler

import (
	"context"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/service"
)

// One session, one turn of each kind, with the book changing before every
// turn: the instructions stay the same to the byte, each turn's message opens
// with the counts of that moment, and no stored message has them.
func TestOwnerTodoCountsRideInTheMessage(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	ctx := context.Background()
	withOwnerTodoAll(t, true)
	rc := newRouterChat(t, ctx)
	cleanupOwnerTodos(t, rc.sessionID)
	cleanupOwnerTodoDetails(t, rc.sessionID)
	store := agentrouter.NewStore(testPool, testPool)
	todoChat := agentrouter.OwnerTodoChat{WorkspaceID: testWorkspaceID, ChatSessionID: rc.sessionID, AgentID: rc.agentID, OwnerUserID: testUserID}
	add := func(title string) agentrouter.OwnerTodo {
		t.Helper()
		todo, err := store.AddOwnerTodo(ctx, todoChat, "", agentrouter.OwnerTodoInput{
			Title: &title, Options: []agentrouter.OwnerTodoOption{{Key: "A", Label: "Yes"}, {Key: "B", Label: "No"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return todo
	}

	var instructions string
	take := func(kind string, open, decided int, input string) {
		t.Helper()
		prompt, got := claimChatTurn(t, rc.runtimeID)
		rest, ok := strings.CutPrefix(prompt, agentrouter.OwnerTodoCountsLine(open, decided, 0)+"\n\n---\n\n")
		if !ok || !strings.Contains(rest, input) {
			t.Errorf("%s turn: message = %q, want %d open and %d decided ahead of %q", kind, prompt, open, decided, input)
		}
		if !strings.Contains(got, "## Owner to-dos") {
			t.Errorf("%s turn: instructions lack the to-do section", kind)
		}
		if instructions == "" {
			instructions = got
		} else if got != instructions {
			t.Errorf("%s turn: instructions changed with the book:\n%s\n\nwere:\n%s", kind, got, instructions)
		}
		dbfx.Exec(t, `UPDATE agent_task_queue SET status = 'completed', completed_at = now() WHERE chat_session_id = $1 AND status = 'dispatched'`, rc.sessionID)
	}

	first := add("First")
	if _, err := rc.d.TickWorkspace(ctx, testWorkspaceID); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	take("batch", 1, 0, agentrouter.RouterBatchLabel)

	add("Second")
	ownerTask := sendDirectChat(t, ctx, rc.agentID, rc.sessionID, "anything new?")
	take("owner", 2, 0, "anything new?")

	if _, err := store.DecideOwnerTodo(ctx, todoChat, first.ID, "A", 1); err != nil {
		t.Fatal(err)
	}
	settleOwnerTodo(t, first.ID)
	handOverOwnerTodo(t, rc.sessionID, first.ID)
	take("decision", 1, 1, agentrouter.OwnerTodoDecisionMessagePrefix)

	add("Third")
	source, err := testHandler.Queries.GetAgentTask(ctx, parseUUID(ownerTask))
	if err != nil {
		t.Fatal(err)
	}
	wakeups := &service.ChatWakeupService{Tasks: testHandler.TaskService}
	wakeup, err := wakeups.Create(ctx, source, service.ChatWakeupInput{Title: "Follow up", Instruction: "Report back", AfterSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dbfx.Exec(t, `DELETE FROM chat_wakeup WHERE id = $1`, wakeup.ID) })
	dbfx.Exec(t, `UPDATE chat_wakeup SET fire_at = now() - interval '1 second', next_eval_at = now() - interval '1 second', expires_at = now() - interval '1 second' WHERE id = $1`, wakeup.ID)
	if err := wakeups.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	take("wakeup", 2, 1, "[WAKEUP]")

	var stored int
	dbfx.QueryRow(t, `SELECT count(*) FROM chat_message WHERE chat_session_id = $1 AND strpos(content, 'This chat''s to-do book has') > 0`, rc.sessionID).Scan(&stored)
	if stored != 0 {
		t.Errorf("%d stored chat message(s) carry the counts, want none", stored)
	}
}

// A retry that resumes its session renders ChatResumeMessage, and the daemon
// needs it to open with the same text as ChatMessage. The thread name of an
// untitled chat stays equal to its input; a title is left alone.
func TestPrependTurnLine(t *testing.T) {
	resume := "second"
	resp := AgentTaskResponse{ChatMessage: "first\n\nsecond", ChatResumeMessage: &resume, ThreadName: "first\n\nsecond"}
	prependTurnLine(&resp, "LINE")
	if resp.ChatMessage != "LINE\n\n---\n\nfirst\n\nsecond" || *resp.ChatResumeMessage != "LINE\n\n---\n\nsecond" || resume != "second" {
		t.Errorf("message = %q, resume message = %q", resp.ChatMessage, *resp.ChatResumeMessage)
	}
	if resp.ThreadName != resp.ChatMessage {
		t.Errorf("untitled chat's thread name = %q, want its input", resp.ThreadName)
	}

	titled := AgentTaskResponse{ThreadName: "Title"}
	prependTurnLine(&titled, "LINE")
	if titled.ChatMessage != "LINE" || titled.ChatResumeMessage != nil || titled.ThreadName != "Title" {
		t.Errorf("titled turn without input = %q, resume %v, thread name %q", titled.ChatMessage, titled.ChatResumeMessage, titled.ThreadName)
	}
}
