// Added by the mouse9527/multica fork: what a continued chat keeps of event batches, and no closed issues among its open items (M-1113).

package chatiterate

import (
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/testutil"
)

// longBatch is a batch as dispatch writes it, with rules longer than what the
// carryover keeps of a message.
func longBatch(events string) string {
	return "[Super Agent 事件批次 · 非 Owner 发言]\nSuper Agent batch for subscription sub-1 (project Example, anchor IT-1): 1 new event(s).\n" +
		strings.Repeat("FIXED RULES. ", 600) + "\n\nEvents, oldest first:\n" + events +
		"\nOpen issues in scope (0 of 0, most recently updated first):\n\nState (revision 1). Keep it.\n(empty)\n"
}

func TestCarryoverKeepsTheEventsOfABatch(t *testing.T) {
	e := newEnv(t)
	old := e.chat()
	e.superAgent(old)
	const event = "2026-12-25T07:22:30Z IT-20 status_changed todo -> in_review by agent Builder: Example"
	e.fx.Exec(t, `INSERT INTO chat_message (chat_session_id, role, content, message_kind, created_at) VALUES ($1, 'user', $2, 'router_batch', clock_timestamp())`,
		old, longBatch("- "+event+"\n"))
	e.message(old, "assistant", "IT-20 needs your review")
	res, err := e.iterate(old)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	if got := res.Carryover.Content; !strings.Contains(got, event) || strings.Contains(got, "FIXED RULES") {
		t.Fatalf("want the batch's event and not its rules:\n%s", got)
	}
}

func TestOpenItemsLeaveOutClosedIssues(t *testing.T) {
	e := newEnv(t)
	old := e.chat()
	sub := e.superAgent(old)
	e.fx.Exec(t, `DELETE FROM issue_status WHERE workspace_id = $1`, e.ws)
	t.Cleanup(func() { e.fx.Exec(t, `DELETE FROM issue_status WHERE workspace_id = $1`, e.ws) })
	for _, s := range []struct {
		key, category string
		system        bool
	}{
		{"backlog", "unstarted", true}, {"todo", "unstarted", true}, {"done", "done", true}, {"cancelled", "closed", true},
		{"wont_fix", "closed", false}, {"shipped", "done", false}, {"needs_owner", "started", false},
	} {
		e.fx.Exec(t, `INSERT INTO issue_status (workspace_id, key, name, category, color, is_system) VALUES ($1, $2::text, $2::text, $3, '#888888', $4)`,
			e.ws, s.key, s.category, s.system)
		issue := e.fx.Issue(t, "item-"+s.key, testutil.Cols{"status": s.key})
		e.fx.Exec(t, `INSERT INTO router_issue_seen (subscription_id, issue_id, workspace_id, status) VALUES ($1, $2, $3, $4)`, sub.ID, issue, e.ws, s.key)
	}
	res, err := e.iterate(old)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	for _, text := range []string{res.Carryover.Content, res.Handoff} {
		for _, open := range []string{"item-todo", "item-needs_owner"} {
			if !strings.Contains(text, open) {
				t.Errorf("open issue %s is missing:\n%s", open, text)
			}
		}
		for _, closed := range []string{"item-backlog", "item-done", "item-cancelled", "item-wont_fix", "item-shipped"} {
			if strings.Contains(text, closed) {
				t.Errorf("%s is listed as open:\n%s", closed, text)
			}
		}
	}
}
