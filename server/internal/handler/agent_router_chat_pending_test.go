// Added by the mouse9527/multica fork: pending events in a Super Agent chat (M-659).

package handler

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/internal/testutil"
)

// pendingRouterEvent writes one unconsumed event of the subscription, as
// capture would.
func pendingRouterEvent(t *testing.T, subID, agentID, issueID string, self bool) {
	t.Helper()
	dbfx.Exec(t, `
		INSERT INTO router_event (workspace_id, subscription_id, agent_id, event_key, kind, issue_id,
		                          actor_type, actor_id, source, is_self, payload, occurred_at)
		VALUES ($1, $2, $3, $4, 'comment_created', $5, 'member', $6, 'bus', $7, '{}', now())`,
		testWorkspaceID, subID, agentID, fmt.Sprintf("comment:test-%d", time.Now().UnixNano()), issueID, testUserID, self)
}

// TestRouterChatPendingAnswersOnlyTheChatsCreator: the chat's creator reads
// its pending events; another member, an unknown chat and a server that does
// not send batches into chats get 404, and the Super Agent's own events are
// left out.
func TestRouterChatPendingAnswersOnlyTheChatsCreator(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	cleanupRouterS2(t, f)
	chat := dbfx.ChatSession(t, f.agentA)
	empty := dbfx.ChatSession(t, f.agentA)
	sub := boundSubscription(t, f.agentA, testUserID, agentrouter.ScopeIssueTree, f.root, chat)
	dbfx.Exec(t, `UPDATE router_subscription SET anchor_issue_id = $2 WHERE id = $1`, sub, f.root)
	boundSubscription(t, f.agentA, testUserID, agentrouter.ScopeIssueTree, f.child, empty)
	pendingRouterEvent(t, sub, f.agentA, f.root, false)
	pendingRouterEvent(t, sub, f.agentA, f.child, false)
	pendingRouterEvent(t, sub, f.agentA, f.root, true)

	path := "/api/router/chats/" + chat + "/pending"
	withRouterChatFlags(t, false)
	routerCall(t, newRequest("GET", path, nil)).Want(http.StatusNotFound)
	routerCall(t, newRequest("POST", path+"/send", nil)).Want(http.StatusNotFound)

	withRouterChatFlags(t, true)
	var got agentrouter.ChatPending
	routerCall(t, newRequest("GET", path, nil)).Want(http.StatusOK).JSON(&got)
	if got.ChatSessionID != chat || got.Count != 2 || len(got.Events) != 2 || got.DueAt == nil || got.EstimatedAt == nil {
		t.Fatalf("pending = %+v, want the two events others caused", got)
	}
	for _, ev := range got.Events {
		if ev.IssueIdentifier == "" || ev.ActorType == nil || *ev.ActorType != "member" {
			t.Fatalf("event = %+v", ev)
		}
	}

	// Nothing pending: an empty list without a due time.
	routerCall(t, newRequest("GET", "/api/router/chats/"+empty+"/pending", nil)).Want(http.StatusOK).JSON(&got)
	if got.Count != 0 || len(got.Events) != 0 || got.DueAt != nil {
		t.Fatalf("empty chat pending = %+v", got)
	}

	// Someone else's chat answers as an unknown one, for reading and sending.
	routerCall(t, newRequestAs(f.member, "GET", path, nil)).Want(http.StatusNotFound)
	routerCall(t, newRequestAs(f.member, "POST", path+"/send", nil)).Want(http.StatusNotFound)
	othersChat := dbfx.ChatSession(t, f.agentB, testutil.Cols{"creator_id": f.member})
	routerCall(t, newRequest("GET", "/api/router/chats/"+othersChat+"/pending", nil)).Want(http.StatusNotFound)
	routerCall(t, newRequest("GET", "/api/router/chats/not-a-uuid/pending", nil)).Want(http.StatusBadRequest)

	// This test server registers no dispatcher, so there is nothing to send
	// through: the request says so rather than pretending.
	routerCall(t, newRequest("POST", path+"/send", nil)).Want(http.StatusServiceUnavailable)
}

// TestRouterChatPendingFlagsFollowDispatch: without router_dispatch the
// chat gets no batches, so there is nothing pending to show.
func TestRouterChatPendingFlagsFollowDispatch(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	cleanupRouterS2(t, f)
	chat := dbfx.ChatSession(t, f.agentA)
	withFeatureFlag(t, testHandler, featureflags.RouterV1, true)
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/pending", nil)).Want(http.StatusNotFound)
}
