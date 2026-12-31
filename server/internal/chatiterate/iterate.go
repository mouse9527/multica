// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353), with the owner's to-do book (M-714), and without closed issues among its open items (M-1113).
//
// Package chatiterate continues a long-running chat in a new chat. A chat
// resumes the same provider session on every turn, so its context only grows;
// once the prompt cache is lost, every turn has to resend all of it, and past
// a point no turn finishes. Iterating archives the old chat as read-only
// history and opens a new one with the same agent and creator whose first
// message carries the recent conversation from the database, and it moves
// what was attached to the old chat (Router subscriptions bound to it, active
// chat wakeups) along. Channel (IM) chats are out of scope: they start a new
// context generation in place instead.
package chatiterate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/issueworkflow"
	"github.com/multica-ai/multica/server/internal/service"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/dbid"
	"github.com/multica-ai/multica/server/pkg/redact"
)

var (
	ErrNotFound    = errors.New("chat session not found")
	ErrArchived    = errors.New("chat session is archived")
	ErrChannelChat = errors.New("a chat connected to an external channel cannot be iterated; start a new context there instead")
	ErrBusy        = errors.New("the chat has a turn running; wait for it to finish")
	// ErrProjectMainChat: the project points at this chat (upstream MUL-11612),
	// so a new chat would leave the project with an archived one.
	ErrProjectMainChat = errors.New("a project's main chat cannot be continued in a new chat")
)

// Querier is the slice of a pgx pool or transaction the package reads with.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// TxStarter begins a transaction.
type TxStarter interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Service iterates chats.
type Service struct {
	DB         Querier
	Tx         TxStarter
	Queries    *db.Queries
	Thresholds Thresholds
	// Tasks queues the new chat's first turn when no waiting turn moved
	// along (M-498).
	Tasks *service.TaskService
	// OwnerTodoListedChats returns the chats listed for the owner's to-do
	// pilot (M-700), also while the book is off; nil means none listed.
	OwnerTodoListedChats func() []string
	// OwnerTodoBook reports whether a chat runs on the owner's to-do book's
	// rules (M-714), read inside the iteration once the book and the
	// bindings moved; nil means no chat does.
	OwnerTodoBook func(ctx context.Context, q Querier, workspaceID, chatSessionID string) (bool, error)
}

// Input names the chat to iterate and why.
type Input struct {
	WorkspaceID   pgtype.UUID
	ChatSessionID pgtype.UUID
	Trigger       string
	// ActorUserID is the member who asked, empty for an automatic trigger.
	ActorUserID     string
	EstimatedTokens int64
	Threshold       int64
	// ClaimingTaskID is a turn of the chat being claimed right now (AtClaim):
	// it has been dispatched but has not started, so it moves to the new chat
	// with the queued turns instead of making the chat busy.
	ClaimingTaskID pgtype.UUID
}

// Result is what one iteration changed.
type Result struct {
	Old           db.ChatSession
	New           db.ChatSession
	Carryover     db.ChatMessage
	Notice        db.ChatMessage
	Subscriptions []string
	Wakeups       []pgtype.UUID
	// OwnerTodos is how many items of the owner's to-do book moved.
	OwnerTodos int64
	// OwnerTodoPilot is whether the new chat continues the to-do pilot.
	OwnerTodoPilot bool
	// Turns are the chat turns that moved to the new chat: the queued ones,
	// and the claiming one when there is one.
	Turns []pgtype.UUID
	// Handoff is the input that asks the new chat's agent for its first reply
	// to the owner (BuildHandoff). When turns moved, it is written into the
	// input of the one that answers first; otherwise HandoffTask is the turn
	// queued for it. Both commit with the iteration, so the owner always hears
	// from the agent.
	Handoff     string
	HandoffTask db.AgentTaskQueue
	// SupersededTurns are moved turns that only carried an earlier
	// iteration's handoff and were cancelled because another turn answers
	// first (attachHandoff).
	SupersededTurns []db.AgentTaskQueue
}

// testHookBeforeCommit lets a test fail the transaction after every write.
var testHookBeforeCommit func() error

