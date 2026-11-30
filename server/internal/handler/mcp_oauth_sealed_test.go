// Added by the mouse9527/multica fork: OAuth MCP over sealed agent settings (M-343).

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/agentsecret"
	"github.com/multica-ai/multica/server/internal/mcpoauth"
)

// With agent settings sealed, the plaintext mcp_config column is NULL. Saving
// the agent's MCP config keeps the connections of the entries it kept and
// drops the rest, and the agent's OAuth list still shows its own entries.
func TestMCPOAuthFollowsSealedAgentConfig(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuth(t, true)
	enableAgentSecretsForTest(t, 0x5a)
	ctx := context.Background()
	connected := func(ref, userID string) bool {
		t.Helper()
		_, err := store.GetConnectionStatus(ctx, testWorkspaceID, ref, userID)
		return err == nil
	}

	agentID, ownerID, _ := privateAgentTestFixture(t)
	cleanupMCPOAuth(t, agentID)
	update := func(config string) {
		t.Helper()
		w := httptest.NewRecorder()
		testHandler.UpdateAgent(w, withURLParam(newRequestAs(ownerID, http.MethodPut, "/api/agents/"+agentID,
			map[string]any{"mcp_config": json.RawMessage(config)}), "id", agentID))
		if w.Code != http.StatusOK {
			t.Fatalf("UpdateAgent: %d %s", w.Code, w.Body.String())
		}
	}

	update(`{"mcpServers":{"keep":` + oauthEntry(mcpOAuthTestURL) + `,"drop":` + oauthEntry(mcpOAuthTestURL) + `}}`)
	if stored := readStoredAgentSecretColumns(t, agentID); stored.mcp != nil || stored.mcpSealed == nil {
		t.Fatalf("mcp_config stored as %s (sealed=%v); want only the sealed column", stored.mcp, stored.mcpSealed != nil)
	}
	keepRef, dropRef := mcpoauth.AgentRef(agentID, "keep"), mcpoauth.AgentRef(agentID, "drop")
	connectForTest(t, store, keepRef, mcpOAuthTestURL, ownerID, "sealed-keep-token")
	connectForTest(t, store, dropRef, mcpOAuthTestURL, ownerID, "sealed-drop-token")

	update(`{"mcpServers":{"keep":` + oauthEntry(mcpOAuthTestURL) + `,"renamed":` + oauthEntry(mcpOAuthTestURL) + `}}`)
	if !connected(keepRef, ownerID) || connected(dropRef, ownerID) {
		t.Fatalf("after the update: keep connected = %v, drop connected = %v", connected(keepRef, ownerID), connected(dropRef, ownerID))
	}

	var listed mcpOAuthListResponse
	mcpOAuthCall(t, ownerID, "GET", "/api/agents/"+agentID+"/mcp-oauth", nil).Want(http.StatusOK).JSON(&listed)
	var names []string
	for _, server := range listed.Servers {
		if server.Source != mcpOAuthSourceAgent {
			t.Fatalf("%s: source = %q, want the agent's own entry", server.Name, server.Source)
		}
		names = append(names, server.Name)
	}
	if strings.Join(names, ",") != "keep,renamed" {
		t.Fatalf("listed = %v, want keep and renamed", names)
	}
	if c := listed.Servers[0].Connection; c == nil || c.Status != mcpoauth.StatusConnected {
		t.Fatalf("keep: connection = %+v", c)
	}
}

// A sealed workspace library entry is listed, and replacing its client still
// takes the grants made with the old one out of use.
func TestMCPOAuthFollowsSealedWorkspaceEntry(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuth(t, true)
	enableAgentSecretsForTest(t, 0x5b)
	ctx := context.Background()

	code, created, raw := createWorkspaceMcpServerViaAPI(t, map[string]any{
		"name":   "sealed-oauth-gw",
		"config": json.RawMessage(preregisteredOAuthEntry("https://sealed.example.com/mcp", "client-a", "https://auth.example.com")),
	}, nil)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, raw)
	}
	ref := mcpoauth.WorkspaceRef(created.ID)
	cleanupMCPOAuthClient(t, ref)
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `DELETE FROM mcp_oauth_connection WHERE server_ref = $1`, ref)
	})
	var plain, sealed []byte
	if err := testPool.QueryRow(ctx, `SELECT config, config_sealed FROM workspace_mcp_server WHERE id = $1`, created.ID).Scan(&plain, &sealed); err != nil {
		t.Fatal(err)
	}
	if plain != nil || sealed == nil {
		t.Fatalf("config stored as %s (sealed=%v); want only the sealed column", plain, sealed != nil)
	}

	var listed workspaceMCPOAuthListResponse
	mcpOAuthCall(t, testUserID, "GET", "/api/workspaces/"+testWorkspaceID+"/mcp-oauth", nil).Want(http.StatusOK).JSON(&listed)
	found := false
	for _, server := range listed.Servers {
		found = found || server.ServerID == created.ID
	}
	if !found {
		t.Fatalf("the sealed entry is not listed: %+v", listed.Servers)
	}

	connectForTest(t, store, ref, "https://sealed.example.com/mcp", testUserID, "sealed-ws-token")
	req := newRequest(http.MethodPut, "/api/workspaces/"+testWorkspaceID+"/mcp-servers/"+created.ID,
		map[string]any{"config": json.RawMessage(preregisteredOAuthEntry("https://sealed.example.com/mcp", "client-b", "https://auth.example.com"))})
	w := httptest.NewRecorder()
	testHandler.UpdateWorkspaceMcpServer(w, withURLParams(req, "id", testWorkspaceID, "serverId", created.ID))
	if w.Code != http.StatusOK {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	status, err := store.GetConnectionStatus(ctx, testWorkspaceID, ref, testUserID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Status != mcpoauth.StatusNeedsReconnect {
		t.Fatalf("after replacing the client: %s, want %s", status.Status, mcpoauth.StatusNeedsReconnect)
	}
}

// A claim mounts the agent's own connected OAuth entry when its mcp_config is
// sealed.
func TestClaimMountsMCPOAuthEntryOfSealedAgentConfig(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuth(t, true)
	codec := enableAgentSecretsForTest(t, 0x5c)
	ctx := context.Background()
	config := `{"mcpServers":{"gateway":` + oauthEntry("https://mcp.example.com/sealed") + `}}`
	runtimeID, agentID, _ := mcpOAuthClaimFixture(t, "mcp-oauth-claim-sealed", "")
	sealed, err := codec.Seal(agentsecret.FieldAgentMcpConfig, workspaceUUIDForAgent(t, agentID), []byte(config))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := testPool.Exec(ctx, `UPDATE agent SET mcp_config = NULL, mcp_config_sealed = $1 WHERE id = $2`, sealed, agentID); err != nil {
		t.Fatal(err)
	}
	connectForTest(t, store, mcpoauth.AgentRef(agentID, "gateway"), "https://mcp.example.com/sealed", testUserID, "claim-token-sealed")

	agent := claimTaskAgentForTest(t, runtimeID)
	servers := decodeServers(t, agent.McpConfig)
	entry, _ := servers["gateway"].(map[string]any)
	headers, _ := entry["headers"].(map[string]any)
	if len(servers) != 1 || headers["Authorization"] != "Bearer claim-token-sealed" {
		t.Fatalf("servers = %v, notices = %v; want gateway mounted with the owner's token", serverNames(servers), agent.MCPOAuthNotices)
	}
}
