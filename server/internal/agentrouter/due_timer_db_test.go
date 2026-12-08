// Added by the mouse9527/multica fork: send a batch as soon as it is due (M-671).

package agentrouter

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

// useDueTimers makes timers dispatching through d this process's due timers,
// as Register does, until the test ends.
func useDueTimers(t *testing.T, d *Dispatcher) *DueTimers {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	timers := NewDueTimers(ctx, d)
	prev := activeDueTimers.Swap(timers)
	t.Cleanup(func() {
		cancel()
		activeDueTimers.Store(prev)
	})
	return timers
}

// setBatching sets the subscription's batching directly, below the API's
// minimum debounce, so a test does not wait for real batching times.
func (e *env) setBatching(subID string, debounce, maxWait int) {
	e.t.Helper()
	e.fx.Exec(e.t, `UPDATE router_subscription SET debounce_seconds = $2, max_wait_seconds = $3 WHERE id = $1`, subID, debounce, maxWait)
}

func (f *fakeRuns) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeRuns) call(i int) fakeRun {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[i]
}

// waitSent waits until runs holds n runs and the dispatch of the last one has
// committed, and fails the test after 5s. fakeRuns records a run inside the
// dispatch transaction, before its commit: a test that changes the run's task
// as soon as the count moves can write to a row nobody else sees yet, and
// the turn then never settles.
func (e *env) waitSent(runs *fakeRuns, n int, what string) {
	e.t.Helper()
	eventually(e.t, 5*time.Second, what, func() bool {
		if runs.count() != n {
			return false
		}
		var committed bool
		err := pool.QueryRow(e.ctx, `SELECT EXISTS (SELECT 1 FROM router_dispatch WHERE task_id = $1::uuid)`,
			runs.call(n-1).task).Scan(&committed)
		return err == nil && committed
	})
}

// eventually waits until cond holds, and fails the test after within.
func eventually(t *testing.T, within time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within %s", what, within)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestABatchGoesOutWhenDue: a chat's batch goes out as soon as its debounce
// has passed, without a dispatch pass.
func TestABatchGoesOutWhenDue(t *testing.T) {
	e, d, runs, sub, chat, root := newChatPendingEnv(t)
	useDueTimers(t, d)
	e.setBatching(sub.ID, 1, 600)

	start := time.Now()
	e.publishComment(e.comment(root))
	if runs.count() != 0 {
		t.Fatalf("runs before due = %+v", runs.calls)
	}
	// No tick runs in this test: only the timer can send the batch.
	e.waitSent(runs, 1, "batch sent when due")
	if took := time.Since(start); took < time.Second {
		t.Fatalf("sent after %s, before the 1s debounce", took)
	}
	if got := runs.call(0); got.chat != chat || !strings.HasPrefix(got.note, RouterBatchLabel) {
		t.Fatalf("run = %+v, want a batch in the chat", got)
	}
	if got := e.chatPending(chat); got.Count != 0 {
		t.Fatalf("pending after the batch went out = %+v", got)
	}
}

// TestALaterEventMovesTheDueTime: an event during the debounce moves the due
// time; a timer firing at the old due time sends nothing, and the batch goes
// out whole at the new one. max_wait still sends a batch whose events keep
// coming.
func TestALaterEventMovesTheDueTime(t *testing.T) {
	e, d, runs, sub, _, root := newChatPendingEnv(t)
	timers := useDueTimers(t, d)
	e.setBatching(sub.ID, 2, 600)

	e.publishComment(e.comment(root))
	time.Sleep(1200 * time.Millisecond)
	e.publishComment(e.comment(root))
	// A timer armed before the second event (on another replica, say) firing
	// at the first due time sends nothing and is armed again.
	time.Sleep(1000 * time.Millisecond)
	timers.sendDue(e.ctx, sub.ID)
	if runs.count() != 0 {
		t.Fatalf("half a batch sent at the old due time: %+v", runs.calls)
	}
	if !timers.armed(sub.ID) {
		t.Fatal("no timer for the new due time")
	}
	e.waitSent(runs, 1, "batch sent at the new due time")
	if note := runs.call(0).note; !strings.Contains(note, ": 2 new event(s).") {
		t.Fatalf("batch does not carry both events:\n%s", note)
	}

	// Events every half second never let a 2s debounce pass; max_wait (3s) sends
	// the batch anyway.
	e.setTask(runs.call(0).task, "completed")
	if _, _, err := d.settle(e.ctx, e.ws); err != nil {
		t.Fatal(err)
	}
	if n := e.openDispatches(e.agentA); n != 0 {
		t.Fatalf("open dispatches after settling the first turn = %d, want 0", n)
	}
	e.setBatching(sub.ID, 2, 3)
	// Publish about every half second, far inside the 2s debounce, until the
	// second batch is triggered. It must be triggered while events keep
	// coming: once publishing stops, the debounce alone would send it, which
	// would not show max_wait at work.
	const window = 10 * time.Second
	start := time.Now()
	var took, maxGap time.Duration
	last := start
	for took == 0 {
		if time.Since(start) > window {
			t.Fatalf("no batch within %s of events every half second: max_wait (3s) never sent it", window)
		}
		e.publishComment(e.comment(root))
		now := time.Now()
		maxGap, last = max(maxGap, now.Sub(last)), now
		for until := now.Add(500 * time.Millisecond); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
			if runs.count() == 2 {
				took = time.Since(start)
				break
			}
		}
	}
	if maxGap >= 2*time.Second {
		t.Fatalf("publishing paused for %s, as long as the debounce: the batch may not have been sent by max_wait", maxGap)
	}
	if took < 3*time.Second {
		t.Fatalf("sent after %s, before max_wait", took)
	}
	// The run is recorded inside the dispatch transaction; wait for its commit.
	e.waitSent(runs, 2, "max_wait batch committed")
}

