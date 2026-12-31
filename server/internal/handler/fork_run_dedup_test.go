// Added by the mouse9527/multica fork: one run per operation (M-280).

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/internal/service"
	"github.com/multica-ai/multica/server/internal/testutil"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// forkDedupAgent returns the workspace agent with a runtime that the other
// task tests use; every fixture below lives on its own issue.
func forkDedupAgent(t *testing.T) (agentID, runtimeID string) {
	t.Helper()
	dbfx.QueryRow(t,
		`SELECT id, runtime_id FROM agent WHERE workspace_id = $1 AND runtime_id IS NOT NULL AND archived_at IS NULL ORDER BY created_at LIMIT 1`,
		testWorkspaceID).Scan(&agentID, &runtimeID)
	return agentID, runtimeID
}

// forkDedupIssue is an issue assigned to agentID whose tasks, including the
// ones the code under test enqueues, are removed after the test.
func forkDedupIssue(t *testing.T, title, status, agentID string) string {
	t.Helper()
	issueID := dbfx.Issue(t, title, testutil.Cols{
		"status":        status,
		"assignee_type": "agent",
		"assignee_id":   agentID,
	})
	dbfx.Cleanup(t, testutil.DeleteTasksWhere(`issue_id = $1`), issueID)
	dbfx.Cleanup(t, `DELETE FROM activity_log WHERE issue_id = $1`, issueID)
	return issueID
}

// forkDedupRun is a running assignment run of agentID bound to step, created
// and claimed at the given SQL times.
func forkDedupRun(t *testing.T, agentID, runtimeID, issueID, step, createdAt, dispatchedAt string) string {
	t.Helper()
	return dbfx.Task(t, agentID, testutil.Cols{
		"runtime_id":            runtimeID,
		"issue_id":              issueID,
		"status":                "running",
		"trigger_evidence_kind": "issue_assignment",
		"workflow_step":         step,
		"created_at":            testutil.Raw(createdAt),
		"dispatched_at":         testutil.Raw(dispatchedAt),
		"started_at":            testutil.Raw(dispatchedAt),
	})
}

// forkDedupCommentRun is the queued run a top-level comment created at
// createdAt (a SQL expression) earned for agentID.
func forkDedupCommentRun(t *testing.T, agentID, runtimeID, issueID, createdAt string) string {
	t.Helper()
	commentID := dbfx.Comment(t, issueID, "please take it from here", testutil.Cols{
		"created_at": testutil.Raw(createdAt),
		"updated_at": testutil.Raw(createdAt),
	})
	return dbfx.Task(t, agentID, testutil.Cols{
		"runtime_id":              runtimeID,
		"issue_id":                issueID,
		"status":                  "queued",
		"trigger_comment_id":      commentID,
		"trigger_evidence_kind":   "comment",
		"trigger_evidence_ref_id": commentID,
		"created_at":              testutil.Raw(createdAt),
	})
}

func forkDedupTaskState(t *testing.T, taskID string) (status, failureReason string) {
	t.Helper()
	dbfx.QueryRow(t,
		`SELECT status, COALESCE(failure_reason, '') FROM agent_task_queue WHERE id = $1`,
		taskID).Scan(&status, &failureReason)
	return status, failureReason
}

