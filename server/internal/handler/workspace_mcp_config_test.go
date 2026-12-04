// Added by the mouse9527/multica fork: read back a workspace MCP entry for editing (M-535).

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func getWorkspaceMcpServerConfigForTest(t *testing.T, serverID string, mutate func(*http.Request)) (*httptest.ResponseRecorder, WorkspaceMcpServerConfigResponse) {
	t.Helper()

	req := newRequest(http.MethodGet, "/api/workspaces/"+testWorkspaceID+"/mcp-servers/"+serverID+"/config", nil)
	req = withURLParams(req, "id", testWorkspaceID, "serverId", serverID)
	if mutate != nil {
		mutate(req)
	}
	w := httptest.NewRecorder()
	testHandler.GetWorkspaceMcpServerConfig(w, req)

	var resp WorkspaceMcpServerConfigResponse
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
	}
	return w, resp
}

// sameJSONForTest compares two JSON documents by value: the stored entry is
// jsonb, which does not keep the key order it was written with.
func sameJSONForTest(t *testing.T, a, b []byte) bool {
	t.Helper()
	var va, vb any
	if err := json.Unmarshal(a, &va); err != nil {
		t.Fatalf("decode %s: %v", a, err)
	}
	if err := json.Unmarshal(b, &vb); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	return reflect.DeepEqual(va, vb)
}

// The edit dialog opens on the saved entry, credentials included, and saving
// it back unchanged leaves the stored entry exactly as it was. Created through
// the API so the entry goes through the same sealing as a real one.
func TestGetWorkspaceMcpServerConfig_ReturnsSavedEntryAndRoundTrips(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	entry := `{"type":"http","url":"https://linear.example/mcp","headers":{"Authorization":"Bearer ` + workspaceMcpTestSecret + `"},"env":{"API_KEY":"k-1"},"timeout":30}`
	code, created, raw := createWorkspaceMcpServerViaAPI(t, map[string]any{
		"name":   "linear-edit",
		"config": json.RawMessage(entry),
	}, nil)
	if code != http.StatusCreated {
		t.Fatalf("create: expected 201, got %d: %s", code, raw)
	}

	w, got := getWorkspaceMcpServerConfigForTest(t, created.ID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}
	if got.ID != created.ID || got.Name != "linear-edit" || got.Transport != "http" {
		t.Fatalf("unexpected identity: %+v", got)
	}
	if !sameJSONForTest(t, got.Config, []byte(entry)) {
		t.Fatalf("config = %s, want the saved entry %s", got.Config, entry)
	}

	// Save exactly what was read back, as the dialog does when nothing changed.
	req := newRequest(http.MethodPut, "/api/workspaces/"+testWorkspaceID+"/mcp-servers/"+created.ID,
		map[string]any{"config": got.Config})
	req = withURLParams(req, "id", testWorkspaceID, "serverId", created.ID)
	put := httptest.NewRecorder()
	testHandler.UpdateWorkspaceMcpServer(put, req)
	if put.Code != http.StatusOK {
		t.Fatalf("update: expected 200, got %d: %s", put.Code, put.Body.String())
	}

	w, again := getWorkspaceMcpServerConfigForTest(t, created.ID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("re-read: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if !sameJSONForTest(t, again.Config, []byte(entry)) {
		t.Fatalf("after an unchanged save config = %s, want %s", again.Config, entry)
	}
}

// Reading the entry back is gated like replacing it: a plain member and an
// agent run are refused, and an id outside the workspace is not found.
func TestGetWorkspaceMcpServerConfig_OnlyHumanOwnersAndAdmins(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	serverID := createWorkspaceMcpServerForTest(t, "linear-gated", workspaceMcpTestEntry)

	ctx := context.Background()
	const memberEmail = "mcp-config-plain-member@multica.test"
	var memberID string
	if err := testPool.QueryRow(ctx, `
		INSERT INTO "user" (name, email) VALUES ('MCP Config Member', $1) RETURNING id
	`, memberEmail).Scan(&memberID); err != nil {
		t.Fatalf("create member user: %v", err)
	}
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `DELETE FROM member WHERE user_id = $1`, memberID)
		testPool.Exec(context.Background(), `DELETE FROM "user" WHERE id = $1`, memberID)
	})
	if _, err := testPool.Exec(ctx, `
		INSERT INTO member (workspace_id, user_id, role) VALUES ($1, $2, 'member')
	`, testWorkspaceID, memberID); err != nil {
		t.Fatalf("add plain member: %v", err)
	}

	w, _ := getWorkspaceMcpServerConfigForTest(t, serverID, func(req *http.Request) {
		req.Header.Set("X-User-ID", memberID)
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("plain member: expected 403, got %d: %s", w.Code, w.Body.String())
	}
	if bytes.Contains(w.Body.Bytes(), []byte(workspaceMcpTestSecret)) {
		t.Fatalf("refusal echoed the entry: %s", w.Body.String())
	}

	caller := createHandlerTestAgent(t, "ws-mcp-config-reader", nil)
	taskID := insertHandlerTestTask(t, caller)
	w, _ = getWorkspaceMcpServerConfigForTest(t, serverID, func(req *http.Request) {
		req.Header.Set("X-Actor-Source", "task_token")
		req.Header.Set("X-Agent-ID", caller)
		req.Header.Set("X-Task-ID", taskID)
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("agent actor: expected 403, got %d: %s", w.Code, w.Body.String())
	}

	w, _ = getWorkspaceMcpServerConfigForTest(t, "00000000-0000-0000-0000-000000000001", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown server: expected 404, got %d: %s", w.Code, w.Body.String())
	}
}
