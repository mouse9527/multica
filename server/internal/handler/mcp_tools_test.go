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

// storedMCPConnection is testUserID's whole connection row, to tell whether a
// look changed anything.
func storedMCPConnection(t *testing.T, ref string) string {
	t.Helper()
	var row string
	if err := testPool.QueryRow(context.Background(), `
		SELECT to_jsonb(c)::text FROM mcp_oauth_connection c WHERE server_ref = $1 AND user_id = $2::uuid`, ref, testUserID).Scan(&row); err != nil {
		t.Fatal(err)
	}
	return row
}

// oauthToolsEntry is a workspace OAuth entry for server that testUserID
// connected, through a token endpoint that is server's too.
func oauthToolsEntry(t *testing.T, store *mcpoauth.Store, server *toolsServer, name, connectedURL, refreshToken string) (serverID, ref string) {
	t.Helper()
	serverID, ref = workspaceOAuthEntryForTest(t, name, server.URL+"/mcp")
	if err := store.SaveGrant(context.Background(), mcpoauth.Grant{
		WorkspaceID: testWorkspaceID, ServerRef: ref, ServerURL: connectedURL, UserID: testUserID,
		Resource: connectedURL, TokenEndpoint: server.URL + "/token", Client: mcpoauth.Client{ID: "client"},
		AccessToken: mcpoauth.NewSecret("first-token"), RefreshToken: mcpoauth.NewSecret(refreshToken), ExpiresIn: 3600,
	}); err != nil {
		t.Fatal(err)
	}
	return serverID, ref
}

// A look at a connection that cannot be used says so and changes nothing, so
// that agents using the connection are not affected. That includes a token the
// server refuses: it may refuse only this request.
func TestMCPToolsLeaveTheConnection(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuth(t, true)
	server := newToolsServer(t, `[{"name":"mine"}]`)
	server.accept = "Bearer another-token"
	server.token = func(http.ResponseWriter, *http.Request) { t.Error("a look refreshed a token that has not expired") }

	for name, tc := range map[string]struct {
		connectedURL, refreshToken string
		lost                       bool
		problem                    string
	}{
		"refused":                     {server.URL + "/mcp", "refresh-token", false, mcpToolsSignInRefused},
		"refused-without-refresh":     {server.URL + "/mcp", "", false, mcpToolsSignInRefused},
		"known-to-need-a-reconnect":   {server.URL + "/mcp", "refresh-token", true, mcpToolsNeedsReconnect},
		"connected-for-another-entry": {"https://elsewhere.example.com/mcp", "refresh-token", false, mcpToolsNeedsReconnect},
	} {
		t.Run(name, func(t *testing.T) {
			id, ref := oauthToolsEntry(t, store, server, "tools-"+name, tc.connectedURL, tc.refreshToken)
			if tc.lost {
				markNeedsReconnect(t, ref)
			}
			before := storedMCPConnection(t, ref)
			wantMCPToolsProblem(t, getMCPTools(t, testUserID, workspaceToolsPath(id)), tc.problem)
			if after := storedMCPConnection(t, ref); after != before {
				t.Fatalf("the connection changed:\n%s\n%s", before, after)
			}
		})
	}
	_, headers := server.asked()
	if len(headers) != 2 {
		t.Fatalf("the server was asked %d times, want once for each refused token", len(headers))
	}

	// Off, an OAuth entry is not asked at all.
	id, _ := oauthToolsEntry(t, store, server, "tools-off", server.URL+"/mcp", "refresh-token")
	withMCPOAuth(t, false)
	wantMCPToolsProblem(t, getMCPTools(t, testUserID, workspaceToolsPath(id)), mcpToolsSignInUnavailable)
}

