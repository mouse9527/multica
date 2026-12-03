// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).

package chatiterate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/internal/service"
	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/taskfailure"
)

var (
	poolOnce sync.Once
	pool     *pgxpool.Pool
	poolErr  error
)

type env struct {
	t       *testing.T
	ctx     context.Context
	fx      *testutil.Fixture
	ws      string
	user    string
	agent   string
	runtime string
	svc     *Service
}

func newEnv(t *testing.T) *env {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("integration test requires Postgres at DATABASE_URL")
	}
	poolOnce.Do(func() { pool, poolErr = pgxpool.New(context.Background(), url) })
	if poolErr != nil {
		t.Fatalf("connect: %v", poolErr)
	}
	fx := testutil.New(pool, "", "")
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	user := fx.User(t, "iterate test", "iterate-"+suffix+"@example.test")
	ws := fx.Workspace(t, "iterate test", "iterate-"+suffix, testutil.Cols{"issue_prefix": "IT"})
	fx.WorkspaceID, fx.UserID = ws, user
	fx.Member(t, ws, user, "owner")
	runtime := fx.Runtime(t, "iterate-runtime")
	e := &env{
		t: t, ctx: context.Background(), fx: fx, ws: ws, user: user,
		agent: fx.Agent(t, "Mika", runtime), runtime: runtime,
		svc: &Service{DB: pool, Tx: pool, Queries: db.New(pool), Thresholds: Thresholds{SuperAgent: DefaultSuperAgentThreshold, Chat: DefaultChatThreshold},
			Tasks: service.NewTaskService(db.New(pool), pool, nil, events.New())},
	}
	t.Cleanup(func() {
		ctx := context.Background()
		_ = agentrouter.DeleteWorkspaceData(ctx, pool, ws)
		for _, sql := range []string{
			`DELETE FROM task_usage WHERE task_id IN (SELECT id FROM agent_task_queue WHERE agent_id IN (SELECT id FROM agent WHERE workspace_id = $1))`,
			`DELETE FROM task_message WHERE task_id IN (SELECT id FROM agent_task_queue WHERE agent_id IN (SELECT id FROM agent WHERE workspace_id = $1))`,
			`DELETE FROM agent_task_queue WHERE agent_id IN (SELECT id FROM agent WHERE workspace_id = $1)`,
			`DELETE FROM chat_wakeup WHERE workspace_id = $1`,
			`DELETE FROM channel_chat_session_binding WHERE chat_session_id IN (SELECT id FROM chat_session WHERE workspace_id = $1)`,
			`DELETE FROM chat_message WHERE chat_session_id IN (SELECT id FROM chat_session WHERE workspace_id = $1)`,
			`DELETE FROM chat_session WHERE workspace_id = $1`,
		} {
			_, _ = pool.Exec(ctx, sql, ws)
		}
	})
	return e
}

func (e *env) chat(over ...testutil.Cols) string {
	e.t.Helper()
	cols := testutil.Cols{"title": "Mika", "work_dir": "/work/mika", "session_id": "provider-session"}
	for _, o := range over {
		for k, v := range o {
			cols[k] = v
		}
	}
	return e.fx.ChatSession(e.t, e.agent, cols)
}

func (e *env) message(chat, role, content string) {
	e.t.Helper()
	e.fx.Exec(e.t, `INSERT INTO chat_message (chat_session_id, role, content, created_at) VALUES ($1, $2, $3, clock_timestamp())`, chat, role, content)
}

func (e *env) wakeup(chat, status string) string {
	e.t.Helper()
	return e.fx.Insert(e.t, "chat_wakeup", testutil.Cols{
		"id": testutil.Raw("gen_random_uuid()"), "workspace_id": e.ws, "chat_session_id": chat, "agent_id": e.agent,
		"requester_id": e.user, "title": "check later", "instruction": "look again", "kind": "at",
		"fire_at": testutil.Raw("now() + interval '1 hour'"), "next_eval_at": testutil.Raw("now() + interval '1 hour'"),
		"expires_at": testutil.Raw("now() + interval '1 day'"), "status": status,
	})
}

