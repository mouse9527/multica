-- Added by the mouse9527/multica fork: one run per operation (M-280).
-- The rules these queries encode are in server/internal/service/fork_run_dedup.go.

-- name: ForkListSupersededStepRuns :many
-- The agent's runs on the issue claimed within the grace window and bound to
-- a step the issue has just left. Left alone such a run works under the
-- previous step's brief and has its status changes refused. A run is only
-- superseded when everything it carries is on the issue for its replacement
-- to read: never one with a legacy handoff note or a forced fresh session,
-- which live on the run itself.
SELECT t.id FROM agent_task_queue t
WHERE t.issue_id = sqlc.arg(issue_id)
  AND t.agent_id = sqlc.arg(agent_id)
  AND t.status IN ('dispatched', 'running')
  AND t.dispatched_at >= now() - sqlc.arg(grace_seconds)::float8 * interval '1 second'
  AND t.workflow_step IS DISTINCT FROM sqlc.arg(status)::text
  AND t.chat_session_id IS NULL
  AND t.trigger_evidence_kind IN ('issue_assignment', 'comment')
  AND t.squad_id IS NULL
  AND NOT t.is_leader_task
  AND t.rerun_of_task_id IS NULL
  AND t.retry_of_task_id IS NULL
  AND t.handoff_note IS NULL
  AND NOT t.force_fresh_session
  AND COALESCE(t.context->>'wakeup_id', '') = ''
ORDER BY t.dispatched_at;

-- name: ForkListRunsSupersededByComment :many
-- The agent's runs on the issue that were claimed within the grace window
-- before the comment was posted, and whose reply belongs where the comment's
-- would: a run outside any comment thread (an assignment or handoff), or a run
-- in the comment's own thread. Their claims could not include the comment.
-- Runs carrying a legacy handoff note or a forced fresh session are excluded
-- for the same reason as in ForkListSupersededStepRuns.
SELECT t.id FROM agent_task_queue t
JOIN comment c ON c.id = sqlc.arg(comment_id)
WHERE t.issue_id = sqlc.arg(issue_id)
  AND t.agent_id = sqlc.arg(agent_id)
  AND c.issue_id = t.issue_id
  AND t.status IN ('dispatched', 'running')
  AND t.dispatched_at >= now() - sqlc.arg(grace_seconds)::float8 * interval '1 second'
  AND t.dispatched_at < c.created_at
  AND (t.comment_thread_id IS NULL OR t.comment_thread_id = comment_thread_root_id(c.id))
  AND t.trigger_comment_id IS DISTINCT FROM c.id
  AND t.chat_session_id IS NULL
  AND t.trigger_evidence_kind IN ('issue_assignment', 'comment')
  AND t.squad_id IS NULL
  AND NOT t.is_leader_task
  AND t.rerun_of_task_id IS NULL
  AND t.retry_of_task_id IS NULL
  AND t.handoff_note IS NULL
  AND NOT t.force_fresh_session
  AND COALESCE(t.context->>'wakeup_id', '') = ''
ORDER BY t.dispatched_at;

-- name: ForkLockCommentObligations :exec
-- Locks what the agent still owes on the issue (upstream's accepted comment
-- inputs, comment_delivery_obligation) before a fold touches its runs. Upstream
-- takes the obligation before the task everywhere, so the fold does too.
SELECT 1 FROM comment_delivery_obligation
WHERE agent_id = sqlc.arg(agent_id) AND issue_id = sqlc.arg(issue_id)
ORDER BY comment_id
FOR UPDATE;

-- name: ForkSettleFoldedCommentObligations :execrows
-- The folded runs' comments reached the run that completed, so nothing is owed
-- for them. Left in place, upstream's sweeper would see a cancelled run without
-- a receipt and queue the comment again.
DELETE FROM comment_delivery_obligation o
USING agent_task_queue t
WHERE t.id = ANY(sqlc.arg(folded_task_ids)::uuid[])
  AND o.issue_id = t.issue_id
  AND o.agent_id = t.agent_id
  AND (o.comment_id = t.trigger_comment_id OR o.comment_id = ANY(t.coalesced_comment_ids));

