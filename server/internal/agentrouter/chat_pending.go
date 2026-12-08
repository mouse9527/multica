// Added by the mouse9527/multica fork: pending events in a Super Agent chat (M-659).

package agentrouter

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/multica-ai/multica/server/internal/events"
)

// A Super Agent chat receives its scopes' events in batches: a batch is due
// debounce_seconds after its last event (or max_wait_seconds after its first),
// and dispatch looks for due batches every DispatchInterval. Until then the
// chat shows nothing, so the owner cannot tell a quiet scope from a stopped
// Super Agent. ChatPending lists what the chat will be sent and when;
// SendChatNow sends it right away through the same dispatch path.

// EventChatRouterPending tells a chat's creator that what the chat has
// pending changed. It carries the chat id only: the client reads the list
// back through the API, which applies its own checks. The "chat:" prefix
// makes the realtime layer deliver it to the chat's creator only.
const EventChatRouterPending = "chat:router_pending"

// MaxChatPendingEvents bounds how many pending events ChatPending lists; the
// count covers them all.
const MaxChatPendingEvents = 50

// ErrSendNowUnavailable: this process does not dispatch batches into chats
// (router_dispatch or router_chat was off at startup).
var ErrSendNowUnavailable = errors.New("router: batches are not dispatched into chats")

// ChatPending is what a Super Agent chat has waiting to be sent.
type ChatPending struct {
	ChatSessionID string             `json:"chat_session_id"`
	Count         int                `json:"count"`
	Events        []ChatPendingEvent `json:"events"`
	// DueAt is when the earliest batch becomes due; EstimatedAt adds one
	// dispatch interval, the latest a dispatch pass picks it up. Both are
	// null with nothing pending.
	DueAt       *time.Time `json:"due_at"`
	EstimatedAt *time.Time `json:"estimated_at"`
	// Blocked: the chat's previous batch turn has not finished, and the next
	// batch waits for it.
	Blocked                 bool `json:"blocked"`
	DispatchIntervalSeconds int  `json:"dispatch_interval_seconds"`
}

// ChatPendingEvent is one event a chat will be sent, as the owner reads it.
type ChatPendingEvent struct {
	ID              string    `json:"id"`
	SubscriptionID  string    `json:"subscription_id"`
	Kind            string    `json:"kind"`
	IssueID         string    `json:"issue_id"`
	IssueIdentifier string    `json:"issue_identifier"`
	IssueTitle      string    `json:"issue_title"`
	ActorType       *string   `json:"actor_type"`
	ActorID         *string   `json:"actor_id"`
	ActorName       string    `json:"actor_name"`
	FromStatus      string    `json:"from_status"`
	ToStatus        string    `json:"to_status"`
	ToAssigneeType  string    `json:"to_assignee_type"`
	ToAssigneeID    string    `json:"to_assignee_id"`
	ToAssigneeName  string    `json:"to_assignee_name"`
	OccurredAt      time.Time `json:"occurred_at"`
}

// chatPendingSub is a subscription whose batches go to the chat, with the
// span of its pending events (nil when it has none).
type chatPendingSub struct {
	ID       string
	AgentID  string
	FirstAt  *time.Time
	LastAt   *time.Time
	Debounce int
	MaxWait  int
}

// dueAt is when the subscription's batch becomes due, the condition
// dueSubscriptions checks.
func (s chatPendingSub) dueAt() *time.Time {
	if s.FirstAt == nil || s.LastAt == nil {
		return nil
	}
	due := s.LastAt.Add(time.Duration(s.Debounce) * time.Second)
	if capAt := s.FirstAt.Add(time.Duration(s.MaxWait) * time.Second); capAt.Before(due) {
		due = capAt
	}
	return &due
}

// chatPendingSubs lists the subscriptions whose batches dispatch would send to
// the chat now: bound to it, dispatching (enabled, not paused, with an anchor
// issue), and the chat still active with their agent. Events of any other
// subscription are not on their way to this chat.
func chatPendingSubs(ctx context.Context, q Querier, workspaceID, chatSessionID string) ([]chatPendingSub, error) {
	rows, err := q.Query(ctx, `
		SELECT s.id::text, s.agent_id::text, p.first_at, p.last_at, s.debounce_seconds, s.max_wait_seconds
		FROM router_chat_anchor ca
		JOIN router_subscription s ON s.id = ca.subscription_id AND s.workspace_id = $1::uuid
		JOIN chat_session cs ON cs.id = ca.chat_session_id AND cs.status = 'active' AND cs.agent_id = s.agent_id
		LEFT JOIN LATERAL (
		    SELECT min(e.created_at) AS first_at, max(e.created_at) AS last_at
		    FROM router_event e
		    WHERE e.subscription_id = s.id AND e.consumed_task_id IS NULL AND NOT e.is_self
		) p ON true
		WHERE ca.workspace_id = $1::uuid AND ca.chat_session_id = $2::uuid
		  AND s.enabled AND s.paused_reason IS NULL AND s.anchor_issue_id IS NOT NULL
		ORDER BY p.first_at NULLS LAST, s.id`, workspaceID, chatSessionID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (chatPendingSub, error) {
		var s chatPendingSub
		err := r.Scan(&s.ID, &s.AgentID, &s.FirstAt, &s.LastAt, &s.Debounce, &s.MaxWait)
		return s, err
	})
}

