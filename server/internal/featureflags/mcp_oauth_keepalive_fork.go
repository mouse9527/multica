// Added by the mouse9527/multica fork: background refresh of idle OAuth MCP connections (M-1063).

package featureflags

import (
	"context"

	"github.com/multica-ai/multica/server/pkg/featureflag"
)

// MCPOAuthKeepAliveV1 gates the background refresh of idle OAuth MCP
// connections (FF_MCP_OAUTH_KEEPALIVE_V1): the refresh loop, what it records
// about token lifetimes and failed refreshes, and the idle limit setting. Off
// by default; off means a connection is refreshed only when a task uses it.
// It needs mcp_oauth_v1.
const MCPOAuthKeepAliveV1 = "mcp_oauth_keepalive_v1"

func MCPOAuthKeepAliveV1Enabled(ctx context.Context, flags *featureflag.Service) bool {
	return MCPOAuthV1Enabled(ctx, flags) && flags.IsEnabled(ctx, MCPOAuthKeepAliveV1, false)
}