// TestATimerTheSchedulerAndARequestSendOnce: a due timer, a dispatch pass
// and "send now" reaching the same batch at once send it once, whichever
// holds the locks.
func TestATimerTheSchedulerAndARequestSendOnce(t *testing.T) {
	for _, first := range []string{"timer", "scheduler", "request"} {
		t.Run(first+" first", func(t *testing.T) {
			e, d, runs, sub, chat, root := newChatPendingEnv(t)
			// Not this process's timers: capture arms nothing, and the test
			// fires the timer's dispatch itself.
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			timers := NewDueTimers(ctx, d)
			e.publishComment(e.comment(root))
			e.age(sub.ID)

			reached, held := make(chan struct{}), make(chan struct{})
			var hold, unhold sync.Once
			release := func() { unhold.Do(func() { close(held) }) }
			testHookBeforeEnqueue = func(id string) {
				if id == sub.ID {
					hold.Do(func() {
						close(reached)
						<-held
					})
				}
			}
			finished := make(chan struct{})
			var heldErr error
			t.Cleanup(func() {
				release()
				<-finished
				testHookBeforeEnqueue = nil
			})
			go func() {
				defer close(finished)
				switch first {
				case "timer":
					timers.sendDue(e.ctx, sub.ID)
				case "scheduler":
					_, heldErr = d.TickWorkspace(e.ctx, e.ws)
				default:
					_, heldErr = d.SendChatNow(e.ctx, e.ws, chat)
				}
			}()
			select {
			case <-reached:
			case <-finished:
				t.Fatalf("the first dispatch never got to the enqueue (error: %v)", heldErr)
			}

			// The first holds the locks but has not committed: the others
			// send nothing.
			if first != "timer" {
				timers.sendDue(e.ctx, sub.ID)
			}
			if first != "scheduler" {
				e.tick(d)
			}
			if first != "request" {
				if res := e.sendNow(d, chat); res.Dispatched != 0 {
					t.Fatalf("request during the %s's dispatch = %+v", first, res)
				}
			}
			release()
			<-finished
			if heldErr != nil {
				t.Fatalf("held dispatch: %v", heldErr)
			}
			// After the first commits, none sends the batch again.
			timers.sendDue(e.ctx, sub.ID)
			e.tick(d)
			e.sendNow(d, chat)
			if runs.count() != 1 {
				t.Fatalf("runs = %+v, want the batch sent once", runs.calls)
			}
			var consumed int
			if err := pool.QueryRow(e.ctx, `SELECT count(DISTINCT consumed_task_id) FROM router_event WHERE subscription_id = $1`, sub.ID).Scan(&consumed); err != nil || consumed != 1 {
				t.Fatalf("events consumed by %d tasks (%v), want 1", consumed, err)
			}
		})
	}
}