// superAgent subscribes the agent to an issue tree and binds the subscription
// to chat, the way `multica router update --anchor-chat` does.
func (e *env) superAgent(chat string) agentrouter.Subscription {
	e.t.Helper()
	store := agentrouter.NewStore(pool, pool)
	root := e.fx.Issue(e.t, "router root")
	types, err := agentrouter.NormalizeEventTypes(nil)
	if err != nil {
		e.t.Fatal(err)
	}
	sub, err := store.Create(e.ctx, agentrouter.CreateParams{
		WorkspaceID: e.ws, AgentID: e.agent, OwnerUserID: e.user,
		ScopeType: agentrouter.ScopeIssueTree, ScopeID: root, EventTypes: types,
		CreatedByType: "member", CreatedByID: e.user,
	})
	if err != nil {
		e.t.Fatalf("subscribe: %v", err)
	}
	change := agentrouter.Change{ActorType: "member", ActorID: e.user, AuthorizedBy: e.user}
	if _, err := store.Update(e.ctx, e.ws, sub.ID, agentrouter.UpdateParams{AnchorIssueID: &root, AnchorChatSessionID: &chat, Change: change}); err != nil {
		e.t.Fatalf("bind chat: %v", err)
	}
	return sub
}

func (e *env) anchorOf(subID string) string {
	e.t.Helper()
	var chat string
	e.fx.QueryRow(e.t, `SELECT chat_session_id::text FROM router_chat_anchor WHERE subscription_id = $1`, subID).Scan(&chat)
	return chat
}

func (e *env) wakeupChat(id string) string {
	e.t.Helper()
	var chat string
	e.fx.QueryRow(e.t, `SELECT chat_session_id::text FROM chat_wakeup WHERE id = $1`, id).Scan(&chat)
	return chat
}

func (e *env) status(chat string) string {
	e.t.Helper()
	var status string
	e.fx.QueryRow(e.t, `SELECT status FROM chat_session WHERE id = $1`, chat).Scan(&status)
	return status
}

func (e *env) chatCount() int {
	e.t.Helper()
	return e.fx.Count(e.t, `SELECT count(*) FROM chat_session WHERE workspace_id = $1`, e.ws)
}

func (e *env) iterate(chat string) (Result, error) {
	return e.svc.Iterate(e.ctx, Input{
		WorkspaceID: util.MustParseUUID(e.ws), ChatSessionID: util.MustParseUUID(chat),
		Trigger: TriggerManual, ActorUserID: e.user,
	})
}

func TestIterateMovesSubscriptionsAndWakeups(t *testing.T) {
	e := newEnv(t)
	old := e.chat()
	e.message(old, "user", "first question")
	e.message(old, "assistant", "first answer")
	e.message(old, "user", "latest question")
	sub := e.superAgent(old)
	active := e.wakeup(old, "active")
	fired := e.wakeup(old, "fired")

	res, err := e.iterate(old)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	newID := util.UUIDToString(res.New.ID)

	if got := e.anchorOf(sub.ID); got != newID {
		t.Errorf("subscription anchor = %s, want the new chat %s", got, newID)
	}
	if len(res.Subscriptions) != 1 || res.Subscriptions[0] != sub.ID {
		t.Errorf("moved subscriptions = %v", res.Subscriptions)
	}
	if got := e.wakeupChat(active); got != newID {
		t.Errorf("active wakeup chat = %s, want the new chat", got)
	}
	if got := e.wakeupChat(fired); got != old {
		t.Errorf("ended wakeup chat = %s, want it left on the old chat", got)
	}
	if res.Old.Status != "archived" || res.Old.SessionID.Valid {
		t.Errorf("old chat = status %s, session %v; want archived with no session pointer", res.Old.Status, res.Old.SessionID)
	}
	n := res.New
	if n.Status != "active" || n.AgentID != res.Old.AgentID || n.CreatorID != res.Old.CreatorID ||
		n.WorkDir.String != "/work/mika" || n.SessionID.Valid || n.Title != "Mika（续 2）" || !n.ExplicitlyCreatedAt.Valid {
		t.Errorf("new chat = %+v", n)
	}
	if res.Carryover.ChatSessionID != res.New.ID || res.Carryover.MessageKind != KindCarryover || res.Carryover.Role != "assistant" {
		t.Errorf("carryover = %+v", res.Carryover)
	}
	for _, want := range []string{"latest question", "first answer", old, "Super Agent 订阅：1 个", "定时唤醒：1 个"} {
		if !strings.Contains(res.Carryover.Content, want) {
			t.Errorf("carryover is missing %q", want)
		}
	}
	if res.Notice.ChatSessionID != res.Old.ID || res.Notice.MessageKind != KindNotice || !strings.Contains(res.Notice.Content, newID) {
		t.Errorf("notice = %+v", res.Notice)
	}
	if got := e.fx.Count(t, `SELECT count(*) FROM router_subscription_change WHERE subscription_id = $1 AND detail->>'reason' = 'chat_iteration'`, sub.ID); got != 1 {
		t.Errorf("subscription change rows = %d, want 1", got)
	}

	carryover, err := CarryoverFor(e.ctx, pool, res.New.ID)
	if err != nil || carryover != res.Carryover.Content {
		t.Errorf("CarryoverFor(new) = %q, %v", carryover, err)
	}
	if carryover, err := CarryoverFor(e.ctx, pool, res.Old.ID); err != nil || carryover != "" {
		t.Errorf("CarryoverFor(old) = %q, %v; the notice is not a carryover", carryover, err)
	}

	// The archived chat cannot be iterated again; the new one can.
	if _, err := e.iterate(old); !errors.Is(err, ErrArchived) {
		t.Errorf("iterating the archived chat: %v, want ErrArchived", err)
	}
	again, err := e.iterate(newID)
	if err != nil {
		t.Fatalf("iterate the new chat: %v", err)
	}
	if again.New.Title != "Mika（续 3）" || e.anchorOf(sub.ID) != util.UUIDToString(again.New.ID) {
		t.Errorf("second iteration: title %q, anchor %s", again.New.Title, e.anchorOf(sub.ID))
	}
}

