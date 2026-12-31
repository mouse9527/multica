// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).

package chatiterate

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/redact"
)

// AfterRun is the automatic trigger, called once a chat run has reached a
// terminal status. It iterates the run's chat when AutoTrigger says so and
// reports whether it did. Turns queued behind the run move to the new chat
// with it (see Iterate). Runs that are not chat turns, chats that are no
// longer active, channel chats, and chats with another turn already claimed
// are left alone; a claim that would resume such a chat past its threshold
// is caught by AtClaim.
func (s *Service) AfterRun(ctx context.Context, task db.AgentTaskQueue) (Result, bool, error) {
	if !task.ChatSessionID.Valid || (task.Status != "completed" && task.Status != "failed") {
		return Result{}, false, nil
	}
	chat, ok, err := s.activeWebChat(ctx, task.ChatSessionID)
	if err != nil || !ok {
		return Result{}, false, err
	}
	estimate, threshold, err := s.contextOf(ctx, chat, task.CreatedAt.Time)
	if err != nil {
		return Result{}, false, err
	}
	previous, err := previousFailureReason(ctx, s.DB, task)
	if err != nil {
		return Result{}, false, err
	}
	trigger, ok := AutoTrigger(Finished{
		Status:                task.Status,
		FailureReason:         task.FailureReason.String,
		PreviousFailureReason: previous,
		EstimatedTokens:       estimate,
		Threshold:             threshold,
	})
	if !ok {
		return Result{}, false, nil
	}
	res, err := s.Iterate(ctx, Input{
		WorkspaceID:     chat.WorkspaceID,
		ChatSessionID:   chat.ID,
		Trigger:         trigger,
		EstimatedTokens: estimate,
		Threshold:       threshold,
	})
	if isRefusal(err) {
		return Result{}, false, nil
	}
	if err != nil {
		return Result{}, false, err
	}
	return res, true, nil
}

// ClaimOutcome is what AtClaim did to a claimed chat turn.
type ClaimOutcome int

const (
	// ClaimUnchanged: the turn resumes its session as before.
	ClaimUnchanged ClaimOutcome = iota
	// ClaimIterated: the chat was iterated and the turn moved to the new chat
	// (Result names it); the turn starts a fresh session there.
	ClaimIterated
	// ClaimFresh: the chat could not be iterated, so the turn stays in the
	// chat but must not resume its session; Carryover is its context.
	ClaimFresh
)

// ClaimDecision is AtClaim's answer.
type ClaimDecision struct {
	Outcome   ClaimOutcome
	Result    Result
	Carryover string
}

// AtClaim is the last guard before a chat turn resumes its provider session:
// called while a turn is claimed with a session to resume, it iterates the
// chat when the chat's last context passed its threshold, moving the claimed
// turn along. This covers every turn AfterRun could not move: one claimed
// while the run that crossed the threshold was finishing, the retry of a turn
// that failed on a provider error, and chats that crossed the threshold before
// the feature was turned on. When the chat cannot be iterated now, the turn
// still does not resume the oversized session: it starts fresh with a
// carryover built the same way.
func (s *Service) AtClaim(ctx context.Context, task db.AgentTaskQueue) (ClaimDecision, error) {
	if !task.ChatSessionID.Valid {
		return ClaimDecision{}, nil
	}
	chat, ok, err := s.activeWebChat(ctx, task.ChatSessionID)
	if err != nil {
		return ClaimDecision{}, err
	}
	if !ok {
		return s.leftBehind(ctx, task.ChatSessionID)
	}
	estimate, threshold, err := s.contextOf(ctx, chat, time.Now())
	if err != nil {
		return ClaimDecision{}, err
	}
	if threshold <= 0 || estimate <= threshold {
		return ClaimDecision{}, nil
	}
	res, err := s.Iterate(ctx, Input{
		WorkspaceID:     chat.WorkspaceID,
		ChatSessionID:   chat.ID,
		Trigger:         TriggerThreshold,
		EstimatedTokens: estimate,
		Threshold:       threshold,
		ClaimingTaskID:  task.ID,
	})
	if err == nil {
		return ClaimDecision{Outcome: ClaimIterated, Result: res, Carryover: res.Carryover.Content}, nil
	}
	if !isRefusal(err) {
		return ClaimDecision{}, err
	}
	return s.fresh(ctx, chat, TriggerThreshold, estimate, threshold)
}

