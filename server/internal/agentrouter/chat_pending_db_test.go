// Added by the mouse9527/multica fork: pending events in a Super Agent chat (M-659), and sending a batch the self-loop brake holds (M-735).

package agentrouter

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

func (e *env) chatPending(chat string) ChatPending {
	e.t.Helper()
	got, err := e.store.ChatPending(e.ctx, e.ws, chat, nil)
	if err != nil {
		e.t.Fatalf("chat pending: %v", err)
	}
	return got
}

func (e *env) sendNow(d *Dispatcher, chat string) SendNowResult {
	e.t.Helper()
	res, err := d.SendChatNow(e.ctx, e.ws, chat)
	if err != nil {
		e.t.Fatalf("send now: %v", err)
	}
	return res
}

// newChatPendingEnv is a dispatch env with batches going into chats and one
// subscription on a fresh tree bound to a chat.
func newChatPendingEnv(t *testing.T) (*env, *Dispatcher, *fakeRuns, Subscription, string, string) {
	e, d, runs := newDispatchEnv(t)
	d.Chat = true
	root := e.issue("router root")
	sub := e.subscribe(e.agentA, ScopeIssueTree, root)
	chat := e.bindChat(sub)
	return e, d, runs, sub, chat, root
}

// TestChatPendingListsWhatTheChatWillBeSent: the list holds the events
// others caused, oldest first, with who did what; the Super Agent's own
// events, other chats' events and those of a paused subscription are left
// out, and the due time follows the subscription's debounce.
func TestChatPendingListsWhatTheChatWillBeSent(t *testing.T) {
	e, _, _, sub, chat, root := newChatPendingEnv(t)

	if got := e.chatPending(chat); got.Count != 0 || len(got.Events) != 0 || got.DueAt != nil || got.EstimatedAt != nil {
		t.Fatalf("nothing captured yet: %+v", got)
	}

	e.publishComment(e.comment(root))
	e.setStatus(root, "in_progress")
	e.publishIssue(protocol.EventIssueUpdated, root, "member", e.user)
	// The Super Agent's own comment is captured but never shown.
	e.publishComment(e.ownComment(sub, root, e.ownRun(sub, root)))
	// Another chat's subscription gets nothing into this list.
	otherRoot := e.issue("router other root")
	other := e.subscribe(e.agentB, ScopeIssueTree, otherRoot)
	e.bindChat(other)
	e.publishComment(e.comment(otherRoot))

	got := e.chatPending(chat)
	if got.ChatSessionID != chat || got.Count != 2 || len(got.Events) != 2 {
		t.Fatalf("pending = %+v, want the comment and the status change", got)
	}
	comment, status := got.Events[0], got.Events[1]
	if comment.Kind != KindCommentCreated || comment.IssueID != root || comment.IssueIdentifier == "" ||
		comment.IssueTitle != "router root" || comment.ActorName != "router test" || comment.SubscriptionID != sub.ID {
		t.Fatalf("comment event = %+v", comment)
	}
	if status.Kind != KindStatusChanged || status.ToStatus != "in_progress" || status.FromStatus == "" {
		t.Fatalf("status event = %+v", status)
	}
	// The batch goes out when it is due (M-671).
	if got.DueAt == nil || got.EstimatedAt == nil || !got.EstimatedAt.Equal(*got.DueAt) {
		t.Fatalf("due %v estimated %v", got.DueAt, got.EstimatedAt)
	}
	if until := time.Until(*got.DueAt); until <= 0 || until > time.Duration(sub.DebounceSeconds)*time.Second {
		t.Fatalf("due in %s, want within the %ds debounce", until, sub.DebounceSeconds)
	}
	if got.Blocked || got.DispatchIntervalSeconds != int(DispatchInterval/time.Second) {
		t.Fatalf("pending = %+v", got)
	}

	// An assignee change names whom the issue went to.
	e.setAssignee(root, "agent", e.agentB)
	e.publishIssue(protocol.EventIssueUpdated, root, "member", e.user)
	got = e.chatPending(chat)
	last := got.Events[len(got.Events)-1]
	if last.Kind != KindAssigneeChanged || last.ToAssigneeType != "agent" || last.ToAssigneeID != e.agentB || last.ToAssigneeName != "router-b" {
		t.Fatalf("assignee event = %+v", last)
	}

	// A paused subscription sends nothing, so nothing is pending.
	if _, err := e.store.Pause(e.ctx, e.ws, sub.ID, testChange); err != nil {
		t.Fatal(err)
	}
	if got := e.chatPending(chat); got.Count != 0 || len(got.Events) != 0 || got.DueAt != nil {
		t.Fatalf("paused subscription still pending: %+v", got)
	}
}