func TestIterateChangesNothingWhenItFails(t *testing.T) {
	e := newEnv(t)
	old := e.chat()
	e.message(old, "user", "hello")
	sub := e.superAgent(old)
	active := e.wakeup(old, "active")
	before := e.chatCount()

	testHookBeforeCommit = func() error { return errors.New("injected failure") }
	t.Cleanup(func() { testHookBeforeCommit = nil })
	if _, err := e.iterate(old); err == nil || !strings.Contains(err.Error(), "injected failure") {
		t.Fatalf("iterate: %v, want the injected failure", err)
	}
	if e.anchorOf(sub.ID) != old || e.wakeupChat(active) != old || e.status(old) != "active" || e.chatCount() != before {
		t.Fatalf("after a failed iteration: anchor %s, wakeup %s, old status %s, chats %d (was %d); want nothing changed",
			e.anchorOf(sub.ID), e.wakeupChat(active), e.status(old), e.chatCount(), before)
	}
	var session string
	e.fx.QueryRow(t, `SELECT COALESCE(session_id, '') FROM chat_session WHERE id = $1`, old).Scan(&session)
	if session != "provider-session" {
		t.Fatalf("session pointer = %q, want it kept", session)
	}
}

func TestIterateRefusesChannelAndBusyChats(t *testing.T) {
	e := newEnv(t)

	channel := e.chat()
	e.fx.Exec(t, `INSERT INTO channel_chat_session_binding (chat_session_id, installation_id, channel_type, channel_chat_id, chat_type)
		VALUES ($1, gen_random_uuid(), 'lark', $2, 'p2p')`, channel, "chat-"+channel)
	if _, err := e.iterate(channel); !errors.Is(err, ErrChannelChat) {
		t.Errorf("channel chat: %v, want ErrChannelChat", err)
	}

	busy := e.chat()
	sub := e.superAgent(busy)
	e.run(busy, "running", "")
	if _, err := e.iterate(busy); !errors.Is(err, ErrBusy) {
		t.Errorf("busy chat: %v, want ErrBusy", err)
	}
	if e.anchorOf(sub.ID) != busy || e.status(busy) != "active" {
		t.Errorf("a refused iteration must leave the chat as it was")
	}
}

// finishedRun records a run of the chat with its usage and a transcript of
// requests model requests: each but the last asks for one tool, the last
// answers with text.
func (e *env) finishedRun(chat, status, failure string, input, cacheRead int64, requests int) db.AgentTaskQueue {
	e.t.Helper()
	id := e.run(chat, status, failure)
	if input+cacheRead > 0 {
		e.fx.Exec(e.t, `INSERT INTO task_usage (task_id, provider, model, input_tokens, cache_read_tokens) VALUES ($1, 'claude', 'm', $2, $3)`, id, input, cacheRead)
	}
	seq := 0
	for i := 1; i < requests; i++ {
		e.transcript(id, &seq, "tool_use", "tool_result")
	}
	if requests > 0 {
		e.transcript(id, &seq, "text")
	}
	return e.task(id)
}

func (e *env) run(chat, status, failure string) string {
	e.t.Helper()
	cols := testutil.Cols{"chat_session_id": chat, "status": status, "runtime_id": e.runtime, "created_at": testutil.Raw("clock_timestamp()")}
	if failure != "" {
		cols["failure_reason"] = failure
	}
	return e.fx.Task(e.t, e.agent, cols)
}

