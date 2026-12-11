// Added by the mouse9527/multica fork: fixed request headers on OAuth entries (M-820).

package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/multica-ai/multica/server/internal/cli"
)

const testOAuthEntry = `{"type":"http","url":"https://mcp.example.com/mcp","headers":{"X-Old":"1"},"auth":{"type":"oauth"}}`

func newWorkspaceMcpHeaderTestCmd(use string) *cobra.Command {
	cmd := newWorkspaceMcpTestCmd(use)
	addWorkspaceMcpHeaderFlags(cmd, use == "update")
	return cmd
}

func TestRunWorkspaceMcpAddSetsFixedHeaders(t *testing.T) {
	var gotBody map[string]any
	mcpTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(serverResponse("gateway"))
	})

	cmd := newWorkspaceMcpHeaderTestCmd("add")
	_ = cmd.Flags().Set("server-config", testOAuthEntry)
	_ = cmd.Flags().Set("header", "X-Tenant: acme corp")
	_ = cmd.Flags().Set("header", "x-old:2")
	if _, err := captureStdout(t, func() error { return runWorkspaceMcpAdd(cmd, []string{"gateway"}) }); err != nil {
		t.Fatalf("runWorkspaceMcpAdd: %v", err)
	}
	entry, _ := gotBody["config"].(map[string]any)
	want := map[string]any{"X-Tenant": "acme corp", "x-old": "2"}
	if !reflect.DeepEqual(entry["headers"], want) || entry["auth"] == nil {
		t.Fatalf("config = %v, want headers %v next to auth", entry, want)
	}
}

// Authorization is the OAuth token's: the CLI refuses it before calling the
// server, without repeating the value.
func TestRunWorkspaceMcpAddRefusesAuthorizationOnOAuth(t *testing.T) {
	called := false
	mcpTestServer(t, func(w http.ResponseWriter, r *http.Request) { called = true })

	cmd := newWorkspaceMcpHeaderTestCmd("add")
	_ = cmd.Flags().Set("server-config", testOAuthEntry)
	_ = cmd.Flags().Set("header", "authorization: Bearer sk-static-key")
	err := runWorkspaceMcpAdd(cmd, []string{"gateway"})
	if err == nil || !strings.Contains(err.Error(), "Authorization is set by OAuth") || strings.Contains(err.Error(), "sk-static-key") {
		t.Fatalf("error = %v", err)
	}
	if called {
		t.Fatal("the server was called")
	}
}

// Only headers given: the saved entry is read, edited and written back, and
// nothing of it is printed.
func TestRunWorkspaceMcpUpdateEditsSavedHeaders(t *testing.T) {
	var calls []string
	var gotBody map[string]any
	mcpTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": testMcpServerID, "name": "gateway", "transport": "http", "config": json.RawMessage(testOAuthEntry), "revision": "rev-1"})
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		_ = json.NewEncoder(w).Encode(serverResponse("gateway"))
	})

	cmd := newWorkspaceMcpHeaderTestCmd("update")
	_ = cmd.Flags().Set("header", "X-Tenant: acme")
	_ = cmd.Flags().Set("remove-header", "x-old")
	out, err := captureStdout(t, func() error { return runWorkspaceMcpUpdate(cmd, []string{testMcpServerID}) })
	if err != nil {
		t.Fatalf("runWorkspaceMcpUpdate: %v", err)
	}
	base := "/api/workspaces/" + testWorkspaceMcpID + "/mcp-servers/" + testMcpServerID
	if !reflect.DeepEqual(calls, []string{"GET " + base + "/config", "PUT " + base}) {
		t.Fatalf("calls = %v", calls)
	}
	entry, _ := gotBody["config"].(map[string]any)
	if !reflect.DeepEqual(entry["headers"], map[string]any{"X-Tenant": "acme"}) || entry["url"] != "https://mcp.example.com/mcp" || entry["auth"] == nil {
		t.Fatalf("config = %v", entry)
	}
	if _, renamed := gotBody["name"]; renamed {
		t.Fatalf("body = %v, want no rename", gotBody)
	}
	// The write is based on the version read, so the server can refuse it
	// if the entry changed in between.
	if gotBody["base_revision"] != "rev-1" {
		t.Fatalf("base_revision = %v, want the revision read", gotBody["base_revision"])
	}
	if strings.Contains(out, "acme") || strings.Contains(out, "headers") {
		t.Fatalf("stdout carries the entry: %q", out)
	}
}