// TestADueBatchWaitsForTheOpenTurn: a batch due while the chat's previous
// turn runs is not sent into the open turn; it goes out once the turn ends,
// without waiting for a dispatch pass.
func TestADueBatchWaitsForTheOpenTurn(t *testing.T) {
	e, d, runs, sub, chat, root := newChatPendingEnv(t)
	timers := useDueTimers(t, d)
	e.setBatching(sub.ID, 1, 600)

	e.publishComment(e.comment(root))
	e.waitSent(runs, 1, "first batch")
	e.publishComment(e.comment(root))
	// Its timer fires while the first turn runs.
	time.Sleep(2500 * time.Millisecond)
	if runs.count() != 1 {
		t.Fatalf("a batch was sent into the open turn: %+v", runs.calls)
	}
	if got := e.chatPending(chat); got.Count != 1 || !got.Blocked {
		t.Fatalf("pending = %+v, want one blocked event", got)
	}
	// A failure with a retry queued has not ended the turn.
	task := runs.call(0).task
	timers.TaskEnded(events.Event{Type: protocol.EventTaskFailed, WorkspaceID: e.ws,
		Payload: map[string]any{"task_id": task, "retry_pending": true}})
	time.Sleep(300 * time.Millisecond)
	if runs.count() != 1 {
		t.Fatalf("sent while a retry is pending: %+v", runs.calls)
	}

	// The turn ends: the run's end settles it and the batch goes out, with no
	// dispatch pass in between.
	e.setTask(task, "completed")
	timers.TaskEnded(events.Event{Type: protocol.EventTaskCompleted, WorkspaceID: e.ws,
		Payload: map[string]any{"task_id": task}})
	e.waitSent(runs, 2, "batch sent after the turn")
	if got := runs.call(1); got.chat != chat {
		t.Fatalf("second run = %+v", got)
	}
}

// TestADispatchPassSendsWhatALostTimerMissed: a timer lost to a restart
// leaves the batch to the next dispatch pass, which sends it once; the chat
// then expects it one dispatch interval after its due time.
func TestADispatchPassSendsWhatALostTimerMissed(t *testing.T) {
	e, d, runs, sub, chat, root := newChatPendingEnv(t)
	timers := useDueTimers(t, d)
	e.setBatching(sub.ID, 1, 600)

	e.publishComment(e.comment(root))
	if !timers.armed(sub.ID) {
		t.Fatal("no timer armed for the captured event")
	}
	// The process stops: its timers are gone.
	timers.Stop()
	// The new process has timers, but nothing armed them.
	useDueTimers(t, d)
	time.Sleep(1500 * time.Millisecond)
	if runs.count() != 0 {
		t.Fatalf("runs without a timer or a pass = %+v", runs.calls)
	}
	got := e.chatPending(chat)
	if got.DueAt == nil || got.EstimatedAt == nil || !got.EstimatedAt.Equal(got.DueAt.Add(DispatchInterval)) {
		t.Fatalf("overdue batch: due %v estimated %v, want one dispatch interval after due", got.DueAt, got.EstimatedAt)
	}

	e.tick(d)
	if runs.count() != 1 {
		t.Fatalf("runs after the pass = %+v, want the batch sent", runs.calls)
	}
	e.tick(d)
	time.Sleep(200 * time.Millisecond)
	if runs.count() != 1 {
		t.Fatalf("runs = %+v, want the batch sent once", runs.calls)
	}
}