func (e *env) transcript(task string, seq *int, types ...string) {
	e.t.Helper()
	for _, typ := range types {
		e.fx.Exec(e.t, `INSERT INTO task_message (task_id, seq, type, tool) VALUES ($1, $2, $3, 'Bash')`, task, *seq, typ)
		*seq++
	}
}

func (e *env) task(id string) db.AgentTaskQueue {
	e.t.Helper()
	task, err := e.svc.Queries.GetAgentTask(e.ctx, util.MustParseUUID(id))
	if err != nil {
		e.t.Fatal(err)
	}
	return task
}

// queuedTurn is a member's message waiting for its turn: a queued task that
// owns the message as its input.
func (e *env) queuedTurn(chat, content, status string) string {
	e.t.Helper()
	id := e.run(chat, status, "")
	e.fx.Exec(e.t, `UPDATE agent_task_queue SET chat_input_task_id = id WHERE id = $1`, id)
	e.fx.Exec(e.t, `INSERT INTO chat_message (chat_session_id, role, content, task_id, created_at) VALUES ($1, 'user', $2, $3, clock_timestamp())`, chat, content, id)
	return id
}

func (e *env) taskChat(id string) string {
	e.t.Helper()
	var chat string
	e.fx.QueryRow(e.t, `SELECT chat_session_id::text FROM agent_task_queue WHERE id = $1`, id).Scan(&chat)
	return chat
}

func TestAfterRunIteratesOnlyPastTheThreshold(t *testing.T) {
	e := newEnv(t)
	provider := string(taskfailure.ReasonAgentProviderServerError)

	small := e.chat()
	run := e.finishedRun(small, "completed", "", 1_000, 380_000, 0)
	if _, iterated, err := e.svc.AfterRun(e.ctx, run); err != nil || iterated || e.status(small) != "active" {
		t.Fatalf("below the threshold: iterated=%v err=%v status=%s; want the chat left alone", iterated, err, e.status(small))
	}
	// Many tool calls in one run do not make a small context large.
	run = e.finishedRun(small, "completed", "", 0, 3_000_000, 30)
	if _, iterated, err := e.svc.AfterRun(e.ctx, run); err != nil || iterated {
		t.Fatalf("tool-heavy run: iterated=%v err=%v", iterated, err)
	}

	// Ten tools asked for in one response are one request: a 500K context
	// sent twice is still 500K.
	batched := e.chat()
	id := e.run(batched, "completed", "")
	e.fx.Exec(t, `INSERT INTO task_usage (task_id, provider, model, cache_read_tokens) VALUES ($1, 'claude', 'm', 1000000)`, id)
	seq := 0
	for i := 0; i < 10; i++ {
		e.transcript(id, &seq, "tool_use")
	}
	for i := 0; i < 10; i++ {
		e.transcript(id, &seq, "tool_result")
	}
	e.transcript(id, &seq, "text")
	if _, iterated, err := e.svc.AfterRun(e.ctx, e.task(id)); err != nil || !iterated {
		t.Fatalf("a batch of tool calls on a 500K context: iterated=%v err=%v", iterated, err)
	}

	large := e.chat()
	run = e.finishedRun(large, "completed", "", 1_000, 450_000, 0)
	res, iterated, err := e.svc.AfterRun(e.ctx, run)
	if err != nil || !iterated || e.status(large) != "archived" {
		t.Fatalf("past the threshold: iterated=%v err=%v status=%s", iterated, err, e.status(large))
	}
	if !strings.Contains(res.Carryover.Content, "超过阈值 400000") {
		t.Errorf("carryover should name the threshold: %q", res.Carryover.Content[:200])
	}

	// A Super Agent chat uses the lower threshold, and a stuck chat iterates
	// on its second provider error in a row.
	stuck := e.chat()
	e.superAgent(stuck)
	e.finishedRun(stuck, "completed", "", 0, 290_000, 0)
	first := e.finishedRun(stuck, "failed", provider, 0, 0, 0)
	if _, iterated, err := e.svc.AfterRun(e.ctx, first); err != nil || iterated {
		t.Fatalf("first provider error below the Super Agent threshold: iterated=%v err=%v", iterated, err)
	}
	e.finishedRun(stuck, "completed", "", 0, 160_000, 4) // 40k per request: below
	second := e.finishedRun(stuck, "failed", provider, 0, 0, 0)
	if _, iterated, err := e.svc.AfterRun(e.ctx, second); err != nil || iterated {
		t.Fatalf("one provider error after a success: iterated=%v err=%v", iterated, err)
	}
	e.finishedRun(stuck, "completed", "", 0, 900_000, 0)
	e.finishedRun(stuck, "failed", provider, 0, 0, 0)
	third := e.finishedRun(stuck, "failed", provider, 0, 0, 0)
	_, iterated, err = e.svc.AfterRun(e.ctx, third)
	if err != nil || !iterated || e.status(stuck) != "archived" {
		t.Fatalf("provider errors in a row past the threshold: iterated=%v err=%v status=%s", iterated, err, e.status(stuck))
	}

	// Between the old 150K limit and 300K a Super Agent chat stays put; past
	// 300K it iterates, and the carryover names the threshold it used.
	growing := e.chat()
	e.superAgent(growing)
	run = e.finishedRun(growing, "completed", "", 0, 200_000, 1)
	if _, iterated, err := e.svc.AfterRun(e.ctx, run); err != nil || iterated || e.status(growing) != "active" {
		t.Fatalf("Super Agent chat at 200K: iterated=%v err=%v status=%s; want it left alone", iterated, err, e.status(growing))
	}
	run = e.finishedRun(growing, "completed", "", 0, 310_000, 1)
	res, iterated, err = e.svc.AfterRun(e.ctx, run)
	if err != nil || !iterated || e.status(growing) != "archived" {
		t.Fatalf("Super Agent chat at 310K: iterated=%v err=%v status=%s", iterated, err, e.status(growing))
	}
	if !strings.Contains(res.Carryover.Content, "超过阈值 300000") {
		t.Errorf("carryover should name the Super Agent threshold: %q", res.Carryover.Content[:200])
	}

	channel := e.chat()
	e.fx.Exec(t, `INSERT INTO channel_chat_session_binding (chat_session_id, installation_id, channel_type, channel_chat_id, chat_type)
		VALUES ($1, gen_random_uuid(), 'lark', $2, 'p2p')`, channel, "chat-"+channel)
	run = e.finishedRun(channel, "completed", "", 0, 900_000, 0)
	if _, iterated, err := e.svc.AfterRun(e.ctx, run); err != nil || iterated || e.status(channel) != "active" {
		t.Fatalf("channel chat: iterated=%v err=%v; channel chats never iterate", iterated, err)
	}
}

