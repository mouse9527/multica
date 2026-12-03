// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).

package handler

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/chatiterate"
	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

func iterateRequest(t *testing.T, sessionID string) *http.Request {
	t.Helper()
	req := newRequest("POST", "/api/chat/sessions/"+sessionID+"/iterate", nil)
	req = withURLParam(req, "sessionId", sessionID)
	return withChatTestWorkspaceCtx(t, req)
}

func TestIterateChatSession(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	agentID := createHandlerTestAgent(t, "ChatIterateAgent", []byte("[]"))
	t.Cleanup(func() {
		dbfx.Exec(t, `DELETE FROM chat_message WHERE chat_session_id IN (SELECT id FROM chat_session WHERE agent_id = $1)`, agentID)
		dbfx.Exec(t, `DELETE FROM agent_task_queue WHERE agent_id = $1`, agentID)
		dbfx.Exec(t, `DELETE FROM chat_session WHERE agent_id = $1`, agentID)
	})
	sessionID := createHandlerTestChatSession(t, agentID)
	dbfx.Exec(t, `INSERT INTO chat_message (chat_session_id, role, content) VALUES ($1, 'user', 'where were we')`, sessionID)

	withFeatureFlag(t, testHandler, featureflags.ChatIterateV1, false)
	testutil.Call(t, testHandler.IterateChatSession, iterateRequest(t, sessionID)).Want(http.StatusNotFound)

	withFeatureFlag(t, testHandler, featureflags.ChatIterateV1, true)
	asRun := iterateRequest(t, sessionID)
	asRun.Header.Set("X-Agent-ID", agentID)
	asRun.Header.Set("X-Task-ID", "00000000-0000-0000-0000-000000000001")
	testutil.Call(t, testHandler.IterateChatSession, asRun).Want(http.StatusForbidden)

	var got IterateChatSessionResponse
	testutil.Call(t, testHandler.IterateChatSession, iterateRequest(t, sessionID)).Want(http.StatusOK).JSON(&got)
	if got.OldSession.ID != sessionID || got.OldSession.Status != "archived" {
		t.Fatalf("old session = %+v, want %s archived", got.OldSession, sessionID)
	}
	if got.NewSession.ID == "" || got.NewSession.ID == sessionID || got.NewSession.Status != "active" ||
		got.NewSession.AgentID != agentID || !strings.HasSuffix(got.NewSession.Title, "（续 2）") {
		t.Fatalf("new session = %+v", got.NewSession)
	}
	// The owner hears of the move from the new chat's agent: a turn is queued
	// whose hidden input asks for that first reply (M-498). It is not a
	// message the owner sees, in the chat or in the chat list.
	var handoffTask, handoffKind, handoffContent string
	dbfx.QueryRow(t, `SELECT t.id::text, m.message_kind, m.content FROM agent_task_queue t
		JOIN chat_message m ON m.task_id = t.id AND m.role = 'user'
		WHERE t.chat_session_id = $1 AND t.status = 'queued'`, got.NewSession.ID).Scan(&handoffTask, &handoffKind, &handoffContent)
	if handoffKind != chatiterate.KindHandoff || !strings.HasPrefix(handoffContent, chatiterate.HandoffLabel) ||
		!strings.Contains(handoffContent, "手动迭代") {
		t.Fatalf("handoff turn input = %s %q", handoffKind, handoffContent)
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM agent_task_queue WHERE chat_session_id = $1`, got.NewSession.ID); n != 1 {
		t.Fatalf("new chat has %d turns, want the one handoff turn", n)
	}
	listed, err := testHandler.Queries.ListChatMessages(context.Background(), util.MustParseUUID(got.NewSession.ID))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range visibleChatMessages(listed) {
		if m.MessageKind == chatiterate.KindHandoff {
			t.Fatal("the handoff is listed among the chat's messages")
		}
	}
	sessions, err := testHandler.Queries.ListChatSessionsByCreator(context.Background(), db.ListChatSessionsByCreatorParams{
		WorkspaceID: util.MustParseUUID(testWorkspaceID), CreatorID: util.MustParseUUID(testUserID),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range sessions {
		if uuidToString(row.ID) == got.NewSession.ID && row.LastMessageKind != chatiterate.KindCarryover {
			t.Fatalf("chat list preview kind = %q, want the carryover, not the hidden handoff", row.LastMessageKind)
		}
	}

	// The archived chat is refused; the new one carries the conversation.
	testutil.Call(t, testHandler.IterateChatSession, iterateRequest(t, sessionID)).Want(http.StatusConflict)

	newChat, err := testHandler.Queries.GetChatSession(context.Background(), util.MustParseUUID(got.NewSession.ID))
	if err != nil {
		t.Fatal(err)
	}
	turn := db.AgentTaskQueue{ChatSessionID: newChat.ID}
	resp := AgentTaskResponse{ChatMessage: "next question"}
	testHandler.forkChatIterationClaim(context.Background(), &turn, newChat, &resp)
	if !strings.HasPrefix(resp.ChatMessage, chatiterate.CarryoverLabel) || !strings.Contains(resp.ChatMessage, "where were we") ||
		!strings.HasSuffix(resp.ChatMessage, "next question") {
		t.Fatalf("fresh run input = %q, want the carryover ahead of the input", resp.ChatMessage)
	}
	// Under its threshold, a resumed run already has the carryover in its session.
	resumed := AgentTaskResponse{ChatMessage: "next question", PriorSessionID: "provider-session"}
	testHandler.forkChatIterationClaim(context.Background(), &turn, newChat, &resumed)
	if resumed.ChatMessage != "next question" {
		t.Fatalf("a resumed run already has the carryover in its session; input = %q", resumed.ChatMessage)
	}

	plain, err := testHandler.Queries.GetChatSession(context.Background(), util.MustParseUUID(createHandlerTestChatSession(t, agentID)))
	if err != nil {
		t.Fatal(err)
	}
	untouched := AgentTaskResponse{ChatMessage: "hello"}
	plainTurn := db.AgentTaskQueue{ChatSessionID: plain.ID}
	testHandler.forkChatIterationClaim(context.Background(), &plainTurn, plain, &untouched)
	if untouched.ChatMessage != "hello" {
		t.Fatalf("a chat that was never iterated must be unchanged; input = %q", untouched.ChatMessage)
	}
}

// An automatic iteration queues the new chat's first reply too (M-498).
func TestAutoIterationQueuesTheFirstReply(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	agentID := createHandlerTestAgent(t, "ChatAutoHandoffAgent", []byte("[]"))
	t.Cleanup(func() {
		dbfx.Exec(t, `DELETE FROM task_usage WHERE task_id IN (SELECT id FROM agent_task_queue WHERE agent_id = $1)`, agentID)
		dbfx.Exec(t, `DELETE FROM chat_message WHERE chat_session_id IN (SELECT id FROM chat_session WHERE agent_id = $1)`, agentID)
		dbfx.Exec(t, `DELETE FROM agent_task_queue WHERE agent_id = $1`, agentID)
		dbfx.Exec(t, `DELETE FROM chat_session WHERE agent_id = $1`, agentID)
	})
	withFeatureFlag(t, testHandler, featureflags.ChatIterateV1, true)
	ctx := context.Background()
	chat := createHandlerTestChatSession(t, agentID)
	dbfx.Exec(t, `INSERT INTO chat_message (chat_session_id, role, content) VALUES ($1, 'user', 'a long conversation')`, chat)
	run := dbfx.Task(t, agentID, testutil.Cols{"chat_session_id": chat, "status": "completed", "runtime_id": handlerTestRuntimeID(t)})
	// One model request on a context past the plain chat threshold.
	dbfx.Exec(t, `INSERT INTO task_usage (task_id, provider, model, input_tokens, cache_read_tokens) VALUES ($1, 'claude', 'm', 1000, 450000)`, run)
	task, err := testHandler.Queries.GetAgentTask(ctx, util.MustParseUUID(run))
	if err != nil {
		t.Fatal(err)
	}

	testHandler.forkAutoIterateChat(ctx, &task)

	var newChat string
	dbfx.QueryRow(t, `SELECT id::text FROM chat_session WHERE agent_id = $1 AND id <> $2`, agentID, chat).Scan(&newChat)
	var kind, content string
	dbfx.QueryRow(t, `SELECT m.message_kind, m.content FROM agent_task_queue t
		JOIN chat_message m ON m.task_id = t.id AND m.role = 'user'
		WHERE t.chat_session_id = $1 AND t.status = 'queued'`, newChat).Scan(&kind, &content)
	if kind != chatiterate.KindHandoff || !strings.Contains(content, "超过阈值 400000") {
		t.Fatalf("new chat's queued turn input = %s %q, want the handoff", kind, content)
	}
}

// A turn the owner sent to the new chat right after the iteration, still
// waiting, takes the handoff into its input: no second run starts for it
// (M-498).
func TestChatIterationHandoffJoinsAWaitingTurn(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	agentID := createHandlerTestAgent(t, "ChatHandoffAgent", []byte("[]"))
	t.Cleanup(func() {
		dbfx.Exec(t, `DELETE FROM chat_message WHERE chat_session_id IN (SELECT id FROM chat_session WHERE agent_id = $1)`, agentID)
		dbfx.Exec(t, `DELETE FROM agent_task_queue WHERE agent_id = $1`, agentID)
	})
	ctx := context.Background()
	waiting := createHandlerTestChatSession(t, agentID)
	turn := dbfx.Task(t, agentID, testutil.Cols{"chat_session_id": waiting, "status": "queued", "priority": 2, "runtime_id": handlerTestRuntimeID(t)})
	dbfx.Exec(t, `UPDATE agent_task_queue SET chat_input_task_id = id WHERE id = $1`, turn)
	dbfx.Exec(t, `INSERT INTO chat_message (chat_session_id, role, content, task_id) VALUES ($1, 'user', 'are you there', $2)`, waiting, turn)

	got, err := testHandler.TaskService.StartChatIterationHandoff(ctx, util.MustParseUUID(waiting), chatiterate.HandoffLabel+"\nfirst reply, please")
	if err != nil {
		t.Fatalf("start handoff: %v", err)
	}
	if got.Task.ID.Valid || uuidToString(got.InputOwner) != turn {
		t.Fatalf("handoff = task %v, owner %s; want it in the waiting turn %s", got.Task.ID.Valid, uuidToString(got.InputOwner), turn)
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM agent_task_queue WHERE chat_session_id = $1`, waiting); n != 1 {
		t.Fatalf("chat has %d turns, want only the waiting one", n)
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM chat_message WHERE task_id = $1 AND message_kind = $2`, turn, chatiterate.KindHandoff); n != 1 {
		t.Fatalf("waiting turn has %d handoffs, want 1", n)
	}

	// With nothing waiting, a turn is queued with the handoff as its only input.
	empty := createHandlerTestChatSession(t, agentID)
	got, err = testHandler.TaskService.StartChatIterationHandoff(ctx, util.MustParseUUID(empty), chatiterate.HandoffLabel+"\nfirst reply, please")
	if err != nil {
		t.Fatalf("start handoff: %v", err)
	}
	if !got.Task.ID.Valid || got.InputOwner != got.Task.ID || got.Task.Status != "queued" || uuidToString(got.Task.ChatSessionID) != empty {
		t.Fatalf("handoff task = %+v", got.Task)
	}
	inputs, err := testHandler.Queries.ListChatInputMessages(ctx, got.Task.ID)
	if err != nil || len(inputs) != 1 || inputs[0].MessageKind != chatiterate.KindHandoff {
		t.Fatalf("handoff turn input = %+v, %v", inputs, err)
	}
}

func originRequest(t *testing.T, sessionID string) *http.Request {
	t.Helper()
	req := newRequest("GET", "/api/chat/sessions/"+sessionID+"/iteration-origin", nil)
	req = withURLParam(req, "sessionId", sessionID)
	return withChatTestWorkspaceCtx(t, req)
}

// A continued chat tells its owner where it came from, whatever page of its
// history is loaded (M-492).
func TestGetChatIterationOrigin(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	agentID := createHandlerTestAgent(t, "ChatOriginAgent", []byte("[]"))
	t.Cleanup(func() {
		dbfx.Exec(t, `DELETE FROM chat_message WHERE chat_session_id IN (SELECT id FROM chat_session WHERE agent_id = $1)`, agentID)
		dbfx.Exec(t, `DELETE FROM agent_task_queue WHERE agent_id = $1`, agentID)
		dbfx.Exec(t, `DELETE FROM chat_session WHERE agent_id = $1`, agentID)
	})
	sessionID := createHandlerTestChatSession(t, agentID)
	dbfx.Exec(t, `INSERT INTO chat_message (chat_session_id, role, content) VALUES ($1, 'user', 'where were we')`, sessionID)

	withFeatureFlag(t, testHandler, featureflags.ChatIterateV1, false)
	testutil.Call(t, testHandler.GetChatIterationOrigin, originRequest(t, sessionID)).Want(http.StatusNotFound)

	withFeatureFlag(t, testHandler, featureflags.ChatIterateV1, true)
	var none ChatIterationOriginResponse
	testutil.Call(t, testHandler.GetChatIterationOrigin, originRequest(t, sessionID)).Want(http.StatusOK).JSON(&none)
	if none.Origin != nil {
		t.Fatalf("origin of a chat that was not continued = %+v", *none.Origin)
	}

	var it IterateChatSessionResponse
	testutil.Call(t, testHandler.IterateChatSession, iterateRequest(t, sessionID)).Want(http.StatusOK).JSON(&it)
	var got ChatIterationOriginResponse
	testutil.Call(t, testHandler.GetChatIterationOrigin, originRequest(t, it.NewSession.ID)).Want(http.StatusOK).JSON(&got)
	if got.Origin == nil || got.Origin.MessageID == "" || got.Origin.OwnerReplied ||
		!strings.HasPrefix(got.Origin.Head, chatiterate.CarryoverLabel) ||
		!strings.Contains(got.Origin.Head, chatiterate.CarryoverSourceLine) || !strings.Contains(got.Origin.Head, sessionID) ||
		strings.Contains(got.Origin.Head, "where were we") {
		t.Fatalf("origin = %+v, want the carryover's head naming %s without the conversation", got.Origin, sessionID)
	}
	// The wire names the client reads.
	raw := testutil.Call(t, testHandler.GetChatIterationOrigin, originRequest(t, it.NewSession.ID)).Want(http.StatusOK)
	var fields map[string]map[string]any
	raw.JSON(&fields)
	for _, key := range []string{"message_id", "head", "owner_replied"} {
		if _, ok := fields["origin"][key]; !ok {
			t.Fatalf("origin on the wire has no %q: %v", key, fields)
		}
	}
}
