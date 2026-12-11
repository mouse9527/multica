// Added by the mouse9527/multica fork: compare-and-swap updates of workspace MCP entries (M-820).

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func putWorkspaceMcpServerForTest(t *testing.T, serverID string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	req := newRequest(http.MethodPut, "/api/workspaces/"+testWorkspaceID+"/mcp-servers/"+serverID, body)
	req = withURLParams(req, "id", testWorkspaceID, "serverId", serverID)
	w := httptest.NewRecorder()
	testHandler.UpdateWorkspaceMcpServer(w, req)
	return w
}

// Two admins edit the same entry from what they read: the one who writes
// second, from a revision that is no longer current, is refused and the first
// one's change stays. Reading again gives the current revision to retry with.
// An update without a base revision replaces the entry, as upstream.
func TestUpdateWorkspaceMcpServerRefusesAStaleRevision(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	original := `{"type":"http","url":"https://mcp.example.com/a","headers":{"X-Tenant":"acme"}}`
	code, created, raw := createWorkspaceMcpServerViaAPI(t, map[string]any{"name": "revision-entry", "config": json.RawMessage(original)}, nil)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, raw)
	}

	// Both read the same revision.
	_, read := getWorkspaceMcpServerConfigForTest(t, created.ID, nil)
	if read.Revision == "" {
		t.Fatal("the config response carries no revision")
	}

	// The other admin moves the entry to a new URL first.
	theirs := `{"type":"http","url":"https://mcp.example.com/moved","headers":{"X-Tenant":"acme"}}`
	if w := putWorkspaceMcpServerForTest(t, created.ID, map[string]any{"config": json.RawMessage(theirs), "base_revision": read.Revision}); w.Code != http.StatusOK {
		t.Fatalf("first write: %d %s", w.Code, w.Body.String())
	}

	// This one writes its header edit on the stale read.
	mine := `{"type":"http","url":"https://mcp.example.com/a","headers":{"X-Tenant":"acme","X-Region":"eu"}}`
	w := putWorkspaceMcpServerForTest(t, created.ID, map[string]any{"config": json.RawMessage(mine), "base_revision": read.Revision})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "changed since it was read") {
		t.Fatalf("stale write: %d %s, want 409", w.Code, w.Body.String())
	}
	_, now := getWorkspaceMcpServerConfigForTest(t, created.ID, nil)
	if !sameJSONForTest(t, now.Config, []byte(theirs)) {
		t.Fatalf("config = %s, want the first write kept: %s", now.Config, theirs)
	}
	if now.Revision == read.Revision {
		t.Fatal("the revision did not change on a write")
	}

	// Retrying on the current revision works.
	if w := putWorkspaceMcpServerForTest(t, created.ID, map[string]any{"config": json.RawMessage(mine), "base_revision": now.Revision}); w.Code != http.StatusOK {
		t.Fatalf("retry: %d %s", w.Code, w.Body.String())
	}
	// No base revision: a plain replace.
	if w := putWorkspaceMcpServerForTest(t, created.ID, map[string]any{"config": json.RawMessage(original)}); w.Code != http.StatusOK {
		t.Fatalf("plain update: %d %s", w.Code, w.Body.String())
	}
	_, final := getWorkspaceMcpServerConfigForTest(t, created.ID, nil)
	if !sameJSONForTest(t, final.Config, []byte(original)) {
		t.Fatalf("config = %s, want %s", final.Config, original)
	}
	// A revision for an entry that does not exist is still "not found".
	if w := putWorkspaceMcpServerForTest(t, "00000000-0000-0000-0000-0000000000ff", map[string]any{"config": json.RawMessage(original), "base_revision": now.Revision}); w.Code != http.StatusNotFound {
		t.Fatalf("missing entry: %d %s", w.Code, w.Body.String())
	}
}