// A turn queued while the run that crossed the threshold was running moves
// to the new chat with its message, so it does not resume the old session.
func TestAfterRunMovesQueuedTurns(t *testing.T) {
	e := newEnv(t)
	chat := e.chat()
	e.message(chat, "user", "long task")
	crossing := e.run(chat, "running", "")
	queued := e.queuedTurn(chat, "one more thing", "queued")
	e.fx.Exec(t, `INSERT INTO task_usage (task_id, provider, model, cache_read_tokens) VALUES ($1, 'claude', 'm', 450000)`, crossing)
	e.fx.Exec(t, `UPDATE agent_task_queue SET status = 'completed' WHERE id = $1`, crossing)

	res, iterated, err := e.svc.AfterRun(e.ctx, e.task(crossing))
	if err != nil || !iterated {
		t.Fatalf("AfterRun: iterated=%v err=%v", iterated, err)
	}
	newID := util.UUIDToString(res.New.ID)
	if e.taskChat(queued) != newID || len(res.Turns) != 1 {
		t.Fatalf("queued turn chat = %s (moved %d), want the new chat", e.taskChat(queued), len(res.Turns))
	}
	if e.taskChat(crossing) != chat {
		t.Fatal("the finished run stays in the old chat")
	}
	var after bool
	e.fx.QueryRow(t, `SELECT m.created_at > c.created_at FROM chat_message m, chat_message c
		WHERE m.task_id = $1 AND m.chat_session_id = $2 AND c.id = $3`, queued, newID, util.UUIDToString(res.Carryover.ID)).Scan(&after)
	if !after {
		t.Fatal("the queued message must be in the new chat, after the carryover")
	}
	if strings.Contains(res.Carryover.Content, "one more thing") || !strings.Contains(res.Carryover.Content, "long task") {
		t.Errorf("carryover must hold the history but not the moved input: %q", res.Carryover.Content)
	}
	if !strings.Contains(res.Notice.Content, "1 轮") {
		t.Errorf("notice should say a turn moved: %q", res.Notice.Content)
	}

	// A turn already claimed keeps the chat busy.
	busy := e.chat()
	e.run(busy, "dispatched", "")
	ended := e.finishedRun(busy, "completed", "", 0, 450_000, 1)
	if _, iterated, err := e.svc.AfterRun(e.ctx, ended); err != nil || iterated {
		t.Fatalf("claimed turn in flight: iterated=%v err=%v, want the chat left for AtClaim", iterated, err)
	}
}

