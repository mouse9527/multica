// Added by the mouse9527/multica fork: list the tools of an MCP server for the MCP pages (M-1096).

package mcpoauth

import (
	"context"
	"net/http"

	"github.com/multica-ai/multica/server/pkg/remotemcp"
)

// ServerTools lists the tools of an OAuth entry's MCP server with credential.
// The request carries what a run's does: the entry's fixed headers and the
// token. Like this package's other calls, it may go to an origin the operator
// allowed (AllowedOriginsEnv).
func ServerTools(ctx context.Context, entry Entry, credential Credential) ([]remotemcp.ServerTool, error) {
	headers := http.Header{}
	for name, value := range entry.Headers {
		headers.Set(name, value)
	}
	for name, value := range credential.Headers() {
		headers.Set(name, value)
	}
	return remotemcp.ServerTools(withAllowedOrigins(ctx), entry.URL, headers)
}
