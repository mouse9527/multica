// Added by the mouse9527/multica fork: list the tools of an MCP server for the MCP pages (M-1096).

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/internal/mcpoauth"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/remotemcp"
)

// Why an entry's tools cannot be listed. The page has a text for each and a
// general one for a code it does not know.
const (
	// The server is a command on the runtime's machine.
	mcpToolsLocalServer = "local_server"
	// Remote, but not Streamable HTTP.
	mcpToolsUnsupportedTransport = "unsupported_transport"
	mcpToolsInvalidConfig        = "invalid_config"
	// Not a public HTTPS address (or, for OAuth, one the operator allowed).
	mcpToolsAddressNotAllowed = "address_not_allowed"
	// OAuth: the caller has not signed in, or has to again.
	mcpToolsNotConnected   = "not_connected"
	mcpToolsNeedsReconnect = "needs_reconnect"
	// OAuth, an agent's own entry: only its owner can sign in to it.
	mcpToolsOwnerOnly = "owner_only"
	// OAuth is off or not configured here, or no current token could be had.
	mcpToolsSignInUnavailable = "sign_in_unavailable"
	// The server answered 401 or 403: to an entry without OAuth, and to the
	// caller's sign-in.
	mcpToolsUnauthorized  = "unauthorized"
	mcpToolsSignInRefused = "sign_in_refused"
	// No connection, no answer in time, or a server error.
	mcpToolsUnreachable = "unreachable"
	mcpToolsTooLarge    = "too_large"
	// The server answered with something other than a tool list.
	mcpToolsBadResponse = "bad_response"
)

// mcpToolsBudget bounds one listing as a whole, a token refresh included.
// Session bounds each request; without this a slow server could take that long
// for every page. A variable for tests.
var mcpToolsBudget = remotemcp.CallTimeout

type mcpToolsResponse struct {
	// Tools is empty when there is a problem, and when the server has none.
	Tools []remotemcp.ServerTool `json:"tools"`
	// Problem is one of the codes above; absent when the tools were listed.
	Problem string `json:"problem,omitempty"`
	// OwnSignIn: listed with the caller's own OAuth connection. Another
	// person's may see other tools.
	OwnSignIn bool `json:"own_sign_in,omitempty"`
}

func mcpToolsFailure(problem string) mcpToolsResponse {
	return mcpToolsResponse{Tools: []remotemcp.ServerTool{}, Problem: problem}
}

// ListWorkspaceMcpServerTools (GET /api/workspaces/{id}/mcp-servers/{serverId}/tools)
// lists the tools of a workspace library entry. Any member may: each can give
// the entry to an agent of theirs and use it. An entry with fixed headers is
// asked with those, an OAuth entry with the caller's own connection.
func (h *Handler) ListWorkspaceMcpServerTools(w http.ResponseWriter, r *http.Request) {
	workspaceID := workspaceIDFromURL(r, "id")
	workspaceUUID, ok := parseUUIDOrBadRequest(w, workspaceID, "workspace id")
	if !ok {
		return
	}
	if _, ok := h.workspaceMember(w, r, workspaceID); !ok {
		return
	}
	if actorType, _ := h.resolveActor(r, requestUserID(r), workspaceID); actsAsAgent(r, actorType) {
		writeError(w, http.StatusForbidden, humanActorOnlyMessage)
		return
	}
	serverUUID, ok := parseUUIDOrBadRequest(w, chi.URLParam(r, "serverId"), "server id")
	if !ok {
		return
	}
	server, err := h.Queries.GetWorkspaceMcpServer(r.Context(), db.GetWorkspaceMcpServerParams{ID: serverUUID, WorkspaceID: workspaceUUID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "MCP server not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to read the MCP server")
		return
	}
	entry, err := h.workspaceMcpServerEntry(server)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to read the MCP server")
		return
	}
	h.writeMCPTools(w, r, server.Name, entry, uuidToString(workspaceUUID), mcpoauth.WorkspaceRef(uuidToString(server.ID)))
}

// ListAgentMcpTools (GET /api/agents/{id}/mcp-tools?name=<entry name>) lists the
// tools of an entry of the agent's own mcp_config, for whoever may read that
// config. An OAuth entry can only be signed in to by the agent's owner, so only
// the owner gets its tools. The workspace entries bound to the agent have the
// route above.
func (h *Handler) ListAgentMcpTools(w http.ResponseWriter, r *http.Request) {
	agent, ok := h.requireAgentMcpWriter(w, r)
	if !ok {
		return
	}
	// Being allowed to change the config is not enough: a workspace can hide
	// it from everyone, as GET /api/agents/{id} does.
	workspace, err := h.Queries.GetWorkspace(r.Context(), agent.WorkspaceID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load the workspace")
		return
	}
	if workspaceAlwaysRedactSecrets(workspace.Settings) {
		writeError(w, http.StatusForbidden, "this workspace hides agents' MCP configurations")
		return
	}
	config, err := h.agentMcpConfig(agent)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load the agent's MCP configuration")
		return
	}
	name := r.URL.Query().Get("name")
	_, servers, _ := mcpServersOf(config)
	entry, ok := servers[name]
	if !ok {
		writeError(w, http.StatusNotFound, "MCP server not found")
		return
	}
	if mcpoauth.IsOAuthEntry(entry) {
		if !mcpoauth.ValidEntryName(name) {
			writeMCPToolsJSON(w, mcpToolsFailure(mcpToolsInvalidConfig))
			return
		}
		if !agent.OwnerID.Valid || uuidToString(agent.OwnerID) != requestUserID(r) {
			writeMCPToolsJSON(w, mcpToolsFailure(mcpToolsOwnerOnly))
			return
		}
	}
	h.writeMCPTools(w, r, name, entry, uuidToString(agent.WorkspaceID), mcpoauth.AgentRef(uuidToString(agent.ID), name))
}