-- name: ForkFoldCoveredQueuedRuns :many
-- Cancels, as folded into the run that just completed, every queued run of the
-- same agent on the same issue whose every input provably reached that run:
--
--   * a comment input is in the run's delivered_comment_ids receipt, or already
--     existed when the run was claimed (and at most lead_seconds before it was
--     created), so the claim counted it in the run's comment delta or left the
--     run to scan for it. A comment posted after the claim never counts;
--   * an assignment input (a queued run without a trigger comment) was created
--     in that same window, before the claim;
--   * no status, assignee, title or description change landed between the
--     run's creation and its claim, so the claim rendered the step and issue
--     the queued run was created under;
--   * it is bound to no other workflow step or handoff revision than the
--     run's. A handoff after the claim rebinds an unclaimed run to the new
--     step and makes it that step's run (MUL-10597); it is not an input of
--     the run that completed;
--   * none of its comments was edited after the claim: the accepted input
--     (comment_delivery_obligation) is then newer than what the run read.
--
-- The checks run in the UPDATE itself, so a comment merged into the queued run
-- concurrently is re-checked against the row it lands on.
--
-- A folded run ends just before the run it is folded into. Notifications read
-- how a request went from its run that ended last (RequestRuns.Progress); a
-- cancelled run ending after the completed one would drop the request's result.
WITH done AS (
    SELECT t.id, t.issue_id, t.agent_id, t.squad_id, t.is_leader_task,
           t.created_at, t.dispatched_at, t.completed_at,
           COALESCE(t.delivered_comment_ids, '{}'::uuid[]) AS delivered_comment_ids,
           t.context->>'head_sha' AS head_sha,
           t.workflow_step,
           t.context->>'workflow_handoff_revision' AS handoff_revision,
           t.created_at - sqlc.arg(lead_seconds)::float8 * interval '1 second' AS window_start
    FROM agent_task_queue t
    WHERE t.id = sqlc.arg(completed_task_id)
      AND t.status = 'completed'
      AND t.issue_id IS NOT NULL
      AND t.dispatched_at IS NOT NULL
      AND t.chat_session_id IS NULL
      AND t.trigger_evidence_kind IN ('issue_assignment', 'comment')
)
UPDATE agent_task_queue b
SET status = 'cancelled',
    completed_at = done.completed_at - interval '1 microsecond',
    prepare_lease_expires_at = NULL,
    error = 'Folded into run ' || done.id::text || ', which received every input of this run.',
    failure_reason = sqlc.arg(failure_reason)::text,
    cancelled_by_type = 'system',
    cancelled_by_id = NULL,
    cancelled_by_name = NULL
FROM done
WHERE b.issue_id = done.issue_id
  AND b.agent_id = done.agent_id
  AND b.id <> done.id
  AND b.status = 'queued'
  AND b.chat_session_id IS NULL
  AND b.trigger_evidence_kind IN ('issue_assignment', 'comment')
  AND b.rerun_of_task_id IS NULL
  AND b.retry_of_task_id IS NULL
  AND b.parent_task_id IS NULL
  AND b.autopilot_run_id IS NULL
  AND b.escalation_for_task_id IS NULL
  AND NOT b.force_fresh_session
  AND b.handoff_note IS NULL
  AND COALESCE(b.context->>'wakeup_id', '') = ''
  AND COALESCE(b.context->>'fresh_rerun', '') <> 'true'
  AND b.squad_id IS NOT DISTINCT FROM done.squad_id
  AND b.is_leader_task = done.is_leader_task
  AND (b.context->>'head_sha') IS NOT DISTINCT FROM done.head_sha
  AND (b.workflow_step IS NULL OR b.workflow_step IS NOT DISTINCT FROM done.workflow_step)
  AND (b.context->>'workflow_handoff_revision' IS NULL
       OR b.context->>'workflow_handoff_revision' = done.handoff_revision)
  AND (b.trigger_comment_id IS NOT NULL
       OR b.created_at BETWEEN done.window_start AND done.dispatched_at)
  AND NOT EXISTS (
      SELECT 1
      FROM unnest(array_append(b.coalesced_comment_ids, b.trigger_comment_id)) AS input(id)
      LEFT JOIN comment c ON c.id = input.id
      WHERE input.id IS NOT NULL
        AND NOT (input.id = ANY(done.delivered_comment_ids))
        AND (c.id IS NULL
             OR c.created_at < done.window_start
             OR c.created_at > done.dispatched_at)
  )
  AND NOT EXISTS (
      SELECT 1 FROM comment_delivery_obligation o
      WHERE o.agent_id = b.agent_id
        AND o.comment_id = ANY(array_append(b.coalesced_comment_ids, b.trigger_comment_id))
        AND o.input_updated_at > done.dispatched_at
  )
  AND NOT EXISTS (
      SELECT 1 FROM activity_log al
      WHERE al.issue_id = done.issue_id
        AND al.action IN ('status_changed', 'assignee_changed', 'title_changed', 'description_updated')
        AND al.created_at > done.created_at
        AND al.created_at <= done.dispatched_at
  )
RETURNING b.*;
