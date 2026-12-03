// Added by the mouse9527/multica fork: the first reply of a continued chat (M-498).

package chatiterate

import (
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/agentrouter"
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
	if !res.HandoffAttached || res.Handoff == "" {
		t.Fatalf("handoff attached = %v, want it in the moved turn's input", res.HandoffAttached)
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

// With no turn to carry it, the handoff is left for the caller to queue; it
// carries the old chat's last open items in full, and each open issue with its
// latest comment.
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
	latest := "1. 是否合并 M-20：A 现在合并；B 等复审。推荐 A。批准不包括部署。"
	e.message(old, "assistant", agentrouter.QuietReplyMarker+"\n"+strings.Repeat("过程说明。", 1500)+"\n\n## 需要你处理\n"+latest)

	res, err := e.iterate(old)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	if res.HandoffAttached {
		t.Fatal("no turn moved, so the handoff is left for the caller")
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
	if n := e.fx.Count(t, `SELECT count(*) FROM chat_message WHERE chat_session_id = $1 AND message_kind = $2`, util.UUIDToString(res.New.ID), KindHandoff); n != 0 {
		t.Fatalf("the iteration wrote %d handoffs, but no turn moved to carry one", n)
	}
}
