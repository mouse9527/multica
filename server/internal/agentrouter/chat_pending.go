// Added by the mouse9527/multica fork: pending events in a Super Agent chat (M-659), sent when due (M-671).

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
// and goes out then (due_timer.go), or at the next dispatch pass when its
// timer was lost. Until then the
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
	// DueAt is when the earliest batch becomes due. EstimatedAt is when it
	// goes out: at DueAt, when its due timer sends it; once DueAt has passed
	// without it going out (its timer was lost, or a turn held it back), one
	// dispatch interval after DueAt, when a dispatch pass picks it up. Both
	// are null with nothing pending.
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

// chatPendingSub is a subscription whose batches go to the chat, with when
// its oldest pending event was captured (nil when it has none).
type chatPendingSub struct {
	ID      string
	AgentID string
	FirstAt *time.Time
}

// chatPendingSubs lists the subscriptions whose batches dispatch would send to
// the chat now: bound to it, dispatching (enabled, not paused, with an anchor
// issue), and the chat still active with their agent. Events of any other
// subscription are not on their way to this chat.
func chatPendingSubs(ctx context.Context, q Querier, workspaceID, chatSessionID string) ([]chatPendingSub, error) {
	rows, err := q.Query(ctx, `
		WITH subs AS (`+chatPendingSubsSQL+`)
		SELECT s.id::text, s.agent_id::text, p.first_at
		FROM subs s
		LEFT JOIN LATERAL (
		    SELECT min(e.created_at) AS first_at
		    FROM router_event e
		    WHERE e.subscription_id = s.id AND e.consumed_task_id IS NULL AND NOT e.is_self
		) p ON true
		ORDER BY p.first_at NULLS LAST, s.id`, workspaceID, chatSessionID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (chatPendingSub, error) {
		var s chatPendingSub
		err := r.Scan(&s.ID, &s.AgentID, &s.FirstAt)
		return s, err
	})
}

// chatPendingSubsSQL selects the subscriptions of chatPendingSubs: workspace
// $1, chat $2.
const chatPendingSubsSQL = `
		    SELECT s.id, s.agent_id, s.debounce_seconds, s.max_wait_seconds
		    FROM router_chat_anchor ca
		    JOIN router_subscription s ON s.id = ca.subscription_id AND s.workspace_id = $1::uuid
		    JOIN chat_session cs ON cs.id = ca.chat_session_id AND cs.status = 'active' AND cs.agent_id = s.agent_id
		    WHERE ca.workspace_id = $1::uuid AND ca.chat_session_id = $2::uuid
		      AND s.enabled AND s.paused_reason IS NULL AND s.anchor_issue_id IS NOT NULL`

