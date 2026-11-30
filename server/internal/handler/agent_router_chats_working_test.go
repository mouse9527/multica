// Added by the mouse9527/multica fork: the chat list's working indicator (M-363).

package handler

import (
	"net/http"
	"slices"
	"testing"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/testutil"
)

type routerChatsWorking struct {
	Chats []struct {
		ChatSessionID string                     `json:"chat_session_id"`
		Issues        []agentrouter.WorkingIssue `json:"issues"`
	} `json:"chats"`
}

func (c routerChatsWorking) issuesOf(chat string) ([]string, bool) {
	for _, entry := range c.Chats {
		if entry.ChatSessionID == chat {
			return workingIssueIDs(entry.Issues), true
		}
	}
	return nil, false
}

// TestRouterChatsWorkingListsEveryChatOfTheCaller: one request answers the
// working panel of each of the caller's Super Agent chats, leaving out chats
// with nothing being worked on and other members' chats; the scope read
// lists the issues of all those chats' scopes once each.
func TestRouterChatsWorkingListsEveryChatOfTheCaller(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	cleanupRouterS2(t, f)
	runtime := dbfx.Runtime(t, "router-chats-working-runtime")
	project := dbfx.Project(t, "router chats working project")
	treeChat := dbfx.ChatSession(t, f.agentA)
	projectChat := dbfx.ChatSession(t, f.agentB)
	idleChat := dbfx.ChatSession(t, f.agentA)
	othersChat := dbfx.ChatSession(t, f.agentB, testutil.Cols{"creator_id": f.member})

	// child sits in both the tree and the project scope.
	dbfx.Exec(t, `UPDATE issue SET project_id = $2 WHERE id = $1`, f.child, project)
	inProject := dbfx.Issue(t, "router chats working project issue", testutil.Cols{"project_id": project})
	queued := dbfx.Issue(t, "router chats working queued", testutil.Cols{"project_id": project})
	idle := dbfx.Issue(t, "router chats working idle")
	outside := dbfx.Issue(t, "router chats working outside")

	boundSubscription(t, f.agentA, testUserID, agentrouter.ScopeIssueTree, f.root, treeChat)
	boundSubscription(t, f.agentB, testUserID, agentrouter.ScopeProject, project, projectChat)
	boundSubscription(t, f.agentA, testUserID, agentrouter.ScopeIssueTree, idle, idleChat)
	boundSubscription(t, f.agentB, f.member, agentrouter.ScopeIssueTree, outside, othersChat)

	task := func(agent, issue, status string) {
		dbfx.Task(t, agent, testutil.Cols{"issue_id": issue, "status": status, "runtime_id": runtime})
	}
	task(f.agentA, f.child, "running")
	task(f.agentB, inProject, "dispatched")
	task(f.agentA, queued, "queued")
	task(f.agentA, idle, "completed")
	task(f.agentB, outside, "running")

	withRouterChatFlags(t, true)
	routerCall(t, newRequest("GET", "/api/router/chats/working", nil)).Want(http.StatusNotFound)
	routerCall(t, newRequest("GET", "/api/router/chats/scope-issues", nil)).Want(http.StatusNotFound)

	withRouterChatWorkingFlags(t, true)
	var got routerChatsWorking
	routerCall(t, newRequest("GET", "/api/router/chats/working", nil)).Want(http.StatusOK).JSON(&got)
	tree, ok := got.issuesOf(treeChat)
	if !ok || !slices.Contains(tree, f.child) || slices.Contains(tree, inProject) {
		t.Fatalf("tree chat's issues = %v (listed %v), want the child and not the project issue", tree, ok)
	}
	inProj, ok := got.issuesOf(projectChat)
	slices.Sort(inProj)
	want := []string{f.child, inProject}
	slices.Sort(want)
	if !ok || !slices.Equal(inProj, want) {
		t.Fatalf("project chat's issues = %v (listed %v), want %v", inProj, ok, want)
	}
	if _, ok := got.issuesOf(idleChat); ok {
		t.Fatalf("a chat with nothing being worked on is listed: %+v", got.Chats)
	}
	if _, ok := got.issuesOf(othersChat); ok {
		t.Fatalf("another member's chat is listed: %+v", got.Chats)
	}

	// The batch answers each chat as its own panel does.
	var single routerChatWorking
	routerCall(t, newRequest("GET", "/api/router/chats/"+projectChat+"/working", nil)).Want(http.StatusOK).JSON(&single)
	singleIDs := workingIssueIDs(single.Issues)
	slices.Sort(singleIDs)
	if !slices.Equal(singleIDs, inProj) {
		t.Fatalf("panel lists %v, batch lists %v", singleIDs, inProj)
	}

	var scope routerChatScopeIssues
	routerCall(t, newRequest("GET", "/api/router/chats/scope-issues", nil)).Want(http.StatusOK).JSON(&scope)
	for _, id := range []string{f.root, f.child, inProject, queued, idle} {
		if !slices.Contains(scope.IssueIDs, id) {
			t.Fatalf("scope issues %v miss %s", scope.IssueIDs, id)
		}
	}
	if slices.Contains(scope.IssueIDs, outside) {
		t.Fatalf("scope issues %v include another member's scope", scope.IssueIDs)
	}
	seen := map[string]bool{}
	for _, id := range scope.IssueIDs {
		if seen[id] {
			t.Fatalf("scope issues list %s twice", id)
		}
		seen[id] = true
	}
}

// TestRouterChatsWorkingHidesPrivateProjects: the batch reads leave out the
// issues of a private project the caller is not a member of, as the panel's
// reads do.
func TestRouterChatsWorkingHidesPrivateProjects(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newRouterFixture(t)
	cleanupRouterS2(t, f)
	runtime := dbfx.Runtime(t, "router-chats-working-private-runtime")
	withRouterChatWorkingFlags(t, true)
	fence := newRouterPrivateFence(t, f)
	dbfx.Task(t, f.agentA, testutil.Cols{"issue_id": fence.hidden, "status": "running", "runtime_id": runtime})

	read := func(userID, agentID string) (working, scope []string) {
		chat := dbfx.ChatSession(t, agentID, testutil.Cols{"creator_id": userID})
		boundSubscription(t, agentID, userID, agentrouter.ScopeIssueTree, f.root, chat)
		var got routerChatsWorking
		routerCall(t, newRequestAs(userID, "GET", "/api/router/chats/working", nil)).Want(http.StatusOK).JSON(&got)
		var ids routerChatScopeIssues
		routerCall(t, newRequestAs(userID, "GET", "/api/router/chats/scope-issues", nil)).Want(http.StatusOK).JSON(&ids)
		working, _ = got.issuesOf(chat)
		return working, ids.IssueIDs
	}

	working, scope := read(fence.outsider, f.agentB)
	if slices.Contains(working, fence.hidden) || slices.Contains(scope, fence.hidden) {
		t.Fatalf("outsider sees the private issue: working %v, scope %v", working, scope)
	}
	if !slices.Contains(working, f.root) {
		t.Fatalf("outsider's working issues %v miss the root", working)
	}
	working, scope = read(fence.insider, dbfx.Agent(t, "router-chats-working-c", runtime))
	if !slices.Contains(working, fence.hidden) || !slices.Contains(scope, fence.hidden) {
		t.Fatalf("project member misses the private issue: working %v, scope %v", working, scope)
	}
}