// TestAnEventDuringTheTimersDispatchIsNotSentEarly: an event that commits
// after the timer's dispatch took its locks but before it read the batch
// makes the batch not due: nothing is sent, the timer is armed for the new
// due time, and the batch then goes out whole.
func TestAnEventDuringTheTimersDispatchIsNotSentEarly(t *testing.T) {
	e, d, runs, sub, _, root := newChatPendingEnv(t)
	// Not this process's timers: capture arms nothing, and the test fires the
	// timer's dispatch itself.
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	timers := NewDueTimers(ctx, d)
	// max_wait far beyond the aged event's wait, so only the debounce decides.
	e.setBatching(sub.ID, 2, 86400)
	e.publishComment(e.comment(root))
	e.age(sub.ID)

	var once atomic.Bool
	testHookBeforeLoadBatch = func(id string) {
		if id == sub.ID && once.CompareAndSwap(false, true) {
			e.publishComment(e.comment(root))
		}
	}
	t.Cleanup(func() { testHookBeforeLoadBatch = nil })

	timers.sendDue(e.ctx, sub.ID)
	if !once.Load() {
		t.Fatal("the dispatch never read the batch")
	}
	if runs.count() != 0 {
		t.Fatalf("sent with an event from during the dispatch: %+v", runs.calls)
	}
	if !timers.armed(sub.ID) {
		t.Fatal("no timer for the new due time")
	}
	e.waitSent(runs, 1, "batch sent at the new due time")
	if note := runs.call(0).note; !strings.Contains(note, ": 2 new event(s).") {
		t.Fatalf("batch does not carry both events:\n%s", note)
	}
}

// TestAnOlderScheduleDoesNotCancelANewerTimer: a Schedule call that read the
// queue before an event was captured, and applies its result after the
// capture armed a timer, leaves that timer alone.
func TestAnOlderScheduleDoesNotCancelANewerTimer(t *testing.T) {
	e, d, runs, sub, _, root := newChatPendingEnv(t)
	timers := useDueTimers(t, d)
	e.setBatching(sub.ID, 1, 600)

	reached, held := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	testHookScheduleRead = func(ids []string) {
		// Only the first call, the one that read an empty queue, waits.
		if first.CompareAndSwap(false, true) {
			close(reached)
			<-held
		}
	}
	t.Cleanup(func() { testHookScheduleRead = nil })

	done := make(chan struct{})
	go func() {
		defer close(done)
		timers.Schedule(e.ctx, pool, []string{sub.ID}, true)
	}()
	<-reached
	// The capture's own Schedule call reads the event and arms the timer.
	e.publishComment(e.comment(root))
	if !timers.armed(sub.ID) {
		t.Fatal("the capture armed no timer")
	}
	close(held)
	<-done
	if !timers.armed(sub.ID) {
		t.Fatal("the older call cancelled the newer timer")
	}
	e.waitSent(runs, 1, "batch sent when due")
}

// TestAFailedTurnIsRetriedAtThePassesPace: the events a failed turn hands
// back are never resent by a timer, however long they have waited. An own
// event riding along arms nothing; an ordinary newer event still waits its
// own debounce (the handed-back events' max_wait does not cut it short) and
// then takes them along; and the dispatch pass retries them as before.
func TestAFailedTurnIsRetriedAtThePassesPace(t *testing.T) {
	e, d, runs, sub, chat, root := newChatPendingEnv(t)
	timers := useDueTimers(t, d)
	e.setBatching(sub.ID, 2, 600)

	e.publishComment(e.comment(root))
	e.waitSent(runs, 1, "first batch")
	// The batch's events have waited far beyond max_wait.
	e.age(sub.ID)
	fail := func(i int) {
		t.Helper()
		task := runs.call(i).task
		e.setTask(task, "failed")
		timers.TaskEnded(events.Event{Type: protocol.EventTaskFailed, WorkspaceID: e.ws,
			Payload: map[string]any{"task_id": task}})
		eventually(t, 5*time.Second, "failed turn settled", func() bool { return e.openDispatches(e.agentA) == 0 })
	}
	fail(0)
	time.Sleep(time.Second)
	if runs.count() != 1 || timers.armed(sub.ID) {
		t.Fatalf("the failed batch was resent or armed at once: runs %+v, armed %v", runs.calls, timers.armed(sub.ID))
	}
	if got := e.chatPending(chat); got.Count != 1 || got.Blocked {
		t.Fatalf("pending after the failed turn = %+v, want its event back and not blocked", got)
	}

	// The failed turn's own comment rides along with the next batch and
	// re-arms the timers, but arms nothing.
	e.publishComment(e.ownComment(sub, root, runs.call(0).task))
	time.Sleep(time.Second)
	if runs.count() != 1 || timers.armed(sub.ID) {
		t.Fatalf("an own event resent the failed batch: runs %+v, armed %v", runs.calls, timers.armed(sub.ID))
	}

	// An ordinary event waits its debounce, then takes the handed-back event
	// along.
	start := time.Now()
	e.publishComment(e.comment(root))
	if !timers.armed(sub.ID) {
		t.Fatal("no timer for the newer event")
	}
	time.Sleep(time.Second)
	if runs.count() != 1 {
		t.Fatalf("the newer event skipped its debounce: %+v", runs.calls)
	}
	e.waitSent(runs, 2, "batch sent with the newer event")
	if took := time.Since(start); took < 2*time.Second {
		t.Fatalf("sent after %s, before the newer event's 2s debounce", took)
	}
	if note := runs.call(1).note; !strings.Contains(note, ": 2 new event(s).") {
		t.Fatalf("batch does not carry the handed-back and the newer event:\n%s", note)
	}

	// That turn fails too: no timer, and the dispatch pass retries it.
	fail(1)
	time.Sleep(500 * time.Millisecond)
	if runs.count() != 2 {
		t.Fatalf("the failed batch was resent at once: %+v", runs.calls)
	}
	e.tick(d)
	if runs.count() != 3 {
		t.Fatalf("runs after the pass = %d, want the batch retried", runs.count())
	}
}

