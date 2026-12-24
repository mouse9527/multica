// Added by the mouse9527/multica fork: list the tools of an MCP server for the MCP pages (M-1096).

package remotemcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
)

// maxListedTools bounds how many tools one ServerTools answer has. Session's
// page and response limits apply first; this one is about what a page can show.
const maxListedTools = 1000

// ErrEndpointNotAllowed: the endpoint fails ValidatePublicHTTPSEndpoint, so
// nothing was sent to it.
var ErrEndpointNotAllowed = errors.New("remote MCP endpoint is not an allowed address")

// ServerTool is what a person is shown about a tool. Both fields are the
// server's own text.
type ServerTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// ServerTools returns the tools the server at rawEndpoint lists, in its order.
// It sends initialize, notifications/initialized and tools/list, and never
// calls a tool. The endpoint rules and limits are OpenSession's and ListTools';
// more than maxListedTools tools, or more than MaxResponseBytes of names and
// descriptions, is ErrResponseTooLarge.
//
// Other errors can quote the server; they are for classifying, not for showing
// or logging.
func ServerTools(ctx context.Context, rawEndpoint string, headers http.Header) ([]ServerTool, error) {
	if _, err := ValidatePublicHTTPSEndpoint(ctx, rawEndpoint, nil, nil); err != nil {
		// A name that does not resolve says nothing about whether the address
		// is allowed.
		var lookup *net.DNSError
		if ctx.Err() != nil || errors.As(err, &lookup) {
			return nil, err
		}
		return nil, ErrEndpointNotAllowed
	}
	session, err := OpenSession(ctx, rawEndpoint, headers)
	if err != nil {
		return nil, err
	}
	defer session.client.CloseIdleConnections()
	listed, err := session.ListTools(ctx)
	if err != nil {
		return nil, err
	}
	tools := make([]ServerTool, 0, min(len(listed), maxListedTools))
	size := 0
	for _, raw := range listed {
		var tool ServerTool
		if err := json.Unmarshal(raw, &tool); err != nil {
			return nil, fmt.Errorf("decode tool: %w", err)
		}
		if strings.TrimSpace(tool.Name) == "" {
			continue
		}
		size += len(tool.Name) + len(tool.Description)
		if len(tools) == maxListedTools || size > MaxResponseBytes {
			return nil, ErrResponseTooLarge
		}
		tools = append(tools, tool)
	}
	return tools, nil
}
