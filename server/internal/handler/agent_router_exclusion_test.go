// Added by the mouse9527/multica fork: issue trees left out of a Super Agent subscription, requests between Super Agents to drop one, and the overlap hint on subscribe (M-802).

package handler

import (
	"net/http"
	"testing"

	"github.com/multica-ai/multica/server/internal/featureflags"
)

func TestRouterExclusions(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RouterV1, true)
	f := newRouterFixture(t)
	cleanupRouterS2(t, f)
	t.Cleanup(func() {
		dbfx.Exec(t, `DELETE FROM router_subscription_exclusion WHERE subscription_id IN (
			SELECT id FROM router_subscription WHERE agent_id = ANY($1::uuid[]))`, []string{f.agentA, f.agentB})
	})
	var sub map[string]any
	routerCall(t, newRequest("POST", "/api/router/subscriptions", map[string]any{
		"agent_id": f.agentA, "scope_type": "issue_tree", "scope_id": f.root,
	})).Want(http.StatusCreated).JSON(&sub)
	path := "/api/router/subscriptions/" + sub["id"].(string) + "/exclusions"

	// Who cannot change the subscription cannot exclude from it.
	routerCall(t, newRequestAs(f.member, "POST", path, map[string]any{"issue": f.child})).Want(http.StatusForbidden)
	// No issue is refused.
	routerCall(t, newRequest("POST", path, map[string]any{"issue": ""})).Want(http.StatusBadRequest)

	var x map[string]any
	routerCall(t, newRequest("POST", path, map[string]any{"issue": f.child, "reason": "followed elsewhere"})).
		Want(http.StatusCreated).JSON(&x)
	if x["issue_id"] != f.child || x["reason"] != "followed elsewhere" || x["identifier"] == "" {
		t.Fatalf("exclusion = %v", x)
	}
	// Again: the same exclusion, not a second one.
	routerCall(t, newRequest("POST", path, map[string]any{"issue": f.child})).Want(http.StatusOK)

	var list struct {
		Exclusions []map[string]any `json:"exclusions"`
	}
	routerCall(t, newRequest("GET", path, nil)).Want(http.StatusOK).JSON(&list)
	if len(list.Exclusions) != 1 || list.Exclusions[0]["issue_id"] != f.child {
		t.Fatalf("exclusions = %v", list.Exclusions)
	}
	var covering struct {
		Covering []map[string]any `json:"covering"`
	}
	routerCall(t, newRequest("GET", "/api/router/issues/"+f.child+"/covering", nil)).Want(http.StatusOK).JSON(&covering)
	if len(covering.Covering) != 1 || covering.Covering[0]["effective"] != false || covering.Covering[0]["excluded_issue_id"] != f.child {
		t.Fatalf("covering = %v", covering.Covering)
	}

	routerCall(t, newRequestAs(f.member, "DELETE", path+"/"+f.child, nil)).Want(http.StatusForbidden)
	routerCall(t, newRequest("DELETE", path+"/"+f.child, nil)).Want(http.StatusNoContent)
	routerCall(t, newRequest("DELETE", path+"/"+f.child, nil)).Want(http.StatusNotFound)
	routerCall(t, newRequest("GET", path, nil)).Want(http.StatusOK).JSON(&list)
	if len(list.Exclusions) != 0 {
		t.Fatalf("exclusions after removal = %v", list.Exclusions)
	}

	// The subscribed agent itself may exclude from its own subscription.
	routerCall(t, asAgent(newRequest("POST", path, map[string]any{"issue": f.child}), f.agentA, f.taskA)).Want(http.StatusCreated)

	// The tree's own root may be excluded, and taken back.
	routerCall(t, newRequest("POST", path, map[string]any{"issue": f.root})).Want(http.StatusCreated)
	routerCall(t, newRequest("DELETE", path+"/"+f.root, nil)).Want(http.StatusNoContent)
}