func writeMCPToolsJSON(w http.ResponseWriter, resp mcpToolsResponse) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, resp)
}

// writeMCPTools answers with the entry's tools, or with why there are none. ref
// identifies the entry; its text is ours, so it can be logged, unlike what the
// server or the network said. name is what the page calls the entry.
func (h *Handler) writeMCPTools(w http.ResponseWriter, r *http.Request, name string, entry json.RawMessage, workspaceID, ref string) {
	ctx, cancel := context.WithTimeout(r.Context(), mcpToolsBudget)
	defer cancel()
	var resp mcpToolsResponse
	if mcpoauth.IsOAuthEntry(entry) {
		resp = h.oauthMCPTools(ctx, name, entry, workspaceID, ref, requestUserID(r))
	} else {
		resp = plainMCPTools(ctx, name, entry)
	}
	if resp.Problem != "" {
		slog.Info("mcp tools not listed", "server_ref", ref, "problem", resp.Problem)
	}
	writeMCPToolsJSON(w, resp)
}

// plainMCPTools lists the tools of an entry without OAuth, with the headers it
// is configured with. Private addresses are refused: the operator's allowed
// origins are for OAuth entries.
func plainMCPTools(ctx context.Context, name string, raw json.RawMessage) mcpToolsResponse {
	switch mcpTransportOf(raw) {
	case "http":
	case "stdio":
		return mcpToolsFailure(mcpToolsLocalServer)
	default:
		return mcpToolsFailure(mcpToolsUnsupportedTransport)
	}
	var entry struct {
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	}
	if json.Unmarshal(raw, &entry) != nil || strings.TrimSpace(entry.URL) == "" {
		return mcpToolsFailure(mcpToolsInvalidConfig)
	}
	headers := http.Header{}
	for header, value := range entry.Headers {
		// The connection sets the rest of the reserved ones itself.
		if reserved, ok := mcpoauth.ReservedFixedHeader(header); ok && reserved != "Authorization" {
			continue
		}
		headers.Set(header, value)
	}
	tools, err := remotemcp.ServerTools(ctx, name, entry.URL, headers)
	if err != nil {
		return mcpToolsFailure(mcpToolsProblem(err))
	}
	return mcpToolsResponse{Tools: tools}
}

// oauthMCPTools lists the tools of an OAuth entry with userID's own connection
// to it, and no one else's. A refusal by the server says nothing certain about
// the connection, which the user's agents may be using: it is reported, and the
// connection stays as it is (see also mcpoauth.TokenSource.ViewCredential).
func (h *Handler) oauthMCPTools(ctx context.Context, name string, raw json.RawMessage, workspaceID, ref, userID string) mcpToolsResponse {
	if !featureflags.MCPOAuthV1Enabled(ctx, h.FeatureFlags) {
		return mcpToolsFailure(mcpToolsSignInUnavailable)
	}
	entry, err := mcpoauth.ParseEntry(raw)
	if err != nil {
		return mcpToolsFailure(mcpToolsInvalidConfig)
	}
	box, err := mcpOAuthBox()
	if err != nil {
		return mcpToolsFailure(mcpToolsSignInUnavailable)
	}
	store, err := mcpoauth.NewStore(mcpOAuthDatabase{h.DB, h.TxStarter}, box)
	if err != nil {
		return mcpToolsFailure(mcpToolsSignInUnavailable)
	}
	source := mcpoauth.NewTokenSource(store, mcpoauth.Refresh, slog.Default())
	source.Track = h.mcpOAuthKeepAliveEnabled(ctx)
	target := mcpoauth.NewTarget(workspaceID, ref, entry)

	credential, err := source.ViewCredential(ctx, target, userID)
	if err != nil {
		return mcpToolsFailure(mcpToolsSignInProblem(err))
	}
	tools, err := mcpoauth.ServerTools(ctx, name, entry, credential)
	if err != nil {
		problem := mcpToolsProblem(err)
		if problem == mcpToolsUnauthorized {
			problem = mcpToolsSignInRefused
		}
		return mcpToolsFailure(problem)
	}
	return mcpToolsResponse{Tools: tools, OwnSignIn: true}
}

func mcpToolsSignInProblem(err error) string {
	switch {
	case errors.Is(err, mcpoauth.ErrNotConnected):
		return mcpToolsNotConnected
	case errors.Is(err, mcpoauth.ErrNeedsReconnect):
		return mcpToolsNeedsReconnect
	default:
		return mcpToolsSignInUnavailable
	}
}

// mcpToolsProblem is the code for an error of remotemcp.ServerTools. The error
// itself can quote the server, so nothing of it goes any further.
func mcpToolsProblem(err error) string {
	status := 0
	var refused *remotemcp.StatusError
	if errors.As(err, &refused) {
		status = refused.Code
	}
	var network net.Error
	switch {
	case errors.Is(err, remotemcp.ErrEndpointNotAllowed):
		return mcpToolsAddressNotAllowed
	case errors.Is(err, remotemcp.ErrResponseTooLarge):
		return mcpToolsTooLarge
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return mcpToolsUnauthorized
	// net.Error covers a failed lookup or connection, a refused redirect and a
	// deadline.
	case status >= http.StatusInternalServerError, errors.As(err, &network), errors.Is(err, io.ErrUnexpectedEOF):
		return mcpToolsUnreachable
	default:
		return mcpToolsBadResponse
	}
}
