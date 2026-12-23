// Added by the mouse9527/multica fork: sign in to an MCP server from a chat (M-1070).

package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/auth"
	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/internal/mcpoauth"
	"github.com/multica-ai/multica/server/internal/mcpsignin"
	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/pkg/featureflag"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

// The claim names the entries only a sign-in brings back, both the agent's own
// and a bound workspace entry, and no other entry that was left out.
func TestClaimNamesMCPServersThatNeedSigningIn(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuth(t, true)
	runtimeID, agentID, _ := mcpOAuthClaimFixture(t, "mcp-sign-in-claim", `{"mcpServers":{`+
		`"working":`+oauthEntry("https://mcp.example.com/working")+`,`+
		`"pending":`+oauthEntry("https://mcp.example.com/pending")+`,`+
		`"broken":{"url":"http://mcp.example.com/mcp","auth":{"type":"oauth"}}}}`)
	connectForTest(t, store, mcpoauth.AgentRef(agentID, "working"), "https://mcp.example.com/working", testUserID, "sign-in-token-a")
	sharedID, sharedRef := workspaceOAuthEntryForTest(t, "shared-sign-in", "https://shared.example.com/mcp")
	bindForTest(t, agentID, sharedID)
	connectForTest(t, store, sharedRef, "https://shared.example.com/mcp", testUserID, "sign-in-token-b")
	markNeedsReconnect(t, sharedRef)

	agent := claimTaskAgentForTest(t, runtimeID, protocol.DaemonCapabilityMCPOAuthProxyV1)
	want := []mcpsignin.Server{
		{Name: "pending", State: mcpsignin.StateNotConnected},
		{Name: "shared-sign-in", State: mcpsignin.StateNeedsReconnect},
	}
	if !reflect.DeepEqual(agent.MCPOAuthSignIn, want) {
		t.Fatalf("sign in = %+v, want %+v", agent.MCPOAuthSignIn, want)
	}
	raw, err := json.Marshal(agent.MCPOAuthSignIn)
	if err != nil {
		t.Fatal(err)
	}
	if text := string(raw); strings.Contains(text, "sign-in-token") || strings.Contains(text, "example.com") {
		t.Fatalf("the sign-in list carries a token or a URL: %s", text)
	}
}

// The chat's button reads the agent's list and connects by agent and name.
// What it shows follows the server: needing a sign-in, then connected.
func TestMCPSignInButtonFollowsTheServer(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuth(t, true)
	agentID, ownerID, memberID, sharedID := mcpOAuthAgentFixture(t)
	sharedRef := mcpoauth.WorkspaceRef(sharedID)
	connectForTest(t, store, sharedRef, "https://shared.example.com/mcp", ownerID, "button-token")
	markNeedsReconnect(t, sharedRef)
	base := "/api/agents/" + agentID + "/mcp-oauth"

	status := func() string {
		t.Helper()
		var listed mcpOAuthListResponse
		if err := json.Unmarshal(mcpOAuthCall(t, ownerID, "GET", base, nil).Want(http.StatusOK).Body.Bytes(), &listed); err != nil {
			t.Fatal(err)
		}
		for _, server := range listed.Servers {
			if server.Name == "shared-gw" && server.Connection != nil {
				return server.Connection.Status
			}
		}
		return ""
	}
	if got := status(); got != mcpoauth.StatusNeedsReconnect {
		t.Fatalf("status = %q, want needs_reconnect", got)
	}
	// Signed in anywhere else, the same read answers connected.
	connectForTest(t, store, sharedRef, "https://shared.example.com/mcp", ownerID, "button-token-2")
	if got := status(); got != mcpoauth.StatusConnected {
		t.Fatalf("status after signing in = %q, want connected", got)
	}

	// Someone who is not the owner is refused by the server, whatever the
	// button shows.
	mcpOAuthCall(t, memberID, "GET", base, nil).Want(http.StatusForbidden)
	mcpOAuthCall(t, memberID, "POST", base+"/shared-gw/connect", nil).Want(http.StatusForbidden)
}

// A link naming an entry the agent does not have, or an agent of another
// workspace, finds nothing to sign in to.
func TestMCPSignInLinkOutsideTheWorkspace(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withMCPOAuth(t, true)
	agentID, ownerID, _, _ := mcpOAuthAgentFixture(t)
	mcpOAuthCall(t, ownerID, "POST", "/api/agents/"+agentID+"/mcp-oauth/no-such-server/connect", nil).Want(http.StatusNotFound)

	// The owner, a member of another workspace too, asks for the agent there.
	ctx := context.Background()
	const otherSlug = "mcp-sign-in-other"
	var otherWorkspaceID string
	if err := testPool.QueryRow(ctx, `
		INSERT INTO workspace (name, slug, description, issue_prefix)
		VALUES ('MCP sign-in other', $1, '', 'MSO') RETURNING id`, otherSlug).Scan(&otherWorkspaceID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { testPool.Exec(context.Background(), testutil.DeleteWorkspaceBySlug, otherSlug) })
	if _, err := testPool.Exec(ctx, `INSERT INTO member (workspace_id, user_id, role) VALUES ($1, $2, 'owner')`, otherWorkspaceID, ownerID); err != nil {
		t.Fatal(err)
	}
	for _, call := range []struct{ method, path string }{
		{"GET", "/api/agents/" + agentID + "/mcp-oauth"},
		{"POST", "/api/agents/" + agentID + "/mcp-oauth/gateway/connect"},
	} {
		req := newRequestAs(ownerID, call.method, call.path, nil)
		req.Header.Set("Authorization", "Bearer "+mcpOAuthSession(t, ownerID, time.Hour, auth.JWTSecret()))
		req.Header.Set("X-Workspace-ID", otherWorkspaceID)
		testutil.Call(t, mcpOAuthRouter(), req).Want(http.StatusNotFound)
	}
}

