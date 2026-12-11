// Added by the mouse9527/multica fork: issue trees left out of a Super Agent subscription, and overlaps marked in batches (M-802).

package agentrouter

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

func (e *env) exclude(sub Subscription, issueID string) bool {
	e.t.Helper()
	_, created, err := e.store.AddExclusion(e.ctx, sub, AddExclusionParams{
		IssueID: issueID, Identifier: e.identifier(issueID), Reason: "the other side follows it", Change: testChange,
	})
	if err != nil {
		e.t.Fatalf("exclude: %v", err)
	}
	return created
}

func (e *env) eventsOn(subID, issueID string) int {
	e.t.Helper()
	n := 0
	for _, ev := range e.events(subID) {
		if ev.IssueID == issueID {
			n++
		}
	}
	return n
}

func (e *env) scopeIDs(subID string) []string {
	e.t.Helper()
	issues, err := e.store.Scope(e.ctx, e.ws, subID, true, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	out := make([]string, len(issues))
	for i, x := range issues {
		out[i] = x.ID
	}
	return out
}

func TestExclusionTakesATreeOutOfOneSubscription(t *testing.T) {
	e := newEnv(t)
	root := e.issue("root")
	child := e.issue("child", testutil.Cols{"parent_issue_id": root})
	grand := e.issue("grand", testutil.Cols{"parent_issue_id": child})
	sibling := e.issue("sibling", testutil.Cols{"parent_issue_id": root})
	outside := e.issue("outside")
	aTree := e.subscribe(e.agentA, ScopeIssueTree, root)
	bTree := e.subscribe(e.agentB, ScopeIssueTree, root)

	// Captured before the exclusion and not yet sent.
	e.publishComment(e.comment(grand))
	if e.eventsOn(aTree.ID, grand) != 1 || e.eventsOn(bTree.ID, grand) != 1 {
		t.Fatal("both agents should have the comment before the exclusion")
	}

	if !e.exclude(aTree, child) {
		t.Fatal("first exclusion not created")
	}
	if e.exclude(aTree, child) {
		t.Fatal("excluding the same tree again created a second exclusion")
	}
	if e.eventsOn(aTree.ID, grand) != 0 {
		t.Fatal("the excluded tree's pending event must be dropped")
	}
	if e.eventsOn(bTree.ID, grand) != 1 {
		t.Fatal("another agent's subscription lost its event")
	}

	// Live capture: the tree is gone from A only.
	e.publishComment(e.comment(grand))
	e.publishComment(e.comment(child))
	e.publishComment(e.comment(sibling))
	if e.eventsOn(aTree.ID, grand)+e.eventsOn(aTree.ID, child) != 0 {
		t.Fatal("A still captures the excluded tree")
	}
	if e.eventsOn(aTree.ID, sibling) != 1 {
		t.Fatal("A lost the rest of its tree")
	}
	if e.eventsOn(bTree.ID, grand) != 2 || e.eventsOn(bTree.ID, child) != 1 {
		t.Fatal("B must keep receiving the tree A excluded")
	}

	// Reconcile follows the same scope.
	e.setStatus(grand, "in_progress")
	e.reconcile()
	for _, ev := range e.events(aTree.ID) {
		if ev.IssueID == grand {
			t.Fatalf("reconcile added %s on the excluded tree to A", ev.Kind)
		}
	}
	if !slices.ContainsFunc(e.events(bTree.ID), func(ev Event) bool { return ev.IssueID == grand && ev.Kind == KindStatusChanged }) {
		t.Fatal("reconcile did not add the status change to B")
	}

	if got := e.scopeIDs(aTree.ID); slices.Contains(got, child) || slices.Contains(got, grand) || !slices.Contains(got, sibling) {
		t.Fatalf("A's scope = %v, want the root and sibling only", got)
	}

	for _, c := range e.covering(grand, e.user) {
		switch c.SubscriptionID {
		case aTree.ID:
			if c.Effective || c.ExcludedIssueID == nil || *c.ExcludedIssueID != child ||
				c.ExcludedIssue == nil || *c.ExcludedIssue != e.identifier(child) || c.Overlap {
				t.Fatalf("A's covering = %+v, want excluded at the child", c)
			}
		case bTree.ID:
			if !c.Effective || c.Overlap {
				t.Fatalf("B's covering = %+v, want delivering without an overlap", c)
			}
		}
	}

	list, err := e.store.ListExclusions(e.ctx, e.ws, aTree.ID, nil)
	if err != nil || len(list) != 1 || list[0].IssueID != child || list[0].Identifier != e.identifier(child) ||
		list[0].Reason != "the other side follows it" {
		t.Fatalf("exclusions = %+v (%v)", list, err)
	}
	if hidden, _ := e.store.ListExclusions(e.ctx, e.ws, bTree.ID, nil); len(hidden) != 0 {
		t.Fatalf("B's exclusions = %+v, want none", hidden)
	}

	// The tree's root and an issue outside the scope cannot be excluded.
	for name, issue := range map[string]string{"root": root, "outside": outside} {
		if _, _, err := e.store.AddExclusion(e.ctx, aTree, AddExclusionParams{IssueID: issue, Identifier: name, Change: testChange}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("exclude %s: err = %v, want ErrInvalid", name, err)
		}
	}

	// Taken back in, the tree reaches A again.
	if err := e.store.RemoveExclusion(e.ctx, aTree, child, e.identifier(child), testChange); err != nil {
		t.Fatal(err)
	}
	if err := e.store.RemoveExclusion(e.ctx, aTree, child, e.identifier(child), testChange); !errors.Is(err, ErrExclusionNotFound) {
		t.Fatalf("second remove: err = %v, want ErrExclusionNotFound", err)
	}
	e.publishComment(e.comment(grand))
	if e.eventsOn(aTree.ID, grand) != 1 {
		t.Fatal("A does not receive the tree after the exclusion was removed")
	}

	changes, err := e.store.ListChanges(e.ctx, e.ws, aTree.ID)
	if err != nil {
		t.Fatal(err)
	}
	var excluded, included bool
	for _, c := range changes {
		excluded = excluded || (c.Action == ChangeUpdate && c.Detail["exclude_issue_id"] == child)
		included = included || (c.Action == ChangeUpdate && c.Detail["include_issue_id"] == child)
	}
	if !excluded || !included {
		t.Fatalf("audit trail = %+v, want the exclusion and its removal", changes)
	}
}

// An agent's wider subscription takes over the tree its narrower one
// excludes: the narrowest-scope rule is unchanged.
func TestExcludedTreeFallsToTheAgentsWiderSubscription(t *testing.T) {
	e := newEnv(t)
	project := e.fx.Project(t, "router project")
	root := e.issue("root", testutil.Cols{"project_id": project})
	child := e.issue("child", testutil.Cols{"project_id": project, "parent_issue_id": root})
	aProject := e.subscribe(e.agentA, ScopeProject, project)
	aTree := e.subscribe(e.agentA, ScopeIssueTree, root)

	e.exclude(aTree, child)
	e.publishComment(e.comment(child))
	if e.eventsOn(aTree.ID, child) != 0 || e.eventsOn(aProject.ID, child) != 1 {
		t.Fatal("the agent's project subscription must receive the tree its issue-tree subscription excludes")
	}
	for _, c := range e.covering(child, e.user) {
		if c.Overlap {
			t.Fatalf("one agent's subscriptions never overlap: %+v", c)
		}
	}
}

func TestBatchesMarkOverlapsUntilOneSideExcludes(t *testing.T) {
	e, d, runs := newDispatchEnv(t)
	project := e.fx.Project(t, "router project")
	board := e.issue("board", testutil.Cols{"project_id": project})
	root := e.issue("root", testutil.Cols{"project_id": project})
	child := e.issue("child", testutil.Cols{"project_id": project, "parent_issue_id": root})
	aTree := e.subscribe(e.agentA, ScopeIssueTree, root)
	bProject := e.subscribe(e.agentB, ScopeProject, project)
	if _, err := e.store.Update(e.ctx, e.ws, bProject.ID, UpdateParams{AnchorIssueID: &board, Change: testChange}); err != nil {
		t.Fatal(err)
	}

	for _, c := range e.covering(child, e.user) {
		if !c.Effective || !c.Overlap {
			t.Fatalf("covering = %+v, want both delivering with an overlap", c)
		}
	}

	e.publishComment(e.comment(child))
	e.age(aTree.ID)
	e.age(bProject.ID)
	e.tick(d)
	if len(runs.calls) != 2 {
		t.Fatalf("runs = %d, want one per agent", len(runs.calls))
	}
	key := e.identifier(child)
	for _, run := range runs.calls {
		other, own := bProject.ID, aTree.ID
		if run.agent == e.agentB {
			other, own = aTree.ID, bProject.ID
		}
		for _, want := range []string{
			"Overlap with other Super Agents",
			"- " + key + ": also ",
			"subscription " + other,
			"multica router exclude add " + own + " --issue <KEY>",
			"多个 Super Agent 的范围重叠",
		} {
			if !strings.Contains(run.note, want) {
				t.Fatalf("%s's batch lacks %q:\n%s", run.agent, want, run.note)
			}
		}
		e.setTask(run.task, "completed")
	}

	// B leaves the tree to A; from then on only A receives it, unmarked.
	e.exclude(bProject, root)
	e.publishComment(e.comment(child))
	e.setStatus(child, "in_progress")
	e.publishIssue(protocol.EventIssueUpdated, child, "member", e.user)
	if len(e.pending(bProject.ID)) != 0 {
		t.Fatal("B captured the tree it excluded")
	}
	e.age(aTree.ID)
	e.tick(d)
	if len(runs.calls) != 3 || runs.calls[2].agent != e.agentA {
		t.Fatalf("runs = %+v, want a third run for A only", runs.calls)
	}
	if strings.Contains(runs.calls[2].note, "Overlap with other Super Agents") {
		t.Fatalf("the overlap is still marked after B excluded it:\n%s", runs.calls[2].note)
	}
	for _, c := range e.covering(child, e.user) {
		if c.Overlap {
			t.Fatalf("covering after the exclusion = %+v, want no overlap", c)
		}
	}
}
