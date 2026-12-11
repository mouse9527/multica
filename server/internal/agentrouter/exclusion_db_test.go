// Added by the mouse9527/multica fork: issue trees left out of a Super Agent subscription, overlaps marked in batches, and requests between Super Agents (M-802).

package agentrouter

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/testutil"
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

	// An issue outside the scope cannot be excluded.
	if _, _, err := e.store.AddExclusion(e.ctx, aTree, AddExclusionParams{IssueID: outside, Identifier: "outside", Change: testChange}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("exclude outside: err = %v, want ErrInvalid", err)
	}

	// Taken back in, the tree reaches A again.
	if err := e.store.RemoveExclusion(e.ctx, aTree, child, testChange); err != nil {
		t.Fatal(err)
	}
	if err := e.store.RemoveExclusion(e.ctx, aTree, child, testChange); !errors.Is(err, ErrExclusionNotFound) {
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
		// The audit trail names the tree by id only: its readers may not
		// see the issue, and the reason stays with the exclusion.
		for _, key := range []string{"exclude_issue", "include_issue", "reason"} {
			if _, ok := c.Detail[key]; ok {
				t.Fatalf("audit detail %+v carries %q", c.Detail, key)
			}
		}
	}
	if !excluded || !included {
		t.Fatalf("audit trail = %+v, want the exclusion and its removal", changes)
	}
}

// An issue-tree subscription may exclude its own root: the whole tree is
// left to the other Super Agents until the exclusion is removed.
func TestExcludingTheTreesOwnRootAndTakingItBack(t *testing.T) {
	e := newEnv(t)
	root := e.issue("root")
	child := e.issue("child", testutil.Cols{"parent_issue_id": root})
	aTree := e.subscribe(e.agentA, ScopeIssueTree, root)
	bTree := e.subscribe(e.agentB, ScopeIssueTree, root)

	e.publishComment(e.comment(child))
	if !e.exclude(aTree, root) {
		t.Fatal("excluding the tree's own root was refused")
	}
	if len(e.pending(aTree.ID)) != 0 {
		t.Fatal("the pending event on the excluded root's tree was kept")
	}
	e.publishComment(e.comment(root))
	e.publishComment(e.comment(child))
	if len(e.events(aTree.ID)) != 0 {
		t.Fatal("A still captures the tree whose root it excluded")
	}
	if e.eventsOn(bTree.ID, root) != 1 || e.eventsOn(bTree.ID, child) != 2 {
		t.Fatal("B must keep receiving the whole tree")
	}
	if got := e.scopeIDs(aTree.ID); len(got) != 0 {
		t.Fatalf("A's scope = %v, want empty", got)
	}
	for _, c := range e.covering(child, e.user) {
		if c.SubscriptionID == aTree.ID && (c.Effective || c.ExcludedIssueID == nil || *c.ExcludedIssueID != root) {
			t.Fatalf("A's covering = %+v, want excluded at its root", c)
		}
	}

	if err := e.store.RemoveExclusion(e.ctx, aTree, root, testChange); err != nil {
		t.Fatal(err)
	}
	e.publishComment(e.comment(root))
	e.publishComment(e.comment(child))
	if e.eventsOn(aTree.ID, root) != 1 || e.eventsOn(aTree.ID, child) != 1 {
		t.Fatal("A does not receive its tree again after the exclusion was removed")
	}
}