// A turn claimed with a session to resume past the threshold does not resume
// it: the chat is iterated with the turn, or the turn starts fresh.
func TestAtClaimKeepsTurnsOffAnOversizedSession(t *testing.T) {
	e := newEnv(t)

	small := e.chat()
	e.finishedRun(small, "completed", "", 0, 100_000, 1)
	claiming := e.queuedTurn(small, "hi", "dispatched")
	if d, err := e.svc.AtClaim(e.ctx, e.task(claiming)); err != nil || d.Outcome != ClaimUnchanged {
		t.Fatalf("below the threshold: %+v %v, want unchanged", d.Outcome, err)
	}

	large := e.chat()
	e.message(large, "user", "earlier work")
	e.finishedRun(large, "completed", "", 0, 900_000, 1)
	claiming = e.queuedTurn(large, "next question", "dispatched")
	waiting := e.queuedTurn(large, "and after that", "queued")
	d, err := e.svc.AtClaim(e.ctx, e.task(claiming))
	if err != nil || d.Outcome != ClaimIterated {
		t.Fatalf("past the threshold: %+v %v, want iterated", d.Outcome, err)
	}
	newID := util.UUIDToString(d.Result.New.ID)
	if e.taskChat(claiming) != newID || e.taskChat(waiting) != newID || e.status(large) != "archived" {
		t.Fatalf("claimed turn in %s, waiting turn in %s, old chat %s; want both in the new chat %s",
			e.taskChat(claiming), e.taskChat(waiting), e.status(large), newID)
	}
	if d.Carryover != d.Result.Carryover.Content || !strings.Contains(d.Carryover, "earlier work") {
		t.Errorf("claim carryover = %q", d.Carryover)
	}

	// With another turn running, the chat cannot be iterated; the claimed
	// turn still does not resume the old session.
	stuck := e.chat()
	e.message(stuck, "user", "stuck work")
	e.finishedRun(stuck, "completed", "", 0, 900_000, 1)
	e.run(stuck, "running", "")
	claiming = e.queuedTurn(stuck, "are you there", "dispatched")
	d, err = e.svc.AtClaim(e.ctx, e.task(claiming))
	if err != nil || d.Outcome != ClaimFresh || !strings.Contains(d.Carryover, "stuck work") || e.status(stuck) != "active" {
		t.Fatalf("busy chat: %+v %v carryover %q status %s; want a fresh start in place", d.Outcome, err, d.Carryover, e.status(stuck))
	}
}

// A turn claimed by another transaction between the moment Iterate starts and
// the moment it locks the chat's turns is not left behind: Iterate sees the
// claim after the lock and refuses.
func TestIterateRefusesATurnClaimedMeanwhile(t *testing.T) {
	e := newEnv(t)
	chat := e.chat()
	e.message(chat, "user", "hello")
	queued := e.queuedTurn(chat, "next", "queued")

	testHookBeforeLockTurns = func() {
		// The claim commits on another connection. The lock timeout turns a
		// wait on Iterate's own locks into a failure instead of a hang.
		ctx := context.Background()
		claim, err := pool.Begin(ctx)
		if err != nil {
			t.Errorf("claim: %v", err)
			return
		}
		defer func() { _ = claim.Rollback(ctx) }()
		if _, err := claim.Exec(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
			t.Errorf("claim: %v", err)
			return
		}
		if _, err := claim.Exec(ctx, `UPDATE agent_task_queue SET status = 'dispatched' WHERE id = $1`, queued); err != nil {
			t.Errorf("claim: %v", err)
			return
		}
		if err := claim.Commit(ctx); err != nil {
			t.Errorf("claim: %v", err)
		}
	}
	t.Cleanup(func() { testHookBeforeLockTurns = nil })
	if _, err := e.iterate(chat); !errors.Is(err, ErrBusy) {
		t.Fatalf("iterate: %v, want ErrBusy", err)
	}
	if e.status(chat) != "active" || e.taskChat(queued) != chat {
		t.Fatalf("after the refusal: chat %s, claimed turn in %s; want nothing changed", e.status(chat), e.taskChat(queued))
	}
}