// TestSendChatNowSendsTheBatchOnce: a batch sent on request goes into the
// chat in the scheduler's format and is not sent again, neither when it
// would have become due nor after its turn ends.
func TestSendChatNowSendsTheBatchOnce(t *testing.T) {
	e, d, runs, sub, chat, root := newChatPendingEnv(t)
	e.publishComment(e.comment(root))

	// Not due yet: the scheduler leaves it.
	e.tick(d)
	if len(runs.calls) != 0 {
		t.Fatalf("runs before due = %+v", runs.calls)
	}
	if res := e.sendNow(d, chat); res.Dispatched != 1 {
		t.Fatalf("send now = %+v, want one batch", res)
	}
	if len(runs.calls) != 1 || runs.calls[0].chat != chat {
		t.Fatalf("runs = %+v, want one batch in the chat", runs.calls)
	}
	note := runs.calls[0].note
	if len(note) < len(RouterBatchLabel) || note[:len(RouterBatchLabel)] != RouterBatchLabel {
		t.Fatalf("batch does not open like a scheduled one:\n%s", note)
	}
	if got := e.chatPending(chat); got.Count != 0 || got.DueAt != nil {
		t.Fatalf("pending after send = %+v", got)
	}

	// When the batch would have been due, the scheduler finds nothing.
	e.age(sub.ID)
	e.tick(d)
	e.setTask(runs.calls[0].task, "completed")
	e.tick(d)
	if res := e.sendNow(d, chat); res.Dispatched != 0 {
		t.Fatalf("second send = %+v, want nothing", res)
	}
	if len(runs.calls) != 1 {
		t.Fatalf("runs = %+v, want the batch sent once", runs.calls)
	}
}

// TestSendChatNowWaitsForTheOpenTurn: while the chat's previous batch turn
// runs, the next batch is pending and blocked; a request then sends nothing,
// and once the turn ends the request sends it without waiting for a tick.
func TestSendChatNowWaitsForTheOpenTurn(t *testing.T) {
	e, d, runs, _, chat, root := newChatPendingEnv(t)
	e.publishComment(e.comment(root))
	e.sendNow(d, chat)
	e.publishComment(e.comment(root))

	got := e.chatPending(chat)
	if got.Count != 1 || !got.Blocked {
		t.Fatalf("pending during the open turn = %+v, want one blocked event", got)
	}
	if res := e.sendNow(d, chat); res.Dispatched != 0 || len(runs.calls) != 1 {
		t.Fatalf("send during the open turn = %+v, runs %+v", res, runs.calls)
	}
	e.setTask(runs.calls[0].task, "completed")
	if res := e.sendNow(d, chat); res.Dispatched != 1 || len(runs.calls) != 2 {
		t.Fatalf("send after the turn = %+v, runs %+v", res, runs.calls)
	}
}

// TestSendChatNowSendsABatchTheSelfLoopBrakeHolds: once the self-loop brake
// holds a batch of only the agent's own events (the agent working issues the
// Super Agent handed it), the scheduler keeps it pending, but the member's
// request sends it at once (M-735).
func TestSendChatNowSendsABatchTheSelfLoopBrakeHolds(t *testing.T) {
	e, d, runs, sub, chat, root := newChatPendingEnv(t)
	agentOnly := func() {
		t.Helper()
		e.publishAgentComment(e.agentComment(root, ""))
		e.age(sub.ID)
		e.tick(d)
	}
	for i := range selfLoopStreak {
		agentOnly()
		if len(runs.calls) != i+1 {
			t.Fatalf("run %d: runs = %d, want %d before the brake", i+1, len(runs.calls), i+1)
		}
		e.setTask(runs.calls[i].task, "completed")
	}

	agentOnly()
	if len(runs.calls) != selfLoopStreak {
		t.Fatalf("runs = %d, want %d: the brake should hold the scheduler", len(runs.calls), selfLoopStreak)
	}
	if got := e.chatPending(chat); got.Count != 1 || got.Blocked {
		t.Fatalf("pending under the brake = %+v, want one event, not blocked", got)
	}

	if res := e.sendNow(d, chat); res.Dispatched != 1 {
		t.Fatalf("send now under the brake = %+v, want one batch", res)
	}
	if len(runs.calls) != selfLoopStreak+1 || runs.calls[selfLoopStreak].chat != chat {
		t.Fatalf("runs = %+v, want the held batch in the chat", runs.calls)
	}
	if got := e.chatPending(chat); got.Count != 0 {
		t.Fatalf("pending after send = %+v, want nothing", got)
	}
}

