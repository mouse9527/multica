// Added by the mouse9527/multica fork: chat session lists without Router
// batch turns, kept below the PostgreSQL JIT threshold (M-96, M-428).

package agentrouter

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// Both session lists skip a Router batch and its silent turn (including a
// retry that inherits the batch as its input owner): neither is the latest
// message, counts as unread, or moves the session up the list. A silent turn
// the owner started stays visible.
func TestChatSessionListsSkipRouterBatchTurns(t *testing.T) {
	e := newEnv(t)
	q := db.New(pool)
	readAt := time.Now().Add(-time.Hour).UTC().Truncate(time.Microsecond)
	at := func(minute int) time.Time { return readAt.Add(time.Duration(minute) * time.Minute) }
	chat := func(status string) string {
		return e.fx.ChatSession(t, e.agentA, testutil.Cols{"status": status, "last_read_at": readAt})
	}
	turn := func(chat, inputOwner string) string {
		t.Helper()
		task := e.fx.Task(t, e.agentA, testutil.Cols{
			"runtime_id": e.runtimeOf(e.agentA), "chat_session_id": chat, "status": "completed",
		})
		if inputOwner == "" {
			inputOwner = task
		}
		e.fx.Exec(t, "UPDATE agent_task_queue SET chat_input_task_id = $2 WHERE id = $1", task, inputOwner)
		return task
	}
	msg := func(chat, task, role, kind, content string, minute int) {
		t.Helper()
		e.fx.Insert(t, "chat_message", testutil.Cols{
			"chat_session_id": chat, "task_id": task, "role": role, "message_kind": kind,
			"content": content, "created_at": at(minute),
		})
	}

	withBatches := chat("active")
	first := turn(withBatches, "")
	msg(withBatches, first, "user", "message", "first ask", 1)
	msg(withBatches, first, "assistant", "message", "first reply", 2)
	batch := turn(withBatches, "")
	msg(withBatches, batch, "user", "router_batch", "batch 1", 10)
	msg(withBatches, batch, "assistant", "no_response", "", 11)
	second := turn(withBatches, "")
	msg(withBatches, second, "user", "message", "second ask", 20)
	msg(withBatches, second, "assistant", "message", "second reply", 21)
	retried := turn(withBatches, "")
	msg(withBatches, retried, "user", "router_batch", "batch 2", 40)
	msg(withBatches, turn(withBatches, retried), "assistant", "no_response", "", 41)

	plain := chat("active")
	ask := turn(plain, "")
	msg(plain, ask, "user", "message", "hello", 25)
	msg(plain, ask, "assistant", "message", "plain reply", 30)
	silent := turn(plain, "")
	msg(plain, silent, "user", "message", "anything new?", 31)
	msg(plain, silent, "assistant", "no_response", "", 32)

	batchOnly := chat("active")
	onlyBatch := turn(batchOnly, "")
	msg(batchOnly, onlyBatch, "user", "router_batch", "batch 3", 50)
	msg(batchOnly, onlyBatch, "assistant", "no_response", "", 51)

	archived := chat("archived")
	old := turn(archived, "")
	msg(archived, old, "user", "message", "old ask", 34)
	msg(archived, old, "assistant", "message", "archived reply", 35)

	type row struct {
		id, last, kind string
		at             time.Time
		unread         int32
	}
	want := map[string]row{
		withBatches: {withBatches, "second reply", "message", at(21), 2},
		plain:       {plain, "", "no_response", at(32), 2},
		archived:    {archived, "archived reply", "message", at(35), 0},
	}
	check := func(name string, got []row, order ...string) {
		t.Helper()
		var ids []string
		for _, r := range got {
			ids = append(ids, r.id)
			w := want[r.id]
			if r.last != w.last || r.kind != w.kind || !r.at.Equal(w.at) || r.unread != w.unread {
				t.Errorf("%s: session %s = last %q (%s) at %s, unread %d; want %q (%s) at %s, unread %d",
					name, r.id, r.last, r.kind, r.at, r.unread, w.last, w.kind, w.at, w.unread)
			}
		}
		if strings.Join(ids, ",") != strings.Join(order, ",") {
			t.Errorf("%s order = %v, want %v", name, ids, order)
		}
	}

	params := db.ListChatSessionsByCreatorParams{WorkspaceID: util.MustParseUUID(e.ws), CreatorID: util.MustParseUUID(e.user)}
	active, err := q.ListChatSessionsByCreator(e.ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	var got []row
	for _, r := range active {
		got = append(got, row{util.UUIDToString(r.ID), r.LastMessageContent, r.LastMessageKind, r.LastMessageAt.Time, r.UnreadCount})
	}
	check("ListChatSessionsByCreator", got, plain, withBatches)

	all, err := q.ListAllChatSessionsByCreator(e.ctx, db.ListAllChatSessionsByCreatorParams(params))
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	for _, r := range all {
		got = append(got, row{util.UUIDToString(r.ID), r.LastMessageContent, r.LastMessageKind, r.LastMessageAt.Time, r.UnreadCount})
	}
	check("ListAllChatSessionsByCreator", got, archived, plain, withBatches)
}

// The batch-turn filter must not price the session lists above
// jit_above_cost: past it, every request pays for JIT compilation, which
// costs far more than the query itself. The probe stays cheap only while it
// can use the user-role task index (idx_chat_message_input_owner); the same
// statement without b.role = 'user' is the control that shows the seed is
// large enough to cross the threshold.
func TestChatSessionListsStayBelowJITCost(t *testing.T) {
	if os.Getenv("DATABASE_URL") == "" {
		t.Skip("explicit disposable DATABASE_URL required")
	}
	// Planner statistics are per table, so the seed gets a database of its own
	// instead of skewing (and being skewed by) the shared test database.
	p := testutil.IsolatedDB(t, os.Getenv("DATABASE_URL"))
	ctx := context.Background()
	fx := testutil.New(p, "", "")
	user := fx.User(t, "plan test", "plan@example.test")
	ws := fx.Workspace(t, "plan test", "plan-test", testutil.Cols{"issue_prefix": "PT"})
	fx.WorkspaceID, fx.UserID = ws, user
	fx.Member(t, ws, user, "owner")
	runtime := fx.Runtime(t, "plan-runtime")
	agent := fx.Agent(t, "plan-agent", runtime)

	// 20 chats of 150 turns; every third turn is a Router batch answered
	// silently. Each turn is one input and one reply.
	fx.Exec(t, `
		INSERT INTO chat_session (workspace_id, agent_id, creator_id, title, status, last_read_at)
		SELECT $1, $2, $3, '', 'active', now() - interval '1 day' FROM generate_series(1, 20)`, ws, agent, user)
	fx.Exec(t, `
		INSERT INTO agent_task_queue (agent_id, runtime_id, chat_session_id, status, priority, created_at)
		SELECT $2, $3, cs.id, 'completed', 0, now() - interval '1 day' + g * interval '1 minute'
		  FROM chat_session cs CROSS JOIN generate_series(1, 150) g
		 WHERE cs.workspace_id = $1`, ws, agent, runtime)
	fx.Exec(t, `UPDATE agent_task_queue SET chat_input_task_id = id WHERE agent_id = $1`, agent)
	fx.Exec(t, `
		INSERT INTO chat_message (chat_session_id, role, content, task_id, message_kind, created_at)
		SELECT t.chat_session_id, r.role, repeat('x', 200), t.id,
		       CASE WHEN t.batch THEN r.batch_kind ELSE 'message' END, t.created_at + r.offs
		  FROM (SELECT id, chat_session_id, created_at,
		               row_number() OVER (PARTITION BY chat_session_id ORDER BY created_at) % 3 = 0 AS batch
		          FROM agent_task_queue WHERE agent_id = $1) t
		 CROSS JOIN (VALUES ('user', 'router_batch', interval '0'),
		                    ('assistant', 'no_response', interval '1 second')) r(role, batch_kind, offs)`, agent)
	fx.Exec(t, `ANALYZE chat_session, chat_message, agent_task_queue`)

	var threshold float64
	fx.QueryRow(t, `SELECT current_setting('jit_above_cost')::float8`).Scan(&threshold)
	if threshold <= 0 {
		t.Skip("jit_above_cost is disabled on this server")
	}

	params := db.ListChatSessionsByCreatorParams{WorkspaceID: util.MustParseUUID(ws), CreatorID: util.MustParseUUID(user)}
	for name, list := range map[string]func(*db.Queries) error{
		"ListChatSessionsByCreator": func(q *db.Queries) error {
			_, err := q.ListChatSessionsByCreator(ctx, params)
			return err
		},
		"ListAllChatSessionsByCreator": func(q *db.Queries) error {
			_, err := q.ListAllChatSessionsByCreator(ctx, db.ListAllChatSessionsByCreatorParams(params))
			return err
		},
	} {
		rec := &statementRecorder{}
		if err := list(db.New(rec)); !errors.Is(err, errRecorded) {
			t.Fatalf("%s: recording the statement returned %v", name, err)
		}
		const rolePredicate = "b.role = 'user' AND "
		if strings.Count(rec.sql, rolePredicate) != 2 {
			t.Fatalf("%s: want the user-role predicate in both batch probes:\n%s", name, rec.sql)
		}
		cost := planCost(t, p, rec.sql, rec.args)
		control := planCost(t, p, strings.ReplaceAll(rec.sql, rolePredicate, ""), rec.args)
		t.Logf("%s: estimated cost %.0f (without the user-role predicate %.0f), jit_above_cost %.0f", name, cost, control, threshold)
		if cost >= threshold {
			t.Errorf("%s: estimated cost %.0f reaches jit_above_cost %.0f", name, cost, threshold)
		}
		if control < threshold {
			t.Errorf("%s: the control costs only %.0f, below jit_above_cost %.0f; the seed no longer reproduces the probe's cost", name, control, threshold)
		}
	}
}

func planCost(t *testing.T, p interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, sql string, args []any) float64 {
	t.Helper()
	var raw []byte
	if err := p.QueryRow(context.Background(), "EXPLAIN (FORMAT JSON)\n"+sql, args...).Scan(&raw); err != nil {
		t.Fatalf("explain: %v", err)
	}
	var plans []struct {
		Plan struct {
			TotalCost float64 `json:"Total Cost"`
		} `json:"Plan"`
	}
	if err := json.Unmarshal(raw, &plans); err != nil || len(plans) != 1 {
		t.Fatalf("explain output %s: %v", raw, err)
	}
	return plans[0].Plan.TotalCost
}

var errRecorded = errors.New("statement recorded, not executed")

// statementRecorder is a db.DBTX that keeps the generated statement and its
// arguments instead of running them, so the test explains exactly what the
// server sends.
type statementRecorder struct {
	sql  string
	args []any
}

func (r *statementRecorder) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	r.sql, r.args = sql, args
	return pgconn.CommandTag{}, errRecorded
}

func (r *statementRecorder) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	r.sql, r.args = sql, args
	return nil, errRecorded
}

func (r *statementRecorder) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	r.sql, r.args = sql, args
	return recordedRow{}
}

type recordedRow struct{}

func (recordedRow) Scan(...any) error { return errRecorded }
