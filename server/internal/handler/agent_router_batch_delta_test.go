// Added by the mouse9527/multica fork: chat batches without what the session already has (M-1113).

package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/chatiterate"
	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/pkg/featureflag"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

const notCompacted = protocol.ContextNotCompacted

var (
	deltaStateOne = strings.Repeat("LEDGER-ONE waits on review\n", 60)
	deltaStateTwo = strings.Repeat("LEDGER-TWO was merged\n", 60)
)

// deltaChat drives batches of one Super Agent chat through dispatch, claim
// and the daemon's completion callback.
type deltaChat struct {
	routerChat
	t      *testing.T
	ctx    context.Context
	store  *agentrouter.Store
	subID  string
	events int
	// capabilities is the claiming daemon's X-Client-Capabilities.
	capabilities string
	// ahead is what the claim puts before the turn's input.
	ahead string
}

type deltaTurn struct {
	ID             string  `json:"id"`
	PriorSessionID string  `json:"prior_session_id"`
	Message        string  `json:"chat_message"`
	Resume         *string `json:"chat_resume_message"`
}

func newDeltaChat(t *testing.T, delta bool, flags ...string) *deltaChat {
	t.Helper()
	provider := featureflag.NewStaticProvider()
	for _, key := range append([]string{featureflags.RouterV1, featureflags.RouterDispatch, featureflags.RouterChat}, flags...) {
		provider.Set(key, featureflag.Rule{Default: true})
	}
	provider.Set(agentrouter.FlagBatchDelta, featureflag.Rule{Default: delta})
	orig := testHandler.FeatureFlags
	testHandler.FeatureFlags = featureflag.NewService(provider)
	t.Cleanup(func() { testHandler.FeatureFlags = orig })

	ctx := context.Background()
	c := &deltaChat{routerChat: newRouterChat(t, ctx), t: t, ctx: ctx, store: agentrouter.NewStore(testPool, testPool)}
	if err := testPool.QueryRow(ctx, `SELECT subscription_id::text FROM router_chat_anchor WHERE chat_session_id = $1`, c.sessionID).Scan(&c.subID); err != nil {
		t.Fatal(err)
	}
	c.setState(deltaStateOne, 0)
	return c
}

func (c *deltaChat) setState(state string, expect int64) {
	c.t.Helper()
	if _, err := c.store.SetState(c.ctx, testWorkspaceID, c.subID, state, expect); err != nil {
		c.t.Fatalf("set state: %v", err)
	}
}

// batch dispatches a new batch and claims its turn.
func (c *deltaChat) batch() deltaTurn {
	c.t.Helper()
	c.events++
	dbfx.Exec(c.t, `
		INSERT INTO router_event (workspace_id, subscription_id, agent_id, event_key, kind, issue_id, actor_type, actor_id, source, occurred_at, created_at)
		SELECT workspace_id, id, agent_id, $2, 'comment_created', scope_id, 'member', $3, 'bus', now(), now() - interval '1 hour'
		FROM router_subscription WHERE id = $1`, c.subID, fmt.Sprintf("comment:delta-%d", c.events), testUserID)
	if _, err := c.d.TickWorkspace(c.ctx, testWorkspaceID); err != nil {
		c.t.Fatalf("dispatch: %v", err)
	}
	turn := c.claim()
	if !strings.HasPrefix(turn.Message, c.ahead+agentrouter.RouterBatchLabel) || !strings.Contains(turn.Message, "LEDGER-") {
		c.t.Fatalf("chat_message must be the whole batch, got:\n%s", turn.Message)
	}
	return turn
}