// TestSendChatNowAndTheSchedulerSendOnce: the scheduler and a request
// reaching the same batch at once send it once, whichever holds the locks.
func TestSendChatNowAndTheSchedulerSendOnce(t *testing.T) {
	for _, first := range []string{"scheduler", "request"} {
		t.Run(first+" first", func(t *testing.T) {
			e, d, runs, sub, chat, root := newChatPendingEnv(t)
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
			var heldErr error
			var heldRes SendNowResult
			finished := make(chan struct{})
			t.Cleanup(func() {
				release()
				<-finished
				testHookBeforeEnqueue = nil
			})
			go func() {
				defer close(finished)
				if first == "scheduler" {
					_, heldErr = d.TickWorkspace(e.ctx, e.ws)
				} else {
					heldRes, heldErr = d.SendChatNow(e.ctx, e.ws, chat)
				}
			}()
			select {
			case <-reached:
			case <-finished:
				t.Fatalf("the first dispatch never got to the enqueue (error: %v)", heldErr)
			}

			// The first holds the locks but has not committed.
			if first == "scheduler" {
				if res := e.sendNow(d, chat); res.Dispatched != 0 {
					t.Fatalf("request during the scheduler's dispatch = %+v", res)
				}
			} else {
				e.tick(d)
			}
			release()
			<-finished
			if heldErr != nil {
				t.Fatalf("held dispatch: %v", heldErr)
			}
			if first == "request" && heldRes.Dispatched != 1 {
				t.Fatalf("held request = %+v, want it to send", heldRes)
			}
			// After the first commits, neither sends the batch again.
			e.tick(d)
			e.sendNow(d, chat)
			runs.mu.Lock()
			defer runs.mu.Unlock()
			if len(runs.calls) != 1 {
				t.Fatalf("runs = %+v, want the batch sent once", runs.calls)
			}
			var consumed int
			if err := pool.QueryRow(e.ctx, `SELECT count(DISTINCT consumed_task_id) FROM router_event WHERE subscription_id = $1`, sub.ID).Scan(&consumed); err != nil || consumed != 1 {
				t.Fatalf("events consumed by %d tasks (%v), want 1", consumed, err)
			}
		})
	}
}

// TestSendChatNowNeedsChatDispatch: a dispatcher that sends batches to anchor
// runs does not take requests for chats.
func TestSendChatNowNeedsChatDispatch(t *testing.T) {
	e, d, _ := newDispatchEnv(t)
	if _, err := d.SendChatNow(e.ctx, e.ws, "00000000-0000-0000-0000-0000000000c1"); err != ErrSendNowUnavailable {
		t.Fatalf("err = %v, want ErrSendNowUnavailable", err)
	}
}

// watchPending collects what is announced as EventChatRouterPending until the
// test ends; take returns and clears what was collected.
func watchPending(t *testing.T) (take func() []events.Event) {
	bus := events.New()
	var mu sync.Mutex
	var got []events.Event
	bus.Subscribe(EventChatRouterPending, func(ev events.Event) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, ev)
	})
	prev := pendingBus.Swap(bus)
	t.Cleanup(func() { pendingBus.Store(prev) })
	return func() []events.Event {
		mu.Lock()
		defer mu.Unlock()
		out := got
		got = nil
		return out
	}
}

