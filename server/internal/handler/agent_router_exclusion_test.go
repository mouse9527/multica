// Added by the mouse9527/multica fork: issue trees left out of a Super Agent subscription, and the overlap hint on subscribe (M-802).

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

// A Super Agent's run excludes only from its own agent's subscriptions, even
// when the member who started it could change the other agent's: only a
// member changes those, outside a run.
func TestRouterExclusionInARunIsOwnSideOnly(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RouterV1, true)
	f := newRouterFixture(t)
	cleanupRouterS2(t, f)
	var a, b map[string]any
	routerCall(t, newRequest("POST", "/api/router/subscriptions", map[string]any{
		"agent_id": f.agentA, "scope_type": "issue_tree", "scope_id": f.root,
	})).Want(http.StatusCreated).JSON(&a)
	routerCall(t, newRequest("POST", "/api/router/subscriptions", map[string]any{
		"agent_id": f.agentB, "scope_type": "issue_tree", "scope_id": f.root, "allow_overlap": true,
	})).Want(http.StatusCreated).JSON(&b)
	t.Cleanup(func() {
		dbfx.Exec(t, `DELETE FROM router_subscription_exclusion WHERE subscription_id IN ($1, $2)`, a["id"], b["id"])
	})
	theirs := "/api/router/subscriptions/" + b["id"].(string) + "/exclusions"
	own := "/api/router/subscriptions/" + a["id"].(string) + "/exclusions"

	// A run without a member, and one a workspace owner started: neither
	// adds to nor removes from B's exclusions.
	ownerRun := routerRun(t, f, f.agentA, testUserID, "running")
	for _, task := range []string{f.taskA, ownerRun} {
		routerCall(t, asAgent(newRequest("POST", theirs, map[string]any{"issue": f.child}), f.agentA, task)).Want(http.StatusForbidden)
	}
	routerCall(t, newRequest("POST", theirs, map[string]any{"issue": f.child})).Want(http.StatusCreated)
	routerCall(t, asAgent(newRequest("DELETE", theirs+"/"+f.child, nil), f.agentA, ownerRun)).Want(http.StatusForbidden)
	routerCall(t, newRequest("DELETE", theirs+"/"+f.child, nil)).Want(http.StatusNoContent)

	// The same run changes A's own exclusions.
	routerCall(t, asAgent(newRequest("POST", own, map[string]any{"issue": f.child}), f.agentA, ownerRun)).Want(http.StatusCreated)
	routerCall(t, asAgent(newRequest("DELETE", own+"/"+f.child, nil), f.agentA, ownerRun)).Want(http.StatusNoContent)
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
