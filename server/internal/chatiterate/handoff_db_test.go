// Added by the mouse9527/multica fork: the first reply of a continued chat (M-498).

package chatiterate

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/service"
	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/internal/util"
)

// batchTurnQueued queues a Router batch turn, the way Router dispatch writes one.
func (e *env) batchTurnQueued(chat, content string) string {
	e.t.Helper()
	id := e.run(chat, "queued", "")
	e.fx.Exec(e.t, `UPDATE agent_task_queue SET chat_input_task_id = id, priority = 1 WHERE id = $1`, id)
	e.fx.Exec(e.t, `INSERT INTO chat_message (chat_session_id, role, content, task_id, message_kind, created_at)
		VALUES ($1, 'user', $2, $3, 'router_batch', clock_timestamp())`, chat, content, id)
	return id
}

// handoffOf returns the turn whose input holds the chat's handoff, and the
// handoff's text.
func (e *env) handoffOf(chat string) (owner, content string) {
	e.t.Helper()
	e.fx.QueryRow(e.t, `SELECT COALESCE(task_id::text, ''), content FROM chat_message
		WHERE chat_session_id = $1 AND role = 'user' AND message_kind = $2`, chat, KindHandoff).Scan(&owner, &content)
	return owner, content
}

// When turns move along, the one that answers first carries the handoff, so
// no other run starts; and a Router batch turn that carries it is no longer a
// batch turn, so a quiet first line cannot silence the reply (M-498).
func TestIterateHandsOffToTheFirstMovedTurn(t *testing.T) {
	e := newEnv(t)
	store := agentrouter.NewStore(pool, pool)
	old := e.chat()
	e.superAgent(old)
	batch := e.batchTurnQueued(old, "[Super Agent 事件批次 · 非 Owner 发言]\nM-20 状态变了")
	const quiet = agentrouter.QuietReplyMarker + "\n批次已处理。"
	if store.ChatReplyAlert(e.ctx, batch, quiet) {
		t.Fatal("before the iteration a quiet batch reply raises no alert")
	}

	res, err := e.iterate(old)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	if res.HandoffTask.ID.Valid || res.Handoff == "" {
		t.Fatalf("handoff task = %v, want the handoff in the moved turn's input instead", res.HandoffTask.ID.Valid)
	}
	newID := util.UUIDToString(res.New.ID)
	owner, content := e.handoffOf(newID)
	if owner != batch || content != res.Handoff {
		t.Fatalf("handoff owner = %s, want the moved batch turn %s; content matches = %v", owner, batch, content == res.Handoff)
	}
	if n := e.fx.Count(t, `SELECT count(*) FROM agent_task_queue WHERE chat_session_id = $1`, newID); n != 1 {
		t.Fatalf("new chat has %d turns, want only the moved one", n)
	}
	if !store.ChatReplyAlert(e.ctx, batch, quiet) {
		t.Fatal("the first reply of the continued chat must alert the owner even with the quiet marker")
	}
	// The handoff is not carried into a later iteration's history.
	if strings.Contains(BuildCarryover(Material{History: e.historyOf(t, res)}), HandoffLabel) {
		t.Fatal("the handoff must not be part of the conversation history")
	}

	// The owner's turn answers before a batch turn, so it takes the handoff.
	two := e.chat()
	e.batchTurnQueued(two, "[Super Agent 事件批次 · 非 Owner 发言]\nbatch")
	mine := e.queuedTurn(two, "owner question", "queued")
	e.fx.Exec(t, `UPDATE agent_task_queue SET priority = 2 WHERE id = $1`, mine)
	res2, err := e.iterate(two)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	if owner, _ := e.handoffOf(util.UUIDToString(res2.New.ID)); owner != mine {
		t.Fatalf("handoff owner = %s, want the owner's turn %s", owner, mine)
	}
}