// TestPendingChangesAreAnnouncedToTheChatsCreator: a captured event, a batch
// sent and a turn settled each tell the chat's creator, and only for chats
// bound to the subscription.
func TestPendingChangesAreAnnouncedToTheChatsCreator(t *testing.T) {
	e, d, runs, sub, chat, root := newChatPendingEnv(t)
	unboundRoot := e.issue("router unbound root")
	e.subscribe(e.agentB, ScopeIssueTree, unboundRoot)

	take := watchPending(t)
	want := func(step string, n int) {
		t.Helper()
		evs := take()
		if len(evs) != n {
			t.Fatalf("%s: announcements = %+v, want %d", step, evs, n)
		}
		for _, ev := range evs {
			if ev.ChatSessionID != chat || ev.ChatSessionOwnerID != e.user || ev.WorkspaceID != e.ws {
				t.Fatalf("%s: announcement = %+v, want chat %s for %s", step, ev, chat, e.user)
			}
		}
	}

	e.publishComment(e.comment(root))
	want("capture", 1)
	e.publishComment(e.comment(unboundRoot))
	want("capture for a subscription without a chat", 0)

	e.age(sub.ID)
	e.tick(d)
	want("dispatch", 1)
	e.setTask(runs.calls[0].task, "failed")
	e.tick(d)
	// The failed turn is settled (its batch handed back), then the batch is
	// sent again.
	want("settle and dispatch", 2)
}

// TestSubscriptionChangesAreAnnouncedToTheirChats: pausing, resuming,
// rebinding and deleting a subscription change what a chat has pending, so
// each tells the creator of every chat concerned: on a rebind both the chat
// the events leave and the one they go to.
func TestSubscriptionChangesAreAnnouncedToTheirChats(t *testing.T) {
	e, _, _, sub, chat, root := newChatPendingEnv(t)
	e.publishComment(e.comment(root))
	take := watchPending(t)
	chatsOf := func(step string) []string {
		t.Helper()
		var chats []string
		for _, ev := range take() {
			if ev.ChatSessionOwnerID != e.user || ev.WorkspaceID != e.ws {
				t.Fatalf("%s: announcement = %+v, want one for %s", step, ev, e.user)
			}
			chats = append(chats, ev.ChatSessionID)
		}
		return chats
	}
	want := func(step string, chats ...string) {
		t.Helper()
		got := chatsOf(step)
		if len(got) != len(chats) {
			t.Fatalf("%s: announced to %v, want %v", step, got, chats)
		}
		for _, c := range chats {
			found := false
			for _, g := range got {
				found = found || g == c
			}
			if !found {
				t.Fatalf("%s: announced to %v, want %v", step, got, chats)
			}
		}
	}

	if _, err := e.store.Pause(e.ctx, e.ws, sub.ID, testChange); err != nil {
		t.Fatal(err)
	}
	want("pause", chat)
	if got := e.chatPending(chat); got.Count != 0 {
		t.Fatalf("pending while paused = %+v", got)
	}
	if _, err := e.store.Pause(e.ctx, e.ws, sub.ID, testChange); err != nil {
		t.Fatal(err)
	}
	want("pause again, which changes nothing")
	if _, err := e.store.Resume(e.ctx, e.ws, sub.ID, testChange); err != nil {
		t.Fatal(err)
	}
	want("resume", chat)

	moved := e.bindChat(sub)
	want("rebind", chat, moved)
	if got := e.chatPending(chat); got.Count != 0 {
		t.Fatalf("old chat after the rebind = %+v", got)
	}
	if got := e.chatPending(moved); got.Count != 1 {
		t.Fatalf("new chat after the rebind = %+v, want the pending event", got)
	}

	none := ""
	if _, err := e.store.Update(e.ctx, e.ws, sub.ID, UpdateParams{AnchorChatSessionID: &none, Change: testChange}); err != nil {
		t.Fatal(err)
	}
	want("unbind", moved)
	e.bindChat(sub)
	bound := chatsOf("bind again")
	if len(bound) != 1 {
		t.Fatalf("bind again: announced to %v, want the new chat", bound)
	}
	if err := e.store.Delete(e.ctx, e.ws, sub.ID, testChange); err != nil {
		t.Fatal(err)
	}
	want("delete", bound[0])
}