func forkDedupComplete(t *testing.T, taskID string) {
	t.Helper()
	if w := completeTaskViaHandler(t, taskID, "done"); w.Code != http.StatusOK {
		t.Fatalf("CompleteTask: expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

// forkDedupPostComment posts a member comment on issueID through the comment
// trigger path and returns its id.
func forkDedupPostComment(t *testing.T, issueID string) string {
	t.Helper()
	ctx := context.Background()
	commentID := dbfx.Comment(t, issueID, "please take it from here")
	issue, err := testHandler.Queries.GetIssue(ctx, parseUUID(issueID))
	if err != nil {
		t.Fatalf("load issue: %v", err)
	}
	comment, err := testHandler.Queries.GetComment(ctx, parseUUID(commentID))
	if err != nil {
		t.Fatalf("load comment: %v", err)
	}
	testHandler.triggerTasksForComment(ctx, issue, comment, nil, "member", testUserID, testUserID, nil, commentSteerRequest{})
	return commentID
}

// forkDedupHandoff dispatches a workflow handoff run for the issue's agent
// assignee, as UpdateIssue does after moving it into a handing-off step.
func forkDedupHandoff(t *testing.T, issueID string) {
	t.Helper()
	ctx := context.Background()
	issue, err := testHandler.Queries.GetIssue(ctx, parseUUID(issueID))
	if err != nil {
		t.Fatalf("load issue: %v", err)
	}
	testHandler.dispatchIssueRun(ctx, issue, service.IssueRunTrigger{
		IssueID:         issue.ID,
		AgentID:         issue.AssigneeID,
		AssigneeType:    "agent",
		WorkflowHandoff: true,
	}, "member", testUserID, service.RunActor{UserID: parseUUID(testUserID)}, "")
}

// Scenario 2: the issue moves into the agent's step (its run is claimed at
// once) and a comment for the agent lands a second later. The comment's run
// supersedes the just-claimed one, so one run remains and its claim comes
// after both inputs.
func TestForkRunDedup_CommentRightAfterClaimSupersedesRun(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, runtimeID := forkDedupAgent(t)
	issueID := forkDedupIssue(t, "run dedup: comment after claim", "in_review", agentID)

	first := forkDedupRun(t, agentID, runtimeID, issueID, "in_review", "now() - interval '2 seconds'", "now() - interval '1 second'")
	commentID := forkDedupPostComment(t, issueID)

	if status, reason := forkDedupTaskState(t, first); status != "cancelled" || reason != service.ForkSupersedeFailureReason {
		t.Fatalf("just-claimed run: got status %q reason %q, want cancelled %q", status, reason, service.ForkSupersedeFailureReason)
	}
	if n := dbfx.Count(t,
		`SELECT count(*) FROM agent_task_queue WHERE issue_id = $1 AND agent_id = $2 AND status IN ('queued', 'dispatched', 'running')`,
		issueID, agentID); n != 1 {
		t.Fatalf("expected exactly one live run, got %d", n)
	}
	if n := dbfx.Count(t,
		`SELECT count(*) FROM agent_task_queue WHERE issue_id = $1 AND agent_id = $2 AND status = 'queued' AND trigger_comment_id = $3`,
		issueID, agentID, commentID); n != 1 {
		t.Fatalf("expected the comment's run to be queued, got %d", n)
	}
}

// A run claimed before the grace window may already be reading: the comment's
// run follows it, as upstream.
func TestForkRunDedup_LaterCommentLeavesRun(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, runtimeID := forkDedupAgent(t)
	issueID := forkDedupIssue(t, "run dedup: later comment", "in_review", agentID)

	first := forkDedupRun(t, agentID, runtimeID, issueID, "in_review", "now() - interval '6 seconds'", "now() - interval '5 seconds'")
	forkDedupPostComment(t, issueID)

	if status, _ := forkDedupTaskState(t, first); status != "running" {
		t.Fatalf("run claimed 5s before the comment: got status %q, want running", status)
	}
	if n := queuedTaskCountForAgentIssue(t, issueID, agentID); n != 1 {
		t.Fatalf("expected the comment's run to be queued, got %d", n)
	}
}

// A comment supersedes only its own agent's run on its own issue.
func TestForkRunDedup_CommentLeavesOtherAgentsAndIssues(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, runtimeID := forkDedupAgent(t)
	otherRuntime := dbfx.Runtime(t, "run dedup other runtime")
	otherAgent := dbfx.Agent(t, "run dedup other agent", otherRuntime)
	issueID := forkDedupIssue(t, "run dedup: comment isolation", "in_review", agentID)
	otherIssueID := forkDedupIssue(t, "run dedup: comment isolation, other issue", "in_review", agentID)

	otherAgentRun := forkDedupRun(t, otherAgent, otherRuntime, issueID, "in_review", "now() - interval '2 seconds'", "now() - interval '1 second'")
	otherIssueRun := forkDedupRun(t, agentID, runtimeID, otherIssueID, "in_review", "now() - interval '2 seconds'", "now() - interval '1 second'")
	forkDedupPostComment(t, issueID)

	for name, id := range map[string]string{"other agent": otherAgentRun, "other issue": otherIssueRun} {
		if status, _ := forkDedupTaskState(t, id); status != "running" {
			t.Errorf("%s: got status %q, want running", name, status)
		}
	}
}

// With the flag off a comment leaves the just-claimed run alone, as upstream.
func TestForkRunDedup_FlagOffCommentKeepsRun(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, false)
	agentID, runtimeID := forkDedupAgent(t)
	issueID := forkDedupIssue(t, "run dedup: flag off, comment", "in_review", agentID)

	first := forkDedupRun(t, agentID, runtimeID, issueID, "in_review", "now() - interval '2 seconds'", "now() - interval '1 second'")
	forkDedupPostComment(t, issueID)

	if status, _ := forkDedupTaskState(t, first); status != "running" {
		t.Fatalf("flag off: got status %q, want running", status)
	}
}

// A comment that was already on the issue when the run was claimed reached
// it through the claim: its queued run is folded when the run completes.
func TestForkRunDedup_CommentBeforeClaimFoldsIntoRun(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, runtimeID := forkDedupAgent(t)
	issueID := forkDedupIssue(t, "run dedup: comment before claim", "in_review", agentID)

	// Queued at -60s, claimed at -50s; the comment came at -55s.
	first := forkDedupRun(t, agentID, runtimeID, issueID, "in_review", "now() - interval '60 seconds'", "now() - interval '50 seconds'")
	second := forkDedupCommentRun(t, agentID, runtimeID, issueID, "now() - interval '55 seconds'")

	forkDedupComplete(t, first)

	if status, reason := forkDedupTaskState(t, second); status != "cancelled" || reason != service.ForkFoldFailureReason {
		t.Fatalf("comment run: got status %q reason %q, want cancelled %q", status, reason, service.ForkFoldFailureReason)
	}
	if n := pendingTaskCountForAgentIssue(t, issueID, agentID); n != 0 {
		t.Fatalf("expected no pending run after the fold, got %d", n)
	}
}

// Both runs come from one earlier run, which mentioned the agent and handed the
// issue to it, so they work on one request. The folded run is cancelled after
// the other completed, but must not make the request look aborted: its result
// would then reach nobody.
func TestForkRunDedup_FoldKeepsTheRequestResult(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, runtimeID := forkDedupAgent(t)
	issueID := forkDedupIssue(t, "run dedup: fold keeps the result", "in_review", agentID)

	source := forkDedupRun(t, agentID, runtimeID, issueID, "in_progress", "now() - interval '120 seconds'", "now() - interval '110 seconds'")
	dbfx.Exec(t, `UPDATE agent_task_queue SET status = 'completed', completed_at = now() - interval '52 seconds' WHERE id = $1`, source)
	first := forkDedupRun(t, agentID, runtimeID, issueID, "in_review", "now() - interval '60 seconds'", "now() - interval '50 seconds'")
	second := forkDedupCommentRun(t, agentID, runtimeID, issueID, "now() - interval '55 seconds'")
	dbfx.Exec(t, `UPDATE agent_task_queue SET delegated_from_task_id = $1 WHERE id = ANY($2::uuid[])`, source, []string{first, second})
	resultID := dbfx.Comment(t, issueID, "the result", testutil.Cols{
		"author_type":    "agent",
		"author_id":      agentID,
		"source_task_id": first,
		"created_at":     testutil.Raw("now() - interval '10 seconds'"),
	})

	forkDedupComplete(t, first)
	if status, reason := forkDedupTaskState(t, second); status != "cancelled" || reason != service.ForkFoldFailureReason {
		t.Fatalf("comment run: got status %q reason %q, want cancelled %q", status, reason, service.ForkFoldFailureReason)
	}

	ctx := context.Background()
	result, err := testHandler.Queries.GetComment(ctx, parseUUID(resultID))
	if err != nil {
		t.Fatalf("load result: %v", err)
	}
	report := db.IssuePendingReport{
		IssueID: result.IssueID, CommentID: result.ID, WorkspaceID: result.WorkspaceID,
		RequestTaskID: parseUUID(source), CreatedAt: result.CreatedAt,
	}
	runs, err := service.LoadRequestRuns(ctx, testHandler.Queries, result.IssueID, parseUUID(second), []db.IssuePendingReport{report})
	if err != nil {
		t.Fatalf("load request runs: %v", err)
	}
	if got := runs.Request(parseUUID(second)); got != parseUUID(source) {
		t.Fatalf("the folded run belongs to request %s, want %s", uuidToString(got), source)
	}
	progress, err := runs.Progress(ctx, report)
	if err != nil {
		t.Fatalf("request progress: %v", err)
	}
	if progress != service.RequestFinished {
		t.Fatalf("request progress after the fold = %d, want finished (%d)", progress, service.RequestFinished)
	}
}

// forkDedupObligation records that agentID still owes an answer to taskID's
// trigger comment, accepted at inputAt (a SQL expression), as upstream's
// comment delivery does before it queues the comment's run.
func forkDedupObligation(t *testing.T, taskID, inputAt string) {
	t.Helper()
	dbfx.Exec(t, `
		INSERT INTO comment_delivery_obligation (
			workspace_id, issue_id, comment_id, agent_id, comment_revision,
			comment_content, input_updated_at, actor_type, actor_id, next_attempt_at)
		SELECT c.workspace_id, c.issue_id, c.id, t.agent_id, c.revision, c.content, `+inputAt+`,
		       'member', c.author_id, now() + interval '1 hour'
		FROM agent_task_queue t JOIN comment c ON c.id = t.trigger_comment_id
		WHERE t.id = $1
	`, taskID)
	dbfx.Cleanup(t, `DELETE FROM comment_delivery_obligation WHERE comment_id = (SELECT trigger_comment_id FROM agent_task_queue WHERE id = $1)`, taskID)
}

func forkDedupObligations(t *testing.T, taskID string) int {
	t.Helper()
	return dbfx.Count(t, `
		SELECT count(*) FROM comment_delivery_obligation o
		JOIN agent_task_queue t ON t.trigger_comment_id = o.comment_id AND t.agent_id = o.agent_id
		WHERE t.id = $1`, taskID)
}

// Folding a comment's run also settles what upstream still owes for the
// comment: its sweeper would otherwise find a cancelled run without a receipt
// and queue the comment again, undoing the fold (M-1009).
func TestForkRunDedup_FoldSettlesCommentObligation(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, runtimeID := forkDedupAgent(t)
	issueID := forkDedupIssue(t, "run dedup: fold settles obligation", "in_review", agentID)

	first := forkDedupRun(t, agentID, runtimeID, issueID, "in_review", "now() - interval '60 seconds'", "now() - interval '50 seconds'")
	second := forkDedupCommentRun(t, agentID, runtimeID, issueID, "now() - interval '55 seconds'")
	forkDedupObligation(t, second, "now() - interval '55 seconds'")

	forkDedupComplete(t, first)

	if status, reason := forkDedupTaskState(t, second); status != "cancelled" || reason != service.ForkFoldFailureReason {
		t.Fatalf("comment run: got status %q reason %q, want cancelled %q", status, reason, service.ForkFoldFailureReason)
	}
	if n := forkDedupObligations(t, second); n != 0 {
		t.Fatalf("the folded comment is still owed (%d obligations): the sweeper would queue it again", n)
	}
}

// A comment edited after the claim is input the run never read, even though the
// comment itself is older: its run and what is owed for it both stay (M-1009).
func TestForkRunDedup_CommentEditedAfterClaimKeepsItsRun(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, runtimeID := forkDedupAgent(t)
	issueID := forkDedupIssue(t, "run dedup: edited after claim", "in_review", agentID)

	first := forkDedupRun(t, agentID, runtimeID, issueID, "in_review", "now() - interval '60 seconds'", "now() - interval '50 seconds'")
	second := forkDedupCommentRun(t, agentID, runtimeID, issueID, "now() - interval '55 seconds'")
	forkDedupObligation(t, second, "now() - interval '40 seconds'")

	forkDedupComplete(t, first)

	if status, _ := forkDedupTaskState(t, second); status != "queued" {
		t.Fatalf("run of a comment edited after the claim: got status %q, want queued", status)
	}
	if n := forkDedupObligations(t, second); n != 1 {
		t.Fatalf("obligations for the edited comment = %d, want 1", n)
	}
}

// Review R1 regression: a comment posted one second after the claim may say
// something the run never read (it could have finished reading by then). Its
// run survives the completion, however short the gap.
func TestForkRunDedup_CommentAfterClaimKeepsItsRun(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, runtimeID := forkDedupAgent(t)
	issueID := forkDedupIssue(t, "run dedup: comment after claim", "in_review", agentID)

	first := forkDedupRun(t, agentID, runtimeID, issueID, "in_review", "now() - interval '60 seconds'", "now() - interval '59 seconds'")
	second := forkDedupCommentRun(t, agentID, runtimeID, issueID, "now() - interval '58 seconds'")

	forkDedupComplete(t, first)

	if status, _ := forkDedupTaskState(t, second); status != "queued" {
		t.Fatalf("run of a comment posted after the claim: got status %q, want queued", status)
	}
}

// The same holds for upstream's completion replay: a reply in the run's own
// thread, one second after its claim, is replayed and the replay is kept.
func TestForkRunDedup_ReplayOfCommentAfterClaimIsKept(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, runtimeID := forkDedupAgent(t)
	issueID := forkDedupIssue(t, "run dedup: replay", "in_progress", agentID)

	trigger := dbfx.Comment(t, issueID, "initial request", testutil.Cols{
		"created_at": testutil.Raw("now() - interval '61 seconds'"),
	})
	first := dbfx.Task(t, agentID, testutil.Cols{
		"runtime_id":              runtimeID,
		"issue_id":                issueID,
		"status":                  "running",
		"trigger_comment_id":      trigger,
		"delivered_comment_ids":   testutil.Raw("ARRAY['" + trigger + "'::uuid]"),
		"trigger_evidence_kind":   "comment",
		"trigger_evidence_ref_id": trigger,
		"workflow_step":           "in_progress",
		"created_at":              testutil.Raw("now() - interval '60 seconds'"),
		"dispatched_at":           testutil.Raw("now() - interval '59 seconds'"),
		"started_at":              testutil.Raw("now() - interval '58 seconds'"),
	})
	dbfx.Comment(t, issueID, "and also this", testutil.Cols{
		"parent_id":  trigger,
		"created_at": testutil.Raw("now() - interval '58 seconds'"),
	})

	forkDedupComplete(t, first)

	if n := pendingTaskCountForAgentIssue(t, issueID, agentID); n != 1 {
		t.Fatalf("expected the replayed comment to keep its run, got %d pending runs", n)
	}
}

// A status change between the run's creation and its claim means the claim
// did not render the step the queued run was created under: it is kept.
func TestForkRunDedup_StatusChangeBeforeClaimKeepsRun(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, runtimeID := forkDedupAgent(t)
	issueID := forkDedupIssue(t, "run dedup: status change", "in_review", agentID)

	first := forkDedupRun(t, agentID, runtimeID, issueID, "todo", "now() - interval '60 seconds'", "now() - interval '50 seconds'")
	dbfx.Exec(t, `
		INSERT INTO activity_log (workspace_id, issue_id, actor_type, actor_id, action, details, created_at)
		VALUES ($1, $2, 'member', $3, 'status_changed', '{"from":"todo","to":"in_review"}'::jsonb, now() - interval '56 seconds')
	`, testWorkspaceID, issueID, testUserID)
	second := forkDedupCommentRun(t, agentID, runtimeID, issueID, "now() - interval '55 seconds'")

	forkDedupComplete(t, first)

	if status, _ := forkDedupTaskState(t, second); status != "queued" {
		t.Fatalf("run after a status change before the claim: got status %q, want queued", status)
	}
}

// The fold touches only the completed run's own agent and issue.
func TestForkRunDedup_FoldLeavesOtherAgentsAndIssues(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, runtimeID := forkDedupAgent(t)
	otherRuntime := dbfx.Runtime(t, "run dedup other runtime")
	otherAgent := dbfx.Agent(t, "run dedup other agent", otherRuntime)
	issueID := forkDedupIssue(t, "run dedup: fold isolation", "in_review", agentID)
	otherIssueID := forkDedupIssue(t, "run dedup: fold isolation, other issue", "in_review", agentID)

	first := forkDedupRun(t, agentID, runtimeID, issueID, "in_review", "now() - interval '60 seconds'", "now() - interval '50 seconds'")
	otherAgentRun := forkDedupCommentRun(t, otherAgent, otherRuntime, issueID, "now() - interval '55 seconds'")
	otherIssueRun := forkDedupCommentRun(t, agentID, runtimeID, otherIssueID, "now() - interval '55 seconds'")

	forkDedupComplete(t, first)

	for name, id := range map[string]string{"other agent": otherAgentRun, "other issue": otherIssueRun} {
		if status, _ := forkDedupTaskState(t, id); status != "queued" {
			t.Errorf("%s: got status %q, want queued", name, status)
		}
	}
}

// With the flag off nothing is folded, as upstream.
func TestForkRunDedup_FlagOffFoldsNothing(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, false)
	agentID, runtimeID := forkDedupAgent(t)
	issueID := forkDedupIssue(t, "run dedup: flag off, fold", "in_review", agentID)

	first := forkDedupRun(t, agentID, runtimeID, issueID, "in_review", "now() - interval '60 seconds'", "now() - interval '50 seconds'")
	second := forkDedupCommentRun(t, agentID, runtimeID, issueID, "now() - interval '55 seconds'")

	forkDedupComplete(t, first)

	if status, _ := forkDedupTaskState(t, second); status != "queued" {
		t.Fatalf("flag off: got status %q, want queued", status)
	}
}

// Scenario 1: the issue is assigned to the agent (its run is claimed at once,
// bound to the current step) and a second later moved into a step that hands
// it to the same agent. The handoff's run replaces the first one.
func TestForkRunDedup_HandoffSupersedesJustClaimedRun(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, runtimeID := forkDedupAgent(t)
	issueID := forkDedupIssue(t, "run dedup: handoff", "in_review", agentID)

	first := forkDedupRun(t, agentID, runtimeID, issueID, "todo", "now() - interval '2 seconds'", "now() - interval '1 second'")
	forkDedupHandoff(t, issueID)

	if status, reason := forkDedupTaskState(t, first); status != "cancelled" || reason != service.ForkSupersedeFailureReason {
		t.Fatalf("first run: got status %q reason %q, want cancelled %q", status, reason, service.ForkSupersedeFailureReason)
	}
	if n := dbfx.Count(t,
		`SELECT count(*) FROM agent_task_queue WHERE issue_id = $1 AND agent_id = $2 AND status IN ('queued', 'dispatched', 'running')`,
		issueID, agentID); n != 1 {
		t.Fatalf("expected exactly one live run, got %d", n)
	}
	if n := dbfx.Count(t,
		`SELECT count(*) FROM agent_task_queue WHERE issue_id = $1 AND agent_id = $2 AND status = 'queued' AND workflow_step = 'in_review'`,
		issueID, agentID); n != 1 {
		t.Fatalf("expected one queued run bound to the new step, got %d", n)
	}
}

// A run claimed before the grace window may already be working; the handoff's
// run follows it as before.
func TestForkRunDedup_HandoffLeavesWorkingRun(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, runtimeID := forkDedupAgent(t)
	issueID := forkDedupIssue(t, "run dedup: handoff, working run", "in_review", agentID)

	first := forkDedupRun(t, agentID, runtimeID, issueID, "todo", "now() - interval '60 seconds'", "now() - interval '59 seconds'")
	forkDedupHandoff(t, issueID)

	if status, _ := forkDedupTaskState(t, first); status != "running" {
		t.Fatalf("working run: got status %q, want running", status)
	}
}

// A handoff that finds the agent's assignment run still queued for the
// previous step moves it to the new step and coalesces into it instead of
// queuing a second run. Upstream does this itself since MUL-10597; the test
// stays to pin the one-run outcome with run dedup on.
func TestForkRunDedup_HandoffRebindsQueuedRun(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, runtimeID := forkDedupAgent(t)
	issueID := forkDedupIssue(t, "run dedup: handoff, queued run", "in_review", agentID)

	queued := dbfx.Task(t, agentID, testutil.Cols{
		"runtime_id":            runtimeID,
		"issue_id":              issueID,
		"status":                "queued",
		"trigger_evidence_kind": "issue_assignment",
		"workflow_step":         "todo",
	})
	forkDedupHandoff(t, issueID)

	var step string
	dbfx.QueryRow(t, `SELECT COALESCE(workflow_step, '') FROM agent_task_queue WHERE id = $1`, queued).Scan(&step)
	if step != "in_review" {
		t.Fatalf("queued run: got step %q, want in_review", step)
	}
	if n := pendingTaskCountForAgentIssue(t, issueID, agentID); n != 1 {
		t.Fatalf("expected the handoff to coalesce into the queued run, got %d pending runs", n)
	}
}

// M-898 regression: a run queued before another run's claim is rebound to the
// new step by a handoff that lands while that run works (MUL-10597), and is
// then the new step's only run. When the working run completes, the queued
// run is not folded into it: the working run never saw the new step.
func TestForkRunDedup_HandoffDuringRunKeepsReboundRun(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, runtimeID := forkDedupAgent(t)
	issueID := forkDedupIssue(t, "run dedup: handoff during run", "in_review", agentID)

	// Claimed before the grace window, so the handoff leaves it working.
	working := forkDedupRun(t, agentID, runtimeID, issueID, "todo", "now() - interval '60 seconds'", "now() - interval '59 seconds'")
	// Queued between the working run's creation and its claim.
	queued := dbfx.Task(t, agentID, testutil.Cols{
		"runtime_id":            runtimeID,
		"issue_id":              issueID,
		"status":                "queued",
		"trigger_evidence_kind": "issue_assignment",
		"workflow_step":         "todo",
		"created_at":            testutil.Raw("now() - interval '59.5 seconds'"),
	})
	forkDedupHandoff(t, issueID)

	var step string
	dbfx.QueryRow(t, `SELECT COALESCE(workflow_step, '') FROM agent_task_queue WHERE id = $1`, queued).Scan(&step)
	if step != "in_review" {
		t.Fatalf("queued run after the handoff: got step %q, want in_review", step)
	}

	forkDedupComplete(t, working)

	if status, reason := forkDedupTaskState(t, queued); status != "queued" {
		t.Fatalf("rebound run after the working run completed: got status %q reason %q, want queued", status, reason)
	}
}

// Review R2 regression: a legacy handoff note and a forced fresh session live
// on the run itself, not on the issue, so a replacement run would not carry
// them. A just-claimed run holding either is never superseded, by a comment or
// by a handoff.
func TestForkRunDedup_RunCarryingItsOwnInputIsNotSuperseded(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, runtimeID := forkDedupAgent(t)

	carriers := map[string]testutil.Cols{
		"handoff note":  {"handoff_note": "please review the migration first"},
		"fresh session": {"force_fresh_session": true},
	}
	triggers := map[string]func(t *testing.T, issueID string){
		"comment": func(t *testing.T, issueID string) { forkDedupPostComment(t, issueID) },
		"handoff": forkDedupHandoff,
	}
	for carrierName, carrier := range carriers {
		for triggerName, trigger := range triggers {
			t.Run(carrierName+"/"+triggerName, func(t *testing.T) {
				issueID := forkDedupIssue(t, "run dedup: "+carrierName+", "+triggerName, "in_review", agentID)
				cols := testutil.Cols{
					"runtime_id":            runtimeID,
					"issue_id":              issueID,
					"status":                "running",
					"trigger_evidence_kind": "issue_assignment",
					"workflow_step":         "todo",
					"created_at":            testutil.Raw("now() - interval '2 seconds'"),
					"dispatched_at":         testutil.Raw("now() - interval '1 second'"),
					"started_at":            testutil.Raw("now() - interval '1 second'"),
				}
				for k, v := range carrier {
					cols[k] = v
				}
				first := dbfx.Task(t, agentID, cols)

				trigger(t, issueID)

				if status, _ := forkDedupTaskState(t, first); status != "running" {
					t.Fatalf("run carrying a %s: got status %q, want running", carrierName, status)
				}
			})
		}
	}
}

// M-325 regression: the tests above hand dispatchIssueRun a trigger built by
// hand, so they passed while WillEnqueueRun never marked an agent handoff and
// the handoff path never ran in production. The tests below take every step
// through the real write paths (CreateComment, UpdateIssue) and simulate only
// the daemon's claim.

// forkDedupHandoffIssue is an unassigned todo issue in a project whose
// workflow hands in_review to agentID.
func forkDedupHandoffIssue(t *testing.T, title, agentID string) string {
	t.Helper()
	seedTestCatalog(t)
	wf := createTestWorkflow(t, "run dedup handoff "+workflowTestSuffix(), "todo", "in_review")
	projectID := createWorkflowTestProject(t, "run dedup handoff project")
	setProjectWorkflow(t, projectID, map[string]any{"workflow_id": wf.ID}).Want(http.StatusOK)
	setWorkflowHandoff(t, wf.ID, "in_review", handToAgent(agentID, "")).Want(http.StatusOK)
	issueID := dbfx.Issue(t, title, testutil.Cols{"project_id": projectID, "status": "todo"})
	dbfx.Cleanup(t, testutil.DeleteTasksWhere(`issue_id = $1`), issueID)
	dbfx.Cleanup(t, `DELETE FROM comment WHERE issue_id = $1`, issueID)
	dbfx.Cleanup(t, `DELETE FROM activity_log WHERE issue_id = $1`, issueID)
	return issueID
}

// forkDedupMention posts a member comment mentioning agentID through
// CreateComment.
func forkDedupMention(t *testing.T, issueID, agentID string) {
	t.Helper()
	w := httptest.NewRecorder()
	req := withURLParam(newRequest("POST", "/api/issues/"+issueID+"/comments", map[string]any{
		"content": "[@Agent](mention://agent/" + agentID + ") please take this",
	}), "id", issueID)
	testHandler.CreateComment(w, req)
	if w.Code != http.StatusCreated && w.Code != http.StatusOK {
		t.Fatalf("CreateComment: expected 200/201, got %d: %s", w.Code, w.Body.String())
	}
}

// forkDedupClaimQueuedRun claims agentID's only queued run on the issue as
// the daemon would have one second ago, and returns it.
func forkDedupClaimQueuedRun(t *testing.T, issueID, agentID string) string {
	t.Helper()
	if n := queuedTaskCountForAgentIssue(t, issueID, agentID); n != 1 {
		t.Fatalf("expected the first operation to queue one run, got %d", n)
	}
	var taskID string
	dbfx.QueryRow(t, `
		UPDATE agent_task_queue
		SET status = 'running', dispatched_at = now() - interval '1 second', started_at = now() - interval '1 second'
		WHERE issue_id = $1 AND agent_id = $2 AND status = 'queued'
		RETURNING id
	`, issueID, agentID).Scan(&taskID)
	return taskID
}

// forkDedupUpdateIssueScenarios are the two operations M-320 found still
// starting a second run: each queues one run of agentID bound to todo, which
// is claimed before the issue moves into in_review.
var forkDedupUpdateIssueScenarios = map[string]func(t *testing.T, issueID, agentID string){
	"mention then move": forkDedupMention,
	"assign then move": func(t *testing.T, issueID, agentID string) {
		t.Helper()
		updateIssueForTest(t, issueID, map[string]any{"assignee_type": "agent", "assignee_id": agentID}).Want(http.StatusOK)
	},
}

// forkDedupRunFirstThenHandoff runs a scenario, claims its run, then moves
// the issue into the agent's in_review step through UpdateIssue. Returns the
// claimed run.
func forkDedupRunFirstThenHandoff(t *testing.T, scenario func(t *testing.T, issueID, agentID string), issueID, agentID string) string {
	t.Helper()
	scenario(t, issueID, agentID)
	first := forkDedupClaimQueuedRun(t, issueID, agentID)
	updateIssueForTest(t, issueID, map[string]any{"status": "in_review"}).Want(http.StatusOK)
	if status, assigneeType, assigneeID := issueStatusAndAssignee(t, issueID); status != "in_review" || assigneeType != "agent" || assigneeID != agentID {
		t.Fatalf("handoff: issue is %q assigned to %s %s, want in_review assigned to agent %s", status, assigneeType, assigneeID, agentID)
	}
	return first
}

func TestForkRunDedup_UpdateIssueHandoffSupersedesJustClaimedRun(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	agentID, _ := forkDedupAgent(t)

	for name, scenario := range forkDedupUpdateIssueScenarios {
		t.Run(name, func(t *testing.T) {
			issueID := forkDedupHandoffIssue(t, "run dedup: "+name, agentID)
			first := forkDedupRunFirstThenHandoff(t, scenario, issueID, agentID)

			if status, reason := forkDedupTaskState(t, first); status != "cancelled" || reason != service.ForkSupersedeFailureReason {
				t.Fatalf("first run: got status %q reason %q, want cancelled %q", status, reason, service.ForkSupersedeFailureReason)
			}
			if n := dbfx.Count(t,
				`SELECT count(*) FROM agent_task_queue WHERE issue_id = $1 AND agent_id = $2 AND status IN ('queued', 'dispatched', 'running')`,
				issueID, agentID); n != 1 {
				t.Fatalf("expected exactly one live run, got %d", n)
			}
			if n := dbfx.Count(t,
				`SELECT count(*) FROM agent_task_queue WHERE issue_id = $1 AND agent_id = $2 AND status = 'queued' AND workflow_step = 'in_review'`,
				issueID, agentID); n != 1 {
				t.Fatalf("expected one queued run bound to in_review, got %d", n)
			}
		})
	}
}

// With the flag off both runs stay, as upstream.
func TestForkRunDedup_UpdateIssueHandoffFlagOffKeepsRun(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, false)
	agentID, _ := forkDedupAgent(t)

	for name, scenario := range forkDedupUpdateIssueScenarios {
		t.Run(name, func(t *testing.T) {
			issueID := forkDedupHandoffIssue(t, "run dedup: flag off, "+name, agentID)
			first := forkDedupRunFirstThenHandoff(t, scenario, issueID, agentID)

			if status, _ := forkDedupTaskState(t, first); status != "running" {
				t.Fatalf("flag off: first run got status %q, want running", status)
			}
			if n := dbfx.Count(t,
				`SELECT count(*) FROM agent_task_queue WHERE issue_id = $1 AND agent_id = $2 AND status = 'queued' AND workflow_step = 'in_review'`,
				issueID, agentID); n != 1 {
				t.Fatalf("flag off: expected the handoff to queue its own run, got %d", n)
			}
		})
	}
}