func (c *deltaChat) claim() deltaTurn {
	c.t.Helper()
	dbfx.Exec(c.t, `UPDATE agent_runtime SET status = 'online', last_seen_at = now() WHERE id = $1`, c.runtimeID)
	w := httptest.NewRecorder()
	req := withURLParam(newOwnerDaemonRequest("POST", "/api/daemon/runtimes/"+c.runtimeID+"/claim", nil), "runtimeId", c.runtimeID)
	req.Header.Set("X-Client-Capabilities", c.capabilities)
	testHandler.ClaimTaskByRuntime(w, req)
	var resp struct {
		Task *deltaTurn `json:"task"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != http.StatusOK || resp.Task == nil {
		c.t.Fatalf("claim: %d %v %s", w.Code, err, w.Body.String())
	}
	markTaskRunning(c.t, c.ctx, resp.Task.ID)
	return *resp.Task
}

// complete reports the turn done the way a daemon does; compaction "" is a
// daemon that does not say.
func (c *deltaChat) complete(turn deltaTurn, session, compaction string) {
	c.t.Helper()
	body := map[string]any{"output": "ok", "session_id": session, "work_dir": "/work/delta"}
	if compaction != "" {
		body["context_compaction"] = compaction
	}
	w := httptest.NewRecorder()
	req := withURLParam(newOwnerDaemonRequest("POST", "/api/daemon/tasks/"+turn.ID+"/complete", body), "taskId", turn.ID)
	testHandler.CompleteTask(w, req)
	if w.Code != http.StatusOK {
		c.t.Fatalf("complete: %d %s", w.Code, w.Body.String())
	}
}

func (c *deltaChat) ownerTurn() deltaTurn {
	c.t.Helper()
	sendDirectChat(c.t, c.ctx, c.agentID, c.sessionID, "how is it going?")
	return c.claim()
}

func (c *deltaChat) wantWhole(turn deltaTurn) {
	c.t.Helper()
	if turn.Resume != nil {
		c.t.Fatalf("the turn must get its whole input, got the short form:\n%s", *turn.Resume)
	}
}

func (c *deltaChat) wantShort(turn deltaTurn) string {
	c.t.Helper()
	if turn.Resume == nil {
		c.t.Fatalf("no short form for a resumed session (prior session %q)", turn.PriorSessionID)
	}
	return *turn.Resume
}

// Two batches in one session: the second repeats the state only when it
// changed, whoever changed it; the revision is always there.
func TestResumedBatchRepeatsOnlyAChangedState(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	c := newDeltaChat(t, true)
	first := c.batch()
	c.wantWhole(first)
	c.complete(first, "session-a", notCompacted)

	second := c.batch()
	short := c.wantShort(second)
	if strings.Contains(short, "LEDGER-ONE") || !strings.Contains(short, "State (revision 1)") {
		t.Errorf("unchanged state: want its revision and not its text:\n%s", short)
	}
	for _, want := range []string{
		"comment_created",
		"multica router state set " + c.subID + " --expect-revision 1",
		"multica router state get " + c.subID,
		"`multica router guide`",
	} {
		if !strings.Contains(short, want) {
			t.Errorf("short form lacks %q:\n%s", want, short)
		}
	}
	c.complete(second, "session-a", notCompacted)

	// Written by something other than this chat's turns.
	c.setState(deltaStateTwo, 1)
	third := c.batch()
	if short := c.wantShort(third); !strings.Contains(short, deltaStateTwo) || !strings.Contains(short, "State (revision 2)") {
		t.Errorf("changed state must come whole:\n%s", short)
	}
	c.complete(third, "session-a", notCompacted)

	// An owner turn in between keeps the session's knowledge.
	owner := c.ownerTurn()
	c.wantWhole(owner)
	c.complete(owner, "session-a", notCompacted)
	if short := c.wantShort(c.batch()); strings.Contains(short, "LEDGER-") {
		t.Errorf("unchanged state repeated after an owner turn:\n%s", short)
	}
}

// A daemon that does not report compaction counts as not compacted, so the
// short form needs no daemon upgrade. A later report of one still counts.
func TestResumedBatchIsShortWithoutACompactionReport(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	c := newDeltaChat(t, true)
	first := c.batch()
	c.wantWhole(first)
	c.complete(first, "session-a", "")
	for range 2 {
		turn := c.batch()
		if short := c.wantShort(turn); strings.Contains(short, "LEDGER-") || !strings.Contains(short, "State (revision 1)") {
			t.Errorf("unchanged state: want its revision and not its text:\n%s", short)
		}
		c.complete(turn, "session-a", "")
	}
	c.complete(c.ownerTurn(), "session-a", protocol.ContextCompacted)
	c.wantWhole(c.batch())
}

// In a chat with the owner's to-do book both forms of a resumed batch open
// with the counts, and the short one still leaves out an unchanged state.
func TestResumedBatchCarriesTheOwnerTodoCountsInBothForms(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	t.Setenv(featureflags.OwnerTodoChatsEnv, "")
	holdOwnerTodoHandOvers(t)
	c := newDeltaChat(t, true, featureflags.OwnerTodoV1, featureflags.OwnerTodoAll)
	cleanupOwnerTodos(t, c.sessionID)
	cleanupOwnerTodoDetails(t, c.sessionID)
	open := 0
	addTodo := func(title string) {
		t.Helper()
		if _, err := c.store.AddOwnerTodo(c.ctx,
			agentrouter.OwnerTodoChat{WorkspaceID: testWorkspaceID, ChatSessionID: c.sessionID, AgentID: c.agentID, OwnerUserID: testUserID}, "",
			agentrouter.OwnerTodoInput{Title: &title, Options: []agentrouter.OwnerTodoOption{{Key: "A", Label: "Yes"}, {Key: "B", Label: "No"}}}); err != nil {
			t.Fatal(err)
		}
		open++
		c.ahead = agentrouter.OwnerTodoCountsLine(open, 0, 0) + "\n\n---\n\n"
	}

	// batch() checks that the whole form opens with c.ahead.
	addTodo("First")
	first := c.batch()
	c.wantWhole(first)
	c.complete(first, "session-a", notCompacted)

	addTodo("Second")
	second := c.batch()
	short := c.wantShort(second)
	if !strings.HasPrefix(short, c.ahead+agentrouter.RouterBatchLabel) {
		t.Errorf("the short form must open with the counts too:\n%s", short)
	}
	if strings.Contains(short, "LEDGER-") || !strings.Contains(short, "State (revision 1)") {
		t.Errorf("unchanged state: want its revision and not its text:\n%s", short)
	}
	c.complete(second, "session-a", notCompacted)

	c.setState(deltaStateTwo, 1)
	if short := c.wantShort(c.batch()); !strings.HasPrefix(short, c.ahead+agentrouter.RouterBatchLabel) || !strings.Contains(short, deltaStateTwo) {
		t.Errorf("changed state: want the counts and the whole state:\n%s", short)
	}
}

// The codex and hermes adapters open a new thread themselves when a resume is
// refused. An older daemon would send that thread the short form, so it is
// never offered one.
func TestResumedBatchComesWholeWhereANewThreadWouldGetTheShortForm(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	for _, provider := range []string{"codex", "hermes"} {
		t.Run(provider, func(t *testing.T) {
			c := newDeltaChat(t, true)
			dbfx.Exec(t, `UPDATE agent_runtime SET provider = $2 WHERE id = $1`, c.runtimeID, provider)
			c.complete(c.batch(), "session-a", "")
			old := c.batch()
			if old.PriorSessionID != "session-a" {
				t.Fatalf("prior session = %q, want a resumed turn", old.PriorSessionID)
			}
			c.wantWhole(old)
			c.complete(old, "session-a", "")

			c.capabilities = protocol.DaemonCapabilityFreshThreadWholeInputV1
			if short := c.wantShort(c.batch()); strings.Contains(short, "LEDGER-") {
				t.Errorf("unchanged state repeated for a daemon with the capability:\n%s", short)
			}
		})
	}
}

// Whatever leaves it unproven that the session read the earlier batch gets
// the whole one.
func TestResumedBatchComesWholeWhenUnsure(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	// Each case starts after one batch completed cleanly in session-a.
	for name, then := range map[string]func(c *deltaChat){
		"flag off": func(*deltaChat) {},
		"last batch run compacted the session": func(c *deltaChat) {
			c.complete(c.batch(), "session-a", protocol.ContextCompacted)
		},
		"owner turn compacted the session": func(c *deltaChat) {
			c.complete(c.ownerTurn(), "session-a", protocol.ContextCompacted)
		},
		"last batch run failed": func(c *deltaChat) {
			if _, err := testHandler.TaskService.FailTask(c.ctx, parseUUID(c.batch().ID), "run timed out", "session-a", "/work/delta", "", "timeout", false, "", ""); err != nil {
				c.t.Fatalf("fail: %v", err)
			}
		},
		"last batch run was cancelled": func(c *deltaChat) {
			if _, err := testHandler.TaskService.CancelTask(c.ctx, parseUUID(c.batch().ID)); err != nil {
				c.t.Fatalf("cancel: %v", err)
			}
		},
		"resume failed and the run went on in a new session": func(c *deltaChat) {
			c.complete(c.ownerTurn(), "session-b", notCompacted)
		},
		"no session to resume": func(c *deltaChat) {
			dbfx.Exec(c.t, `UPDATE chat_session SET session_id = NULL WHERE id = $1`, c.sessionID)
			dbfx.Exec(c.t, `UPDATE agent_task_queue SET session_id = NULL WHERE chat_session_id = $1`, c.sessionID)
		},
		"chat continued in a new chat": func(c *deltaChat) {
			res, err := testHandler.chatIterate().Iterate(c.ctx, chatiterate.Input{
				WorkspaceID: parseUUID(testWorkspaceID), ChatSessionID: parseUUID(c.sessionID),
				Trigger: chatiterate.TriggerManual, ActorUserID: testUserID,
			})
			if err != nil {
				c.t.Fatalf("iterate: %v", err)
			}
			next := uuidToString(res.New.ID)
			c.t.Cleanup(func() {
				dbfx.Exec(c.t, `DELETE FROM chat_message WHERE chat_session_id = $1`, next)
				dbfx.Exec(c.t, `DELETE FROM agent_task_queue WHERE chat_session_id = $1`, next)
				dbfx.Exec(c.t, testutil.DeleteChatSessionByID, next)
			})
			// The new chat's first turn, which answers the owner.
			c.complete(c.claim(), "session-b", notCompacted)
		},
	} {
		t.Run(name, func(t *testing.T) {
			on := name != "flag off"
			c := newDeltaChat(t, on)
			c.complete(c.batch(), "session-a", notCompacted)
			then(c)
			unsure := c.batch()
			c.wantWhole(unsure)
			if !on {
				return
			}
			// The whole batch is the new starting point.
			session := unsure.PriorSessionID
			if session == "" {
				session = "session-c"
			}
			c.complete(unsure, session, notCompacted)
			if short := c.wantShort(c.batch()); strings.Contains(short, "LEDGER-") {
				t.Errorf("the batch after the whole one repeats the state:\n%s", short)
			}
		})
	}
}
