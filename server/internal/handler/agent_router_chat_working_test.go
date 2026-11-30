// Added by the mouse9527/multica fork: a Super Agent chat's working panel (M-356).

package handler

import (
	"net/http"
	"slices"
	"testing"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/pkg/featureflag"
)

type routerChatWorking struct {
	ChatSessionID string                     `json:"chat_session_id"`
	Issues        []agentrouter.WorkingIssue `json:"issues"`
}

type routerChatScopeIssues struct {
	IssueIDs []string `json:"issue_ids"`
}

// withRouterChatWorkingFlags turns on everything router_chat_working needs,
// and router_chat_working itself as working says.
func withRouterChatWorkingFlags(t *testing.T, working bool) {
	t.Helper()
	provider := featureflag.NewStaticProvider()
	for _, key := range []string{featureflags.RouterV1, featureflags.RouterDispatch, featureflags.RouterChat} {
		provider.Set(key, featureflag.Rule{Default: true})
	}
	provider.Set(featureflags.RouterChatWorking, featureflag.Rule{Default: working})
	orig := testHandler.FeatureFlags
	testHandler.FeatureFlags = featureflag.NewService(provider)
	t.Cleanup(func() { testHandler.FeatureFlags = orig })
}

func workingIssueIDs(issues []agentrouter.WorkingIssue) []string {
	ids := make([]string, 0, len(issues))
	for _, wi := range issues {
		ids = append(ids, wi.IssueID)
	}
	return ids
}

// TestRouterChatWorkingListsIssuesWithRunningAgents: the panel lists, once
// each, the issues of every scope bound to the chat that have a dispatched or
// running run; queued and finished runs, issues outside the scopes and other
// chats' scopes are left out.
func TestRouterChatWorkingListsIssuesWithRunningAgents(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	cleanupRouterS2(t, f)
	runtime := dbfx.Runtime(t, "router-working-runtime")
	project := dbfx.Project(t, "router working project")
	chat := dbfx.ChatSession(t, f.agentA)
	empty := dbfx.ChatSession(t, f.agentA)
	othersChat := dbfx.ChatSession(t, f.agentB, testutil.Cols{"creator_id": f.member})

	// child sits in both the tree and the project scope.
	dbfx.Exec(t, `UPDATE issue SET project_id = $2 WHERE id = $1`, f.child, project)
	inProject := dbfx.Issue(t, "router working project issue", testutil.Cols{"project_id": project})
	queued := dbfx.Issue(t, "router working queued", testutil.Cols{"project_id": project})
	finished := dbfx.Issue(t, "router working finished", testutil.Cols{"project_id": project})
	outside := dbfx.Issue(t, "router working outside")

	boundSubscription(t, f.agentA, testUserID, agentrouter.ScopeIssueTree, f.root, chat)
	boundSubscription(t, f.agentA, testUserID, agentrouter.ScopeProject, project, chat)
	boundSubscription(t, f.agentB, f.member, agentrouter.ScopeIssueTree, outside, othersChat)

	task := func(agent, issue, status string) string {
		return dbfx.Task(t, agent, testutil.Cols{"issue_id": issue, "status": status, "runtime_id": runtime})
	}
	childA := task(f.agentA, f.child, "running")
	childB := task(f.agentB, f.child, "dispatched")
	task(f.agentA, inProject, "running")
	task(f.agentA, queued, "queued")
	task(f.agentA, finished, "completed")
	task(f.agentA, finished, "failed")
	task(f.agentA, outside, "running")

	withRouterChatFlags(t, true)
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/working", nil)).Want(http.StatusNotFound)
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/scope-issues", nil)).Want(http.StatusNotFound)

	withRouterChatWorkingFlags(t, true)
	var got routerChatWorking
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/working", nil)).Want(http.StatusOK).JSON(&got)
	ids := workingIssueIDs(got.Issues)
	slices.Sort(ids)
	want := []string{f.root, f.child, inProject}
	slices.Sort(want)
	if !slices.Equal(ids, want) {
		t.Fatalf("working issues = %v, want root, child and the project issue %v", ids, want)
	}
	for _, wi := range got.Issues {
		if wi.IssueID != f.child {
			continue
		}
		if wi.Identifier == "" || wi.Title != "router child" || wi.Status == "" {
			t.Fatalf("child = %+v", wi)
		}
		runs := map[string]agentrouter.WorkingRun{}
		for _, run := range wi.Runs {
			runs[run.TaskID] = run
		}
		if len(runs) != 2 || runs[childA].Status != "running" || runs[childB].Status != "dispatched" ||
			runs[childA].AgentName != "router-handler-a" || runs[childB].AgentID != f.agentB || runs[childA].StartedAt.IsZero() {
			t.Fatalf("child runs = %+v", wi.Runs)
		}
	}

	var scope routerChatScopeIssues
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/scope-issues", nil)).Want(http.StatusOK).JSON(&scope)
	for _, id := range []string{f.root, f.child, inProject, queued, finished} {
		if !slices.Contains(scope.IssueIDs, id) {
			t.Fatalf("scope issues %v miss %s", scope.IssueIDs, id)
		}
	}
	if slices.Contains(scope.IssueIDs, outside) {
		t.Fatalf("scope issues %v include an issue outside the chat's scopes", scope.IssueIDs)
	}
	seen := map[string]bool{}
	for _, id := range scope.IssueIDs {
		if seen[id] {
			t.Fatalf("scope issues list %s twice", id)
		}
		seen[id] = true
	}

	// A run ending takes its issue off the panel.
	dbfx.Exec(t, `UPDATE agent_task_queue SET status = 'completed' WHERE issue_id = $1`, inProject)
	routerCall(t, newRequest("GET", "/api/router/chats/"+chat+"/working", nil)).Want(http.StatusOK).JSON(&got)
	if slices.Contains(workingIssueIDs(got.Issues), inProject) {
		t.Fatalf("finished issue still listed: %+v", got.Issues)
	}

	// A chat with no scopes has nothing to show.
	routerCall(t, newRequest("GET", "/api/router/chats/"+empty+"/working", nil)).Want(http.StatusOK).JSON(&got)
	if len(got.Issues) != 0 {
		t.Fatalf("chat without scopes lists %+v", got.Issues)
	}

	// Another member's chat answers as an unknown one.
	routerCall(t, newRequest("GET", "/api/router/chats/"+othersChat+"/working", nil)).Want(http.StatusNotFound)
	routerCall(t, newRequest("GET", "/api/router/chats/"+othersChat+"/scope-issues", nil)).Want(http.StatusNotFound)
	routerCall(t, newRequest("GET", "/api/router/chats/not-a-uuid/working", nil)).Want(http.StatusBadRequest)
}