// TestAnEventTakenIntoAFailedBatchIsNotResentEarly: a comment captured
// after the dispatch began, but before it read the batch, goes out with the
// batch; when that turn fails, the comment is handed back as part of the
// batch it was in, however its timestamp compares to the dispatch's, and with
// nothing captured after it no timer resends it before the dispatch pass.
func TestAnEventTakenIntoAFailedBatchIsNotResentEarly(t *testing.T) {
	e, d, runs, sub, _, root := newChatPendingEnv(t)
	timers := useDueTimers(t, d)
	e.setBatching(sub.ID, 2, 600)
	// An old event, far beyond max_wait: the batch is due.
	e.publishComment(e.comment(root))
	e.age(sub.ID)

	var once atomic.Bool
	testHookBeforeLoadBatch = func(id string) {
		if id == sub.ID && once.CompareAndSwap(false, true) {
			e.publishComment(e.comment(root))
		}
	}
	t.Cleanup(func() { testHookBeforeLoadBatch = nil })
	e.tick(d)
	testHookBeforeLoadBatch = nil
	if !once.Load() || runs.count() != 1 {
		t.Fatalf("runs = %+v, want one batch", runs.calls)
	}
	if note := runs.call(0).note; !strings.Contains(note, ": 2 new event(s).") {
		t.Fatalf("the batch did not take the comment captured during its dispatch:\n%s", note)
	}

	task := runs.call(0).task
	e.setTask(task, "failed")
	timers.TaskEnded(events.Event{Type: protocol.EventTaskFailed, WorkspaceID: e.ws,
		Payload: map[string]any{"task_id": task}})
	eventually(t, 5*time.Second, "failed turn settled", func() bool { return e.openDispatches(e.agentA) == 0 })
	var marked int
	if err := pool.QueryRow(e.ctx, `
		SELECT count(*) FROM router_event
		WHERE subscription_id = $1 AND consumed_task_id IS NULL AND payload->>'`+ReturnedByTaskKey+`' = $2`,
		sub.ID, task).Scan(&marked); err != nil || marked != 2 {
		t.Fatalf("events marked as handed back by the failed run = %d (%v), want both", marked, err)
	}

	// Well past the comment's 2s debounce, nothing captured since: no timer
	// resends it.
	time.Sleep(3 * time.Second)
	if runs.count() != 1 || timers.armed(sub.ID) {
		t.Fatalf("the failed batch was resent before the pass: runs %+v, armed %v", runs.calls, timers.armed(sub.ID))
	}
	e.tick(d)
	if runs.count() != 2 {
		t.Fatalf("runs after the pass = %d, want the batch retried", runs.count())
	}
}
