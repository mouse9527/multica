// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).

package chatiterate

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// AfterRun is the automatic trigger, called once a chat run has reached a
// terminal status. It iterates the run's chat when AutoTrigger says so and
// reports whether it did. Runs that are not chat turns, chats that are no
// longer active, channel chats, and chats with another turn queued are left
// alone; the next finished run checks again.
//
// The decision is made when a run ends rather than when the next one is
// claimed, so the next turn already starts in the new chat instead of
// resuming the oversized session once more.
func (s *Service) AfterRun(ctx context.Context, task db.AgentTaskQueue) (Result, bool, error) {
	if !task.ChatSessionID.Valid || (task.Status != "completed" && task.Status != "failed") {
		return Result{}, false, nil
	}
	chat, err := s.Queries.GetChatSession(ctx, task.ChatSessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result{}, false, nil
	}
	if err != nil {
		return Result{}, false, fmt.Errorf("load chat session: %w", err)
	}
	if chat.Status != "active" {
		return Result{}, false, nil
	}
	if channel, err := IsChannelChat(ctx, s.DB, chat.ID); err != nil || channel {
		return Result{}, false, err
	}
	superAgent, err := IsSuperAgentChat(ctx, s.DB, chat.ID)
	if err != nil {
		return Result{}, false, err
	}
	usage, err := latestUsage(ctx, s.DB, task)
	if err != nil {
		return Result{}, false, err
	}
	previous, err := previousFailureReason(ctx, s.DB, task)
	if err != nil {
		return Result{}, false, err
	}
	finished := Finished{
		Status:                task.Status,
		FailureReason:         task.FailureReason.String,
		PreviousFailureReason: previous,
		EstimatedTokens:       EstimateContextTokens(usage),
		Threshold:             s.Thresholds.For(superAgent),
	}
	trigger, ok := AutoTrigger(finished)
	if !ok {
		return Result{}, false, nil
	}
	res, err := s.Iterate(ctx, Input{
		WorkspaceID:     chat.WorkspaceID,
		ChatSessionID:   chat.ID,
		Trigger:         trigger,
		EstimatedTokens: finished.EstimatedTokens,
		Threshold:       finished.Threshold,
	})
	if errors.Is(err, ErrBusy) || errors.Is(err, ErrArchived) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrChannelChat) {
		return Result{}, false, nil
	}
	if err != nil {
		return Result{}, false, err
	}
	return res, true, nil
}

// latestUsage is the usage of the chat's newest run that reported any tokens,
// as of task: task itself when it reported usage, which the daemon does before
// it reports the run's end. A run that failed before the provider answered
// reports none, so a failing chat is judged by its last real context.
func latestUsage(ctx context.Context, q Querier, task db.AgentTaskQueue) (Usage, error) {
	var u Usage
	err := q.QueryRow(ctx, `
		SELECT COALESCE(SUM(u.input_tokens), 0), COALESCE(SUM(u.cache_read_tokens), 0), COALESCE(SUM(u.cache_write_tokens), 0),
		       (SELECT count(*) FROM task_message m WHERE m.task_id = t.id AND m.type = 'tool_use')
		FROM agent_task_queue t
		JOIN task_usage u ON u.task_id = t.id
		WHERE t.chat_session_id = $1 AND t.created_at <= $2
		GROUP BY t.id, t.created_at
		HAVING SUM(u.input_tokens + u.cache_read_tokens + u.cache_write_tokens) > 0
		ORDER BY t.created_at DESC, t.id DESC
		LIMIT 1`, task.ChatSessionID, task.CreatedAt,
	).Scan(&u.Input, &u.CacheRead, &u.CacheWrite, &u.ToolCalls)
	if errors.Is(err, pgx.ErrNoRows) {
		return Usage{}, nil
	}
	if err != nil {
		return Usage{}, fmt.Errorf("load chat usage: %w", err)
	}
	return u, nil
}

// previousFailureReason is the failure reason of the chat's run that finished
// before task, "" when that run did not fail or there is none.
func previousFailureReason(ctx context.Context, q Querier, task db.AgentTaskQueue) (string, error) {
	var status, reason string
	err := q.QueryRow(ctx, `
		SELECT status, COALESCE(failure_reason, '')
		FROM agent_task_queue
		WHERE chat_session_id = $1 AND id <> $2 AND created_at <= $3
		  AND status IN ('completed', 'failed', 'cancelled')
		ORDER BY created_at DESC, id DESC
		LIMIT 1`, task.ChatSessionID, task.ID, task.CreatedAt,
	).Scan(&status, &reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("load previous chat run: %w", err)
	}
	if status != "failed" {
		return "", nil
	}
	return reason, nil
}