// Iterate continues the chat in a new chat, in one transaction:
//
//  1. active chat wakeups of the old chat move to the new chat;
//  2. Router subscriptions bound to the old chat are rebound to the new chat;
//  3. the old chat is checked: active, not a channel chat or a project's main
//     chat, no turn running or claimed (other than ClaimingTaskID);
//  4. the new chat is created with the same agent, creator, project and work
//     directory, titled with a continuation number, pinned when the old one
//     was, and unread from its carryover on;
//  5. the old chat is archived and its provider session pointer cleared;
//  6. a notice is left in the old chat and the carryover opens the new one;
//  7. the turns still waiting in the old chat (queued, deferred, and the one
//     being claimed) move to the new chat with the messages that are their
//     input, placed right after the carryover, so no turn that comes after
//     the threshold resumes the old session;
//  8. the handoff (BuildHandoff) joins the input of the moved turn that is
//     claimed first, or, when no claimable turn moved (none, or only retries
//     not due yet), a turn is queued in the new chat with the handoff as its
//     input.
//
// Locks are taken in the order the other writers of these rows use: a firing
// wakeup locks its row before the chat (ChatWakeupService.fire), and Router
// dispatch locks the subscription before the chat (Dispatcher.dispatchOne
// then EnqueueRouterChatRun). The new chat's id is chosen up front so the
// wakeups and bindings can point at it before the chat row is locked.
func (s *Service) Iterate(ctx context.Context, in Input) (Result, error) {
	newID := dbid.NewV7()
	if !newID.Valid {
		return Result{}, errors.New("chat iteration: could not generate an id for the new chat")
	}
	workspaceID := util.UUIDToString(in.WorkspaceID)
	oldID := util.UUIDToString(in.ChatSessionID)
	if s.Tasks == nil {
		return Result{}, errors.New("chat iteration: a task service is required to queue the new chat's first turn")
	}
	// Read before the transaction, like any chat enqueue (it may call out for
	// the runtime overlay); used only when no claimable turn moves along to
	// answer the owner first. A claim's own turn always moves along and
	// takes the handoff, so a claim skips it.
	var prepared service.PreparedChatIterationHandoff
	prepareErr := errors.New("no handoff turn was prepared for a claim")
	if !in.ClaimingTaskID.Valid {
		prepared, prepareErr = s.Tasks.PrepareChatIterationHandoff(ctx, in.ChatSessionID)
	}

	tx, err := s.Tx.Begin(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("begin chat iteration: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	qtx := s.Queries.WithTx(tx)
	var res Result

	rows, err := tx.Query(ctx, `
		UPDATE chat_wakeup SET chat_session_id = $3, updated_at = now()
		WHERE workspace_id = $1 AND chat_session_id = $2 AND status = 'active'
		RETURNING id`, in.WorkspaceID, in.ChatSessionID, newID)
	if err != nil {
		return Result{}, fmt.Errorf("move chat wakeups: %w", err)
	}
	if res.Wakeups, err = pgx.CollectRows(rows, pgx.RowTo[pgtype.UUID]); err != nil {
		return Result{}, fmt.Errorf("move chat wakeups: %w", err)
	}

	change := agentrouter.Change{ActorType: "system"}
	if in.ActorUserID != "" {
		change = agentrouter.Change{ActorType: "member", ActorID: in.ActorUserID, AuthorizedBy: in.ActorUserID}
	}
	if res.Subscriptions, err = agentrouter.MoveChatAnchors(ctx, tx, workspaceID, oldID, util.UUIDToString(newID), change); err != nil {
		return Result{}, err
	}

	if _, err := qtx.LockChatSessionForRuntimeBind(ctx, in.ChatSessionID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Result{}, ErrNotFound
		}
		return Result{}, fmt.Errorf("lock chat session: %w", err)
	}
	old, err := qtx.GetChatSession(ctx, in.ChatSessionID)
	if err != nil {
		return Result{}, fmt.Errorf("reload chat session: %w", err)
	}
	if old.WorkspaceID != in.WorkspaceID {
		return Result{}, ErrNotFound
	}
	if old.Status != "active" {
		return Result{}, ErrArchived
	}
	if old.IsProjectMain {
		return Result{}, ErrProjectMainChat
	}
	if channel, err := IsChannelChat(ctx, tx, old.ID); err != nil {
		return Result{}, err
	} else if channel {
		return Result{}, ErrChannelChat
	}
	// The owner's to-do book follows the chat (M-700). Moved under the chat
	// lock: a to-do write holds the chat FOR SHARE, so one that started
	// before has committed and moves too, and one after sees the chat
	// archived.
	if res.OwnerTodos, err = agentrouter.MoveOwnerTodos(ctx, tx, workspaceID, oldID, util.UUIDToString(newID)); err != nil {
		return Result{}, err
	}
	// The pilot moves with the book, also while the book is off, so turning
	// it back on finds the book and its pilot in the same chat.
	var listed []string
	if s.OwnerTodoListedChats != nil {
		listed = s.OwnerTodoListedChats()
	}
	if res.OwnerTodoPilot, err = agentrouter.CarryOwnerTodoPilot(ctx, tx, workspaceID, oldID, util.UUIDToString(newID), listed); err != nil {
		return Result{}, err
	}
	turns, owners, err := waitingTurns(ctx, tx, old.ID, in.ClaimingTaskID)
	if err != nil {
		return Result{}, err
	}
	res.Turns = turns
	material, err := s.loadMaterial(ctx, tx, old, res.Subscriptions, owners)
	if err != nil {
		return Result{}, err
	}
	material.Trigger, material.EstimatedTokens, material.Threshold = in.Trigger, in.EstimatedTokens, in.Threshold
	material.Wakeups = len(res.Wakeups)
	material.Turns = len(res.Turns)
	if s.OwnerTodoBook != nil {
		if material.OwnerTodoBook, err = s.OwnerTodoBook(ctx, tx, workspaceID, util.UUIDToString(newID)); err != nil {
			return Result{}, fmt.Errorf("owner to-do book of the new chat: %w", err)
		}
	}
	if material.OwnerAsks, err = loadOwnerAsks(ctx, tx, old.ID); err != nil {
		return Result{}, err
	}
	if material.OwnerAsks == "" {
		// The chat being iterated may itself be a continuation whose handoff
		// is still waiting: no reply restated its open items yet.
		if material.OwnerAsks, err = pendingOwnerAsks(ctx, tx, owners); err != nil {
			return Result{}, err
		}
	}
	if err := loadOpenItemCards(ctx, tx, material.OpenItems); err != nil {
		return Result{}, err
	}
	// The long texts were masked as they were read, before any cut; this also
	// covers the titles.
	res.Handoff = redact.Comment(BuildHandoff(material))

	if _, err := qtx.LockWorkspaceForChatSessionCreate(ctx, old.WorkspaceID); err != nil {
		return Result{}, fmt.Errorf("lock workspace: %w", err)
	}
	projectID := old.ProjectID
	if projectID.Valid {
		if _, err := qtx.LockProjectForChatSessionCreate(ctx, db.LockProjectForChatSessionCreateParams{ID: projectID, WorkspaceID: old.WorkspaceID}); err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				return Result{}, fmt.Errorf("lock project: %w", err)
			}
			projectID = pgtype.UUID{}
		}
	}
	title := NextTitle(old.Title, material.AgentName)
	created, err := qtx.CreateChatSession(ctx, db.CreateChatSessionParams{
		ID:          newID,
		WorkspaceID: old.WorkspaceID,
		AgentID:     old.AgentID,
		CreatorID:   old.CreatorID,
		Title:       title,
		ProjectID:   projectID,
	})
	if err != nil {
		return Result{}, fmt.Errorf("create chat session: %w", err)
	}
	if _, err := qtx.MarkChatSessionExplicitlyCreated(ctx, created.ID); err != nil {
		return Result{}, fmt.Errorf("mark chat session explicit: %w", err)
	}
	if old.WorkDir.Valid {
		if _, err := tx.Exec(ctx, `UPDATE chat_session SET work_dir = $2 WHERE id = $1`, created.ID, old.WorkDir); err != nil {
			return Result{}, fmt.Errorf("carry work dir: %w", err)
		}
	}

	if _, err := qtx.SetChatSessionArchived(ctx, db.SetChatSessionArchivedParams{ID: old.ID, Archived: true}); err != nil {
		return Result{}, fmt.Errorf("archive chat session: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE chat_session SET session_id = NULL WHERE id = $1`, old.ID); err != nil {
		return Result{}, fmt.Errorf("clear session pointer: %w", err)
	}

	// Read before the notice is written and the waiting turns move out: this
	// is where the old chat stood in its owner's chat list.
	activity, err := lastActivity(ctx, tx, old.ID)
	if err != nil {
		return Result{}, err
	}
	if res.Carryover, err = qtx.CreateChatMessage(ctx, db.CreateChatMessageParams{
		ID:            dbid.NewV7(),
		ChatSessionID: created.ID,
		Role:          "assistant",
		Content:       redact.Comment(BuildCarryover(material)),
		MessageKind:   pgtype.Text{String: KindCarryover, Valid: true},
	}); err != nil {
		return Result{}, fmt.Errorf("write carryover: %w", err)
	}
	// The chat list orders chats by their latest message, so a carryover
	// stamped now() would lift the new chat above chats that were more recent
	// than the old one. Dating it at the old chat's latest activity puts the
	// new chat where the old one was (M-492).
	if activity.Valid && activity.Time.Before(res.Carryover.CreatedAt.Time) {
		if _, err := tx.Exec(ctx, `UPDATE chat_message SET created_at = $2 WHERE id = $1`, res.Carryover.ID, activity); err != nil {
			return Result{}, fmt.Errorf("date carryover: %w", err)
		}
		res.Carryover.CreatedAt = activity
	}
	// The new chat opens unread, and pinned when the old one was. Its read
	// cursor and the carryover were both stamped with this transaction's
	// now(), which would count the carryover as already read; moving the
	// cursor just before it leaves the carryover as the one unread message.
	if _, err := tx.Exec(ctx, `
		UPDATE chat_session SET last_read_at = $2::timestamptz - interval '1 microsecond', pinned_at = $3
		WHERE id = $1`, created.ID, res.Carryover.CreatedAt, old.PinnedAt); err != nil {
		return Result{}, fmt.Errorf("mark new chat unread: %w", err)
	}
	if res.Notice, err = qtx.CreateChatMessage(ctx, db.CreateChatMessageParams{
		ID:            dbid.NewV7(),
		ChatSessionID: old.ID,
		Role:          "assistant",
		Content:       BuildNotice(title, util.UUIDToString(created.ID), material),
		MessageKind:   pgtype.Text{String: KindNotice, Valid: true},
	}); err != nil {
		return Result{}, fmt.Errorf("write notice: %w", err)
	}
	if err := moveTurns(ctx, tx, old.ID, created.ID, res.Carryover.CreatedAt, turns, owners); err != nil {
		return Result{}, err
	}
	attached, superseded, err := attachHandoff(ctx, tx, created.ID, in.ClaimingTaskID, turns, res.Handoff)
	if err != nil {
		return Result{}, err
	}
	res.SupersededTurns = superseded
	if !attached {
		// No moved turn is claimable now (none moved, or only retries not
		// due yet): a turn of its own answers the owner first.
		if prepareErr != nil {
			return Result{}, fmt.Errorf("prepare the new chat's first turn: %w", prepareErr)
		}
		if res.HandoffTask, err = s.Tasks.EnqueueChatIterationHandoffTx(ctx, tx, created, res.Handoff, prepared); err != nil {
			return Result{}, fmt.Errorf("queue the new chat's first turn: %w", err)
		}
	}
	if err := qtx.TouchChatSession(ctx, created.ID); err != nil {
		return Result{}, fmt.Errorf("touch chat session: %w", err)
	}

	if testHookBeforeCommit != nil {
		if err := testHookBeforeCommit(); err != nil {
			return Result{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Result{}, fmt.Errorf("commit chat iteration: %w", err)
	}
	if len(res.Subscriptions) > 0 {
		// The moved subscriptions' pending events now go to the new chat.
		agentrouter.AnnounceChatsPending(ctx, s.DB, oldID, util.UUIDToString(newID))
	}
	if res.HandoffTask.ID.Valid {
		s.Tasks.FinalizeChatIterationHandoff(ctx, res.HandoffTask)
	}
	for _, task := range res.SupersededTurns {
		s.Tasks.FinalizeSupersededChatIterationHandoff(ctx, task)
	}
	if res.Old, err = s.Queries.GetChatSession(ctx, old.ID); err != nil {
		return Result{}, fmt.Errorf("reload archived chat: %w", err)
	}
	if res.New, err = s.Queries.GetChatSession(ctx, created.ID); err != nil {
		return Result{}, fmt.Errorf("reload new chat: %w", err)
	}
	return res, nil
}

// testHookBeforeLockTurns lets a test change the chat's turns from another
// transaction just before waitingTurns locks them.
var testHookBeforeLockTurns func()

// waitingTurns locks the old chat's turns that have not been claimed (and the
// one being claimed) and returns them with the ids that own their input
// messages. It fails with ErrBusy while another turn is claimed or running:
// that turn may already have read the old session, and it ends before the chat
// is checked again.
//
// The check runs after the lock, so it sees every claim committed before the
// lock was taken: a turn claimed in between is no longer queued and shows up
// as dispatched, and a turn whose claim is still in flight holds its row lock,
// is skipped by SKIP LOCKED, and shows up as a queued turn that was not
// locked. A claim that starts after the lock cannot take a locked turn; and no
// new turn can be queued meanwhile, because enqueueing locks the chat row,
// which Iterate holds.
func waitingTurns(ctx context.Context, tx pgx.Tx, chatID, claiming pgtype.UUID) ([]pgtype.UUID, []pgtype.UUID, error) {
	if testHookBeforeLockTurns != nil {
		testHookBeforeLockTurns()
	}
	rows, err := tx.Query(ctx, `
		SELECT id, COALESCE(chat_input_task_id, id)
		FROM agent_task_queue
		WHERE chat_session_id = $1
		  AND (status IN ('queued', 'deferred') OR (id = $2 AND status = 'dispatched'))
		ORDER BY created_at, id
		FOR UPDATE SKIP LOCKED`, chatID, claiming)
	if err != nil {
		return nil, nil, fmt.Errorf("lock queued chat turns: %w", err)
	}
	var turns, owners []pgtype.UUID
	for rows.Next() {
		var id, owner pgtype.UUID
		if err := rows.Scan(&id, &owner); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("lock queued chat turns: %w", err)
		}
		turns, owners = append(turns, id), append(owners, owner)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("lock queued chat turns: %w", err)
	}
	var busy bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1 FROM agent_task_queue
		    WHERE chat_session_id = $1
		      AND NOT (id = ANY(COALESCE($3::uuid[], '{}'::uuid[])))
		      AND (status IN ('queued', 'deferred')
		           OR (id IS DISTINCT FROM $2 AND status IN ('dispatched', 'waiting_local_directory', 'running'))))`,
		chatID, claiming, turns).Scan(&busy); err != nil {
		return nil, nil, fmt.Errorf("check chat turns: %w", err)
	}
	if busy {
		return nil, nil, ErrBusy
	}
	if claiming.Valid && !slices.Contains(turns, claiming) {
		// The turn being claimed is no longer a dispatched turn of this chat
		// that this transaction holds; it cannot be moved.
		return nil, nil, ErrBusy
	}
	return turns, owners, nil
}

// moveTurns moves turns to the new chat with their input messages, which keep
// their order and are placed just after the carryover (at), so the new chat
// reads carryover, question, answer.
//
// Each input lands a microsecond after the one before it, starting just after
// the carryover, unless it was sent later than that. The carryover is dated at
// the old chat's latest activity (M-492), which already counts every input
// that the chat list counts, so the new chat's latest message stays where the
// old chat stood: spreading the inputs by their original gaps would push the
// last one past the old chat's activity by as much as the gaps add up to.
// Inputs the list does not count (Router batches) may be later than the
// carryover and keep their own time.
func moveTurns(ctx context.Context, tx pgx.Tx, fromChatID, toChatID pgtype.UUID, at pgtype.Timestamptz, turns, owners []pgtype.UUID) error {
	if len(turns) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE agent_task_queue SET chat_session_id = $2 WHERE id = ANY($1::uuid[])`, turns, toChatID); err != nil {
		return fmt.Errorf("move queued chat turns: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		WITH input AS (
		    SELECT id, created_at, row_number() OVER (ORDER BY created_at, id) AS n
		    FROM chat_message
		    WHERE chat_session_id = $1 AND role = 'user' AND task_id = ANY($3::uuid[])
		)
		UPDATE chat_message m
		SET chat_session_id = $2,
		    created_at = GREATEST(input.created_at, $4::timestamptz + input.n * interval '1 microsecond')
		FROM input WHERE m.id = input.id`, fromChatID, toChatID, owners, at); err != nil {
		return fmt.Errorf("move queued chat input: %w", err)
	}
	return nil
}

// lastActivity is the time of a chat's latest message as the chat list counts
// it (ListChatSessionsByCreator's latest-message lateral: channel commands,
// Router batches, handoffs and the silent replies to batches do not count), or
// an invalid time for a chat without one.
func lastActivity(ctx context.Context, q Querier, chatID pgtype.UUID) (pgtype.Timestamptz, error) {
	var at pgtype.Timestamptz
	err := q.QueryRow(ctx, `
		SELECT max(m.created_at) FROM chat_message m
		WHERE m.chat_session_id = $1
		  AND m.message_kind != 'channel_command'
		  AND m.message_kind != 'router_batch'
		  AND m.message_kind != 'chat_iteration_handoff'
		  AND NOT (m.message_kind = 'no_response' AND EXISTS (
		      SELECT 1 FROM agent_task_queue t
		      JOIN chat_message b ON b.task_id = COALESCE(t.chat_input_task_id, t.id)
		      WHERE t.id = m.task_id AND b.role = 'user' AND b.message_kind = 'router_batch'))`, chatID).Scan(&at)
	if err != nil {
		return pgtype.Timestamptz{}, fmt.Errorf("read chat activity: %w", err)
	}
	return at, nil
}

// IsChannelChat reports whether a chat is connected to an external channel.
func IsChannelChat(ctx context.Context, q Querier, chatSessionID pgtype.UUID) (bool, error) {
	var bound bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM channel_chat_session_binding WHERE chat_session_id = $1)
		    OR EXISTS (SELECT 1 FROM lark_chat_session_binding WHERE chat_session_id = $1)`, chatSessionID).Scan(&bound)
	if err != nil {
		return false, fmt.Errorf("read channel binding: %w", err)
	}
	return bound, nil
}

