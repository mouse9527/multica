// Added by the mouse9527/multica fork: list the tools of an MCP server for the MCP pages (M-1096).

package handler

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/multica-ai/multica/server/internal/mcpoauth"
	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/pkg/remotemcp"
)

// toolsServer is an MCP server over HTTPS that also is a token endpoint, at
// /token. It records what it was asked.
type toolsServer struct {
	*httptest.Server
	// accept is the Authorization value it admits; empty admits any.
	accept string
	// pages are the tools arrays of successive tools/list answers.
	pages []string
	// answer, when set, replaces the answer to an MCP request.
	answer func(w http.ResponseWriter, r *http.Request, method string) bool
	// token answers the token endpoint.
	token http.HandlerFunc

	mu      sync.Mutex
	methods []string
	headers []http.Header
}

// newToolsServer starts one and makes the server under test trust it as a
// development origin.
func newToolsServer(t *testing.T, pages ...string) *toolsServer {
	t.Helper()
	s := &toolsServer{pages: pages}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	caPath := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(remotemcp.DevOriginsEnv, s.URL)
	t.Setenv(remotemcp.DevCAEnv, caPath)
	return s
}

func (s *toolsServer) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/token" {
		s.token(w, r)
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Cursor string `json:"cursor"`
		} `json:"params"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	s.mu.Lock()
	s.methods = append(s.methods, req.Method)
	s.headers = append(s.headers, r.Header.Clone())
	s.mu.Unlock()
	if s.answer != nil && s.answer(w, r, req.Method) {
		return
	}
	if s.accept != "" && r.Header.Get("Authorization") != s.accept {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case "initialize":
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-03-26","capabilities":{}}}`, req.ID)
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		page := 0
		if req.Params.Cursor != "" {
			fmt.Sscan(req.Params.Cursor, &page)
		}
		next := ""
		if page+1 < len(s.pages) {
			next = fmt.Sprintf(`,"nextCursor":"%d"`, page+1)
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"tools":%s%s}}`, req.ID, s.pages[page], next)
	default:
		w.WriteHeader(http.StatusTeapot)
	}
}

func (s *toolsServer) asked() ([]string, []http.Header) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.methods), slices.Clone(s.headers)
}

func mcpToolsRouter() http.HandlerFunc {
	r := chi.NewRouter()
	r.Get("/api/workspaces/{id}/mcp-servers/{serverId}/tools", testHandler.ListWorkspaceMcpServerTools)
	r.Get("/api/agents/{id}/mcp-tools", testHandler.ListAgentMcpTools)
	return r.ServeHTTP
}

func workspaceToolsPath(serverID string) string {
	return "/api/workspaces/" + testWorkspaceID + "/mcp-servers/" + serverID + "/tools"
}

func agentToolsPath(agentID, name string) string {
	return "/api/agents/" + agentID + "/mcp-tools?name=" + url.QueryEscape(name)
}

func getMCPTools(t *testing.T, userID, path string) mcpToolsResponse {
	t.Helper()
	var got mcpToolsResponse
	resp := testutil.Call(t, mcpToolsRouter(), newRequestAs(userID, http.MethodGet, path, nil)).Want(http.StatusOK)
	resp.JSON(&got)
	if got.Tools == nil {
		t.Fatalf("tools is null: %s", resp.Body.String())
	}
	if resp.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", resp.Header().Get("Cache-Control"))
	}
	return got
}

func wantMCPToolsProblem(t *testing.T, got mcpToolsResponse, problem string) {
	t.Helper()
	if got.Problem != problem || len(got.Tools) != 0 || got.OwnSignIn {
		t.Fatalf("got %+v, want problem %q and no tools", got, problem)
	}
}

func toolNames(resp mcpToolsResponse) []string {
	names := make([]string, 0, len(resp.Tools))
	for _, tool := range resp.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// A member sees the tools of an entry with fixed headers, over every page. The
// server is sent the headers, asked for its list and nothing else.
func TestMCPToolsOfAnEntryWithFixedHeaders(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	server := newToolsServer(t,
		`[{"name":"search","description":"Find <b>things</b>","inputSchema":{"type":"object"}},{"name":" "}]`,
		`[{"name":"write"}]`)
	server.accept = "Bearer fixed-key"
	_, _, memberID := privateAgentTestFixture(t)
	id := createWorkspaceMcpServerForTest(t, "tools-fixed",
		`{"type":"http","url":"`+server.URL+`/mcp","headers":{"Authorization":"Bearer fixed-key","X-Team":"blue","Content-Length":"1"}}`)

	got := getMCPTools(t, memberID, workspaceToolsPath(id))
	if got.Problem != "" || got.OwnSignIn || !slices.Equal(toolNames(got), []string{"search", "write"}) ||
		got.Tools[0].Description != "Find <b>things</b>" || got.Tools[1].Description != "" {
		t.Fatalf("got %+v", got)
	}
	methods, headers := server.asked()
	if want := []string{"initialize", "notifications/initialized", "tools/list", "tools/list"}; !slices.Equal(methods, want) {
		t.Fatalf("asked %v, want %v", methods, want)
	}
	if headers[2].Get("X-Team") != "blue" {
		t.Fatalf("X-Team = %q", headers[2].Get("X-Team"))
	}
}

func TestMCPToolsOfAServerWithoutTools(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	server := newToolsServer(t, `[]`)
	id := createWorkspaceMcpServerForTest(t, "tools-none", `{"url":"`+server.URL+`/mcp"}`)
	if got := getMCPTools(t, testUserID, workspaceToolsPath(id)); got.Problem != "" || len(got.Tools) != 0 {
		t.Fatalf("got %+v", got)
	}
}

// Entries that cannot be asked say why, without a request.
func TestMCPToolsEntriesThatCannotBeAsked(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withMCPOAuth(t, true)
	for name, tc := range map[string]struct{ config, problem string }{
		"stdio":       {`{"command":"npx","args":["-y","some-server"]}`, mcpToolsLocalServer},
		"sse":         {`{"type":"sse","url":"https://mcp.example.com/sse"}`, mcpToolsUnsupportedTransport},
		"no-url":      {`{"type":"http"}`, mcpToolsInvalidConfig},
		"bad-headers": {`{"url":"https://mcp.example.com/mcp","headers":{"X-Count":3}}`, mcpToolsInvalidConfig},
		"bad-oauth":   {`{"url":"http://mcp.example.com/mcp","auth":{"type":"oauth"}}`, mcpToolsInvalidConfig},
		"plain-http":  {`{"url":"http://mcp.example.com/mcp"}`, mcpToolsAddressNotAllowed},
		"query":       {`{"url":"https://mcp.example.com/mcp?key=in-the-url"}`, mcpToolsAddressNotAllowed},
		"loopback":    {`{"url":"https://127.0.0.1:1/mcp"}`, mcpToolsAddressNotAllowed},
		"private":     {`{"url":"https://10.0.0.8/mcp"}`, mcpToolsAddressNotAllowed},
	} {
		t.Run(name, func(t *testing.T) {
			id := createWorkspaceMcpServerForTest(t, "tools-"+name, tc.config)
			wantMCPToolsProblem(t, getMCPTools(t, testUserID, workspaceToolsPath(id)), tc.problem)
		})
	}
}

// The origins the operator allowed for OAuth servers do not open private
// addresses to an entry with fixed headers.
func TestMCPToolsAllowedOriginsAreForOAuthEntries(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuth(t, true)
	// No certificate this process trusts: a request that gets as far as the
	// connection fails there.
	private := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(private.Close)
	t.Setenv(mcpoauth.AllowedOriginsEnv, private.URL)

	plainID := createWorkspaceMcpServerForTest(t, "tools-private-plain", `{"url":"`+private.URL+`/mcp"}`)
	wantMCPToolsProblem(t, getMCPTools(t, testUserID, workspaceToolsPath(plainID)), mcpToolsAddressNotAllowed)

	oauthID, ref := workspaceOAuthEntryForTest(t, "tools-private-oauth", private.URL+"/mcp")
	connectForTest(t, store, ref, private.URL+"/mcp", testUserID, "private-token")
	wantMCPToolsProblem(t, getMCPTools(t, testUserID, workspaceToolsPath(oauthID)), mcpToolsUnreachable)
}

// An OAuth entry is asked with the caller's own sign-in. Without one nothing is
// sent, whoever else is signed in.
func TestMCPToolsUseTheCallersOwnSignIn(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuth(t, true)
	server := newToolsServer(t, `[{"name":"mine"}]`)
	_, ownerID, memberID := privateAgentTestFixture(t)
	id, ref := workspaceOAuthEntryForTest(t, "tools-oauth", server.URL+"/mcp")
	connectForTest(t, store, ref, server.URL+"/mcp", ownerID, "owner-token")

	for _, userID := range []string{memberID, testUserID} {
		wantMCPToolsProblem(t, getMCPTools(t, userID, workspaceToolsPath(id)), mcpToolsNotConnected)
	}
	if methods, _ := server.asked(); len(methods) != 0 {
		t.Fatalf("a caller who is not signed in reached the server: %v", methods)
	}

	connectForTest(t, store, ref, server.URL+"/mcp", memberID, "member-token")
	got := getMCPTools(t, memberID, workspaceToolsPath(id))
	if got.Problem != "" || !got.OwnSignIn || !slices.Equal(toolNames(got), []string{"mine"}) {
		t.Fatalf("got %+v", got)
	}
	_, headers := server.asked()
	for _, header := range headers {
		if header.Get("Authorization") != "Bearer member-token" {
			t.Fatalf("Authorization = %q", header.Get("Authorization"))
		}
	}
}

// A lost sign-in: one already known, an entry that moved since (its token is
// not sent to the new address), and a token the server refuses, which is
// replaced once.
func TestMCPToolsWithALostSignIn(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuth(t, true)
	server := newToolsServer(t, `[{"name":"mine"}]`)
	server.accept = "Bearer renewed-token"
	save := func(ref, entryURL string) {
		t.Helper()
		if err := store.SaveGrant(context.Background(), mcpoauth.Grant{
			WorkspaceID: testWorkspaceID, ServerRef: ref, ServerURL: entryURL, UserID: testUserID,
			Resource: entryURL, TokenEndpoint: server.URL + "/token", Client: mcpoauth.Client{ID: "client"},
			AccessToken: mcpoauth.NewSecret("revoked-token"), RefreshToken: mcpoauth.NewSecret("refresh-token"), ExpiresIn: 3600,
		}); err != nil {
			t.Fatal(err)
		}
	}

	expiredID, expiredRef := workspaceOAuthEntryForTest(t, "tools-expired", server.URL+"/mcp")
	save(expiredRef, server.URL+"/mcp")
	markNeedsReconnect(t, expiredRef)
	wantMCPToolsProblem(t, getMCPTools(t, testUserID, workspaceToolsPath(expiredID)), mcpToolsNeedsReconnect)

	movedID, movedRef := workspaceOAuthEntryForTest(t, "tools-moved", server.URL+"/mcp")
	save(movedRef, "https://elsewhere.example.com/mcp")
	wantMCPToolsProblem(t, getMCPTools(t, testUserID, workspaceToolsPath(movedID)), mcpToolsNeedsReconnect)
	if methods, _ := server.asked(); len(methods) != 0 {
		t.Fatalf("an unusable sign-in reached the server: %v", methods)
	}

	renewedID, renewedRef := workspaceOAuthEntryForTest(t, "tools-renewed", server.URL+"/mcp")
	save(renewedRef, server.URL+"/mcp")
	server.token = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"renewed-token","token_type":"Bearer","expires_in":3600}`)
	}
	if got := getMCPTools(t, testUserID, workspaceToolsPath(renewedID)); got.Problem != "" || !slices.Equal(toolNames(got), []string{"mine"}) {
		t.Fatalf("got %+v", got)
	}

	revokedID, revokedRef := workspaceOAuthEntryForTest(t, "tools-revoked", server.URL+"/mcp")
	save(revokedRef, server.URL+"/mcp")
	server.token = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"invalid_grant"}`)
	}
	wantMCPToolsProblem(t, getMCPTools(t, testUserID, workspaceToolsPath(revokedID)), mcpToolsNeedsReconnect)

	// Off, an OAuth entry is not asked at all.
	withMCPOAuth(t, false)
	wantMCPToolsProblem(t, getMCPTools(t, testUserID, workspaceToolsPath(renewedID)), mcpToolsSignInUnavailable)
}

// Whatever goes wrong at the server, the caller gets a code, and neither the
// answer nor the log has the server's words, the token or the headers.
func TestMCPToolsServerFailures(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	const words = "words-of-the-server"
	server := newToolsServer(t, `[]`)
	id := createWorkspaceMcpServerForTest(t, "tools-failing",
		`{"url":"`+server.URL+`/mcp","headers":{"Authorization":"Bearer header-secret"}}`)
	logs := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	status := func(code int) func(http.ResponseWriter, *http.Request, string) bool {
		return func(w http.ResponseWriter, _ *http.Request, _ string) bool {
			w.WriteHeader(code)
			fmt.Fprint(w, words)
			return true
		}
	}
	onList := func(body string) func(http.ResponseWriter, *http.Request, string) bool {
		return func(w http.ResponseWriter, _ *http.Request, method string) bool {
			if method != "tools/list" {
				return false
			}
			fmt.Fprint(w, body)
			return true
		}
	}

	for name, tc := range map[string]struct {
		answer  func(http.ResponseWriter, *http.Request, string) bool
		problem string
	}{
		"401":           {status(http.StatusUnauthorized), mcpToolsUnauthorized},
		"403":           {status(http.StatusForbidden), mcpToolsUnauthorized},
		"404":           {status(http.StatusNotFound), mcpToolsBadResponse},
		"502":           {status(http.StatusBadGateway), mcpToolsUnreachable},
		"JSON-RPC":      {onList(`{"jsonrpc":"2.0","id":2,"error":{"code":-32603,"message":"` + words + ` Bearer header-secret"}}`), mcpToolsBadResponse},
		"not JSON":      {onList(words), mcpToolsBadResponse},
		"too large":     {onList(strings.Repeat(" ", remotemcp.MaxResponseBytes+1)), mcpToolsTooLarge},
		"endless pages": {onList(`{"jsonrpc":"2.0","id":2,"result":{"tools":[],"nextCursor":"0"}}`), mcpToolsBadResponse},
		"redirect": {func(w http.ResponseWriter, r *http.Request, _ string) bool {
			http.Redirect(w, r, "https://elsewhere.example.com/"+words, http.StatusTemporaryRedirect)
			return true
		}, mcpToolsUnreachable},
		"hung up": {func(http.ResponseWriter, *http.Request, string) bool { panic(http.ErrAbortHandler) }, mcpToolsUnreachable},
	} {
		t.Run(name, func(t *testing.T) {
			server.answer = tc.answer
			wantMCPToolsProblem(t, getMCPTools(t, testUserID, workspaceToolsPath(id)), tc.problem)
		})
	}

	t.Run("too slow", func(t *testing.T) {
		budget := mcpToolsBudget
		mcpToolsBudget = 200 * time.Millisecond
		t.Cleanup(func() { mcpToolsBudget = budget })
		server.answer = func(_ http.ResponseWriter, r *http.Request, _ string) bool {
			<-r.Context().Done()
			return true
		}
		wantMCPToolsProblem(t, getMCPTools(t, testUserID, workspaceToolsPath(id)), mcpToolsUnreachable)
	})

	logged := logs.String()
	if !strings.Contains(logged, mcpToolsUnauthorized) {
		t.Fatalf("the failures are not logged: %s", logged)
	}
	for _, secret := range []string{words, "header-secret", server.URL} {
		if strings.Contains(logged, secret) {
			t.Fatalf("the log carries %q: %s", secret, logged)
		}
	}
}

// Who may ask about a library entry: a member of its workspace, in person.
func TestMCPToolsWorkspacePermissions(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	server := newToolsServer(t, `[{"name":"search"}]`)
	id := createWorkspaceMcpServerForTest(t, "tools-permissions", `{"url":"`+server.URL+`/mcp"}`)
	call := func(req *http.Request) *testutil.Response {
		t.Helper()
		return testutil.Call(t, mcpToolsRouter(), req)
	}

	outsider := dbfx.User(t, "MCP Tools Outsider", "mcp-tools-"+uuid.NewString()+"@multica.test")
	call(newRequestAs(outsider, http.MethodGet, workspaceToolsPath(id), nil)).WantOneOf(http.StatusForbidden, http.StatusNotFound)
	run := newRequest(http.MethodGet, workspaceToolsPath(id), nil)
	run.Header.Set("X-Actor-Source", "task_token")
	call(run).Want(http.StatusForbidden)
	call(newRequest(http.MethodGet, workspaceToolsPath(uuid.NewString()), nil)).Want(http.StatusNotFound)

	// An entry is only found in its own workspace.
	other := dbfx.Workspace(t, "MCP Tools Other", "mcp-tools-"+uuid.NewString())
	dbfx.Member(t, other, testUserID, "owner")
	elsewhere := newRequest(http.MethodGet, "/api/workspaces/"+other+"/mcp-servers/"+id+"/tools", nil)
	elsewhere.Header.Set("X-Workspace-ID", other)
	call(elsewhere).Want(http.StatusNotFound)

	if methods, _ := server.asked(); len(methods) != 0 {
		t.Fatalf("a refused call reached the server: %v", methods)
	}
}

// An agent's own entries: for whoever may read its MCP config, and an OAuth one
// only for the owner, whose sign-in it is.
func TestMCPToolsOfAnAgentsOwnEntries(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuth(t, true)
	server := newToolsServer(t, `[{"name":"search"}]`)
	agentID, ownerID, memberID := privateAgentTestFixture(t)
	cleanupMCPOAuth(t, agentID)
	setAgentMcpConfig(t, agentID, `{"mcpServers":{"gateway":`+oauthEntry(server.URL+"/mcp")+`,"local":{"command":"npx"}},`+
		`"mcp":{"old name":{"url":"`+server.URL+`/mcp"}}}`)
	ref := mcpoauth.AgentRef(agentID, "gateway")

	wantMCPToolsProblem(t, getMCPTools(t, ownerID, agentToolsPath(agentID, "local")), mcpToolsLocalServer)
	wantMCPToolsProblem(t, getMCPTools(t, ownerID, agentToolsPath(agentID, "gateway")), mcpToolsNotConnected)
	connectForTest(t, store, ref, server.URL+"/mcp", ownerID, "agent-owner-token")
	wantMCPToolsProblem(t, getMCPTools(t, testUserID, agentToolsPath(agentID, "gateway")), mcpToolsOwnerOnly)
	if methods, _ := server.asked(); len(methods) != 0 {
		t.Fatalf("the server was asked: %v", methods)
	}
	if got := getMCPTools(t, ownerID, agentToolsPath(agentID, "gateway")); !got.OwnSignIn || !slices.Equal(toolNames(got), []string{"search"}) {
		t.Fatalf("got %+v", got)
	}
	// A workspace admin reads the config, so also an entry with its own headers.
	if got := getMCPTools(t, testUserID, agentToolsPath(agentID, "old name")); got.OwnSignIn || !slices.Equal(toolNames(got), []string{"search"}) {
		t.Fatalf("got %+v", got)
	}

	call := func(req *http.Request, status int) {
		t.Helper()
		testutil.Call(t, mcpToolsRouter(), req).Want(status)
	}
	call(newRequestAs(ownerID, http.MethodGet, agentToolsPath(agentID, "missing"), nil), http.StatusNotFound)
	call(newRequestAs(memberID, http.MethodGet, agentToolsPath(agentID, "gateway"), nil), http.StatusForbidden)
	run := newRequestAs(ownerID, http.MethodGet, agentToolsPath(agentID, "gateway"), nil)
	run.Header.Set("X-Actor-Source", "task_token")
	call(run, http.StatusForbidden)
}
