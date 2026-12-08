// Added by the mouse9527/multica fork: send a batch as soon as it is due (M-671).

package agentrouter

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

// A batch becomes due debounce_seconds after its last event (or
// max_wait_seconds after its first), but the dispatch pass only looks for due
// batches when the scheduler runs it, so a due batch used to wait up to one
// more scheduler tick. DueTimers sends it when it becomes due: whenever what a
// subscription has pending changes (announcePending: an event captured, a
// batch sent, a turn settled), it arms an in-process timer for the
// subscription's due time, re-arming it when a new event moves the due time
// later. When the timer fires, the batch goes through dispatchOne like a
// scheduled one, which checks under its locks that the batch is still due, so
// a timer armed before a later event never sends half a batch.
//
// Every Schedule call takes a sequence number before it reads, and a
// subscription's timer only follows a call newer than the last one applied
// to it: a call that read before a later change cannot cancel or move back
// the timer the later change armed. Each change announces after it commits,
// so the newest call read the newest state.
//
// The timers are an accelerator only. The dispatch pass is unchanged and
// still sends whatever a timer missed: a timer lost to a restart, a batch
// whose events another replica captured, a turn that settled elsewhere.
//
// A batch that cannot go out when its timer fires (the previous turn is still
// open, the agent cannot take the run yet, another dispatch holds the lock)
// is not retried by the timer. Settling the open turn announces the
// subscription again, which fires the timer at once; TaskEnded settles a turn
// as soon as its run ends rather than at the next pass.
//
// A turn that failed or was cancelled hands its events back, and a timer
// never resends them: a batch that keeps failing fast would otherwise go out
// again right after each settle instead of once a dispatch pass. While the
// subscription's latest batch is a failed one, timers judge only the events
// captured after it (afterFailedBatchSQL), both when arming and when the
// dispatch re-checks the batch: handed-back events alone arm nothing, and
// they cannot make a newer event skip its debounce or reach max_wait early.
// A newer event that becomes due takes them along; the dispatch pass, whose
// rule is unchanged, sends them otherwise.
type DueTimers struct {
	d      *Dispatcher
	base   context.Context
	logger *slog.Logger

	seq atomic.Uint64

	mu     sync.Mutex
	timers map[string]*dueEntry
	// applied is, per subscription, the sequence number of the newest
	// Schedule call applied to it.
	applied map[string]uint64
	stopped bool
}

type dueEntry struct{ timer *time.Timer }

const (
	// dueDispatchTimeout bounds one timer's dispatch, like the dispatch job's
	// run timeout bounds a pass.
	dueDispatchTimeout = time.Minute
	// dueSlack is added to every delay so that, by the database's clock, the
	// batch is due when the timer's dispatch reads it.
	dueSlack = 20 * time.Millisecond
)

// NewDueTimers returns timers that dispatch through d. Every timer stops when
// base is done.
func NewDueTimers(base context.Context, d *Dispatcher) *DueTimers {
	t := &DueTimers{d: d, base: base, logger: d.Logger, timers: map[string]*dueEntry{}, applied: map[string]uint64{}}
	context.AfterFunc(base, t.Stop)
	return t
}

// activeDueTimers is the timers this process registered; nil while batches
// are not dispatched into chats.
var activeDueTimers atomic.Pointer[DueTimers]

// afterFailedBatchSQL holds for an event e of subscription s that a due
// timer counts: one captured after s's latest batch when that batch failed
// (its settle set outcome 'failed', for a failed or cancelled turn), and any
// event otherwise. An event whose capture committed after the failed batch
// but was stamped before it counts as handed back; the dispatch pass sends
// it.
const afterFailedBatchSQL = `e.created_at > COALESCE((
		        SELECT CASE WHEN dp.outcome = 'failed' THEN dp.created_at END
		        FROM router_dispatch dp WHERE dp.subscription_id = s.id
		        ORDER BY dp.created_at DESC, dp.id DESC LIMIT 1), '-infinity'::timestamptz)`

// scheduleDue re-arms the timers of subscriptionIDs, when this process has
// timers. A batch already due fires at once.
func scheduleDue(ctx context.Context, q Querier, subscriptionIDs []string) {
	if t := activeDueTimers.Load(); t != nil {
		t.Schedule(ctx, q, subscriptionIDs, true)
	}
}