// A turn whose claim is still in flight holds its row lock: Iterate skips the
// row, sees a queued turn it could not lock, and refuses.
func TestIterateRefusesATurnBeingClaimed(t *testing.T) {
	e := newEnv(t)
	chat := e.chat()
	queued := e.queuedTurn(chat, "next", "queued")

	claim, err := pool.Begin(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = claim.Rollback(context.Background()) }()
	if _, err := claim.Exec(e.ctx, `SELECT 1 FROM agent_task_queue WHERE id = $1 FOR UPDATE`, queued); err != nil {
		t.Fatal(err)
	}
	if _, err := e.iterate(chat); !errors.Is(err, ErrBusy) {
		t.Fatalf("iterate: %v, want ErrBusy", err)
	}
	if e.status(chat) != "active" || e.taskChat(queued) != chat {
		t.Fatalf("after the refusal: chat %s, turn in %s; want nothing changed", e.status(chat), e.taskChat(queued))
	}
}

// A turn claimed in a chat that was already iterated does not resume the old
// session; a chat archived by hand is left as upstream has it.
func TestAtClaimInAnIteratedChat(t *testing.T) {
	e := newEnv(t)
	old := e.chat()
	e.message(old, "user", "old work")
	if _, err := e.iterate(old); err != nil {
		t.Fatal(err)
	}
	left := e.run(old, "dispatched", "")
	d, err := e.svc.AtClaim(e.ctx, e.task(left))
	if err != nil || d.Outcome != ClaimFresh || !strings.Contains(d.Carryover, "old work") || !strings.Contains(d.Carryover, "这一轮留在了原对话") {
		t.Fatalf("turn left in an iterated chat: %+v %v %q; want a fresh start", d.Outcome, err, d.Carryover)
	}

	archived := e.chat(testutil.Cols{"status": "archived"})
	turn := e.run(archived, "dispatched", "")
	if d, err := e.svc.AtClaim(e.ctx, e.task(turn)); err != nil || d.Outcome != ClaimUnchanged {
		t.Fatalf("chat archived by hand: %+v %v; want unchanged", d.Outcome, err)
	}
}

// The owner learns about the new chat from the chat list: it opens with its
// carryover unread, and it stays pinned when the old chat was pinned.
func TestIterateOpensTheNewChatUnreadAndPinned(t *testing.T) {
	e := newEnv(t)
	old := e.chat(testutil.Cols{"pinned_at": testutil.Raw("now()")})
	e.message(old, "user", "question")
	e.message(old, "assistant", "answer")
	e.fx.Exec(t, `UPDATE chat_session SET last_read_at = clock_timestamp() WHERE id = $1`, old)
	queued := e.queuedTurn(old, "sent while it moved", "queued")

	res, err := e.iterate(old)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	newID := util.UUIDToString(res.New.ID)
	if e.taskChat(queued) != newID {
		t.Fatalf("queued turn chat = %s, want the new chat", e.taskChat(queued))
	}
	rows, err := e.svc.Queries.ListAllChatSessionsByCreator(e.ctx, db.ListAllChatSessionsByCreatorParams{
		WorkspaceID: util.MustParseUUID(e.ws), CreatorID: util.MustParseUUID(e.user),
	})
	if err != nil {
		t.Fatalf("list chats: %v", err)
	}
	found := false
	for _, row := range rows {
		if util.UUIDToString(row.ID) != newID {
			continue
		}
		found = true
		// The carryover is the one unread assistant message; the moved input
		// is the owner's own.
		if row.UnreadCount != 1 {
			t.Errorf("new chat unread = %d, want 1 (the carryover)", row.UnreadCount)
		}
		if !row.PinnedAt.Valid {
			t.Error("new chat is not pinned, but the old chat was")
		}
	}
	if !found {
		t.Fatalf("new chat %s is not in its owner's chat list", newID)
	}

	// An unpinned chat continues unpinned.
	plain := e.chat()
	e.message(plain, "user", "hello")
	again, err := e.iterate(plain)
	if err != nil {
		t.Fatalf("iterate unpinned: %v", err)
	}
	if again.New.PinnedAt.Valid {
		t.Error("an unpinned chat's continuation is pinned")
	}
}