// chatSubscriptions returns the Router subscriptions bound to a chat.
func chatSubscriptions(ctx context.Context, q Querier, chatSessionID pgtype.UUID) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT subscription_id::text FROM router_chat_anchor WHERE chat_session_id = $1 ORDER BY subscription_id`, chatSessionID)
	if err != nil {
		return nil, fmt.Errorf("read router bindings: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("read router bindings: %w", err)
	}
	return ids, nil
}

// IsSuperAgentChat reports whether a Router subscription is bound to a chat.
func IsSuperAgentChat(ctx context.Context, q Querier, chatSessionID pgtype.UUID) (bool, error) {
	var bound bool
	if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM router_chat_anchor WHERE chat_session_id = $1)`, chatSessionID).Scan(&bound); err != nil {
		return false, fmt.Errorf("read router binding: %w", err)
	}
	return bound, nil
}

// historyLimit caps how many messages are read for the carryover; the byte
// budget keeps far fewer.
const historyLimit = 200

// maxBatchRead caps how many characters of an event batch are read: enough for
// the rules it opens with and all its events, which are what is kept of it.
const maxBatchRead = 20_000

// loadMaterial reads what the carryover is built from. The input of turns
// owned by inputOwners is left out: those messages move to the new chat.
func (s *Service) loadMaterial(ctx context.Context, q Querier, old db.ChatSession, subscriptions []string, inputOwners []pgtype.UUID) (Material, error) {
	m := Material{
		OldTitle:      old.Title,
		OldChatID:     util.UUIDToString(old.ID),
		SuperAgent:    len(subscriptions) > 0,
		Subscriptions: len(subscriptions),
	}
	if err := q.QueryRow(ctx, `SELECT name FROM agent WHERE id = $1`, old.AgentID).Scan(&m.AgentName); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Material{}, fmt.Errorf("load agent name: %w", err)
	}
	rows, err := q.Query(ctx, `
		SELECT role, left(content, CASE WHEN message_kind = 'router_batch' THEN $8::int ELSE $3::int END), message_kind, COALESCE(failure_reason, ''), created_at
		FROM chat_message
		WHERE chat_session_id = $1
		  AND message_kind NOT IN ('no_response', 'channel_command', 'onboarding_kickoff', $4, $5, $7)
		  AND NOT (role = 'user' AND task_id IS NOT NULL AND task_id = ANY(COALESCE($6::uuid[], '{}'::uuid[])))
		ORDER BY created_at DESC, id DESC
		LIMIT $2`, old.ID, historyLimit, maxMessageBytes+redactMargin, KindCarryover, KindNotice, inputOwners, KindHandoff, maxBatchRead)
	if err != nil {
		return Material{}, fmt.Errorf("load chat history: %w", err)
	}
	history, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (HistoryMessage, error) {
		var h HistoryMessage
		var at time.Time
		err := r.Scan(&h.Role, &h.Content, &h.Kind, &h.FailureReason, &at)
		h.Content = redact.Comment(h.Content)
		h.CreatedAt = at
		return h, err
	})
	if err != nil {
		return Material{}, fmt.Errorf("load chat history: %w", err)
	}
	for i, j := 0, len(history)-1; i < j; i, j = i+1, j-1 {
		history[i], history[j] = history[j], history[i]
	}
	m.History = history
	if m.SuperAgent {
		if m.OpenItems, err = openItems(ctx, q, old.WorkspaceID, subscriptions); err != nil {
			return Material{}, err
		}
	}
	return m, nil
}

