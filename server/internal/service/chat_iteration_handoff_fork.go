// Added by the mouse9527/multica fork: the first reply of a continued chat (M-498).

package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/attribution"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/dbid"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

// ChatIterationHandoff is what StartChatIterationHandoff did.
type ChatIterationHandoff struct {
	// Task is the turn queued for the handoff; invalid when the handoff joined
	// a turn that was already waiting.
	Task db.AgentTaskQueue
	// InputOwner is the turn whose input now holds the handoff.
	InputOwner pgtype.UUID
}

// StartChatIterationHandoff makes sure the first turn of a continued chat
// (chatiterate, M-353) carries handoff, the hidden input asking the agent to
// write the owner its first reply there, so the owner hears of the move from
// that reply and its ordinary alert. It is called after an iteration whose
// moved turns could not carry it, that is, when no turn moved.
//
// Under the chat's lock: a turn the owner sent to the new chat meanwhile, still
// waiting, takes the handoff into its input, so no second run starts; otherwise
// a turn is queued whose only input is the handoff, the way a Router batch
// turn is (no member acted, so the run has no originator, and the chat's
// creator is its initiator). A chat that is no longer active gets nothing.
func (s *TaskService) StartChatIterationHandoff(ctx context.Context, sessionID pgtype.UUID, handoff string) (ChatIterationHandoff, error) {
	session, err := s.Queries.GetChatSession(ctx, sessionID)
	if err != nil {
		return ChatIterationHandoff{}, fmt.Errorf("load chat session: %w", err)
	}
	agent, err := s.Queries.GetAgent(ctx, session.AgentID)
	if err != nil {
		return ChatIterationHandoff{}, fmt.Errorf("load chat agent: %w", err)
	}
	attr, err := s.applyAttributionFallback(ctx, attribution.Unattributed(attribution.EvidenceChat, session.ID), agent)
	if err != nil {
		return ChatIterationHandoff{}, err
	}
	attrSource, _, attrEvidenceKind, attrEvidenceRef := attributionCreateParams(attr)
	overlay, err := s.buildRuntimeMCPOverlay(ctx, attr.UserID, agent)
	if err != nil {
		return ChatIterationHandoff{}, err
	}
	if s.TxStarter == nil {
		return ChatIterationHandoff{}, errors.New("chat handoff: transaction starter is required")
	}
	tx, err := s.TxStarter.Begin(ctx)
	if err != nil {
		return ChatIterationHandoff{}, fmt.Errorf("begin chat handoff: %w", err)
	}
	defer tx.Rollback(ctx)
	qtx := s.Queries.WithTx(tx)

	var out ChatIterationHandoff
	// Same locks, in the same order, as a member's send.
	if _, err := qtx.LockChatSessionForRuntimeBind(ctx, session.ID); err != nil {
		return ChatIterationHandoff{}, fmt.Errorf("lock chat session: %w", err)
	}
	current, err := qtx.GetChatSession(ctx, session.ID)
	if err != nil {
		return ChatIterationHandoff{}, fmt.Errorf("reload chat session: %w", err)
	}
	if current.Status != "active" {
		return ChatIterationHandoff{}, ErrChatSessionArchived
	}
	// The waiting turn the claim picks first: priority, then age.
	err = tx.QueryRow(ctx, `
		SELECT COALESCE(chat_input_task_id, id) FROM agent_task_queue
		WHERE chat_session_id = $1 AND status IN ('queued', 'deferred')
		ORDER BY priority DESC, created_at, id
		LIMIT 1`, session.ID).Scan(&out.InputOwner)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ChatIterationHandoff{}, fmt.Errorf("find waiting chat turn: %w", err)
	}
	if !out.InputOwner.Valid {
		carrier, err := qtx.GetAgentForClaimUpdate(ctx, session.AgentID)
		if err != nil {
			return ChatIterationHandoff{}, fmt.Errorf("reload chat agent: %w", err)
		}
		if carrier.ArchivedAt.Valid {
			return ChatIterationHandoff{}, ErrChatTaskAgentArchived
		}
		if !carrier.RuntimeID.Valid {
			return ChatIterationHandoff{}, ErrChatTaskAgentNoRuntime
		}
		task, err := qtx.CreateChatTask(ctx, db.CreateChatTaskParams{
			ID:                   dbid.NewV7(),
			AgentID:              session.AgentID,
			RuntimeID:            carrier.RuntimeID,
			Priority:             2,
			ChatSessionID:        session.ID,
			InitiatorUserID:      session.CreatorID,
			OriginatorUserID:     attr.UserID,
			AccountableUserID:    attr.AccountableUserID,
			ForceFreshSession:    pgtype.Bool{Bool: false, Valid: true},
			RuntimeMcpOverlay:    overlay.Overlay,
			RuntimeConnectedApps: overlay.ConnectedApps,
			OriginatorSource:     attrSource,
			TriggerEvidenceKind:  attrEvidenceKind,
			TriggerEvidenceRefID: attrEvidenceRef,
		})
		if err != nil {
			return ChatIterationHandoff{}, fmt.Errorf("create chat handoff task: %w", err)
		}
		if task, err = qtx.SetChatTaskInputOwnerSelf(ctx, task.ID); err != nil {
			return ChatIterationHandoff{}, fmt.Errorf("stamp chat handoff input owner: %w", err)
		}
		out.Task, out.InputOwner = task, task.ID
	}
	if _, err := qtx.CreateChatMessage(ctx, db.CreateChatMessageParams{
		ID:            dbid.NewV7(),
		ChatSessionID: session.ID,
		Role:          "user",
		Content:       handoff,
		TaskID:        out.InputOwner,
		MessageKind:   pgtype.Text{String: protocol.ChatMessageKindChatIterationHandoff, Valid: true},
	}); err != nil {
		return ChatIterationHandoff{}, fmt.Errorf("write chat handoff: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return ChatIterationHandoff{}, fmt.Errorf("commit chat handoff: %w", err)
	}
	if out.Task.ID.Valid {
		slog.Info("chat handoff turn enqueued",
			"task_id", util.UUIDToString(out.Task.ID),
			"chat_session_id", util.UUIDToString(session.ID),
			"agent_id", util.UUIDToString(session.AgentID))
		s.broadcastTaskEvent(ctx, protocol.EventTaskQueued, out.Task)
		s.NotifyTaskEnqueued(ctx, out.Task)
	}
	return out, nil
}
