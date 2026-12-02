// Added by the mouse9527/multica fork: workspace chat iteration thresholds (M-425).

package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/testutil"
)

func TestUpdateWorkspace_ChatIterateThresholds(t *testing.T) {
	if testHandler == nil {
		t.Skip("handler test fixture not initialized (no DB?)")
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	wsID := dbfx.Insert(t, "workspace", testutil.Cols{
		"name": "Chat iterate thresholds", "slug": "chat-iterate-thresholds-" + suffix, "description": "", "issue_prefix": "CIT",
	})
	dbfx.Exec(t, `INSERT INTO member (workspace_id, user_id, role) VALUES ($1, $2, 'owner')`, wsID, testUserID)
	dbfx.Cleanup(t, `DELETE FROM member WHERE workspace_id = $1`, wsID)

	stored := func() map[string]any {
		t.Helper()
		var raw []byte
		dbfx.QueryRow(t, `SELECT settings FROM workspace WHERE id = $1`, wsID).Scan(&raw)
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("stored settings: %v", err)
		}
		return out
	}
	save := func(settings map[string]any) *testutil.Response {
		t.Helper()
		req := withURLParam(newRequest("PATCH", "/api/workspaces/"+wsID, map[string]any{"settings": settings}), "id", wsID)
		return testutil.Call(t, testHandler.UpdateWorkspace, req)
	}

	// A valid value is saved next to the other settings the client sent.
	save(map[string]any{"pr_merge_status": "done", "chat_iterate_super_agent_tokens": 200000}).Want(http.StatusOK)
	got := stored()
	if got["pr_merge_status"] != "done" || got["chat_iterate_super_agent_tokens"] != float64(200000) {
		t.Fatalf("settings after a valid save = %v", got)
	}

	// Out of range, a fraction, or a string is refused with the range, and
	// nothing is saved.
	for _, bad := range []any{99999, 800001, 300000.5, "300000"} {
		res := save(map[string]any{"pr_merge_status": "in_review", "chat_iterate_chat_tokens": bad}).Want(http.StatusBadRequest)
		if body := res.Text(); !strings.Contains(body, "chat_iterate_chat_tokens") || !strings.Contains(body, "100000 to 800000") {
			t.Errorf("refusal of %v = %s, want the key and the range", bad, body)
		}
		if after := stored(); after["pr_merge_status"] != "done" || after["chat_iterate_chat_tokens"] != nil {
			t.Fatalf("a refused save of %v changed the settings: %v", bad, after)
		}
	}

	// Null clears a threshold and keeps the rest.
	save(map[string]any{"pr_merge_status": "done", "chat_iterate_super_agent_tokens": nil, "chat_iterate_chat_tokens": 800000}).Want(http.StatusOK)
	got = stored()
	if got["pr_merge_status"] != "done" || got["chat_iterate_super_agent_tokens"] != nil || got["chat_iterate_chat_tokens"] != float64(800000) {
		t.Fatalf("settings after clearing = %v", got)
	}

	// An invalid value already stored can be echoed back with other changes,
	// so it does not block the workspace's other settings.
	dbfx.Exec(t, `UPDATE workspace SET settings = settings || '{"chat_iterate_chat_tokens": 5}'::jsonb WHERE id = $1`, wsID)
	save(map[string]any{"pr_merge_status": "in_review", "chat_iterate_chat_tokens": 5}).Want(http.StatusOK)
	if got = stored(); got["pr_merge_status"] != "in_review" {
		t.Fatalf("echoing a stored value blocked another setting: %v", got)
	}
}