// A batch that was running when its tree was excluded and then failed does
// not send the excluded tree's events again.
func TestFailedBatchDoesNotResendAnExcludedTree(t *testing.T) {
	e, d, runs := newDispatchEnv(t)
	root := e.issue("root")
	child := e.issue("child", testutil.Cols{"parent_issue_id": root})
	sibling := e.issue("sibling", testutil.Cols{"parent_issue_id": root})
	aTree := e.subscribe(e.agentA, ScopeIssueTree, root)

	e.publishComment(e.comment(child))
	e.publishComment(e.comment(sibling))
	e.age(aTree.ID)
	e.tick(d)
	if len(runs.calls) != 1 {
		t.Fatalf("runs = %d, want 1", len(runs.calls))
	}
	first := runs.calls[0].task

	// Excluded while the batch runs: its events are already consumed.
	e.exclude(aTree, child)
	if e.eventsOn(aTree.ID, child) != 1 {
		t.Fatal("the running batch's event was dropped before the batch ended")
	}

	e.setTask(first, "failed")
	e.tick(d)
	if e.eventsOn(aTree.ID, child) != 0 {
		t.Fatal("the failed batch handed the excluded tree's event back")
	}
	if len(runs.calls) != 2 {
		t.Fatalf("runs = %d, want the rest of the batch sent again", len(runs.calls))
	}
	for _, ev := range e.events(aTree.ID) {
		if ev.IssueID != sibling || ev.ConsumedTaskID == nil || *ev.ConsumedTaskID != runs.calls[1].task {
			t.Fatalf("event after the retry = %+v, want only the sibling's, in the second batch", ev)
		}
	}

	// An event on the excluded tree that still lands (a replica whose
	// subscription cache predates the exclusion) is dropped at dispatch.
	e.setTask(runs.calls[1].task, "completed")
	e.tick(d)
	e.fx.Exec(t, `INSERT INTO router_event (workspace_id, subscription_id, agent_id, event_key, kind, issue_id, source, occurred_at, created_at)
		VALUES ($1, $2, $3, 'stray-' || gen_random_uuid(), 'comment_created', $4, 'bus', now(), now() - interval '2 hours')`,
		e.ws, aTree.ID, e.agentA, child)
	e.tick(d)
	if len(runs.calls) != 2 || e.eventsOn(aTree.ID, child) != 0 {
		t.Fatalf("runs = %d, child events = %d: the stray event on the excluded tree was dispatched or kept", len(runs.calls), e.eventsOn(aTree.ID, child))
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

// runsOf returns the notes of the runs of agent from index from on.
func runsOf(runs *fakeRuns, agent string, from int) []fakeRun {
	var out []fakeRun
	for _, r := range runs.calls[from:] {
		if r.agent == agent {
			out = append(out, r)
		}
	}
	return out
}

func mustContain(t *testing.T, note string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(note, w) {
			t.Fatalf("batch lacks %q:\n%s", w, note)
		}
	}
}

// overlapEnv is two Super Agents of different agents sharing a tree: A
// follows the tree, B the project, both bound to a chat. C is a plain
// subscription of a third agent on the same project, without a chat.
type overlapEnv struct {
	*env
	d                    *Dispatcher
	runs                 *fakeRuns
	project, root, child string
	aTree, bProject, cP  Subscription
	agentC               string
}

func newOverlapEnv(t *testing.T, projectCols ...testutil.Cols) *overlapEnv {
	e, d, runs := newDispatchEnv(t)
	d.Chat = true
	project := e.fx.Project(t, "router project", projectCols...)
	board := e.issue("board", testutil.Cols{"project_id": project})
	root := e.issue("root", testutil.Cols{"project_id": project})
	child := e.issue("child", testutil.Cols{"project_id": project, "parent_issue_id": root})
	o := &overlapEnv{env: e, d: d, runs: runs, project: project, root: root, child: child}
	o.agentC = e.fx.Agent(t, "router-c", e.runtimeOf(e.agentA))
	o.aTree = e.subscribe(e.agentA, ScopeIssueTree, root)
	o.bProject = e.subscribe(e.agentB, ScopeProject, project)
	o.cP = e.subscribe(o.agentC, ScopeProject, project)
	for _, sub := range []Subscription{o.bProject, o.cP} {
		if _, err := e.store.Update(e.ctx, e.ws, sub.ID, UpdateParams{AnchorIssueID: &board, Change: testChange}); err != nil {
			t.Fatal(err)
		}
	}
	e.bindChat(o.aTree)
	e.bindChat(o.bProject)
	return o
}

// round publishes a comment on the child, sends every due batch and
// completes its runs; it returns the runs it started.
func (o *overlapEnv) round() []fakeRun {
	o.t.Helper()
	from := len(o.runs.calls)
	o.publishComment(o.comment(o.child))
	for _, sub := range []Subscription{o.aTree, o.bProject, o.cP} {
		o.age(sub.ID)
	}
	o.tick(o.d)
	started := o.runs.calls[from:]
	for _, r := range started {
		o.setTask(r.task, "completed")
	}
	o.tick(o.d)
	return started
}

func TestBatchesMarkOverlapsUntilOneSideExcludes(t *testing.T) {
	o := newOverlapEnv(t)
	e := o.env
	for _, c := range e.covering(o.child, e.user) {
		want := c.SubscriptionID != o.cP.ID
		if !c.Effective || c.Overlap != want {
			t.Fatalf("covering = %+v, want all delivering and an overlap only between the two Super Agents", c)
		}
	}

	o.round()
	key := e.identifier(o.child)
	for _, own := range []Subscription{o.aTree, o.bProject} {
		other := o.bProject
		if own.ID == o.bProject.ID {
			other = o.aTree
		}
		got := runsOf(o.runs, own.AgentID, 0)
		if len(got) != 1 {
			t.Fatalf("%s's runs = %d, want 1", own.AgentID, len(got))
		}
		mustContain(t, got[0].note,
			"Overlap with other Super Agents",
			"- "+key+": also ",
			"subscription "+other.ID,
			"multica router exclude add "+own.ID+" --issue <KEY>",
			"multica router exclude request <its subscription> --from "+own.ID,
			"多个 Super Agent 的范围重叠",
		)
		if strings.Contains(got[0].note, o.cP.ID) {
			t.Fatalf("a subscription without a chat is named as an overlap:\n%s", got[0].note)
		}
	}
	// The plain subscription receives the issue, unmarked.
	if c := runsOf(o.runs, o.agentC, 0); len(c) != 1 || strings.Contains(c[0].note, "Overlap with other Super Agents") {
		t.Fatalf("the plain subscription's runs = %+v, want one without an overlap section", c)
	}

	// B leaves the tree to A; from then on only A receives it, unmarked.
	e.exclude(o.bProject, o.root)
	started := o.round()
	if len(runsOf(o.runs, e.agentB, len(o.runs.calls)-len(started))) != 0 {
		t.Fatal("B received the tree it excluded")
	}
	a := runsOf(o.runs, e.agentA, len(o.runs.calls)-len(started))
	if len(a) != 1 || strings.Contains(a[0].note, "Overlap with other Super Agents") {
		t.Fatalf("A's runs after B excluded = %+v, want one without an overlap section", a)
	}
	for _, c := range e.covering(o.child, e.user) {
		if c.Overlap {
			t.Fatalf("covering after the exclusion = %+v, want no overlap", c)
		}
	}
}

// ask files a request from from to target on issue.
func (o *overlapEnv) ask(target, from Subscription, issue string) error {
	o.t.Helper()
	_, err := o.store.RequestExclusion(o.ctx, target, from, AddExclusionParams{
		IssueID: issue, Identifier: o.identifier(issue), Reason: "A follows this tree", Change: testChange,
	})
	return err
}

// deliver makes the pending requests and declines old enough to be due,
// runs one dispatch pass and returns the runs it started.
func (o *overlapEnv) deliver() []fakeRun {
	o.t.Helper()
	o.fx.Exec(o.t, `UPDATE router_exclusion_request
		SET created_at = created_at - interval '2 hours', declined_at = declined_at - interval '2 hours'
		WHERE workspace_id = $1`, o.ws)
	from := len(o.runs.calls)
	o.tick(o.d)
	return o.runs.calls[from:]
}

func (o *overlapEnv) complete(runs []fakeRun) {
	o.t.Helper()
	for _, r := range runs {
		o.setTask(r.task, "completed")
	}
	o.tick(o.d)
}

// A Super Agent that decides the other side should drop the tree asks it.
// The request reaches the other chat in a batch of its own after both sides
// already took the events and nothing else happens on the tree; a decline
// comes back the same way, and the asking side then drops the tree itself.
func TestOverlapRequestLetsTheOtherSideDropTheTree(t *testing.T) {
	o := newOverlapEnv(t)
	e := o.env
	rootKey := e.identifier(o.root)
	// Only between two Super Agents that both receive the issue now.
	if err := o.ask(o.cP, o.aTree, o.root); !errors.Is(err, ErrInvalid) {
		t.Fatalf("asking a subscription without a chat: err = %v, want ErrInvalid", err)
	}
	if err := o.ask(o.aTree, o.aTree, o.root); !errors.Is(err, ErrInvalid) {
		t.Fatalf("asking the same agent: err = %v, want ErrInvalid", err)
	}

	// Both sides took the comment's batch; then A asks, and no event follows.
	o.round()
	if err := o.ask(o.bProject, o.aTree, o.root); err != nil {
		t.Fatal(err)
	}
	got := o.deliver()
	if len(got) != 1 || got[0].agent != e.agentB {
		t.Fatalf("runs = %+v, want one for B carrying the request", got)
	}
	mustContain(t, got[0].note,
		"none: this batch brings exclusion requests from other Super Agents only",
		"Exclusion requests from other Super Agents",
		"asks you to drop "+rootKey+" and its sub-issues",
		`"A follows this tree"`,
		"multica router exclude add "+o.bProject.ID+" --issue "+rootKey,
		"multica router exclude decline "+o.bProject.ID+" --issue "+rootKey+" --from "+o.aTree.ID,
	)
	// A failed turn hands the request back; it goes out once more.
	e.setTask(got[0].task, "failed")
	if again := o.deliver(); len(again) != 1 || !strings.Contains(again[0].note, "asks you to drop "+rootKey) {
		t.Fatalf("after the failed turn: runs = %+v", again)
	} else {
		o.complete(again)
	}
	if more := o.deliver(); len(more) != 0 {
		t.Fatalf("a delivered request went out again: %+v", more)
	}

	// B declines: the decline reaches A's chat on its own, once.
	if _, err := e.store.DeclineExclusionRequest(e.ctx, o.bProject, o.child, ""); !errors.Is(err, ErrExclusionRequestNotFound) {
		t.Fatalf("declining a request never made: err = %v", err)
	}
	if _, err := e.store.DeclineExclusionRequest(e.ctx, o.bProject, o.root, o.aTree.ID); err != nil {
		t.Fatal(err)
	}
	got = o.deliver()
	if len(got) != 1 || got[0].agent != e.agentA {
		t.Fatalf("runs = %+v, want one for A carrying the decline", got)
	}
	mustContain(t, got[0].note, "declined your request that it drop "+rootKey,
		"`multica router exclude add "+o.aTree.ID+" --issue "+rootKey+" --reason")
	o.complete(got)
	if more := o.deliver(); len(more) != 0 {
		t.Fatalf("a delivered decline went out again: %+v", more)
	}

	// Batches on the tree keep showing where the request stands.
	started := o.round()
	from := len(o.runs.calls) - len(started)
	mustContain(t, runsOf(o.runs, e.agentA, from)[0].note,
		"it declined your request that it drop "+rootKey+", so drop it here: `multica router exclude add "+o.aTree.ID+" --issue "+rootKey+"`")
	mustContain(t, runsOf(o.runs, e.agentB, from)[0].note, "you declined its request that you drop "+rootKey)

	// Asked again, B drops the tree from its own subscription: the request
	// is settled and A keeps receiving the tree.
	if err := o.ask(o.bProject, o.aTree, o.root); err != nil {
		t.Fatal(err)
	}
	e.exclude(o.bProject, o.root)
	var left int
	if err := pool.QueryRow(e.ctx, `SELECT count(*) FROM router_exclusion_request WHERE subscription_id = $1`, o.bProject.ID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("requests left after B excluded the tree = %d (%v), want 0", left, err)
	}
	if more := o.deliver(); len(more) != 0 {
		t.Fatalf("a settled request was delivered: %+v", more)
	}
	started = o.round()
	from = len(o.runs.calls) - len(started)
	if len(runsOf(o.runs, e.agentB, from)) != 0 || len(runsOf(o.runs, e.agentA, from)) != 1 {
		t.Fatalf("runs after B excluded = %+v, want A only", started)
	}
	if err := o.ask(o.bProject, o.aTree, o.root); !errors.Is(err, ErrInvalid) {
		t.Fatalf("asking after the overlap is settled: err = %v, want ErrInvalid", err)
	}
}

// Two Super Agents asking a third about the same tree are kept apart: the
// third sees both, and declining one answers only that one.
func TestThreeSuperAgentsAskTheSameSideSeparately(t *testing.T) {
	o := newOverlapEnv(t)
	e := o.env
	e.bindChat(o.cP)
	rootKey := e.identifier(o.root)
	o.round()
	for _, from := range []Subscription{o.aTree, o.bProject} {
		if err := o.ask(o.cP, from, o.root); err != nil {
			t.Fatal(err)
		}
	}
	got := o.deliver()
	if len(got) != 1 || got[0].agent != o.agentC {
		t.Fatalf("runs = %+v, want one for C", got)
	}
	for _, from := range []Subscription{o.aTree, o.bProject} {
		mustContain(t, got[0].note, "multica router exclude decline "+o.cP.ID+" --issue "+rootKey+" --from "+from.ID)
	}
	o.complete(got)

	answered, err := e.store.DeclineExclusionRequest(e.ctx, o.cP, o.root, o.aTree.ID)
	if err != nil || len(answered) != 1 || answered[0].FromSubscriptionID != o.aTree.ID {
		t.Fatalf("declined = %+v (%v), want A's request only", answered, err)
	}
	got = o.deliver()
	if len(got) != 1 || got[0].agent != e.agentA {
		t.Fatalf("runs = %+v, want the decline for A only", got)
	}
	var pending int
	if err := pool.QueryRow(e.ctx, `SELECT count(*) FROM router_exclusion_request
		WHERE subscription_id = $1 AND from_subscription_id = $2 AND declined_at IS NULL`, o.cP.ID, o.bProject.ID).Scan(&pending); err != nil || pending != 1 {
		t.Fatalf("B's request = %d open (%v), want still open", pending, err)
	}
}

// A request on a root the asked side can no longer see offers only what it
// can run on that exact request: declining it by id.
func TestRequestOnAHiddenRootOffersOnlyTheDecline(t *testing.T) {
	o := newOverlapEnv(t)
	e := o.env
	o.round()
	if err := o.ask(o.bProject, o.aTree, o.root); err != nil {
		t.Fatal(err)
	}
	e.fx.Exec(t, `UPDATE project SET visibility = 'private' WHERE id = $1`, o.project)
	got := o.deliver()
	if len(got) != 1 || got[0].agent != e.agentB {
		t.Fatalf("runs = %+v, want one for B", got)
	}
	mustContain(t, got[0].note, "which you cannot see",
		"multica router exclude decline "+o.bProject.ID+" --issue "+o.root+" --from "+o.aTree.ID)
	if strings.Contains(got[0].note, "multica router exclude add "+o.bProject.ID) {
		t.Fatalf("the batch offers an action on another tree:\n%s", got[0].note)
	}
	if _, err := e.store.DeclineExclusionRequest(e.ctx, o.bProject, o.root, o.aTree.ID); err != nil {
		t.Fatalf("the offered decline fails: %v", err)
	}
	// A new request the asked side could not act on is refused.
	if err := o.ask(o.bProject, o.aTree, o.root); !errors.Is(err, ErrInvalid) {
		t.Fatalf("asking on a root the other side cannot see: err = %v, want ErrInvalid", err)
	}
}

// Shadow holds captured before a tree was excluded stay out of the batch.
func TestBatchLeavesOutHoldsOnAnExcludedTree(t *testing.T) {
	e, d, runs := newDispatchEnv(t)
	d.Chat, d.HoldShadow = true, true
	root := e.issue("router root")
	child := e.issue("router child", testutil.Cols{"parent_issue_id": root})
	sibling := e.issue("router sibling", testutil.Cols{"parent_issue_id": root})
	sub := e.subscribe(e.agentA, ScopeIssueTree, root)
	e.bindChat(sub)
	e.shadowHold()
	e.writeInbox(inboxWrite{recipient: e.user, issue: child, typ: "mentioned", actorType: "agent", actorID: e.agentB})
	if len(e.holds()) != 1 {
		t.Fatalf("holds = %+v, want the child's", e.holds())
	}
	e.exclude(sub, child)
	e.publishComment(e.comment(sibling))
	e.age(sub.ID)
	e.tick(d)
	if len(runs.calls) != 1 || strings.Contains(runs.calls[0].note, "Hold preview") {
		t.Fatalf("runs = %d, want one batch without the excluded child's hold:\n%v", len(runs.calls), runs.calls)
	}
}

// An exclusion whose issue was deleted keeps no name and no reason: who may
// have seen the issue can no longer be told.
func TestExclusionOfADeletedIssueHidesItsReason(t *testing.T) {
	e := newEnv(t)
	root := e.issue("root")
	gone := e.issue("gone", testutil.Cols{"parent_issue_id": root})
	sub := e.subscribe(e.agentA, ScopeIssueTree, root)
	e.exclude(sub, gone)
	e.fx.Exec(t, `DELETE FROM issue WHERE id = $1`, gone)
	list, err := e.store.ListExclusions(e.ctx, e.ws, sub.ID, nil)
	if err != nil || len(list) != 1 || list[0].IssueID != gone || list[0].Identifier != "" || list[0].Title != "" || list[0].Reason != "" {
		t.Fatalf("exclusions after the issue was deleted = %+v (%v)", list, err)
	}
}

// What the batch, the exclusion list and the audit trail name follows what
// the reader may see of a private project.
func TestOverlapAndExclusionsHidePrivateProjects(t *testing.T) {
	o := newOverlapEnv(t)
	e := o.env
	// A second tree of A, rooted in a private project nobody here is a
	// member of; its child is in the shared project, so B receives it too.
	secret := e.fx.Project(t, "secret project", testutil.Cols{"visibility": "private"})
	hiddenRoot := e.issue("hidden root", testutil.Cols{"project_id": secret})
	shared := e.issue("shared child", testutil.Cols{"project_id": o.project, "parent_issue_id": hiddenRoot})
	aHidden := e.subscribe(e.agentA, ScopeIssueTree, hiddenRoot)
	e.bindChat(aHidden)

	from := len(o.runs.calls)
	e.publishComment(e.comment(shared))
	e.age(aHidden.ID)
	e.age(o.bProject.ID)
	e.age(o.cP.ID)
	e.tick(o.d)
	b := runsOf(o.runs, e.agentB, from)
	if len(b) != 1 {
		t.Fatalf("B's runs = %d, want 1", len(b))
	}
	mustContain(t, b[0].note, "subscription "+aHidden.ID+" (issue tree), chat ")
	if strings.Contains(b[0].note, "hidden root") || strings.Contains(b[0].note, "secret project") {
		t.Fatalf("B's batch names the private tree:\n%s", b[0].note)
	}

	// The exclusion's name and reason are left out for a reader who cannot
	// see the issue; its creator sees them.
	e.exclude(aHidden, hiddenRoot)
	all, err := e.store.ListExclusions(e.ctx, e.ws, aHidden.ID, nil)
	if err != nil || len(all) != 1 || all[0].Identifier == "" || all[0].Reason == "" {
		t.Fatalf("exclusions for a reader who sees everything = %+v (%v)", all, err)
	}
	hidden, err := e.store.ListExclusions(e.ctx, e.ws, aHidden.ID, []string{secret})
	if err != nil || len(hidden) != 1 || hidden[0].Identifier != "" || hidden[0].Title != "" || hidden[0].Reason != "" {
		t.Fatalf("exclusions for a reader outside the private project = %+v (%v)", hidden, err)
	}
}