// TestDeletingASubscriptionAnnouncesTheChatItWasBoundTo: a rebind that
// commits while a deletion is under way moves the events to another chat;
// the deletion then takes them from that chat and announces it there.
func TestDeletingASubscriptionAnnouncesTheChatItWasBoundTo(t *testing.T) {
	e, _, _, sub, _, root := newChatPendingEnv(t)
	e.publishComment(e.comment(root))
	take := watchPending(t)
	moved := ""
	testHookDeleteBegun = func(id string) {
		if id != sub.ID || moved != "" {
			return
		}
		moved = e.bindChat(sub)
		take() // the rebind's own announcements
	}
	t.Cleanup(func() { testHookDeleteBegun = nil })

	if err := e.store.Delete(e.ctx, e.ws, sub.ID, testChange); err != nil {
		t.Fatal(err)
	}
	evs := take()
	if moved == "" || len(evs) != 1 || evs[0].ChatSessionID != moved || evs[0].ChatSessionOwnerID != e.user {
		t.Fatalf("delete announced %+v, want only the chat it was bound to then (%s)", evs, moved)
	}
	if got := e.chatPending(moved); got.Count != 0 {
		t.Fatalf("pending in the chat after the delete = %+v", got)
	}
}

// TestABatchSentNowGoesBackToTheQueueWhileItsTurnsFail: a batch sent on
// request is a normal batch. Each time its turn fails or is cancelled, its
// events go back to the queue and go out again as a new batch, the recovery
// every batch has; once a turn completes they are never sent again.
func TestABatchSentNowGoesBackToTheQueueWhileItsTurnsFail(t *testing.T) {
	e, d, runs, sub, chat, root := newChatPendingEnv(t)
	e.publishComment(e.comment(root))
	if res := e.sendNow(d, chat); res.Dispatched != 1 {
		t.Fatalf("send now = %+v", res)
	}
	consumedBy := func(task string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(e.ctx, `SELECT count(*) FROM router_event WHERE subscription_id = $1::uuid AND consumed_task_id = $2::uuid`, sub.ID, task).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Two turns fail in a row (one failed, one cancelled): each hands the
	// event back, and each time it goes out again as a new batch.
	for i, status := range []string{"failed", "cancelled"} {
		e.setTask(runs.calls[i].task, status)
		e.age(sub.ID)
		e.tick(d)
		if len(runs.calls) != i+2 || runs.calls[i+1].chat != chat || consumedBy(runs.calls[i+1].task) != 1 {
			t.Fatalf("runs after turn %d was %s = %+v, want the event in a new batch", i+1, status, runs.calls)
		}
	}

	last := len(runs.calls)
	e.setTask(runs.calls[last-1].task, "completed")
	e.age(sub.ID)
	e.tick(d)
	e.tick(d)
	if res := e.sendNow(d, chat); res.Dispatched != 0 {
		t.Fatalf("send after the completed turn = %+v, want nothing", res)
	}
	if len(runs.calls) != last {
		t.Fatalf("runs = %+v, want no batch after the completed turn", runs.calls)
	}
}

// TestChatPendingNeverListsEventsWithoutADueTime: the list and the due time
// describe the same moment even while events arrive and are consumed, the
// first event after an empty queue included: a read never lists events
// without a due time, or a due time without events.
func TestChatPendingNeverListsEventsWithoutADueTime(t *testing.T) {
	e, _, _, sub, chat, root := newChatPendingEnv(t)
	task := e.fx.Task(t, e.agentA, testutil.Cols{"chat_session_id": chat, "status": "completed", "runtime_id": e.runtimeOf(e.agentA)})

	stop, done := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var bad []string
	reads := 0
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			got, err := e.store.ChatPending(e.ctx, e.ws, chat, nil)
			ok := err == nil && (got.Count == 0) == (got.DueAt == nil) && (got.DueAt == nil) == (got.EstimatedAt == nil) &&
				len(got.Events) <= got.Count && (got.Count == 0) == (len(got.Events) == 0)
			mu.Lock()
			reads++
			if !ok {
				bad = append(bad, fmt.Sprintf("%+v (%v)", got, err))
			}
			mu.Unlock()
		}
	}()
	for i := 0; i < 20; i++ {
		e.publishComment(e.comment(root))
		e.fx.Exec(t, `UPDATE router_event SET consumed_task_id = $2::uuid WHERE subscription_id = $1::uuid AND consumed_task_id IS NULL`, sub.ID, task)
	}
	close(stop)
	<-done
	mu.Lock()
	defer mu.Unlock()
	if len(bad) > 0 {
		t.Fatalf("%d of %d reads were inconsistent, first: %s", len(bad), reads, bad[0])
	}
}