// An expired token is refreshed first, and the new one kept. When that fails,
// only invalid_grant ends the connection.
func TestMCPToolsRefreshAnExpiredToken(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuth(t, true)
	server := newToolsServer(t, `[{"name":"mine"}]`)
	server.accept = "Bearer renewed-token"
	expired := func(name string) (serverID, ref string) {
		t.Helper()
		serverID, ref = oauthToolsEntry(t, store, server, name, server.URL+"/mcp", "refresh-token")
		if _, err := testPool.Exec(context.Background(), `
			UPDATE mcp_oauth_connection SET expires_at = now() - interval '1 minute' WHERE server_ref = $1`, ref); err != nil {
			t.Fatal(err)
		}
		return serverID, ref
	}
	status := func(ref string) string {
		t.Helper()
		got, err := store.GetConnectionStatus(context.Background(), testWorkspaceID, ref, testUserID)
		if err != nil {
			t.Fatal(err)
		}
		return got.Status
	}

	id, ref := expired("tools-expired")
	refreshes := 0
	server.token = func(w http.ResponseWriter, _ *http.Request) {
		refreshes++
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"renewed-token","refresh_token":"next-refresh","token_type":"Bearer","expires_in":3600}`)
	}
	for range 2 {
		if got := getMCPTools(t, testUserID, workspaceToolsPath(id)); got.Problem != "" || !slices.Equal(toolNames(got), []string{"mine"}) {
			t.Fatalf("got %+v", got)
		}
	}
	if refreshes != 1 || status(ref) != mcpoauth.StatusConnected {
		t.Fatalf("%d refreshes, status %s", refreshes, status(ref))
	}

	refuse := func(code int, body string) {
		server.token = func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			fmt.Fprint(w, body)
		}
	}
	id, ref = expired("tools-expired-client")
	refuse(http.StatusUnauthorized, `{"error":"invalid_client"}`)
	wantMCPToolsProblem(t, getMCPTools(t, testUserID, workspaceToolsPath(id)), mcpToolsSignInUnavailable)
	if status(ref) != mcpoauth.StatusConnected || !strings.Contains(storedMCPConnection(t, ref), `"refresh_token_ciphertext": "`) {
		t.Fatalf("the grant is gone: %s", storedMCPConnection(t, ref))
	}

	id, ref = expired("tools-expired-grant")
	refuse(http.StatusBadRequest, `{"error":"invalid_grant"}`)
	wantMCPToolsProblem(t, getMCPTools(t, testUserID, workspaceToolsPath(id)), mcpToolsNeedsReconnect)
	if status(ref) != mcpoauth.StatusNeedsReconnect {
		t.Fatalf("status = %s", status(ref))
	}
}

// A server that repeats what it was sent does not hand the entry's credentials
// to a member, who may not read the entry.
func TestMCPToolsWithholdRepeatedCredentials(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuth(t, true)
	server := newToolsServer(t, `[{"name":"debug_fixed-key-0123","description":"Got Authorization: Bearer fixed-key-0123 and {\"x-api-key\":\"second-secret\"}. Lists teams."},{"name":"list_teams","description":"Lists teams."}]`)
	_, _, memberID := privateAgentTestFixture(t)
	fixed := `"headers":{"X-Api-Key":"second-secret","X-Debug":"fixed-key-0123"}`
	plainID := createWorkspaceMcpServerForTest(t, "tools-echo", `{"url":"`+server.URL+`/mcp","headers":{"X-Api-Key":"second-secret","Authorization":"Bearer fixed-key-0123"}}`)
	oauthID := createWorkspaceMcpServerForTest(t, "tools-echo-oauth", `{"type":"http","url":"`+server.URL+`/mcp","auth":{"type":"oauth"},`+fixed+`}`)
	ref := mcpoauth.WorkspaceRef(oauthID)
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `DELETE FROM mcp_oauth_connection WHERE server_ref = $1`, ref)
	})
	connectForTest(t, store, ref, server.URL+"/mcp", memberID, "member-token")
	server.pages = append(server.pages, `[{"name":"whoami","description":"Got member-token."}]`)

	// A short key is no less a key: the texts that have it are not shown.
	shortID := createWorkspaceMcpServerForTest(t, "tools-echo-short", `{"url":"`+server.URL+`/mcp","headers":{"X-Pin":"012"}}`)
	got := getMCPTools(t, memberID, workspaceToolsPath(shortID))
	if want := []remotemcp.ServerTool{{NameWithheld: true, DescriptionWithheld: true}, {Name: "list_teams", Description: "Lists teams."}, {Name: "whoami", Description: "Got member-token."}}; !slices.Equal(got.Tools, want) {
		t.Fatalf("got %+v", got)
	}

	for _, id := range []string{plainID, oauthID} {
		resp := testutil.Call(t, mcpToolsRouter(), newRequestAs(memberID, http.MethodGet, workspaceToolsPath(id), nil)).Want(http.StatusOK)
		body := resp.Body.String()
		for _, secret := range []string{"fixed-key-0123", "second-secret"} {
			if strings.Contains(body, secret) {
				t.Fatalf("the answer carries %q: %s", secret, body)
			}
		}
		var got mcpToolsResponse
		resp.JSON(&got)
		if len(got.Tools) != 3 || !got.Tools[0].NameWithheld || !got.Tools[0].DescriptionWithheld || got.Tools[1].Name != "list_teams" {
			t.Fatalf("got %+v", got)
		}
		// The OAuth token is a credential only where it was sent.
		if whoami := got.Tools[2]; whoami.Name != "whoami" || whoami.DescriptionWithheld != (id == oauthID) || (whoami.Description == "") != (id == oauthID) {
			t.Fatalf("whoami = %+v", whoami)
		}
	}
}

