// Added by the mouse9527/multica fork: sign in to an MCP server from a chat (M-1070).

package daemon

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/mcpsignin"
)

// The claim's field reaches the prompt of every kind of run, and a run whose
// servers all work gets the prompt it got before.
func TestPromptNamesMCPServersThatNeedSigningIn(t *testing.T) {
	t.Parallel()
	var agent AgentData
	if err := json.Unmarshal([]byte(`{"id":"agent-1","mcp_oauth_sign_in":[{"name":"gateway","state":"needs_reconnect"}]}`), &agent); err != nil {
		t.Fatal(err)
	}
	const link = "(mention://mcp/agent-1/gateway)"
	for name, tc := range map[string]struct {
		task Task
		want string
		link bool
	}{
		"issue":        {Task{IssueID: "issue-1"}, "say in words what you could not do", true},
		"comment":      {Task{IssueID: "issue-1", TriggerCommentID: "c-1", TriggerCommentContent: "hi"}, "say in words what you could not do", true},
		"chat":         {Task{ChatSessionID: "chat-1", ChatMessage: "hi"}, "this chat shows it as a line with a sign-in button", true},
		"channel chat": {Task{ChatSessionID: "chat-1", ChatMessage: "hi", ChatChannelType: "slack"}, "Settings, MCP servers", false},
	} {
		tc.task.Agent = &AgentData{ID: "agent-1"}
		if before := BuildPrompt(tc.task, "claude"); strings.Contains(before, "need signing in") || strings.Contains(before, "mention://mcp/") {
			t.Errorf("%s: prompt without a server to sign in to mentions one:\n%s", name, before)
		}
		tc.task.Agent = &agent
		got := BuildPrompt(tc.task, "claude")
		if !strings.Contains(got, tc.want) || strings.Contains(got, link) != tc.link {
			t.Errorf("%s: prompt = %s", name, got)
		}
	}
}

func TestIsMCPOAuthSignInError(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]bool{
		`{"code":"mcp_oauth_needs_reconnect","error":"x"}`: true,
		`{"code":"mcp_oauth_not_connected","error":"x"}`:   true,
		`{"code":"mcp_oauth_unavailable","error":"x"}`:     false,
		`bad gateway`: false,
	} {
		if got := isMCPOAuthSignInError(&requestError{StatusCode: http.StatusConflict, Body: body}); got != want {
			t.Errorf("%s = %v, want %v", body, got, want)
		}
	}
	if isMCPOAuthSignInError(errors.New("mcp_oauth_needs_reconnect")) {
		t.Error("an error that is not the server's answer counts")
	}
}

// A sign-in lost during the run reaches the agent as such; a token that could
// not be had right now stays a plain "unavailable".
func TestMCPOAuthProxyTellsTheAgentToAskForASignIn(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		body   string
		signIn bool
	}{
		"revoked":     {`{"code":"mcp_oauth_needs_reconnect","error":"x"}`, true},
		"unavailable": {`{"code":"mcp_oauth_unavailable","error":"x"}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			upstream := newUpstreamMCP(t, "never", nil)
			fetcher := &countingFetcher{tokens: []string{"t"}, ttl: time.Hour, err: &requestError{StatusCode: http.StatusConflict, Body: tc.body}}
			url, _ := startTestProxy(t, upstream, fetcher.fetch)
			resp := postMCP(t, url, `{}`, nil)
			defer resp.Body.Close()
			raw, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			got := string(raw)
			if resp.StatusCode != http.StatusBadGateway {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			if strings.Contains(got, "mention://mcp/") != tc.signIn || strings.Contains(got, "is unavailable") == tc.signIn {
				t.Fatalf("body = %s", got)
			}
			if tc.signIn && !strings.Contains(got, mcpsignin.ToolError("", "gateway")) {
				t.Fatalf("body = %s", got)
			}
		})
	}
}
