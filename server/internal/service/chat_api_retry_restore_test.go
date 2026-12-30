// This file belongs to the mouse9527/multica fork (not present upstream).
// M-312 / mouse9527/multica#209: a chat turn that only ever retried the model
// API keeps its prompt, whether it fails fast or the member cancels it.

package service

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/protocol"
	"github.com/multica-ai/multica/server/pkg/taskfailure"
)

// apiRetryGaveUpError is the shape of the daemon's fail-fast error
// (pkg/agent/claude_api_retry.go), including the stderr tail it may append.
const apiRetryGaveUpError = taskfailure.ClaudeAPIRetryGaveUpPrefix +
	" with HTTP 504 (server_error) and the turn produced no output; gave up after 4 retries.; claude stderr: (none)"

// insertAPIRetryRows writes the transcript rows the daemon persists for model
// API retries: type "error", tool "api_retry".
func (f cancelFinalizeFixture) insertAPIRetryRows(t *testing.T, ctx context.Context, n int) {
	t.Helper()
	for seq := 1; seq <= n; seq++ {
		if _, err := f.pool.Exec(ctx, `
			INSERT INTO task_message (task_id, seq, type, tool, content)
			VALUES ($1, $2, 'error', $3, 'Model API returned HTTP 504 (server_error); Claude Code is retrying')
		`, f.taskID, seq, protocol.TaskMessageToolAPIRetry); err != nil {
			t.Fatalf("insert api_retry task message: %v", err)
		}
	}
}