// A connect starts only from an entry that still has the hosts its user
// confirmed, on the agent's and on the workspace's route: anything else is
// refused before an authorization is started.
func TestMCPOAuthConnectIsBoundToTheConfirmedHosts(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withMCPOAuth(t, true)
	agentID, ownerID, _, sharedID := mcpOAuthAgentFixture(t)
	// Non-public addresses, saved directly: a connect that passes the check
	// goes on to the flow, which refuses them with a code of its own.
	manual := `{"type":"http","url":"` + mcpOAuthTestURL + `","auth":{"type":"oauth","client_id":"pre-1","issuer":"https://auth.example.com",` +
		`"authorization_endpoint":"https://127.0.0.1:1/authorize","token_endpoint":"https://127.0.0.1:2/token"}}`
	setAgentMcpConfig(t, agentID, `{"mcpServers":{"gateway":`+manual+`,"discovered":`+oauthEntry("https://127.0.0.1:1/mcp")+`}}`)
	if _, err := testPool.Exec(context.Background(), `UPDATE workspace_mcp_server SET config = $1 WHERE id = $2`, []byte(manual), sharedID); err != nil {
		t.Fatal(err)
	}
	agentBase := "/api/agents/" + agentID + "/mcp-oauth/"
	workspaceConnect := "/api/workspaces/" + testWorkspaceID + "/mcp-oauth/" + sharedID + "/connect"
	hosts := func(authorization, token string) map[string]any {
		return map[string]any{"return_to": "/", "confirmed_hosts": map[string]string{"authorization": authorization, "token": token}}
	}

	for _, path := range []string{agentBase + "gateway/connect", workspaceConnect} {
		for name, body := range map[string]map[string]any{
			"none were shown":            hosts("", ""),
			"another authorization host": hosts("login.example.com", "127.0.0.1:2"),
			"another token host":         hosts("127.0.0.1:1", "api.example.com"),
		} {
			resp := mcpOAuthCall(t, ownerID, "POST", path, body).Want(http.StatusConflict)
			if !strings.Contains(resp.Body.String(), "mcp_oauth_hosts_changed") {
				t.Errorf("%s, %s: %s", path, name, resp.Body.String())
			}
		}
		for name, body := range map[string]map[string]any{
			"the confirmed hosts": hosts("127.0.0.1:1", "127.0.0.1:2"),
			"an older client":     {"return_to": "/"},
		} {
			resp := mcpOAuthCall(t, ownerID, "POST", path, body).Want(http.StatusBadRequest)
			if !strings.Contains(resp.Body.String(), "mcp_oauth_endpoint_not_allowed") {
				t.Errorf("%s, %s did not reach the flow: %s", path, name, resp.Body.String())
			}
		}
	}
	// Hosts were confirmed, and the entry has gone back to discovery since.
	mcpOAuthCall(t, ownerID, "POST", agentBase+"discovered/connect", hosts("127.0.0.1:1", "127.0.0.1:2")).Want(http.StatusConflict)

	var started int
	if err := testPool.QueryRow(context.Background(), `SELECT count(*) FROM mcp_oauth_state WHERE user_id = $1`, ownerID).Scan(&started); err != nil {
		t.Fatal(err)
	}
	if started != 0 {
		t.Fatalf("%d authorizations were started", started)
	}
}

// A Super Agent is told to pass on the link another run reported, and only
// while OAuth MCP is on.
func TestSuperAgentPassesOnMCPSignInLinks(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	ctx := context.Background()
	for _, on := range []bool{false, true} {
		t.Run(fmt.Sprintf("mcp_oauth_v1 %v", on), func(t *testing.T) {
			withRouterChatFlags(t, true)
			rc := newRouterChat(t, ctx)
			provider := featureflag.NewStaticProvider()
			for _, flag := range []string{featureflags.RouterV1, featureflags.RouterDispatch, featureflags.RouterChat} {
				provider.Set(flag, featureflag.Rule{Default: true})
			}
			provider.Set(featureflags.MCPOAuthV1, featureflag.Rule{Default: on})
			previous := testHandler.FeatureFlags
			testHandler.FeatureFlags = featureflag.NewService(provider)
			t.Cleanup(func() { testHandler.FeatureFlags = previous })

			sendDirectChat(t, ctx, rc.agentID, rc.sessionID, "anything new?")
			got := claimAndDecodeAgent(t, rc.runtimeID).Instructions
			if !strings.Contains(got, superAgentNoteMarker) {
				t.Fatalf("not a Super Agent turn:\n%s", got)
			}
			if strings.Contains(got, mcpsignin.RelayNote) != on {
				t.Fatalf("relay note present = %v, want %v:\n%s", !on, on, got)
			}
		})
	}
}
