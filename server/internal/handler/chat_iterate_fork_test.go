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
	t.Cleanup(func() { dbfx.Exec(t, `DELETE FROM chat_session WHERE agent_id = $1`, agentID) })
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