// A Super Agent cannot exclude from another agent's subscription in its own
// run; it asks, and the asked side answers on its own subscription.
func TestRouterExclusionRequests(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RouterV1, true)
	withRouterChatFlags(t, true)
	f := newRouterFixture(t)
	cleanupRouterS2(t, f)
	subscribe := func(agent string) string {
		var sub map[string]any
		routerCall(t, newRequest("POST", "/api/router/subscriptions", map[string]any{
			"agent_id": agent, "scope_type": "issue_tree", "scope_id": f.root, "allow_overlap": true,
		})).Want(http.StatusCreated).JSON(&sub)
		id := sub["id"].(string)
		routerCall(t, newRequest("PATCH", "/api/router/subscriptions/"+id, map[string]any{
			"anchor_chat_session_id": dbfx.ChatSession(t, agent),
		})).Want(http.StatusOK)
		return id
	}
	a, b := subscribe(f.agentA), subscribe(f.agentB)
	t.Cleanup(func() {
		for _, table := range []string{"router_exclusion_request", "router_subscription_exclusion", "router_chat_anchor"} {
			dbfx.Exec(t, `DELETE FROM `+table+` WHERE subscription_id = ANY($1::uuid[])`, []string{a, b})
		}
	})
	asA := func(req *http.Request) *http.Request { return asAgent(req, f.agentA, f.taskA) }
	requests := "/api/router/subscriptions/" + b + "/exclusion-requests"

	// A's run may not exclude from B's subscription, but may ask it.
	routerCall(t, asA(newRequest("POST", "/api/router/subscriptions/"+b+"/exclusions", map[string]any{"issue": f.root}))).
		Want(http.StatusForbidden)
	ask := map[string]any{"issue": f.root, "from_subscription_id": a, "reason": "A follows this tree"}
	routerCall(t, newRequestAs(f.member, "POST", requests, ask)).Want(http.StatusForbidden)
	routerCall(t, asA(newRequest("POST", requests, map[string]any{"issue": f.root, "from_subscription_id": "nope"}))).
		Want(http.StatusBadRequest)
	var req map[string]any
	routerCall(t, asA(newRequest("POST", requests, ask))).Want(http.StatusCreated).JSON(&req)
	if req["subscription_id"] != b || req["from_subscription_id"] != a || req["issue_id"] != f.root || req["declined_at"] != nil {
		t.Fatalf("request = %v", req)
	}

	// Only who may change B's subscription answers for it.
	decline := requests + "/decline"
	routerCall(t, asA(newRequest("POST", decline, map[string]any{"issue": f.root}))).Want(http.StatusForbidden)
	routerCall(t, newRequest("POST", decline, map[string]any{"issue": f.child})).Want(http.StatusNotFound)
	routerCall(t, newRequest("POST", decline, map[string]any{"issue": f.root, "from_subscription_id": b})).Want(http.StatusNotFound)
	var answered struct {
		Requests []map[string]any `json:"requests"`
	}
	// By UUID, as a batch names a root its reader cannot see.
	routerCall(t, newRequest("POST", decline, map[string]any{"issue": f.root, "from_subscription_id": a})).
		Want(http.StatusOK).JSON(&answered)
	if len(answered.Requests) != 1 || answered.Requests[0]["from_subscription_id"] != a || answered.Requests[0]["declined_at"] == nil {
		t.Fatalf("declined = %v", answered.Requests)
	}

	// B drops the tree from its own subscription: the overlap and the
	// request are gone, so asking again is refused.
	routerCall(t, newRequest("POST", "/api/router/subscriptions/"+b+"/exclusions", map[string]any{"issue": f.root})).
		Want(http.StatusCreated)
	routerCall(t, asA(newRequest("POST", requests, ask))).Want(http.StatusBadRequest)
}

func TestRouterSubscribeAnywayListsTheOverlaps(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RouterV1, true)
	f := newRouterFixture(t)
	cleanupRouterS2(t, f)
	var a map[string]any
	routerCall(t, newRequest("POST", "/api/router/subscriptions", map[string]any{
		"agent_id": f.agentA, "scope_type": "issue_tree", "scope_id": f.root,
	})).Want(http.StatusCreated).JSON(&a)
	if _, ok := a["overlaps"]; ok {
		t.Fatalf("a subscription without overlaps lists them: %v", a["overlaps"])
	}
	var b struct {
		ID       string           `json:"id"`
		Overlaps []map[string]any `json:"overlaps"`
	}
	routerCall(t, newRequest("POST", "/api/router/subscriptions", map[string]any{
		"agent_id": f.agentB, "scope_type": "issue_tree", "scope_id": f.child, "allow_overlap": true,
	})).Want(http.StatusCreated).JSON(&b)
	if b.ID == "" || len(b.Overlaps) != 1 || b.Overlaps[0]["subscription_id"] != a["id"] {
		t.Fatalf("created anyway = %+v, want the overlap with agent A listed", b)
	}
}
