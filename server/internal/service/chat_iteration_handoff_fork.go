// Added by the mouse9527/multica fork: the first reply of a continued chat (M-498).

package service

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/attribution"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/dbid"
	"github.com/multica-ai/multica/server/pkg/protocol"
	"github.com/multica-ai/multica/server/pkg/redact"
)

// PreparedChatIterationHandoff is what queueing a continued chat's first turn
// needs that must be read before the iteration's transaction: who the run is
// attributed to, and its runtime overlay.
type PreparedChatIterationHandoff struct {
	attr    attribution.Result
	overlay runtimeMCPOverlayData
}

// PrepareChatIterationHandoff resolves the attribution of the turn a continued
// chat (chatiterate, M-353) starts with when no waiting turn moved along. No
// member acted, so like a Router batch turn the run has no originator and the
// agent's owner is accountable; a workspace that refuses unattributed runs
// refuses it.
func (s *TaskService) PrepareChatIterationHandoff(ctx context.Context, chatID pgtype.UUID) (PreparedChatIterationHandoff, error) {
	chat, err := s.Queries.GetChatSession(ctx, chatID)
	if err != nil {
		return PreparedChatIterationHandoff{}, fmt.Errorf("load chat session: %w", err)
	}
	agent, err := s.Queries.GetAgent(ctx, chat.AgentID)
	if err != nil {
		return PreparedChatIterationHandoff{}, fmt.Errorf("load chat agent: %w", err)
	}
	attr, err := s.applyAttributionFallback(ctx, attribution.Unattributed(attribution.EvidenceChat, chat.ID), agent)
	if err != nil {
		return PreparedChatIterationHandoff{}, err
	}
	overlay, err := s.buildRuntimeMCPOverlay(ctx, attr.UserID, agent)
	if err != nil {
		return PreparedChatIterationHandoff{}, err
	}
	return PreparedChatIterationHandoff{attr: attr, overlay: overlay}, nil
}

// EnqueueChatIterationHandoffTx queues the first turn of a continued chat
// inside the iteration's transaction, so the iteration and the turn that
// answers the owner commit together. Its only input is handoff, a hidden
// user-role row (protocol.ChatMessageKindChatIterationHandoff) asking the agent
// for its first reply. The caller holds the new chat, which no one else can
// see yet; the agent row is locked after it, as a member's send does after
// locking its chat. FinalizeChatIterationHandoff runs after the commit.
func (s *TaskService) EnqueueChatIterationHandoffTx(ctx context.Context, tx pgx.Tx, chat db.ChatSession, handoff string, prepared PreparedChatIterationHandoff) (db.AgentTaskQueue, error) {
	qtx := s.Queries.WithTx(tx)
	carrier, err := qtx.GetAgentForClaimUpdate(ctx, chat.AgentID)
	if err != nil {
		return db.AgentTaskQueue{}, fmt.Errorf("reload chat agent: %w", err)
	}
	if carrier.ArchivedAt.Valid {
		return db.AgentTaskQueue{}, ErrChatTaskAgentArchived
	}
	if !carrier.RuntimeID.Valid {
		return db.AgentTaskQueue{}, ErrChatTaskAgentNoRuntime
	}
	attrSource, _, attrEvidenceKind, _ := attributionCreateParams(prepared.attr)
	task, err := qtx.CreateChatTask(ctx, db.CreateChatTaskParams{
		ID:                   dbid.NewV7(),
		AgentID:              chat.AgentID,
		RuntimeID:            carrier.RuntimeID,
		Priority:             2,
		ChatSessionID:        chat.ID,
		InitiatorUserID:      chat.CreatorID,
		OriginatorUserID:     prepared.attr.UserID,
		AccountableUserID:    prepared.attr.AccountableUserID,
		ForceFreshSession:    pgtype.Bool{Bool: false, Valid: true},
		RuntimeMcpOverlay:    prepared.overlay.Overlay,
		RuntimeConnectedApps: prepared.overlay.ConnectedApps,
		OriginatorSource:     attrSource,
		TriggerEvidenceKind:  attrEvidenceKind,
		TriggerEvidenceRefID: chat.ID,
	})
	if err != nil {
		return db.AgentTaskQueue{}, fmt.Errorf("create chat handoff task: %w", err)
	}
	if task, err = qtx.SetChatTaskInputOwnerSelf(ctx, task.ID); err != nil {
		return db.AgentTaskQueue{}, fmt.Errorf("stamp chat handoff input owner: %w", err)
	}
	if _, err := qtx.CreateChatMessage(ctx, db.CreateChatMessageParams{
		ID:            dbid.NewV7(),
		ChatSessionID: chat.ID,
		Role:          "user",
		Content:       redact.Comment(handoff),
		TaskID:        task.ID,
		MessageKind:   pgtype.Text{String: protocol.ChatMessageKindChatIterationHandoff, Valid: true},
	}); err != nil {
		return db.AgentTaskQueue{}, fmt.Errorf("write chat handoff: %w", err)
	}
	return task, nil
}

// FinalizeChatIterationHandoff announces a committed handoff turn and wakes
// the runtime that claims it.
func (s *TaskService) FinalizeChatIterationHandoff(ctx context.Context, task db.AgentTaskQueue) {
	slog.Info("chat handoff turn enqueued",
		"task_id", util.UUIDToString(task.ID),
		"chat_session_id", util.UUIDToString(task.ChatSessionID),
		"agent_id", util.UUIDToString(task.AgentID))
	s.broadcastTaskEvent(ctx, protocol.EventTaskQueued, task)
	s.NotifyTaskEnqueued(ctx, task)
}

// FinalizeSupersededChatIterationHandoff announces a waiting handoff turn the
// iteration cancelled because another turn now carries the handoff. It never
// ran, so there is no agent status or runtime to settle.
func (s *TaskService) FinalizeSupersededChatIterationHandoff(ctx context.Context, task db.AgentTaskQueue) {
	slog.Info("chat handoff turn superseded",
		"task_id", util.UUIDToString(task.ID),
		"chat_session_id", util.UUIDToString(task.ChatSessionID))
	s.broadcastTaskEvent(ctx, protocol.EventTaskCancelled, task)
}