// ChatPending returns what the chat will be sent: the events others caused
// (the Super Agent's own never show, as they never show in a batch), oldest
// first, and when. Events on issues in hiddenProjects are left out of the
// list and the count.
func (s *Store) ChatPending(ctx context.Context, workspaceID, chatSessionID string, hiddenProjects []string) (ChatPending, error) {
	out := ChatPending{
		ChatSessionID:           chatSessionID,
		Events:                  []ChatPendingEvent{},
		DispatchIntervalSeconds: int(DispatchInterval / time.Second),
	}
	if hiddenProjects == nil {
		hiddenProjects = []string{}
	}
	subs, err := chatPendingSubs(ctx, s.DB, workspaceID, chatSessionID)
	if err != nil || len(subs) == 0 {
		return out, err
	}
	ids := make([]string, 0, len(subs))
	for _, sub := range subs {
		ids = append(ids, sub.ID)
		if due := sub.dueAt(); due != nil && (out.DueAt == nil || due.Before(*out.DueAt)) {
			out.DueAt = due
		}
	}
	rows, err := s.DB.Query(ctx, `
		SELECT e.id::text, e.subscription_id::text, e.kind, COALESCE(e.issue_id::text, ''),
		       COALESCE(w.issue_prefix || '-' || i.number, ''), COALESCE(i.title, ''),
		       e.actor_type, e.actor_id::text, COALESCE(a.name, u.name, ''),
		       CASE WHEN e.kind = 'status_changed' THEN COALESCE(e.payload->>'from', '') ELSE '' END,
		       CASE WHEN e.kind = 'status_changed' THEN COALESCE(e.payload->>'to', '') ELSE '' END,
		       CASE WHEN e.kind = 'assignee_changed' THEN COALESCE(e.payload->'to'->>'type', '') ELSE '' END,
		       CASE WHEN e.kind = 'assignee_changed' THEN COALESCE(e.payload->'to'->>'id', '') ELSE '' END,
		       COALESCE(ta.name, tu.name, ''),
		       e.occurred_at, count(*) OVER ()
		FROM router_event e
		LEFT JOIN issue i ON i.id = e.issue_id
		LEFT JOIN workspace w ON w.id = i.workspace_id
		LEFT JOIN agent a ON e.actor_type = 'agent' AND a.id = e.actor_id
		LEFT JOIN "user" u ON e.actor_type = 'member' AND u.id = e.actor_id
		LEFT JOIN agent ta ON e.kind = 'assignee_changed' AND e.payload->'to'->>'type' = 'agent'
		     AND ta.id::text = e.payload->'to'->>'id'
		LEFT JOIN "user" tu ON e.kind = 'assignee_changed' AND e.payload->'to'->>'type' = 'member'
		     AND tu.id::text = e.payload->'to'->>'id'
		WHERE e.subscription_id = ANY($1::uuid[]) AND e.consumed_task_id IS NULL AND NOT e.is_self
		  AND (i.project_id IS NULL OR NOT (i.project_id = ANY($2::uuid[])))
		ORDER BY e.created_at, e.id
		LIMIT $3`, ids, hiddenProjects, MaxChatPendingEvents)
	if err != nil {
		return out, err
	}
	evs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ChatPendingEvent, error) {
		var ev ChatPendingEvent
		err := r.Scan(&ev.ID, &ev.SubscriptionID, &ev.Kind, &ev.IssueID, &ev.IssueIdentifier, &ev.IssueTitle,
			&ev.ActorType, &ev.ActorID, &ev.ActorName, &ev.FromStatus, &ev.ToStatus,
			&ev.ToAssigneeType, &ev.ToAssigneeID, &ev.ToAssigneeName, &ev.OccurredAt, &out.Count)
		return ev, err
	})
	if err != nil {
		return out, err
	}
	if len(evs) == 0 {
		// Only events the reader cannot see are pending: show nothing.
		out.Count, out.DueAt = 0, nil
		return out, nil
	}
	out.Events = evs
	if err := s.DB.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1 FROM router_dispatch dp
		    LEFT JOIN agent_task_queue t ON t.id = dp.task_id
		    WHERE dp.settled_at IS NULL
		      AND (dp.subscription_id = ANY($1::uuid[]) OR t.chat_session_id = $2::uuid))`,
		ids, chatSessionID).Scan(&out.Blocked); err != nil {
		return out, err
	}
	estimated := out.DueAt.Add(DispatchInterval)
	out.EstimatedAt = &estimated
	return out, nil
}

// SendNowResult is what SendChatNow did.
type SendNowResult struct {
	// Dispatched is how many batches it queued into the chat: 0 when another
	// dispatch got there first, the previous batch turn is still open, or
	// nothing was pending.
	Dispatched int `json:"dispatched"`
}

// SendChatNow sends the chat's pending batches now instead of when they
// become due. It goes through dispatchOne, so a batch it sends is the batch
// the scheduler would have sent, and the same locks keep the two from
// sending one batch twice: each dispatch holds the subscription's and the
// chat's advisory locks and consumes only events still unconsumed, and the
// chat takes one batch turn at a time. Finished turns are settled first, so
// a turn that has just ended does not hold the batch back.
func (d *Dispatcher) SendChatNow(ctx context.Context, workspaceID, chatSessionID string) (SendNowResult, error) {
	var res SendNowResult
	if !d.Chat {
		return res, ErrSendNowUnavailable
	}
	if _, _, err := d.settle(ctx, workspaceID); err != nil {
		return res, err
	}
	subs, err := chatPendingSubs(ctx, d.Store.DB, workspaceID, chatSessionID)
	if err != nil {
		return res, err
	}
	var errs []error
	for _, sub := range subs {
		if sub.FirstAt == nil {
			continue
		}
		outcome, notice, err := d.dispatchOne(ctx, dueSub{ID: sub.ID, WorkspaceID: workspaceID, AgentID: sub.AgentID})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if notice != "" && d.Notices != nil {
			d.Notices.Deliver(ctx, notice)
		}
		if outcome != outcomeWaiting {
			announcePending(ctx, d.Store.DB, []string{sub.ID})
		}
		if outcome == outcomeDispatched {
			res.Dispatched++
			d.Logger.Info("router: batch sent on request", "subscription_id", sub.ID, "chat_session_id", chatSessionID)
		}
	}
	return res, errors.Join(errs...)
}

// activeChatDispatcher is the dispatcher this process registered, when it
// dispatches batches into chats.
var activeChatDispatcher atomic.Pointer[Dispatcher]

// SendChatNow sends a chat's pending batches through this process's
// dispatcher. ErrSendNowUnavailable when there is none.
func SendChatNow(ctx context.Context, workspaceID, chatSessionID string) (SendNowResult, error) {
	d := activeChatDispatcher.Load()
	if d == nil {
		return SendNowResult{}, ErrSendNowUnavailable
	}
	return d.SendChatNow(ctx, workspaceID, chatSessionID)
}

// pendingBus is where announcePending publishes; nil while batches are not
// dispatched into chats, and then nothing is announced.
var pendingBus atomic.Pointer[events.Bus]

// announcePending tells the creator of each chat bound to subscriptionIDs
// that what the chat has pending may have changed. It is best effort: a lost
// announcement leaves the chat's list stale until the next one or a
// reconnect.
func announcePending(ctx context.Context, q Querier, subscriptionIDs []string) {
	bus := pendingBus.Load()
	if bus == nil || len(subscriptionIDs) == 0 {
		return
	}
	rows, err := q.Query(ctx, `
		SELECT DISTINCT cs.id::text, cs.workspace_id::text, cs.creator_id::text
		FROM router_chat_anchor ca
		JOIN chat_session cs ON cs.id = ca.chat_session_id
		WHERE ca.subscription_id = ANY($1::uuid[])`, subscriptionIDs)
	if err != nil {
		slog.Debug("router: announcing pending events failed", "error", err)
		return
	}
	type chat struct{ id, ws, creator string }
	chats, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (chat, error) {
		var c chat
		err := r.Scan(&c.id, &c.ws, &c.creator)
		return c, err
	})
	if err != nil {
		slog.Debug("router: announcing pending events failed", "error", err)
		return
	}
	for _, c := range chats {
		publishChatPending(bus, c.ws, c.id, c.creator)
	}
}

// announceWorkspacePending announces every chat-bound subscription of the
// workspace, for a reconcile pass that added events without saying where.
func announceWorkspacePending(ctx context.Context, q Querier, workspaceID string) {
	if pendingBus.Load() == nil {
		return
	}
	rows, err := q.Query(ctx, `SELECT subscription_id::text FROM router_chat_anchor WHERE workspace_id = $1::uuid`, workspaceID)
	if err != nil {
		slog.Debug("router: announcing pending events failed", "error", err)
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		slog.Debug("router: announcing pending events failed", "error", err)
		return
	}
	announcePending(ctx, q, ids)
}

func publishChatPending(bus *events.Bus, workspaceID, chatSessionID, creatorID string) {
	bus.Publish(events.Event{
		Type:               EventChatRouterPending,
		WorkspaceID:        workspaceID,
		ActorType:          "system",
		ChatSessionID:      chatSessionID,
		ChatSessionOwnerID: creatorID,
		Payload:            map[string]any{"chat_session_id": chatSessionID},
	})
}
