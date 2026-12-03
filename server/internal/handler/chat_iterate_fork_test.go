// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/chatiterate"
	"github.com/multica-ai/multica/server/internal/events"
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

	// The bus is shared with other tests: keep the alerts for this owner's
	// chats and pick the new chat's below.
	alerts := make(chan chatiterate.AlertPayload, 16)
	testHandler.Bus.Subscribe(chatiterate.AlertEvent, func(e events.Event) {
		if p, ok := e.Payload.(chatiterate.AlertPayload); ok && e.ChatSessionOwnerID == testUserID {
			select {
			case alerts <- p:
			default:
			}
		}
	})

	var got IterateChatSessionResponse
	testutil.Call(t, testHandler.IterateChatSession, iterateRequest(t, sessionID)).Want(http.StatusOK).JSON(&got)
	if got.OldSession.ID != sessionID || got.OldSession.Status != "archived" {
		t.Fatalf("old session = %+v, want %s archived", got.OldSession, sessionID)
	}
	if got.NewSession.ID == "" || got.NewSession.ID == sessionID || got.NewSession.Status != "active" ||
		got.NewSession.AgentID != agentID || !strings.HasSuffix(got.NewSession.Title, "（续 2）") {
		t.Fatalf("new session = %+v", got.NewSession)
	}
	// The owner is alerted to the new chat, with where it came from: not the
	// carryover's text, which is written for the agent.
	var alert *chatiterate.AlertPayload
	for len(alerts) > 0 {
		if p := <-alerts; p.ChatSessionID == got.NewSession.ID {
			alert = &p
		}
	}
	if alert == nil {
		t.Fatal("no reply alert for the new chat")
	}
	if alert.Title != got.NewSession.Title || alert.WorkspaceID != got.NewSession.WorkspaceID ||
		!strings.Contains(alert.Body, "移到这里继续") || !strings.Contains(alert.Body, "手动迭代") ||
		strings.Contains(alert.Body, chatiterate.CarryoverLabel) {
		t.Fatalf("alert = %+v, want the new chat's title and where it came from", *alert)
	}
	// On the wire it is a reply alert with the source chat added, which the web
	// reads for its in-app notice.
	wire, err := json.Marshal(alert)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(wire, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["iterated_from_chat_session_id"] != sessionID || fields["chat_session_id"] != got.NewSession.ID || fields["title"] != got.NewSession.Title {
		t.Fatalf("alert on the wire = %s", wire)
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
	t.Cleanup(func() { dbfx.Exec(t, `DELETE FROM chat_session WHERE agent_id = $1`, agentID) })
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
