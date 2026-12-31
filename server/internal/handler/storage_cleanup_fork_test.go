// Added by the mouse9527/multica fork: storage cleanup keeps files that only
// the fork's own tables mention.

package handler

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestStorageCleanupKeepsAttachmentsOnlyForkTablesMention(t *testing.T) {
	f := newUnusedCleanupFixture(t)
	useMockStorage(t)

	kept := map[string]string{}
	// $1 is the workspace, $2 the text that links the file, $3 a fresh id.
	for name, source := range map[string]struct{ table, insert string }{
		"decision card": {"router_owner_todo", `INSERT INTO router_owner_todo (id, workspace_id, chat_session_id, agent_id, owner_user_id, title, why, options, status)
			VALUES ($3, $1, $3, $3, $3, 'Pick one', $2, '[]', 'open')`},
		"decision card option": {"router_owner_todo", `INSERT INTO router_owner_todo (id, workspace_id, chat_session_id, agent_id, owner_user_id, title, options, status)
			VALUES ($3, $1, $3, $3, $3, 'Pick one', jsonb_build_array(jsonb_build_object('key', 'A', 'label', $2::text)), 'open')`},
		"answer to a card": {"router_owner_todo_detail", `INSERT INTO router_owner_todo_detail (todo_id, workspace_id, owner_words) VALUES ($3, $1, $2)`},
		"note on a card":   {"router_owner_todo_note", `INSERT INTO router_owner_todo_note (todo_id, workspace_id, note) VALUES ($3, $1, $2)`},
		"submitted answers": {"router_owner_todo_view", `INSERT INTO router_owner_todo_view (submission_id, workspace_id, chat_session_id, content, cards)
			VALUES ($3, $1, $3, $2, '[]')`},
		"subscription state": {"router_subscription", `INSERT INTO router_subscription (id, workspace_id, agent_id, scope_type, scope_id, event_types, state, created_by_type, created_by_id)
			VALUES ($3, $1, $3, 'project', $3, '{}', $2, 'member', $3)`},
		"exclusion reason": {"router_subscription_exclusion", `INSERT INTO router_subscription_exclusion (subscription_id, issue_id, workspace_id, reason, created_by_type)
			VALUES ($3, $3, $1, $2, 'member')`},
		"held notification": {"router_hold", `INSERT INTO router_hold (id, workspace_id, subscription_id, agent_id, recipient_user_id, inbox_item_id, issue_id, item_type, severity, title, item, mode, status, decide_micros)
			VALUES ($3, $1, $3, $3, $3, $3, $3, 'mentioned', 'info', 'Held', jsonb_build_object('body', $2::text), 'hold', 'held', 0)`},
		"owner notice": {"owner_notice", `INSERT INTO owner_notice (id, workspace_id, recipient_user_id, title, body, sender_type)
			VALUES ($3, $1, $3, 'Notice', $2, 'agent')`},
		"evolution proposal": {"evolution_proposal", `INSERT INTO evolution_proposal (issue_id, workspace_id, run_id, target_type, target_id, field, base_hash, change_before, change_after, base_value, proposed_value)
			VALUES ($3, $1, $3, 'agent', $3, 'instructions', '', '', '', $2, '')`},
		"configuration to roll back to": {"evolution_config_version", `INSERT INTO evolution_config_version (id, workspace_id, target_type, target_id, version, action, field, proposal_issue_id, before_hash, after_hash, before_snapshot, after_snapshot, actor_id)
			VALUES ($3, $1, 'agent', $3, 1, 'apply', 'instructions', $3, '', '', jsonb_build_object('instructions', $2::text), '{}', $3)`},
	} {
		dbfx.Cleanup(t, `DELETE FROM `+source.table+` WHERE workspace_id = $1`, f.WorkspaceID)
		id := f.upload(t)
		dbfx.Exec(t, source.insert, f.WorkspaceID, "![shot]("+downloadPath(id)+")", uuid.NewString())
		kept[name] = id
	}
	f.upload(t)

	previewID, preview := previewOne(t, f.WorkspaceID, 30)
	if preview.UnusedCount != 1 {
		t.Errorf("preview = %+v, want only the file nothing mentions", preview)
	}
	if got := f.clean(t, previewID); got.DeletedCount != 1 {
		t.Errorf("cleanup = %+v, want one file deleted", got)
	}
	remaining := map[string]bool{}
	for _, id := range remainingAttachmentIDs(t, f.WorkspaceID) {
		remaining[id] = true
	}
	for name, id := range kept {
		if !remaining[id] {
			t.Errorf("%s: its file was deleted", name)
		}
	}
}

// When the fork's tables cannot be read, no file counts as unused.
func TestStorageCleanupKeepsAttachmentsWhenForkTablesCannotBeRead(t *testing.T) {
	f := newUnusedCleanupFixture(t)
	useMockStorage(t)
	unused := f.upload(t)
	pinned, _ := f.preview(t)

	prior := testHandler.DB
	t.Cleanup(func() { testHandler.DB = prior })
	testHandler.DB = failQueryDBTX{DBTX: testPool, failOn: "-- name: ForkReferencedAttachments", err: context.DeadlineExceeded}

	if _, preview := f.preview(t); preview.Options[0].UnusedCount != 0 || !preview.UnusedCheckFailed {
		t.Errorf("preview = %+v, want no unused file and the failed check", preview)
	}
	if got := f.clean(t, pinned); got.DeletedCount != 0 || !got.HasMore {
		t.Errorf("cleanup = %+v, want nothing deleted and more to do", got)
	}
	f.wantRemaining(t, unused)
}