// A continued chat takes the old chat's place in its owner's chat list: chats
// that were more recent than the old one stay above it, older ones below. The
// owner's messages still queued in the old chat move along without pushing the
// new chat past a neighbour that was active between them and now (M-492).
func TestIterateKeepsTheChatsPlaceInTheList(t *testing.T) {
	e := newEnv(t)
	at := func(chat, role, content, when string) {
		e.fx.Exec(t, `INSERT INTO chat_message (chat_session_id, role, content, created_at) VALUES ($1, $2, $3, now() - $4::interval)`, chat, role, content, when)
	}
	queuedAt := func(chat, content, when string) string {
		id := e.run(chat, "queued", "")
		e.fx.Exec(t, `UPDATE agent_task_queue SET chat_input_task_id = id WHERE id = $1`, id)
		e.fx.Exec(t, `INSERT INTO chat_message (chat_session_id, role, content, task_id, created_at) VALUES ($1, 'user', $2, $3, now() - $4::interval)`, chat, content, id, when)
		return id
	}
	older := e.chat(testutil.Cols{"title": "older"})
	at(older, "user", "older question", "3 hours")
	old := e.chat()
	at(old, "user", "question", "2 hours")
	at(old, "assistant", "answer", "2 hours")
	// Two messages the owner sent ten minutes apart, still queued.
	first := queuedAt(old, "first follow-up", "60 minutes")
	second := queuedAt(old, "second follow-up", "50 minutes")
	// A chat active between the old chat's last message and now.
	between := e.chat(testutil.Cols{"title": "between"})
	at(between, "user", "between question", "45 minutes")
	newer := e.chat(testutil.Cols{"title": "newer"})
	at(newer, "user", "newer question", "10 minutes")

	var oldActivity pgtype.Timestamptz
	e.fx.QueryRow(t, `SELECT max(created_at) FROM chat_message WHERE chat_session_id = $1`, old).Scan(&oldActivity)

	res, err := e.iterate(old)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	if len(res.Turns) != 2 {
		t.Fatalf("moved %d turns, want 2", len(res.Turns))
	}
	if !res.Carryover.CreatedAt.Time.Equal(oldActivity.Time) {
		t.Errorf("carryover dated %v, want the old chat's latest activity %v", res.Carryover.CreatedAt.Time, oldActivity.Time)
	}
	// The moved messages follow the carryover in their order.
	var inOrder bool
	e.fx.QueryRow(t, `
		SELECT c.created_at < a.created_at AND a.created_at < b.created_at
		FROM chat_message c, chat_message a, chat_message b
		WHERE c.id = $1 AND a.task_id = $2 AND a.role = 'user' AND b.task_id = $3 AND b.role = 'user'
		  AND a.message_kind <> $4 AND b.message_kind <> $4`,
		util.UUIDToString(res.Carryover.ID), first, second, KindHandoff).Scan(&inOrder)
	if !inOrder {
		t.Error("the moved messages are not after the carryover in the order they were sent")
	}

	rows, err := e.svc.Queries.ListChatSessionsByCreator(e.ctx, db.ListChatSessionsByCreatorParams{
		WorkspaceID: util.MustParseUUID(e.ws), CreatorID: util.MustParseUUID(e.user),
	})
	if err != nil {
		t.Fatalf("list chats: %v", err)
	}
	var order []string
	for _, row := range rows {
		order = append(order, util.UUIDToString(row.ID))
		if row.ID == res.New.ID && row.UnreadCount != 1 {
			t.Errorf("new chat unread = %d, want 1 (the carryover)", row.UnreadCount)
		}
	}
	want := []string{newer, between, util.UUIDToString(res.New.ID), older}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("chat list order = %v, want newer, between, the continuation, older %v", order, want)
	}
}

// OriginOf names where a continued chat came from until the owner writes in
// it; the turns that moved along were written before and do not count (M-492).
func TestOriginOfAContinuedChat(t *testing.T) {
	e := newEnv(t)
	old := e.chat()
	e.message(old, "user", "question")
	e.queuedTurn(old, "sent while it moved", "queued")
	if _, ok, err := OriginOf(e.ctx, e.svc.DB, util.MustParseUUID(old)); err != nil || ok {
		t.Fatalf("origin of a chat that was not continued = %v, %v", ok, err)
	}

	res, err := e.iterate(old)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	origin, ok, err := OriginOf(e.ctx, e.svc.DB, res.New.ID)
	if err != nil || !ok {
		t.Fatalf("origin of the continued chat = %v, %v", ok, err)
	}
	if origin.CarryoverID != res.Carryover.ID || !strings.Contains(origin.Head, CarryoverSourceLine+"「Mika」（"+old+"）") ||
		!strings.Contains(origin.Head, CarryoverTurnsLine+" 1 轮") || strings.Contains(origin.Head, "## 最近的对话") {
		t.Fatalf("origin = %+v", origin)
	}
	if origin.OwnerReplied {
		t.Fatal("the moved turn counts as the owner writing in the new chat")
	}

	e.queuedTurn(util.UUIDToString(res.New.ID), "a new question", "queued")
	if origin, _, _ = OriginOf(e.ctx, e.svc.DB, res.New.ID); !origin.OwnerReplied {
		t.Fatal("the owner's message in the new chat does not count")
	}
}
