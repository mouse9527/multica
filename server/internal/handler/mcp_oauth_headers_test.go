// Added by the mouse9527/multica fork: fixed request headers on OAuth entries (M-820).

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/mcpoauth"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

// oauthEntryWithHeaders is an OAuth entry that also sends fixed headers.
func oauthEntryWithHeaders(url, headers string) string {
	return `{"type":"http","url":"` + url + `","headers":` + headers + `,"auth":{"type":"oauth"}}`
}

// The fixed headers of an OAuth entry are saved and read back as plain
// settings, on a workspace entry and an agent's own; Authorization is refused
// on both, with a message that says why.
func TestMCPOAuthFixedHeadersAreSaved(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withMCPOAuth(t, true)

	entry := oauthEntryWithHeaders(mcpOAuthTestURL, `{"X-Tenant":"acme","x-region":"eu"}`)
	code, created, raw := createWorkspaceMcpServerViaAPI(t, map[string]any{"name": "oauth-fixed-headers", "config": json.RawMessage(entry)}, nil)
	if code != http.StatusCreated {
		t.Fatalf("create with fixed headers: %d %s", code, raw)
	}
	w, got := getWorkspaceMcpServerConfigForTest(t, created.ID, nil)
	if w.Code != http.StatusOK || !sameJSONForTest(t, got.Config, []byte(entry)) {
		t.Fatalf("read back: %d, config = %s, want %s", w.Code, got.Config, entry)
	}

	for _, header := range []string{"Authorization", "authorization"} {
		code, _, raw = createWorkspaceMcpServerViaAPI(t, map[string]any{
			"name":   "oauth-auth-header-" + strings.ToLower(header[:1]),
			"config": json.RawMessage(oauthEntryWithHeaders(mcpOAuthTestURL, `{"`+header+`":"Bearer sk-static-key"}`)),
		}, nil)
		if code != http.StatusBadRequest || !strings.Contains(raw, "Authorization is set by OAuth") || strings.Contains(raw, "sk-static-key") {
			t.Fatalf("workspace entry with %s: %d %s", header, code, raw)
		}
	}

	agentID, ownerID, _ := privateAgentTestFixture(t)
	cleanupMCPOAuth(t, agentID)
	updateConfig := func(config string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		testHandler.UpdateAgent(w, withURLParam(newRequestAs(ownerID, http.MethodPut, "/api/agents/"+agentID,
			map[string]any{"mcp_config": json.RawMessage(config)}), "id", agentID))
		return w
	}
	if w := updateConfig(`{"mcpServers":{"gateway":` + oauthEntryWithHeaders(mcpOAuthTestURL, `{"X-Tenant":"acme"}`) + `}}`); w.Code != http.StatusOK {
		t.Fatalf("agent entry with fixed headers: %d %s", w.Code, w.Body.String())
	}
	if w := updateConfig(`{"mcpServers":{"gateway":` + oauthEntryWithHeaders(mcpOAuthTestURL, `{"Authorization":"Bearer x"}`) + `}}`); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "Authorization is set by OAuth") {
		t.Fatalf("agent entry with Authorization: %d %s", w.Code, w.Body.String())
	}
}

// Without the proxy the claim mounts the entry with its fixed headers and the
// token side by side. A plain entry's headers, Authorization included, go out
// exactly as saved.
func TestClaimSendsFixedHeadersWithTheToken(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuth(t, true)
	plain := `{"url":"https://own.example","headers":{"Authorization":"Bearer static-plain","X-Plain":"1"}}`
	runtimeID, agentID, _ := mcpOAuthClaimFixture(t, "mcp-oauth-claim-fixed-headers", `{"mcpServers":{`+
		`"own":`+plain+`,`+
		`"gateway":`+oauthEntryWithHeaders("https://mcp.example.com/gateway", `{"X-Tenant":"acme","x-region":"eu"}`)+`}}`)
	connectForTest(t, store, mcpoauth.AgentRef(agentID, "gateway"), "https://mcp.example.com/gateway", testUserID, "claim-token-fixed")

	agent := claimTaskAgentForTest(t, runtimeID)
	servers := decodeServers(t, agent.McpConfig)
	entry, _ := servers["gateway"].(map[string]any)
	want := map[string]any{"Authorization": "Bearer claim-token-fixed", "X-Tenant": "acme", "x-region": "eu"}
	if !reflect.DeepEqual(entry["headers"], want) || entry["auth"] != nil || len(agent.MCPOAuthNotices) != 0 {
		t.Fatalf("gateway entry = %v, notices = %v; want headers %v", entry, agent.MCPOAuthNotices, want)
	}
	ownJSON, err := json.Marshal(servers["own"])
	if err != nil {
		t.Fatal(err)
	}
	if !sameJSONForTest(t, ownJSON, []byte(plain)) {
		t.Fatalf("own entry = %s, want it unchanged: %s", ownJSON, plain)
	}
}

