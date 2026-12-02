// Added by the mouse9527/multica fork: workspace chat iteration thresholds (M-425).

package chatiterate

import (
	"strings"
	"testing"
)

// The workspace's settings decide its chats' thresholds from the next check
// on; an invalid setting is ignored and the Service's thresholds apply.
func TestAfterRunUsesWorkspaceThresholds(t *testing.T) {
	e := newEnv(t)
	setSettings := func(settings string) {
		t.Helper()
		e.fx.Exec(t, `UPDATE workspace SET settings = $2::jsonb WHERE id = $1`, e.ws, settings)
	}

	// A lower chat threshold iterates a 200K chat that the default 400K keeps.
	setSettings(`{"chat_iterate_chat_tokens": 150000, "pr_merge_status": "done"}`)
	chat := e.chat()
	run := e.finishedRun(chat, "completed", "", 0, 200_000, 1)
	res, iterated, err := e.svc.AfterRun(e.ctx, run)
	if err != nil || !iterated || e.status(chat) != "archived" {
		t.Fatalf("chat at 200K with a 150K setting: iterated=%v err=%v status=%s", iterated, err, e.status(chat))
	}
	if !strings.Contains(res.Carryover.Content, "超过阈值 150000") {
		t.Errorf("carryover should name the workspace threshold: %q", res.Carryover.Content[:200])
	}

	// A higher Super Agent threshold keeps a 350K Super Agent chat that the
	// default 300K would iterate; the chat setting does not apply to it.
	setSettings(`{"chat_iterate_super_agent_tokens": 500000, "chat_iterate_chat_tokens": 150000}`)
	super := e.chat()
	e.superAgent(super)
	run = e.finishedRun(super, "completed", "", 0, 350_000, 1)
	if _, iterated, err := e.svc.AfterRun(e.ctx, run); err != nil || iterated || e.status(super) != "active" {
		t.Fatalf("Super Agent chat at 350K with a 500K setting: iterated=%v err=%v status=%s; want it left alone", iterated, err, e.status(super))
	}

	// Cleared, the default applies again at the next check.
	setSettings(`{"chat_iterate_super_agent_tokens": null}`)
	run = e.finishedRun(super, "completed", "", 0, 350_000, 1)
	if _, iterated, err := e.svc.AfterRun(e.ctx, run); err != nil || !iterated || e.status(super) != "archived" {
		t.Fatalf("Super Agent chat at 350K after clearing the setting: iterated=%v err=%v status=%s", iterated, err, e.status(super))
	}

	// An invalid stored value is ignored: the default 400K keeps a 200K chat.
	setSettings(`{"chat_iterate_chat_tokens": 5}`)
	small := e.chat()
	run = e.finishedRun(small, "completed", "", 0, 200_000, 1)
	if _, iterated, err := e.svc.AfterRun(e.ctx, run); err != nil || iterated || e.status(small) != "active" {
		t.Fatalf("chat at 200K with an invalid setting: iterated=%v err=%v status=%s; want the default to apply", iterated, err, e.status(small))
	}
}

// AtClaim reads the same workspace threshold: a turn about to resume a chat
// past the workspace's lower threshold moves to a new chat.
func TestAtClaimUsesWorkspaceThresholds(t *testing.T) {
	e := newEnv(t)
	e.fx.Exec(t, `UPDATE workspace SET settings = $2::jsonb WHERE id = $1`, e.ws, `{"chat_iterate_chat_tokens": 150000}`)
	chat := e.chat()
	e.finishedRun(chat, "completed", "", 0, 200_000, 1)
	turn := e.queuedTurn(chat, "next", "dispatched")
	decision, err := e.svc.AtClaim(e.ctx, e.task(turn))
	if err != nil || decision.Outcome != ClaimIterated {
		t.Fatalf("claim in a 200K chat with a 150K setting: outcome=%v err=%v; want it iterated", decision.Outcome, err)
	}
}