// ChatPending returns what the chat will be sent: the events others caused
// (the Super Agent's own never show, as they never show in a batch), oldest
// first, and when. Events on issues in hiddenProjects are left out of the
// list and the count; they still count toward when the batch is due, as they
// do for dispatch.
//
// The list, the due time and whether a turn holds the batch back come from
// one statement, so they describe the same moment: an event captured or a
// batch sent while it runs is either in all three or in none.
func (s *Store) ChatPending(ctx context.Context, workspaceID, chatSessionID string, hiddenProjects []string) (ChatPending, error) {
	out := ChatPending{
		ChatSessionID:           chatSessionID,
		Events:                  []ChatPendingEvent{},
		DispatchIntervalSeconds: int(DispatchInterval / time.Second),
	}
	if hiddenProjects == nil {
		hiddenProjects = []string{}
	}
	rows, err := s.DB.Query(ctx, `
		WITH subs AS (`+chatPendingSubsSQL+`),
		pending AS (
		    SELECT e.*
		    FROM router_event e
		    WHERE e.subscription_id IN (SELECT id FROM subs) AND e.consumed_task_id IS NULL AND NOT e.is_self
		),
		due AS (
		    SELECT min(LEAST(p.last_at + s.debounce_seconds * interval '1 second',
		                     p.first_at + s.max_wait_seconds * interval '1 second')) AS due_at
		    FROM subs s
		    JOIN (SELECT subscription_id, min(created_at) AS first_at, max(created_at) AS last_at
		          FROM pending GROUP BY subscription_id) p ON p.subscription_id = s.id
		),
		blocked AS (
		    SELECT EXISTS (
		        SELECT 1 FROM router_dispatch dp
		        LEFT JOIN agent_task_queue t ON t.id = dp.task_id
		        WHERE dp.settled_at IS NULL
		          AND (dp.subscription_id IN (SELECT id FROM subs) OR t.chat_session_id = $2::uuid)) AS blocked
		)
		SELECT e.id::text, e.subscription_id::text, e.kind, COALESCE(e.issue_id::text, ''),
		       COALESCE(w.issue_prefix || '-' || i.number, ''), COALESCE(i.title, ''),
		       e.actor_type, e.actor_id::text, COALESCE(a.name, u.name, ''),
		       CASE WHEN e.kind = 'status_changed' THEN COALESCE(e.payload->>'from', '') ELSE '' END,
		       CASE WHEN e.kind = 'status_changed' THEN COALESCE(e.payload->>'to', '') ELSE '' END,
		       CASE WHEN e.kind = 'assignee_changed' THEN COALESCE(e.payload->'to'->>'type', '') ELSE '' END,
		       CASE WHEN e.kind = 'assignee_changed' THEN COALESCE(e.payload->'to'->>'id', '') ELSE '' END,
		       COALESCE(ta.name, tu.name, ''),
		       e.occurred_at, count(*) OVER (), due.due_at, blocked.blocked
		FROM pending e
		CROSS JOIN due
		CROSS JOIN blocked
		LEFT JOIN issue i ON i.id = e.issue_id
		LEFT JOIN workspace w ON w.id = i.workspace_id
		LEFT JOIN agent a ON e.actor_type = 'agent' AND a.id = e.actor_id
		LEFT JOIN "user" u ON e.actor_type = 'member' AND u.id = e.actor_id
		LEFT JOIN agent ta ON e.kind = 'assignee_changed' AND e.payload->'to'->>'type' = 'agent'
		     AND ta.id::text = e.payload->'to'->>'id'
		LEFT JOIN "user" tu ON e.kind = 'assignee_changed' AND e.payload->'to'->>'type' = 'member'
		     AND tu.id::text = e.payload->'to'->>'id'
		WHERE i.project_id IS NULL OR NOT (i.project_id = ANY($3::uuid[]))
		ORDER BY e.created_at, e.id
		LIMIT $4`, workspaceID, chatSessionID, hiddenProjects, MaxChatPendingEvents)
	if err != nil {
		return out, err
	}
	var dueAt *time.Time
	var blocked bool
	evs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ChatPendingEvent, error) {
		var ev ChatPendingEvent
		err := r.Scan(&ev.ID, &ev.SubscriptionID, &ev.Kind, &ev.IssueID, &ev.IssueIdentifier, &ev.IssueTitle,
			&ev.ActorType, &ev.ActorID, &ev.ActorName, &ev.FromStatus, &ev.ToStatus,
			&ev.ToAssigneeType, &ev.ToAssigneeID, &ev.ToAssigneeName, &ev.OccurredAt, &out.Count, &dueAt, &blocked)
		return ev, err
	})
	if err != nil {
		return out, err
	}
	// Nothing the reader can see is pending: show nothing. A listed event
	// always has a due time, as both come from the same pending rows; the
	// check keeps a mismatch from failing the read.
	if len(evs) == 0 || dueAt == nil {
		out.Count = 0
		return out, nil
	}
	out.Events, out.DueAt, out.Blocked = evs, dueAt, blocked
	estimated := *dueAt
	if !estimated.After(time.Now()) {
		estimated = estimated.Add(DispatchInterval)
	}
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
	if testHookSendNowListed != nil {
		testHookSendNowListed()
	}
	var errs []error
	for _, sub := range subs {
		if sub.FirstAt == nil {
			continue
		}
		// Chat: the subscription may have been moved to another chat, or
		// unbound, since it was listed; dispatchOne then leaves it to the
		// scheduler rather than send this chat's request elsewhere.
		outcome, notice, err := d.dispatchOne(ctx, dueSub{ID: sub.ID, WorkspaceID: workspaceID, AgentID: sub.AgentID, Chat: chatSessionID})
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

// testHookSendNowListed, when set by a test, runs in SendChatNow after the
// chat's subscriptions are listed and before any is dispatched.
var testHookSendNowListed func()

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
//
// It also re-arms their due timers (scheduleDue), so every change that moves a
// batch's due time, or frees a batch to go, reaches the timers.
func announcePending(ctx context.Context, q Querier, subscriptionIDs []string) {
	announcePendingExcept(ctx, q, subscriptionIDs, nil)
}

// announcePendingExcept is announcePending for a settle that handed back
// released, a failed turn's events: they do not make a batch due at once
// (see DueTimers.schedule), and go out with the next dispatch pass, or with
// newer events when those become due.
func announcePendingExcept(ctx context.Context, q Querier, subscriptionIDs, released []string) {
	scheduleDue(ctx, q, subscriptionIDs, released)
	if pendingBus.Load() == nil || len(subscriptionIDs) == 0 {
		return
	}
	chats, err := boundChats(ctx, q, subscriptionIDs)
	if err != nil {
		slog.Debug("router: announcing pending events failed", "error", err)
		return
	}
	AnnounceChatsPending(ctx, q, chats...)
}

// boundChats returns the chats subscriptionIDs are bound to.
func boundChats(ctx context.Context, q Querier, subscriptionIDs []string) ([]string, error) {
	rows, err := q.Query(ctx, `
		SELECT DISTINCT chat_session_id::text FROM router_chat_anchor
		WHERE subscription_id = ANY($1::uuid[])`, subscriptionIDs)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// AnnounceChatsPending tells each chat's creator that what the chat has
// pending may have changed, for a change that moved, stopped or started what
// a chat is sent (a subscription paused, resumed, deleted, or bound to
// another chat). Best effort, like announcePending; nothing while batches are
// not dispatched into chats.
func AnnounceChatsPending(ctx context.Context, q Querier, chatSessionIDs ...string) {
	bus := pendingBus.Load()
	if bus == nil || len(chatSessionIDs) == 0 {
		return
	}
	rows, err := q.Query(ctx, `
		SELECT id::text, workspace_id::text, creator_id::text
		FROM chat_session WHERE id = ANY($1::uuid[])`, chatSessionIDs)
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

// chatsBefore returns the chats subscriptionID is bound to before a change
// in tx, so the change can announce to them after it commits, together with
// the chats it is bound to then (see announceChange). tx must hold the
// subscription's row lock, which every binding change takes, so no rebind
// can commit between this read and the change. Nil while nothing is
// announced.
func chatsBefore(ctx context.Context, tx pgx.Tx, subscriptionID string) []string {
	if pendingBus.Load() == nil {
		return nil
	}
	chats, err := boundChats(ctx, tx, []string{subscriptionID})
	if err != nil {
		slog.Debug("router: announcing pending events failed", "error", err)
		return nil
	}
	return chats
}

// announceChange announces a committed change of subscriptionID to the chats
// it was bound to before (from chatsBefore) and is bound to now.
func (s *Store) announceChange(ctx context.Context, subscriptionID string, before []string) {
	if pendingBus.Load() == nil {
		return
	}
	after, err := boundChats(ctx, s.DB, []string{subscriptionID})
	if err != nil {
		slog.Debug("router: announcing pending events failed", "error", err)
	}
	chats := append(append([]string{}, before...), after...)
	seen := make(map[string]bool, len(chats))
	uniq := chats[:0]
	for _, c := range chats {
		if !seen[c] {
			seen[c] = true
			uniq = append(uniq, c)
		}
	}
	AnnounceChatsPending(ctx, s.DB, uniq...)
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
