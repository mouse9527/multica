// Added by the mouse9527/multica fork: sign in to an MCP server from a chat (M-1070).

package daemon

import (
	"encoding/json"
	"errors"

	"github.com/multica-ai/multica/server/internal/mcpsignin"
)

// buildMCPSignInBlock tells the run which OAuth MCP servers it is missing
// until the agent's owner signs in. The transcript notice (M-230) is for the
// person reading the run; the agent itself saw only an empty tool list.
func buildMCPSignInBlock(task Task) string {
	if task.Agent == nil {
		return ""
	}
	surface := mcpsignin.SurfaceOther
	if task.ChatSessionID != "" {
		surface = mcpsignin.SurfaceChat
		if task.ChatChannelType != "" {
			surface = mcpsignin.SurfaceChannel
		}
	}
	return mcpsignin.PromptBlock(task.Agent.ID, task.Agent.MCPOAuthSignIn, surface)
}

// isMCPOAuthSignInError reports whether the server refused a credential
// because the agent's owner has to sign in (ResolveMCPOAuthCredential's codes),
// as opposed to one it could not get right now.
func isMCPOAuthSignInError(err error) bool {
	var reqErr *requestError
	if !errors.As(err, &reqErr) {
		return false
	}
	var body struct {
		Code string `json:"code"`
	}
	if json.Unmarshal([]byte(reqErr.Body), &body) != nil {
		return false
	}
	return body.Code == "mcp_oauth_needs_reconnect" || body.Code == "mcp_oauth_not_connected"
}