// TestRouterChatWorkingHidesPrivateProjects: an issue in a private project
// the chat's creator is not a member of is neither listed nor counted in
// the scope, even with an agent working on it.
func TestRouterChatWorkingHidesPrivateProjects(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	cleanupRouterS2(t, f)
	runtime := dbfx.Runtime(t, "router-working-private-runtime")
	withRouterChatWorkingFlags(t, true)
	fence := newRouterPrivateFence(t, f)
	dbfx.Task(t, f.agentA, testutil.Cols{"issue_id": fence.hidden, "status": "running", "runtime_id": runtime})

	// The fence already subscribes agentA to the tree, so each reader's chat
	// gets an agent of its own.
	read := func(userID, agentID string) (working, scope []string) {
		chat := dbfx.ChatSession(t, agentID, testutil.Cols{"creator_id": userID})
		boundSubscription(t, agentID, userID, agentrouter.ScopeIssueTree, f.root, chat)
		var got routerChatWorking
		routerCall(t, newRequestAs(userID, "GET", "/api/router/chats/"+chat+"/working", nil)).Want(http.StatusOK).JSON(&got)
		var ids routerChatScopeIssues
		routerCall(t, newRequestAs(userID, "GET", "/api/router/chats/"+chat+"/scope-issues", nil)).Want(http.StatusOK).JSON(&ids)
		return workingIssueIDs(got.Issues), ids.IssueIDs
	}

	working, scope := read(fence.outsider, f.agentB)
	if slices.Contains(working, fence.hidden) || slices.Contains(scope, fence.hidden) {
		t.Fatalf("outsider sees the private issue: working %v, scope %v", working, scope)
	}
	if !slices.Contains(working, f.root) {
		t.Fatalf("outsider's working issues %v miss the root", working)
	}
	working, scope = read(fence.insider, dbfx.Agent(t, "router-working-c", runtime))
	if !slices.Contains(working, fence.hidden) || !slices.Contains(scope, fence.hidden) {
		t.Fatalf("project member misses the private issue: working %v, scope %v", working, scope)
	}
}
