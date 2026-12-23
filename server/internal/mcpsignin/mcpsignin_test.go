// Added by the mouse9527/multica fork: sign in to an MCP server from a chat (M-1070).

package mcpsignin

import (
	"strings"
	"testing"
)

const agentID = "11111111-2222-3333-4444-555555555555"

func TestLink(t *testing.T) {
	for _, tc := range []struct {
		server Server
		want   string
	}{
		{Server{"gateway", StateNeedsReconnect}, "[gateway needs signing in again](mention://mcp/" + agentID + "/gateway)"},
		{Server{"gateway", StateNotConnected}, "[gateway needs signing in](mention://mcp/" + agentID + "/gateway)"},
		// A name can neither end the label or the target nor add a path segment.
		{Server{"a](b)/c d", StateNeedsReconnect}, `[a\](b)/c d needs signing in again](mention://mcp/` + agentID + "/a%5D%28b%29%2Fc%20d)"},
	} {
		if got := Link(agentID, tc.server); got != tc.want {
			t.Errorf("Link(%+v) = %s, want %s", tc.server, got, tc.want)
		}
	}
}

func TestPromptBlock(t *testing.T) {
	servers := []Server{{"gateway", StateNeedsReconnect}, {"memory", StateNotConnected}}
	if got := PromptBlock(agentID, nil, SurfaceChat); got != "" {
		t.Fatalf("block without servers = %q", got)
	}
	for surface, want := range map[Surface]string{
		SurfaceChat:  "on a line of its own in your reply",
		SurfaceOther: "an agent that tells the owner in a chat can copy it",
	} {
		got := PromptBlock(agentID, servers, surface)
		for _, part := range []string{want, Link(agentID, servers[0]), Link(agentID, servers[1]), "nobody has signed in", "expired"} {
			if !strings.Contains(got, part) {
				t.Errorf("surface %d: block lacks %q:\n%s", surface, part, got)
			}
		}
	}
	channel := PromptBlock(agentID, servers, SurfaceChannel)
	if strings.Contains(channel, "mention://") || !strings.Contains(channel, `"gateway"`) || !strings.Contains(channel, "Settings, MCP servers") {
		t.Errorf("channel block = %s", channel)
	}
}