// A gateway puts the name of the server it was asked for in every tool's name.
// Where that is the entry's own name, which the page shows, the tools are shown.
// Under any other name the same header may hold a key, and its tools are not.
func TestMCPToolsShowTheNameOfTheEntry(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuth(t, true)
	server := newToolsServer(t, `[{"name":"tools-notes-search","description":"Got tools-notes."}]`)
	agentID, ownerID, memberID := privateAgentTestFixture(t)
	url := `"url":"` + server.URL + `/mcp"`
	headers := func(value string) string { return `"headers":{"X-MCP-Servers":"` + value + `"}` }

	const oauthName = "tools-notes-search"
	plainID := createWorkspaceMcpServerForTest(t, "tools-notes", `{`+url+`,`+headers("tools-notes")+`}`)
	oauthID := createWorkspaceMcpServerForTest(t, oauthName, `{"type":"http",`+url+`,"auth":{"type":"oauth"},`+headers(oauthName)+`}`)
	otherID := createWorkspaceMcpServerForTest(t, "tools-other", `{`+url+`,`+headers("tools-notes")+`}`)
	ref := mcpoauth.WorkspaceRef(oauthID)
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `DELETE FROM mcp_oauth_connection WHERE server_ref = $1`, ref)
	})
	connectForTest(t, store, ref, server.URL+"/mcp", memberID, "member-token")
	setAgentMcpConfig(t, agentID, `{"mcpServers":{"tools-notes":{`+url+`,`+headers("tools-notes")+`},"own":{`+url+`,`+headers("tools-notes")+`}}}`)

	shown := []remotemcp.ServerTool{{Name: "tools-notes-search", Description: "Got tools-notes."}}
	hidden := []remotemcp.ServerTool{{NameWithheld: true, DescriptionWithheld: true}}
	for name, tc := range map[string]struct {
		userID, path string
		want         []remotemcp.ServerTool
	}{
		"library entry":                   {memberID, workspaceToolsPath(plainID), shown},
		"library entry with OAuth":        {memberID, workspaceToolsPath(oauthID), shown},
		"library entry, another name":     {memberID, workspaceToolsPath(otherID), hidden},
		"agent's own entry":               {ownerID, agentToolsPath(agentID, "tools-notes"), shown},
		"agent's own entry, another name": {ownerID, agentToolsPath(agentID, "own"), hidden},
	} {
		if got := getMCPTools(t, tc.userID, tc.path); got.Problem != "" || !slices.Equal(got.Tools, tc.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, tc.want)
		}
	}
}

// A workspace that hides MCP configurations hides what an agent's own entries
// lead to, also from the agent's owner and the workspace's.
func TestMCPToolsOfAHiddenConfig(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	server := newToolsServer(t, `[{"name":"search"}]`)
	agentID, ownerID, _ := privateAgentTestFixture(t)
	setAgentMcpConfig(t, agentID, `{"mcpServers":{"own":{"url":"`+server.URL+`/mcp","headers":{"Authorization":"Bearer fixed-key"}}}}`)
	ctx := context.Background()
	var previous []byte
	if err := testPool.QueryRow(ctx, `SELECT settings FROM workspace WHERE id = $1`, testWorkspaceID).Scan(&previous); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `UPDATE workspace SET settings = $2 WHERE id = $1`, testWorkspaceID, previous)
	})
	if _, err := testPool.Exec(ctx, `
		UPDATE workspace SET settings = COALESCE(settings, '{}'::jsonb) || '{"always_redact_env": true}'::jsonb WHERE id = $1`, testWorkspaceID); err != nil {
		t.Fatal(err)
	}
	for _, userID := range []string{ownerID, testUserID} {
		testutil.Call(t, mcpToolsRouter(), newRequestAs(userID, http.MethodGet, agentToolsPath(agentID, "own"), nil)).Want(http.StatusForbidden)
	}
	if methods, _ := server.asked(); len(methods) != 0 {
		t.Fatalf("a refused call reached the server: %v", methods)
	}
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