// Schedule arms a timer for each of subscriptionIDs, and for every
// subscription bound to the same chat (one turn's end can free them all),
// that has a batch on its way: it fires when the batch becomes due. With
// overdue false, a batch already due gets no timer: the caller has just
// tried it. A subscription with nothing on its way loses its timer, and so
// does one whose only pending events a failed batch handed back.
func (t *DueTimers) Schedule(ctx context.Context, q Querier, subscriptionIDs []string, overdue bool) {
	if len(subscriptionIDs) == 0 {
		return
	}
	seq := t.seq.Add(1)
	rows, err := q.Query(ctx, `
		WITH ids AS (
		    SELECT unnest($1::uuid[]) AS id
		    UNION
		    SELECT sib.subscription_id
		    FROM router_chat_anchor ca
		    JOIN router_chat_anchor sib ON sib.chat_session_id = ca.chat_session_id
		    WHERE ca.subscription_id = ANY($1::uuid[])
		)
		SELECT s.id::text,
		       EXTRACT(EPOCH FROM LEAST(p.last_at + make_interval(secs => s.debounce_seconds),
		                                p.first_at + make_interval(secs => s.max_wait_seconds)) - now())::float8
		FROM router_subscription s
		JOIN ids ON ids.id = s.id
		JOIN LATERAL (
		    SELECT min(e.created_at) AS first_at, max(e.created_at) AS last_at
		    FROM router_event e
		    WHERE e.subscription_id = s.id AND e.consumed_task_id IS NULL AND NOT e.is_self
		      AND `+afterFailedBatchSQL+`
		) p ON p.first_at IS NOT NULL
		WHERE s.enabled AND s.paused_reason IS NULL AND s.anchor_issue_id IS NOT NULL`, subscriptionIDs)
	if err != nil {
		t.logger.Debug("router: arming due timers failed; dispatch passes send the batches", "error", err)
		return
	}
	type due struct {
		id   string
		wait float64
	}
	found, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (due, error) {
		var x due
		err := r.Scan(&x.id, &x.wait)
		return x, err
	})
	if err != nil {
		t.logger.Debug("router: arming due timers failed; dispatch passes send the batches", "error", err)
		return
	}
	if testHookScheduleRead != nil {
		testHookScheduleRead(subscriptionIDs)
	}
	armed := make(map[string]bool, len(found))
	for _, x := range found {
		if x.wait <= 0 && !overdue {
			continue
		}
		armed[x.id] = true
		t.arm(x.id, seq, time.Duration(max(x.wait, 0)*float64(time.Second))+dueSlack)
	}
	for _, id := range subscriptionIDs {
		if !armed[id] {
			t.cancel(id, seq)
		}
	}
}

// testHookScheduleRead, when set by a test, runs in Schedule after it read
// the due times and before it applies them.
var testHookScheduleRead func(subscriptionIDs []string)

// newer records seq as the newest call applied to id, and reports whether it
// is newer than every call applied before. t.mu must be held.
func (t *DueTimers) newer(id string, seq uint64) bool {
	if seq < t.applied[id] {
		return false
	}
	t.applied[id] = seq
	return true
}

func (t *DueTimers) arm(id string, seq uint64, wait time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped || !t.newer(id, seq) {
		return
	}
	if old := t.timers[id]; old != nil {
		old.timer.Stop()
	}
	e := &dueEntry{}
	e.timer = time.AfterFunc(wait, func() { t.fire(id, e) })
	t.timers[id] = e
}

func (t *DueTimers) cancel(id string, seq uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.newer(id, seq) {
		return
	}
	if old := t.timers[id]; old != nil {
		old.timer.Stop()
		delete(t.timers, id)
	}
}

// Stop stops every timer; later Schedule calls arm nothing.
func (t *DueTimers) Stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopped = true
	for id, e := range t.timers {
		e.timer.Stop()
		delete(t.timers, id)
	}
}

// armed reports whether subscriptionID has a timer; for tests.
func (t *DueTimers) armed(subscriptionID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.timers[subscriptionID] != nil
}