// historyOf reads the new chat the way loadMaterial reads a chat to iterate.
func (e *env) historyOf(t *testing.T, res Result) []HistoryMessage {
	t.Helper()
	m, err := e.svc.loadMaterial(e.ctx, pool, res.New, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return m.History
}

// With no turn to carry it, the iteration queues a turn for the handoff; it
// carries the old chat's last open items in full, however long, and each open
// issue with its latest comment.
func TestIterateHandoffCarriesTheOpenItemsInFull(t *testing.T) {
	e := newEnv(t)
	old := e.chat()
	sub := e.superAgent(old)
	issue := e.fx.Issue(t, "Merge the carryover", testutil.Cols{"status": "todo"})
	e.fx.Exec(t, `INSERT INTO router_issue_seen (subscription_id, issue_id, workspace_id, status) VALUES ($1, $2, $3, 'todo')`, sub.ID, issue, e.ws)
	e.fx.Comment(t, issue, "an older comment", testutil.Cols{"created_at": testutil.Raw("now() - interval '1 hour'")})
	card := "决定卡：是否合并。选项 A：现在合并；选项 B：等复审。推荐 A。批准不包括部署。"
	e.fx.Comment(t, issue, card)

	// An earlier reply, then a long quiet reply whose section is past the
	// 4000 characters the carryover keeps of a message.
	e.message(old, "assistant", "早先的回复\n## 需要你处理\n1. stale item")
	// The section itself runs past 12 KiB; its last item exists only here.
	latest := "1. 是否合并 M-20：A 现在合并；B 等复审。推荐 A。批准不包括部署。\n" + strings.Repeat("2. 背景说明。\n", 1200) +
		"3. 是否批准在聊天里提的数据清理：A 现在清理；B 下周再清。推荐 A。批准不包括删除备份。"
	e.message(old, "assistant", agentrouter.QuietReplyMarker+"\n"+strings.Repeat("过程说明。", 1500)+"\n\n## 需要你处理\n"+latest)

	res, err := e.iterate(old)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	if len(latest) <= 12*1024 {
		t.Fatalf("the sample section is %d bytes; it must be longer than 12 KiB", len(latest))
	}
	if !res.HandoffTask.ID.Valid || res.HandoffTask.Status != "queued" || res.HandoffTask.ChatSessionID != res.New.ID {
		t.Fatalf("handoff task = %+v, want a queued turn in the new chat", res.HandoffTask)
	}
	for _, want := range []string{"## 需要你处理\n" + latest, card} {
		if !strings.Contains(res.Handoff, want) {
			t.Errorf("handoff is missing %q:\n%s", want, res.Handoff)
		}
	}
	for _, gone := range []string{"stale item", "an older comment"} {
		if strings.Contains(res.Handoff, gone) {
			t.Errorf("handoff carries %q, which is superseded", gone)
		}
	}
	inputs, err := e.svc.Queries.ListChatInputMessages(e.ctx, res.HandoffTask.ID)
	if err != nil || len(inputs) != 1 || inputs[0].MessageKind != KindHandoff || inputs[0].Content != res.Handoff {
		t.Fatalf("handoff turn input = %+v, %v; want the handoff alone", inputs, err)
	}
}

// The iteration and the turn that answers the owner commit together: when the
// turn cannot be queued, or the transaction fails after it was, nothing
// changes and no turn is left behind (M-498).
func TestIterateCommitsTheHandoffTurnWithTheIteration(t *testing.T) {
	e := newEnv(t)
	old := e.chat()
	e.message(old, "user", "hello")
	before := e.chatCount()
	turns := func() int {
		return e.fx.Count(t, `SELECT count(*) FROM agent_task_queue WHERE agent_id = $1`, e.agent)
	}

	testHookBeforeCommit = func() error { return errors.New("injected failure") }
	_, err := e.iterate(old)
	testHookBeforeCommit = nil
	if err == nil || e.status(old) != "active" || e.chatCount() != before || turns() != 0 {
		t.Fatalf("failed iteration: err=%v status=%s chats=%d (was %d) turns=%d; want nothing changed", err, e.status(old), e.chatCount(), before, turns())
	}

	e.fx.Exec(t, `UPDATE agent SET runtime_id = NULL WHERE id = $1`, e.agent)
	if _, err := e.iterate(old); !errors.Is(err, service.ErrChatTaskAgentNoRuntime) {
		t.Fatalf("iterate with no runtime: %v, want ErrChatTaskAgentNoRuntime", err)
	}
	if e.status(old) != "active" || e.chatCount() != before || turns() != 0 {
		t.Fatal("an iteration whose first turn cannot be queued must change nothing")
	}

	e.fx.Exec(t, `UPDATE agent SET runtime_id = $2 WHERE id = $1`, e.agent, e.runtime)
	res, err := e.iterate(old)
	if err != nil || !res.HandoffTask.ID.Valid || e.taskChat(util.UUIDToString(res.HandoffTask.ID)) != util.UUIDToString(res.New.ID) {
		t.Fatalf("iterate: %v; handoff task %+v", err, res.HandoffTask)
	}
}

// A moved turn is locked until the iteration commits, so a claim (which skips
// locked rows) cannot read its input before the handoff is in it (M-498).
func TestAMovedTurnCannotBeClaimedBeforeItsHandoff(t *testing.T) {
	e := newEnv(t)
	old := e.chat()
	queued := e.queuedTurn(old, "are you there", "queued")
	claimable := -1
	testHookBeforeCommit = func() error {
		var n int
		err := pool.QueryRow(e.ctx, `SELECT count(*) FROM (
			SELECT id FROM agent_task_queue WHERE id = $1 AND status = 'queued' FOR UPDATE SKIP LOCKED) x`, queued).Scan(&n)
		claimable = n
		return err
	}
	t.Cleanup(func() { testHookBeforeCommit = nil })
	res, err := e.iterate(old)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	if claimable != 0 {
		t.Fatalf("a claim could lock the moved turn %d time(s) before the iteration committed", claimable)
	}
	inputs, err := e.svc.Queries.ListChatInputMessages(e.ctx, util.MustParseUUID(queued))
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, in := range inputs {
		kinds = append(kinds, in.MessageKind)
	}
	if len(inputs) != 2 || !strings.Contains(strings.Join(kinds, ","), KindHandoff) || res.HandoffTask.ID.Valid {
		t.Fatalf("moved turn input kinds = %v (extra turn %v); want the owner's message and the handoff", kinds, res.HandoffTask.ID.Valid)
	}
}

// A handoff turn still waiting when its chat is iterated again moves along and
// is brought up to date; no second handoff is added (M-498).
func TestIteratingAgainUpdatesAWaitingHandoff(t *testing.T) {
	e := newEnv(t)
	first, err := e.iterate(e.chat())
	if err != nil {
		t.Fatal(err)
	}
	second, err := e.iterate(util.UUIDToString(first.New.ID))
	if err != nil {
		t.Fatal(err)
	}
	if second.HandoffTask.ID.Valid {
		t.Fatal("the waiting handoff turn moved along; no other turn should be queued")
	}
	owner, content := e.handoffOf(util.UUIDToString(second.New.ID))
	if owner != util.UUIDToString(first.HandoffTask.ID) || content != second.Handoff || !strings.Contains(content, "「Mika（续 2）」") {
		t.Fatalf("handoff after the second iteration: owner %s, content %q", owner, content)
	}
	if n := e.fx.Count(t, `SELECT count(*) FROM chat_message WHERE message_kind = $1 AND task_id = $2`, KindHandoff, owner); n != 1 {
		t.Fatalf("%d handoffs on the turn, want 1", n)
	}
}

// Iterating again while the first handoff is still waiting keeps the open
// items it carried: the chat in between has no reply that restates them
// (M-498, review round 2).
func TestIteratingTwiceKeepsTheOpenItems(t *testing.T) {
	e := newEnv(t)
	old := e.chat()
	approval := "1. 是否批准在聊天里提的数据清理：A 现在清理；B 下周再清。推荐 A。批准不包括删除备份。"
	e.message(old, "assistant", strings.Repeat("过程说明。", 1000)+"\n\n## 需要你处理\n"+approval)

	first, err := e.iterate(old)
	if err != nil || !first.HandoffTask.ID.Valid || !strings.Contains(first.Handoff, approval) {
		t.Fatalf("first iteration: %v; handoff task %v; carries the approval: %v", err, first.HandoffTask.ID.Valid, strings.Contains(first.Handoff, approval))
	}
	second, err := e.iterate(util.UUIDToString(first.New.ID))
	if err != nil {
		t.Fatal(err)
	}
	_, content := e.handoffOf(util.UUIDToString(second.New.ID))
	if !strings.Contains(content, approval) || strings.Contains(content, "（旧对话里没有找到）") {
		t.Fatalf("the second iteration lost the waiting open items:\n%s", content)
	}
}

// The handoff goes with the turn the claim picks first, and no other moved
// turn keeps one (M-498, review round 2).
func TestTheHandoffGoesWithTheTurnClaimedFirst(t *testing.T) {
	e := newEnv(t)
	inputKinds := func(owner string) []string {
		rows, err := pool.Query(e.ctx, `SELECT message_kind FROM chat_message WHERE task_id = $1 AND role = 'user' ORDER BY created_at, id`, owner)
		if err != nil {
			t.Fatal(err)
		}
		kinds, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return kinds
	}

	// The first iteration puts it on a Router batch; then the owner writes,
	// and the owner's turn is claimed before the batch.
	old := e.chat()
	batch := e.batchTurnQueued(old, "[Super Agent 事件批次 · 非 Owner 发言]\nbatch")
	first, err := e.iterate(old)
	if err != nil {
		t.Fatal(err)
	}
	mine := e.queuedTurn(util.UUIDToString(first.New.ID), "owner question", "queued")
	e.fx.Exec(t, `UPDATE agent_task_queue SET priority = 2 WHERE id = $1`, mine)
	second, err := e.iterate(util.UUIDToString(first.New.ID))
	if err != nil {
		t.Fatal(err)
	}
	if owner, _ := e.handoffOf(util.UUIDToString(second.New.ID)); owner != mine {
		t.Fatalf("handoff owner = %s, want the owner's turn %s, which is claimed first", owner, mine)
	}
	if kinds := inputKinds(batch); strings.Join(kinds, ",") != "router_batch" {
		t.Fatalf("batch turn input kinds = %v, want the batch alone", kinds)
	}

	// A waiting turn that only carried the handoff is cancelled when a turn
	// claimed before it takes the handoff.
	plain, err := e.iterate(e.chat())
	if err != nil || !plain.HandoffTask.ID.Valid {
		t.Fatalf("iterate: %v", err)
	}
	urgent := e.queuedTurn(util.UUIDToString(plain.New.ID), "retry", "queued")
	e.fx.Exec(t, `UPDATE agent_task_queue SET priority = 3 WHERE id = $1`, urgent)
	again, err := e.iterate(util.UUIDToString(plain.New.ID))
	if err != nil {
		t.Fatal(err)
	}
	if owner, _ := e.handoffOf(util.UUIDToString(again.New.ID)); owner != urgent {
		t.Fatalf("handoff owner = %s, want the priority-3 turn %s", owner, urgent)
	}
	var status string
	e.fx.QueryRow(t, `SELECT status FROM agent_task_queue WHERE id = $1`, util.UUIDToString(plain.HandoffTask.ID)).Scan(&status)
	if status != "cancelled" || len(again.SupersededTurns) != 1 || again.SupersededTurns[0].ID != plain.HandoffTask.ID {
		t.Fatalf("superseded handoff turn status %s, reported %d; want it cancelled and reported", status, len(again.SupersededTurns))
	}
}

// A retry that is not due yet is not claimable, so it never takes the
// handoff: the owner's queued turn does, and a handoff the retry shares with
// its failed root from an earlier iteration is dropped. With only such a
// retry waiting, a turn of its own carries the handoff (M-498, review round 3).
func TestADeferredRetryNeverTakesTheHandoff(t *testing.T) {
	e := newEnv(t)
	inputKinds := func(owner string) string {
		rows, err := pool.Query(e.ctx, `SELECT message_kind FROM chat_message WHERE task_id = $1 AND role = 'user' ORDER BY created_at, id`, owner)
		if err != nil {
			t.Fatal(err)
		}
		kinds, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(kinds, ",")
	}
	// retry is a deferred retry of a failed turn whose input already carries
	// a handoff from an earlier iteration.
	retry := func(chat string) (root, id string) {
		root = e.run(chat, "failed", "agent_error.provider_server_error")
		e.fx.Exec(t, `UPDATE agent_task_queue SET chat_input_task_id = id WHERE id = $1`, root)
		e.fx.Exec(t, `INSERT INTO chat_message (chat_session_id, role, content, task_id, created_at) VALUES ($1, 'user', 'retry me', $2, clock_timestamp())`, chat, root)
		e.fx.Exec(t, `INSERT INTO chat_message (chat_session_id, role, content, task_id, message_kind, created_at) VALUES ($1, 'user', 'earlier handoff', $2, $3, clock_timestamp())`, chat, root, KindHandoff)
		id = e.run(chat, "deferred", "")
		e.fx.Exec(t, `UPDATE agent_task_queue SET chat_input_task_id = $2, retry_of_task_id = $2, priority = 3, fire_at = now() + interval '1 hour' WHERE id = $1`, id, root)
		return root, id
	}

	old := e.chat()
	root, deferred := retry(old)
	mine := e.queuedTurn(old, "owner question", "queued")
	e.fx.Exec(t, `UPDATE agent_task_queue SET priority = 2 WHERE id = $1`, mine)
	res, err := e.iterate(old)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	newID := util.UUIDToString(res.New.ID)
	if e.taskChat(deferred) != newID || e.taskChat(mine) != newID {
		t.Fatal("both waiting turns move to the new chat")
	}
	if owner, content := e.handoffOf(newID); owner != mine || content != res.Handoff {
		t.Fatalf("handoff owner = %s, want the owner's queued turn %s", owner, mine)
	}
	if kinds := inputKinds(root); kinds != "message" {
		t.Fatalf("the retry's input kinds = %s, want its message without a handoff", kinds)
	}
	if res.HandoffTask.ID.Valid || len(res.SupersededTurns) != 0 {
		t.Fatalf("handoff task %v, superseded %d; want neither", res.HandoffTask.ID.Valid, len(res.SupersededTurns))
	}

	// Only the retry waits: a turn of its own answers the owner first, and
	// iterating again before it ran keeps exactly one handoff, on that turn
	// (it is older than a queued owner message of the same priority).
	lone := e.chat()
	loneRoot, _ := retry(lone)
	first, err := e.iterate(lone)
	if err != nil || !first.HandoffTask.ID.Valid {
		t.Fatalf("iterate with only a deferred retry: %v; want a handoff turn", err)
	}
	if kinds := inputKinds(loneRoot); kinds != "message" {
		t.Fatalf("the retry's input kinds = %s, want its message without a handoff", kinds)
	}
	later := e.queuedTurn(util.UUIDToString(first.New.ID), "owner question", "queued")
	e.fx.Exec(t, `UPDATE agent_task_queue SET priority = 2 WHERE id = $1`, later)
	second, err := e.iterate(util.UUIDToString(first.New.ID))
	if err != nil {
		t.Fatal(err)
	}
	if owner, _ := e.handoffOf(util.UUIDToString(second.New.ID)); owner != util.UUIDToString(first.HandoffTask.ID) {
		t.Fatalf("handoff owner = %s, want the handoff turn %s", owner, util.UUIDToString(first.HandoffTask.ID))
	}
	if kinds := inputKinds(later); kinds != "message" {
		t.Fatalf("the owner's turn input kinds = %s, want its message alone", kinds)
	}
	if second.HandoffTask.ID.Valid || len(second.SupersededTurns) != 0 {
		t.Fatal("the waiting handoff turn moved along; nothing else should be queued or cancelled")
	}
}