func (f cancelFinalizeFixture) insertTranscriptRowAt(t *testing.T, ctx context.Context, seq int) {
	t.Helper()
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO task_message (task_id, seq, type, content)
		VALUES ($1, $2, 'text', 'partial output')
	`, f.taskID, seq); err != nil {
		t.Fatalf("insert task message: %v", err)
	}
}

func (f cancelFinalizeFixture) failureReason(t *testing.T, ctx context.Context) string {
	t.Helper()
	var status, reason string
	if err := f.pool.QueryRow(ctx, `
		SELECT status, COALESCE(failure_reason, '') FROM agent_task_queue WHERE id = $1
	`, f.taskID).Scan(&status, &reason); err != nil {
		t.Fatalf("read task: %v", err)
	}
	if status != "failed" {
		t.Fatalf("task status = %q, want failed", status)
	}
	return reason
}

// The daemon gave up after retries whose progress rows are already in the
// transcript: the turn still had no output, so the prompt (with its
// attachment) goes back to the composer, the failure stays visible as an
// assistant message, and the initiator's client is told to fetch the restore.
func TestFailTask_APIRetryGaveUp_RestoresDraftDespiteRetryRows(t *testing.T) {
	ctx := context.Background()
	pool := newCancelFinalizePool(t)
	f := createCancelFinalizeFixture(t, ctx, pool, "running", true)
	attachmentID := f.attachUserMessageAttachment(t, ctx)
	f.insertAPIRetryRows(t, ctx, 4)
	var quotedID string
	if err := pool.QueryRow(ctx, `
		WITH quoted AS (
			INSERT INTO chat_message (chat_session_id, role, content, created_at)
			SELECT chat_session_id, 'assistant', 'an earlier answer', created_at - interval '1 minute'
			FROM chat_message WHERE id = $1
			RETURNING id
		)
		UPDATE chat_message SET quoted_message_id = (SELECT id FROM quoted) WHERE id = $1
		RETURNING quoted_message_id::text
	`, f.userMessageID).Scan(&quotedID); err != nil {
		t.Fatalf("quote an earlier message: %v", err)
	}
	bus := events.New()
	rec := recordCancelFinalizedEvents(bus)
	svc := NewTaskService(db.New(pool), pool, nil, bus)

	if _, _, err := svc.FailTaskWithTransition(ctx, util.MustParseUUID(f.taskID), protocol.TaskFailRequest{
		Error: apiRetryGaveUpError,
	}); err != nil {
		t.Fatalf("fail task: %v", err)
	}

	if got := f.failureReason(t, ctx); got != taskfailure.ReasonAgentProviderServerError.String() {
		t.Errorf("failure_reason = %q, want %q (not auto-retried)", got, taskfailure.ReasonAgentProviderServerError)
	}
	if f.userMessageExists(t, ctx) {
		t.Error("the triggering user message should have been moved back to the composer")
	}
	restores := f.draftRestores(t, ctx)
	if len(restores) != 1 {
		t.Fatalf("expected 1 chat_draft_restore row, got %d", len(restores))
	}
	if got := util.UUIDToString(restores[0].ID); got != f.userMessageID {
		t.Errorf("restore id = %q, want deleted message id %q", got, f.userMessageID)
	}
	if restores[0].Content != "run the thing" {
		t.Errorf("restore content = %q, want %q", restores[0].Content, "run the thing")
	}
	if got := util.UUIDToString(restores[0].QuotedMessageID); got != quotedID {
		t.Errorf("restore quoted message = %q, want %q", got, quotedID)
	}
	if len(restores[0].AttachmentIds) != 1 || util.UUIDToString(restores[0].AttachmentIds[0]) != attachmentID {
		t.Errorf("restore attachment ids = %v, want [%s]", restores[0].AttachmentIds, attachmentID)
	}
	if got := f.assistantMessages(t, ctx); len(got) != 1 || got[0] != apiRetryGaveUpError {
		t.Errorf("assistant messages = %v, want the failure text", got)
	}

	evts := rec.snapshot()
	if len(evts) != 1 {
		t.Fatalf("expected 1 chat:cancel_finalized event, got %d", len(evts))
	}
	payload, ok := evts[0].Payload.(protocol.ChatCancelFinalizedPayload)
	if !ok {
		t.Fatalf("payload type = %T", evts[0].Payload)
	}
	if payload.Outcome != protocol.ChatCancelOutcomeRestored || payload.MessageID != f.userMessageID || payload.TaskID != f.taskID {
		t.Errorf("payload = %+v, want restored outcome for the deleted message", payload)
	}
	if payload.Content != "" {
		t.Errorf("restored event must not carry the prompt content, got %q", payload.Content)
	}
	if evts[0].ChatSessionOwnerID != f.creatorID {
		t.Errorf("owner = %q, want session creator %q", evts[0].ChatSessionOwnerID, f.creatorID)
	}
}

// Output before the give-up keeps the prompt where it is: the turn did
// something, exactly as a cancelled non-empty turn keeps its prompt.
func TestFailTask_APIRetryGaveUp_KeepsPromptAfterOutput(t *testing.T) {
	ctx := context.Background()
	pool := newCancelFinalizePool(t)
	f := createCancelFinalizeFixture(t, ctx, pool, "running", true)
	f.insertAPIRetryRows(t, ctx, 2)
	f.insertTranscriptRowAt(t, ctx, 3)
	bus := events.New()
	rec := recordCancelFinalizedEvents(bus)
	svc := NewTaskService(db.New(pool), pool, nil, bus)

	if _, _, err := svc.FailTaskWithTransition(ctx, util.MustParseUUID(f.taskID), protocol.TaskFailRequest{
		Error: apiRetryGaveUpError,
	}); err != nil {
		t.Fatalf("fail task: %v", err)
	}

	if !f.userMessageExists(t, ctx) {
		t.Error("user chat message should be preserved")
	}
	if got := f.draftRestores(t, ctx); len(got) != 0 {
		t.Errorf("expected no draft restore, got %d", len(got))
	}
	if got := len(rec.snapshot()); got != 0 {
		t.Errorf("expected no chat:cancel_finalized event, got %d", got)
	}
}

// Any other failure is unchanged: the prompt stays a sent message, even with
// an empty transcript.
func TestFailTask_OtherFailure_KeepsPrompt(t *testing.T) {
	ctx := context.Background()
	pool := newCancelFinalizePool(t)
	f := createCancelFinalizeFixture(t, ctx, pool, "running", true)
	bus := events.New()
	rec := recordCancelFinalizedEvents(bus)
	svc := NewTaskService(db.New(pool), pool, nil, bus)

	const errText = "API Error: 504 Gateway Time-out"
	if _, _, err := svc.FailTaskWithTransition(ctx, util.MustParseUUID(f.taskID), protocol.TaskFailRequest{
		Error: errText,
	}); err != nil {
		t.Fatalf("fail task: %v", err)
	}

	if !f.userMessageExists(t, ctx) {
		t.Error("user chat message should be preserved")
	}
	if got := f.draftRestores(t, ctx); len(got) != 0 {
		t.Errorf("expected no draft restore, got %d", len(got))
	}
	if got := f.assistantMessages(t, ctx); len(got) != 1 || got[0] != errText {
		t.Errorf("assistant messages = %v, want [%q]", got, errText)
	}
	if got := len(rec.snapshot()); got != 0 {
		t.Errorf("expected no chat:cancel_finalized event, got %d", got)
	}
}

// Retry progress rows do not make a cancelled turn "non-empty": the member who
// stops a turn that only retried gets the prompt back, as before the rows
// existed.
func TestCancelTask_OnlyAPIRetryRows_StillRestoresDraft(t *testing.T) {
	ctx := context.Background()
	pool := newCancelFinalizePool(t)
	f := createCancelFinalizeFixture(t, ctx, pool, "running", true)
	f.insertAPIRetryRows(t, ctx, 3)
	bus := events.New()
	rec := recordCancelFinalizedEvents(bus)
	svc := NewTaskService(db.New(pool), pool, nil, bus)

	result, err := svc.CancelTaskWithResult(ctx, util.MustParseUUID(f.taskID), CancelTaskOptions{ClientSupportsDraftRestore: true})
	if err != nil {
		t.Fatalf("cancel task: %v", err)
	}
	if result.CancelledChatMessage != nil {
		t.Fatalf("a started empty turn defers its judgment, got %+v", result.CancelledChatMessage)
	}
	if got := f.assistantMessages(t, ctx); len(got) != 0 {
		t.Fatalf("retry rows must not settle the turn as Stopped., got %v", got)
	}
	if got := f.chatFinalizeDeferredAt(t, ctx); got == nil {
		t.Fatal("chat_finalize_deferred_at should be set: the transcript is still empty")
	}

	svc.FinalizeDeferredCancelledChat(ctx, util.MustParseUUID(f.taskID))

	if f.userMessageExists(t, ctx) {
		t.Error("user chat message should have been deleted")
	}
	if restores := f.draftRestores(t, ctx); len(restores) != 1 || restores[0].Content != "run the thing" {
		t.Fatalf("draft restores = %+v, want the prompt", restores)
	}
	evts := rec.snapshot()
	if len(evts) != 1 {
		t.Fatalf("expected 1 chat:cancel_finalized event, got %d", len(evts))
	}
	if payload, _ := evts[0].Payload.(protocol.ChatCancelFinalizedPayload); payload.Outcome != protocol.ChatCancelOutcomeRestored {
		t.Errorf("outcome = %q, want restored", payload.Outcome)
	}
}

// refuseNthTxStarter refuses exactly one transaction start, the refuse-th,
// and lets every other one through.
//
// FailTaskWithTransition opens its own transactions in a fixed order: the
// terminal write, then the draft restore, then the delegated-failure recovery
// (which opens one for every failed task and decides inside it whether the
// task was delegated). Refusing only the second start therefore refuses the
// restore and nothing else, so the steps after it run as they do in
// production.
type refuseNthTxStarter struct {
	pool    *pgxpool.Pool
	refuse  int
	mu      sync.Mutex
	begins  int
	refused bool
}

func (s *refuseNthTxStarter) Begin(ctx context.Context) (pgx.Tx, error) {
	s.mu.Lock()
	s.begins++
	refuse := s.begins == s.refuse
	if refuse {
		s.refused = true
	}
	s.mu.Unlock()
	if refuse {
		return nil, errors.New("tx starter unavailable")
	}
	return s.pool.Begin(ctx)
}

// The restore is best-effort: when its transaction cannot start, the failure
// still lands with its assistant message. Sharing the terminal write's
// transaction used to roll the failure back instead (M-316).
func TestFailTask_APIRetryGaveUp_RestoreFailureKeepsTheFailure(t *testing.T) {
	ctx := context.Background()
	pool := newCancelFinalizePool(t)
	f := createCancelFinalizeFixture(t, ctx, pool, "running", true)
	bus := events.New()
	rec := recordCancelFinalizedEvents(bus)
	starter := &refuseNthTxStarter{pool: pool, refuse: 2}
	svc := NewTaskService(db.New(pool), starter, nil, bus)

	if _, _, err := svc.FailTaskWithTransition(ctx, util.MustParseUUID(f.taskID), protocol.TaskFailRequest{
		Error: apiRetryGaveUpError,
	}); err != nil {
		t.Fatalf("fail task must not depend on the draft restore: %v", err)
	}
	if !starter.refused {
		t.Fatalf("the restore transaction was never attempted (%d starts)", starter.begins)
	}

	// The terminal write committed in the first transaction.
	if got := f.failureReason(t, ctx); got != taskfailure.ReasonAgentProviderServerError.String() {
		t.Errorf("failure_reason = %q, want %q", got, taskfailure.ReasonAgentProviderServerError)
	}
	if got := f.assistantMessages(t, ctx); len(got) != 1 || got[0] != apiRetryGaveUpError {
		t.Errorf("assistant messages = %v, want the failure text", got)
	}
	// The refused transaction was the restore: none of its writes or its
	// broadcast happened, so the prompt stays a sent message.
	if !f.userMessageExists(t, ctx) {
		t.Error("without a restore the prompt stays a sent message")
	}
	if got := f.draftRestores(t, ctx); len(got) != 0 {
		t.Errorf("expected no draft restore, got %d", len(got))
	}
	if got := len(rec.snapshot()); got != 0 {
		t.Errorf("expected no chat:cancel_finalized event, got %d", got)
	}
}

// A retry's input batch can also hold guidance its earlier attempt never
// delivered. Every message goes back to the composer, in the order it was
// sent; none is deleted without a restore.
func TestFailTask_APIRetryGaveUp_RestoresRetainedGuidance(t *testing.T) {
	ctx := context.Background()
	pool := newCancelFinalizePool(t)
	f := createCancelFinalizeFixture(t, ctx, pool, "running", true)
	var guidanceID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO chat_message (chat_session_id, role, content, task_id, created_at)
		VALUES ($1, 'user', 'and use the staging data', $2, now() + interval '1 second')
		RETURNING id
	`, f.chatSessionID, f.taskID).Scan(&guidanceID); err != nil {
		t.Fatalf("create guidance message: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO chat_task_supplement (task_id, message_id, chat_session_id, workspace_id, author_id, status)
		VALUES (gen_random_uuid(), $1, $2, $3, $4, 'withdrawn')
	`, guidanceID, f.chatSessionID, f.workspaceID, f.creatorID); err != nil {
		t.Fatalf("create retained guidance: %v", err)
	}
	t.Cleanup(func() {
		pool.Exec(context.Background(), `DELETE FROM chat_task_supplement WHERE chat_session_id = $1`, f.chatSessionID)
	})
	svc := NewTaskService(db.New(pool), pool, nil, events.New())

	if _, _, err := svc.FailTaskWithTransition(ctx, util.MustParseUUID(f.taskID), protocol.TaskFailRequest{
		Error: apiRetryGaveUpError,
	}); err != nil {
		t.Fatalf("fail task: %v", err)
	}

	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM chat_message WHERE chat_session_id = $1 AND role = 'user'`, f.chatSessionID).Scan(&left); err != nil {
		t.Fatalf("count user messages: %v", err)
	}
	if left != 0 {
		t.Errorf("%d user messages left, want both moved back to the composer", left)
	}
	restores, err := db.New(pool).ListChatDraftRestoresBySession(ctx, util.MustParseUUID(f.chatSessionID))
	if err != nil {
		t.Fatalf("list draft restores: %v", err)
	}
	got := make([]string, 0, len(restores))
	for _, restore := range restores {
		got = append(got, util.UUIDToString(restore.ID)+" "+restore.Content)
	}
	want := []string{f.userMessageID + " run the thing", guidanceID + " and use the staging data"}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("restores = %v, want %v", got, want)
	}
}