// A reply steered into a run that ends without reading it becomes the input of
// the agent's next run (upstream's HandOffMissedSteers, in the transaction
// that completes the run). It was posted after the claim, so the fold leaves
// that run alone.
func TestForkRunDedup_MissedSteerKeepsItsRun(t *testing.T) {
	withFeatureFlag(t, testHandler, featureflags.RunDedupV1, true)
	f, c := newMemberSteer(t, "pi")
	// A run the fold considers: claimed for its trigger comment a while ago.
	dbfx.Exec(t, `
		UPDATE agent_task_queue
		SET trigger_evidence_kind = 'comment', trigger_evidence_ref_id = trigger_comment_id,
		    created_at = now() - interval '6 seconds', dispatched_at = now() - interval '5 seconds'
		WHERE id = $1`, f.taskID)
	// The next run is queued before this one ends, so that the fold sees it.
	queued := dbfx.Task(t, f.agentID, testutil.Cols{
		"runtime_id":              f.runtimeID,
		"issue_id":                f.issueID,
		"status":                  "queued",
		"trigger_comment_id":      c.ID,
		"trigger_evidence_kind":   "comment",
		"trigger_evidence_ref_id": c.ID,
	})

	completeTaskViaDaemon(t, f.taskID)
	drainSteerHandOff(t, f.issueID)

	if status, reason := forkDedupTaskState(t, queued); status != "queued" {
		t.Fatalf("the missed reply's run is %s (%s), want queued", status, reason)
	}
	if n := runsCovering(t, f.agentID, c.ID); n != 1 {
		t.Fatalf("runs carrying the missed reply = %d, want 1", n)
	}
}