// openItems lists the issues the subscriptions track that wait on a person:
// not in backlog, in progress, done or closed (a status's category is 'closed'
// or, in older rows, 'cancelled'), and in a status whose
// step in the issue's project workflow hands the issue to no one (a project
// without a workflow uses the workspace default; no workflow at all hands
// nothing off). Newest change first.
func openItems(ctx context.Context, q Querier, workspaceID pgtype.UUID, subscriptions []string) ([]OpenItem, error) {
	rows, err := q.Query(ctx, `
		SELECT id, key, title, status, status_name, project_workflow FROM (
		    SELECT DISTINCT ON (i.id) i.id,
		           w.issue_prefix || '-' || i.number AS key, i.title, i.status,
		           COALESCE(st.name, i.status) AS status_name,
		           COALESCE(p.workflow_id::text, '') AS project_workflow, i.updated_at
		    FROM router_issue_seen seen
		    JOIN issue i ON i.id = seen.issue_id AND i.workspace_id = seen.workspace_id
		    JOIN workspace w ON w.id = i.workspace_id
		    LEFT JOIN issue_status st ON st.workspace_id = i.workspace_id AND st.key = i.status
		    LEFT JOIN project p ON p.id = i.project_id
		    WHERE seen.workspace_id = $1 AND seen.subscription_id = ANY($2::uuid[])
		      AND i.status NOT IN ('backlog', 'in_progress', 'done', 'cancelled')
		      AND COALESCE(st.category, '') NOT IN ('backlog', 'done', 'cancelled', 'closed')
		    ORDER BY i.id
		) x
		ORDER BY updated_at DESC
		LIMIT $3`, workspaceID, subscriptions, maxOpenItems*3)
	if err != nil {
		return nil, fmt.Errorf("load open items: %w", err)
	}
	type candidate struct {
		item     OpenItem
		status   string
		workflow string
	}
	cands, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (candidate, error) {
		var c candidate
		err := r.Scan(&c.item.IssueID, &c.item.Key, &c.item.Title, &c.status, &c.item.StatusName, &c.workflow)
		return c, err
	})
	if err != nil {
		return nil, fmt.Errorf("load open items: %w", err)
	}
	if len(cands) == 0 {
		return nil, nil
	}
	workflows, defaultID, err := loadWorkflows(ctx, q, workspaceID)
	if err != nil {
		return nil, err
	}
	var out []OpenItem
	for _, c := range cands {
		id := c.workflow
		if id == "" {
			id = defaultID
		}
		if step, ok := workflows[id][c.status]; ok && step.HandsOff() {
			continue
		}
		out = append(out, c.item)
	}
	return out, nil
}

func loadWorkflows(ctx context.Context, q Querier, workspaceID pgtype.UUID) (map[string]map[string]issueworkflow.Step, string, error) {
	rows, err := q.Query(ctx, `SELECT id::text, steps, is_default FROM issue_workflow WHERE workspace_id = $1`, workspaceID)
	if err != nil {
		return nil, "", fmt.Errorf("load workflows: %w", err)
	}
	defer rows.Close()
	out := map[string]map[string]issueworkflow.Step{}
	defaultID := ""
	for rows.Next() {
		var id string
		var raw []byte
		var isDefault bool
		if err := rows.Scan(&id, &raw, &isDefault); err != nil {
			return nil, "", fmt.Errorf("load workflows: %w", err)
		}
		steps, err := issueworkflow.DecodeSteps(raw)
		if err != nil {
			continue
		}
		byKey := make(map[string]issueworkflow.Step, len(steps))
		for _, st := range steps {
			byKey[st.StatusKey] = st
		}
		out[id] = byKey
		if isDefault {
			defaultID = id
		}
	}
	return out, defaultID, rows.Err()
}