// A proxying daemon that can send fixed headers gets a workspace entry's
// fixed headers in the proxy list, still with no token anywhere in the claim.
func TestClaimForAProxyingDaemonCarriesFixedHeaders(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuth(t, true)
	url := "https://mcp.example.com/fixed-proxy"
	serverID := createWorkspaceMcpServerForTest(t, "fixed-proxy", oauthEntryWithHeaders(url, `{"X-Tenant":"acme"}`))
	ref := mcpoauth.WorkspaceRef(serverID)
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `DELETE FROM mcp_oauth_connection WHERE server_ref = $1`, ref)
	})
	runtimeID, agentID, _ := mcpOAuthClaimFixture(t, "mcp-oauth-claim-fixed-proxy", "")
	bindForTest(t, agentID, serverID)
	connectForTest(t, store, ref, url, testUserID, "claim-token-fixed-proxy")

	agent := claimTaskAgentForTest(t, runtimeID, protocol.DaemonCapabilityMCPOAuthProxyV1, protocol.DaemonCapabilityMCPOAuthProxyHeadersV1)
	if strings.Contains(string(agent.McpConfig), "claim-token-fixed-proxy") {
		t.Fatalf("mcp_config carries a token: %s", agent.McpConfig)
	}
	want := []MCPOAuthProxyServer{{Name: "fixed-proxy", ServerID: mcpoauth.ProxyHandle(ref, url), URL: url, Headers: map[string]string{"X-Tenant": "acme"}}}
	if !reflect.DeepEqual(agent.MCPOAuthProxy, want) {
		t.Fatalf("proxy = %+v, want %+v", agent.MCPOAuthProxy, want)
	}
}

// A proxying daemon from before fixed headers would call the server without
// them: an entry with fixed headers is not mounted for it, and the notice asks
// for a daemon update. An entry without fixed headers is proxied as before.
func TestClaimForAnOlderProxyingDaemonWithholdsFixedHeaderEntries(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuth(t, true)
	runtimeID, agentID, _ := mcpOAuthClaimFixture(t, "mcp-oauth-claim-old-proxy", `{"mcpServers":{`+
		`"tenant":`+oauthEntryWithHeaders("https://mcp.example.com/tenant", `{"X-Tenant":"acme"}`)+`,`+
		`"gateway":`+oauthEntry("https://mcp.example.com/gateway")+`}}`)
	connectForTest(t, store, mcpoauth.AgentRef(agentID, "tenant"), "https://mcp.example.com/tenant", testUserID, "claim-token-old-tenant")
	connectForTest(t, store, mcpoauth.AgentRef(agentID, "gateway"), "https://mcp.example.com/gateway", testUserID, "claim-token-old-gateway")

	agent := claimTaskAgentForTest(t, runtimeID, protocol.DaemonCapabilityMCPOAuthProxyV1)
	if len(agent.MCPOAuthProxy) != 1 || agent.MCPOAuthProxy[0].Name != "gateway" || agent.MCPOAuthProxy[0].Headers != nil {
		t.Fatalf("proxy = %+v, want only gateway", agent.MCPOAuthProxy)
	}
	if len(agent.MCPOAuthNotices) != 1 || !strings.Contains(agent.MCPOAuthNotices[0], `"tenant" was not mounted`) ||
		!strings.Contains(agent.MCPOAuthNotices[0], "Update the Multica daemon") {
		t.Fatalf("notices = %v", agent.MCPOAuthNotices)
	}
	// Still withheld from the runtime's own config, as every OAuth name is.
	if strings.Join(agent.MCPOAuthNames, ",") != "gateway,tenant" || strings.Contains(string(agent.McpConfig), "acme") {
		t.Fatalf("names = %v, mcp_config = %s", agent.MCPOAuthNames, agent.McpConfig)
	}
}

// The token's header wins over a fixed one of the same name in any letter
// case. ParseEntry refuses such an entry; this holds even so.
func TestMCPOAuthRequestHeaders(t *testing.T) {
	got := mcpOAuthRequestHeaders(
		map[string]string{"X-Tenant": "acme", "authorization": "Bearer fixed"},
		map[string]string{"Authorization": "Bearer token"},
	)
	want := map[string]string{"X-Tenant": "acme", "Authorization": "Bearer token"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("headers = %v, want %v", got, want)
	}
	if got := mcpOAuthRequestHeaders(nil, map[string]string{"Authorization": "Bearer token"}); !reflect.DeepEqual(got, map[string]string{"Authorization": "Bearer token"}) {
		t.Fatalf("no fixed headers: %v", got)
	}
}