// leftBehind handles a turn claimed in a chat that is no longer active. Iterate
// moves every turn it can and refuses while one is claimed, so a turn of an
// iterated chat should never be claimed there; if one is, it must not resume
// the session the iteration left behind. Any other inactive chat (archived by
// hand, a channel chat) is unchanged.
func (s *Service) leftBehind(ctx context.Context, chatID pgtype.UUID) (ClaimDecision, error) {
	var iterated bool
	if err := s.DB.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM chat_message WHERE chat_session_id = $1 AND message_kind = $2)`,
		chatID, KindNotice).Scan(&iterated); err != nil {
		return ClaimDecision{}, fmt.Errorf("check chat iteration: %w", err)
	}
	if !iterated {
		return ClaimDecision{}, nil
	}
	chat, err := s.Queries.GetChatSession(ctx, chatID)
	if err != nil {
		return ClaimDecision{}, fmt.Errorf("load chat session: %w", err)
	}
	return s.fresh(ctx, chat, TriggerLeftBehind, 0, 0)
}

// fresh is the decision for a turn that stays in its chat but starts a new
// session there, with a carryover built from the chat.
func (s *Service) fresh(ctx context.Context, chat db.ChatSession, trigger string, estimate, threshold int64) (ClaimDecision, error) {
	subscriptions, err := chatSubscriptions(ctx, s.DB, chat.ID)
	if err != nil {
		return ClaimDecision{}, err
	}
	material, err := s.loadMaterial(ctx, s.DB, chat, subscriptions, nil)
	if err != nil {
		return ClaimDecision{}, err
	}
	material.Trigger, material.EstimatedTokens, material.Threshold = trigger, estimate, threshold
	material.Fresh = true
	return ClaimDecision{Outcome: ClaimFresh, Carryover: redact.Comment(BuildCarryover(material))}, nil
}

func isRefusal(err error) bool {
	return errors.Is(err, ErrBusy) || errors.Is(err, ErrArchived) || errors.Is(err, ErrNotFound) ||
		errors.Is(err, ErrChannelChat) || errors.Is(err, ErrProjectMainChat)
}

// activeWebChat loads a chat that iteration applies to: active, not connected
// to a channel, and not a project's main chat.
func (s *Service) activeWebChat(ctx context.Context, id pgtype.UUID) (db.ChatSession, bool, error) {
	chat, err := s.Queries.GetChatSession(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.ChatSession{}, false, nil
	}
	if err != nil {
		return db.ChatSession{}, false, fmt.Errorf("load chat session: %w", err)
	}
	if chat.Status != "active" || chat.IsProjectMain {
		return db.ChatSession{}, false, nil
	}
	channel, err := IsChannelChat(ctx, s.DB, chat.ID)
	if err != nil || channel {
		return db.ChatSession{}, false, err
	}
	return chat, true, nil
}

// contextOf returns a chat's estimated context, from its newest run created
// at or before before that reported tokens, and the chat's threshold in its
// workspace (see thresholdFor).
func (s *Service) contextOf(ctx context.Context, chat db.ChatSession, before time.Time) (int64, int64, error) {
	superAgent, err := IsSuperAgentChat(ctx, s.DB, chat.ID)
	if err != nil {
		return 0, 0, err
	}
	usage, err := latestUsage(ctx, s.DB, chat.ID, before)
	if err != nil {
		return 0, 0, err
	}
	threshold, err := s.thresholdFor(ctx, chat.WorkspaceID, superAgent)
	if err != nil {
		return 0, 0, err
	}
	return EstimateContextTokens(usage), threshold, nil
}

// requestCountSQL counts a run's model requests from its transcript: the first
// request, plus one for every model output (text, thinking, tool use) that
// follows a tool result, since the model is called again once the tools it
// asked for have answered. All tool calls of one response come back before
// that next call, so a response asking for several tools counts once.
const requestCountSQL = `(
	SELECT 1 + count(*) FROM (
	    SELECT m.type, lag(m.type) OVER (ORDER BY m.seq, m.id) AS previous
	    FROM task_message m WHERE m.task_id = t.id
	) x
	WHERE x.previous = 'tool_result' AND x.type IN ('text', 'thinking', 'tool_use'))`

// latestUsage is the usage of the chat's newest run created at or before
// before that reported any tokens. The daemon reports a run's usage before it
// reports the run's end, so a finished run reads its own usage. A run that
// failed before the provider answered reports none, so a failing chat is
// judged by its last real context.
func latestUsage(ctx context.Context, q Querier, chatID pgtype.UUID, before time.Time) (Usage, error) {
	var u Usage
	err := q.QueryRow(ctx, `
		SELECT COALESCE(SUM(u.input_tokens), 0), COALESCE(SUM(u.cache_read_tokens), 0), COALESCE(SUM(u.cache_write_tokens), 0),
		       `+requestCountSQL+`
		FROM agent_task_queue t
		JOIN task_usage u ON u.task_id = t.id
		WHERE t.chat_session_id = $1 AND t.created_at <= $2
		GROUP BY t.id, t.created_at
		HAVING SUM(u.input_tokens + u.cache_read_tokens + u.cache_write_tokens) > 0
		ORDER BY t.created_at DESC, t.id DESC
		LIMIT 1`, chatID, before,
	).Scan(&u.Input, &u.CacheRead, &u.CacheWrite, &u.Requests)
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