// TestADispatchFailingBeforeItsCommitSendsNothing: a chat batch is written
// into the chat in the dispatch's transaction, so a dispatch that fails after
// queuing the turn (a cancelled request, a lost commit) leaves neither the
// turn nor consumed events behind, and the next dispatch sends the batch
// once.
func TestADispatchFailingBeforeItsCommitSendsNothing(t *testing.T) {
	for _, via := range []string{"request", "scheduler"} {
		t.Run(via, func(t *testing.T) {
			e, d, runs, sub, chat, root := newChatPendingEnv(t)
			e.publishComment(e.comment(root))
			e.age(sub.ID)
			chatTasks := func() []string {
				t.Helper()
				rows, err := pool.Query(e.ctx, `SELECT id::text FROM agent_task_queue WHERE chat_session_id = $1::uuid`, chat)
				if err != nil {
					t.Fatal(err)
				}
				var ids []string
				for rows.Next() {
					var id string
					if err := rows.Scan(&id); err != nil {
						t.Fatal(err)
					}
					ids = append(ids, id)
				}
				return ids
			}

			lost := errors.New("the commit was lost")
			testHookAfterEnqueue = func(string) error { return lost }
			t.Cleanup(func() { testHookAfterEnqueue = nil })
			var err error
			if via == "request" {
				_, err = d.SendChatNow(e.ctx, e.ws, chat)
			} else {
				_, err = d.TickWorkspace(e.ctx, e.ws)
			}
			if !errors.Is(err, lost) {
				t.Fatalf("dispatch err = %v, want the failure", err)
			}
			if len(runs.calls) != 1 {
				t.Fatalf("runs = %+v, want the one that failed to commit", runs.calls)
			}
			if tasks := chatTasks(); len(tasks) != 0 {
				t.Fatalf("turns left in the chat after the failure: %v", tasks)
			}
			if got := e.chatPending(chat); got.Count != 1 || got.Blocked {
				t.Fatalf("pending after the failure = %+v, want the event, not blocked", got)
			}

			testHookAfterEnqueue = nil
			if res := e.sendNow(d, chat); res.Dispatched != 1 {
				t.Fatalf("send after the failure = %+v", res)
			}
			e.tick(d)
			tasks := chatTasks()
			if len(tasks) != 1 || tasks[0] != runs.calls[1].task {
				t.Fatalf("turns = %v, want only %s", tasks, runs.calls[1].task)
			}
			var consumers []string
			rows, err := pool.Query(e.ctx, `SELECT DISTINCT consumed_task_id::text FROM router_event WHERE subscription_id = $1::uuid`, sub.ID)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var id *string
				if err := rows.Scan(&id); err != nil {
					t.Fatal(err)
				}
				if id == nil {
					consumers = append(consumers, "<none>")
				} else {
					consumers = append(consumers, *id)
				}
			}
			if len(consumers) != 1 || consumers[0] != tasks[0] {
				t.Fatalf("events consumed by %v, want only %s", consumers, tasks[0])
			}
		})
	}
}

// TestSendChatNowLeavesASubscriptionThatLeftTheChat: a subscription unbound
// or moved to another chat after the request listed it is not sent: not as
// an anchor run, not into its new chat on this chat's request.
func TestSendChatNowLeavesASubscriptionThatLeftTheChat(t *testing.T) {
	for _, change := range []string{"unbound", "moved"} {
		t.Run(change, func(t *testing.T) {
			e, d, runs, sub, chat, root := newChatPendingEnv(t)
			e.publishComment(e.comment(root))
			moved := ""
			testHookSendNowListed = func() {
				if change == "moved" {
					moved = e.bindChat(sub)
					return
				}
				none := ""
				if _, err := e.store.Update(e.ctx, e.ws, sub.ID, UpdateParams{AnchorChatSessionID: &none, Change: testChange}); err != nil {
					t.Fatal(err)
				}
			}
			t.Cleanup(func() { testHookSendNowListed = nil })
			if res := e.sendNow(d, chat); res.Dispatched != 0 {
				t.Fatalf("send now = %+v, want nothing sent", res)
			}
			if len(runs.calls) != 0 {
				t.Fatalf("runs = %+v, want none", runs.calls)
			}
			testHookSendNowListed = nil
			if moved != "" {
				if got := e.chatPending(moved); got.Count != 1 {
					t.Fatalf("new chat = %+v, want the event still pending there", got)
				}
			}
		})
	}
}