// Another admin changed the entry between the read and the write: the
// server's 409 is returned as is, with no retry that would overwrite it.
func TestRunWorkspaceMcpUpdateHeadersStopsOnAConflict(t *testing.T) {
	var calls []string
	mcpTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{"config": json.RawMessage(testOAuthEntry), "revision": "rev-1"})
			return
		}
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "the MCP server was changed since it was read; read it again and retry"})
	})

	cmd := newWorkspaceMcpHeaderTestCmd("update")
	_ = cmd.Flags().Set("header", "X-Tenant: acme")
	err := runWorkspaceMcpUpdate(cmd, []string{testMcpServerID})
	var httpErr *cli.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusConflict {
		t.Fatalf("error = %v, want the 409", err)
	}
	if strings.Join(calls, ",") != "GET,PUT" {
		t.Fatalf("calls = %v, want one read and one refused write", calls)
	}
}

// A server that returns no revision cannot refuse a stale write, so the CLI
// does not write a header-only edit to it.
func TestRunWorkspaceMcpUpdateHeadersNeedsARevision(t *testing.T) {
	var calls []string
	mcpTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"config": json.RawMessage(testOAuthEntry)})
	})

	cmd := newWorkspaceMcpHeaderTestCmd("update")
	_ = cmd.Flags().Set("header", "X-Tenant: acme")
	if err := runWorkspaceMcpUpdate(cmd, []string{testMcpServerID}); err == nil || !strings.Contains(err.Error(), "--server-config-file") {
		t.Fatalf("error = %v", err)
	}
	if strings.Join(calls, ",") != "GET" {
		t.Fatalf("calls = %v, want no write", calls)
	}
}

func TestApplyWorkspaceMcpHeaders(t *testing.T) {
	change := workspaceMcpHeaderChange{remove: []string{"X-OLD"}}
	got, err := applyWorkspaceMcpHeaders(json.RawMessage(testOAuthEntry), change)
	if err != nil || strings.Contains(string(got), "headers") {
		t.Fatalf("removing the last header: %s, %v; want no headers key", got, err)
	}

	// A plain entry keeps upstream's rules: Authorization is a header like
	// any other there.
	plain := json.RawMessage(`{"url":"https://plain.example"}`)
	got, err = applyWorkspaceMcpHeaders(plain, workspaceMcpHeaderChange{set: [][2]string{{"Authorization", "Bearer k"}}})
	if err != nil || !strings.Contains(string(got), `"Authorization":"Bearer k"`) {
		t.Fatalf("plain entry: %s, %v", got, err)
	}

	if got, err := applyWorkspaceMcpHeaders(plain, workspaceMcpHeaderChange{}); err != nil || string(got) != string(plain) {
		t.Fatalf("no change: %s, %v; want the entry untouched", got, err)
	}
	if _, err := applyWorkspaceMcpHeaders(json.RawMessage(`{"url":"https://x.example","headers":{"a":1}}`), change); err == nil {
		t.Fatal("headers that are not strings were accepted")
	}
}

func TestWorkspaceMcpHeaderFlagsNeedNameAndValue(t *testing.T) {
	for _, raw := range []string{"X-Tenant", ": acme", "  : x"} {
		cmd := newWorkspaceMcpHeaderTestCmd("add")
		_ = cmd.Flags().Set("header", raw)
		if _, err := workspaceMcpHeaderFlags(cmd); err == nil || !strings.Contains(err.Error(), `"Name: value"`) {
			t.Errorf("--header %q: err = %v", raw, err)
		}
	}
	cmd := newWorkspaceMcpHeaderTestCmd("update")
	_ = cmd.Flags().Set("remove-header", " ")
	if _, err := workspaceMcpHeaderFlags(cmd); err == nil {
		t.Fatal("an empty --remove-header was accepted")
	}
}