func (t *DueTimers) fire(id string, e *dueEntry) {
	t.mu.Lock()
	if t.timers[id] != e {
		// Re-armed or cancelled after this timer had already started.
		t.mu.Unlock()
		return
	}
	delete(t.timers, id)
	t.mu.Unlock()
	ctx, cancel := context.WithTimeout(t.base, dueDispatchTimeout)
	defer cancel()
	t.sendDue(ctx, id)
}

// sendDue sends subscriptionID's batch if it is due, as the dispatch pass
// would. A batch that is not due yet gets its timer back; one that is due
// but cannot go out now is left to the turn's settling or the next pass.
func (t *DueTimers) sendDue(ctx context.Context, subscriptionID string) {
	outcome, notice, err := t.d.dispatchOne(ctx, dueSub{ID: subscriptionID, WhenDue: true})
	if err != nil {
		t.logger.Warn("router: dispatch on due failed; the batch stays queued",
			"subscription_id", subscriptionID, "error", err)
		return
	}
	if notice != "" && t.d.Notices != nil {
		t.d.Notices.Deliver(ctx, notice)
	}
	if outcome == outcomeWaiting {
		t.Schedule(ctx, t.d.Store.DB, []string{subscriptionID}, false)
		return
	}
	announcePending(ctx, t.d.Store.DB, []string{subscriptionID})
	if outcome == outcomeDispatched {
		t.logger.Info("router: batch sent when due", "subscription_id", subscriptionID)
	}
}

// Subscribe settles a Super Agent turn as soon as its run ends.
func (t *DueTimers) Subscribe(bus *events.Bus) {
	bus.Subscribe(protocol.EventTaskCompleted, t.TaskEnded)
	bus.Subscribe(protocol.EventTaskFailed, t.TaskEnded)
	bus.Subscribe(protocol.EventTaskCancelled, t.TaskEnded)
}

// TaskEnded settles the workspace's finished Router runs when a run ends,
// instead of at the next dispatch pass, so a batch held back by the run goes
// out right away: settling announces the subscription, which fires its due
// timer. A failure with a retry queued has not ended the run. It returns at
// once; the settling runs on its own goroutine.
func (t *DueTimers) TaskEnded(e events.Event) {
	if e.WorkspaceID == "" {
		return
	}
	if p, ok := e.Payload.(map[string]any); ok {
		if retry, _ := p["retry_pending"].(bool); retry {
			return
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(t.base, dueDispatchTimeout)
		defer cancel()
		t.settleWorkspace(ctx, e.WorkspaceID)
	}()
}

func (t *DueTimers) settleWorkspace(ctx context.Context, workspaceID string) {
	var open bool
	if err := t.d.Store.DB.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM router_dispatch WHERE workspace_id = $1::uuid AND settled_at IS NULL)`,
		workspaceID).Scan(&open); err != nil || !open {
		return
	}
	if _, _, err := t.d.settle(ctx, workspaceID); err != nil {
		t.logger.Debug("router: settling on task end failed; the next dispatch pass settles", "workspace_id", workspaceID, "error", err)
	}
}

// batchDue reports whether a batch of the subscription's events eventIDs is
// due, by the rule of dueSubscriptions applied to exactly those events: no
// event among them for debounce_seconds, or the first of them waited
// max_wait_seconds. The batch is read under the dispatch's locks, so an event
// committed after it is neither judged nor sent. A batch cut at
// maxBatchEvents is judged on the events it takes. Events a failed batch
// handed back are left out, as when arming (afterFailedBatchSQL): a batch of
// only those is never due for a timer.
func batchDue(ctx context.Context, q Querier, subscriptionID string, eventIDs []string) (bool, error) {
	var due bool
	err := q.QueryRow(ctx, `
		SELECT COALESCE((
		    SELECT max(e.created_at) <= now() - make_interval(secs => s.debounce_seconds)
		        OR min(e.created_at) <= now() - make_interval(secs => s.max_wait_seconds)
		    FROM router_event e
		    WHERE e.subscription_id = s.id AND e.id = ANY($2::uuid[])
		      AND `+afterFailedBatchSQL+`), false)
		FROM router_subscription s WHERE s.id = $1::uuid`, subscriptionID, eventIDs).Scan(&due)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return due, err
}
