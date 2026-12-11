// Added by the mouse9527/multica fork: read back a workspace MCP entry for editing (M-535).
// Modified for the mouse9527/multica fork: the entry's revision, for compare-and-swap updates (M-820).

package handler

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/multica-ai/multica/server/internal/logger"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// WorkspaceMcpServerConfigResponse is one library entry as saved, credentials
// included, so the settings dialog can open on the current values instead of
// a blank form. Only the human owners and admins who may already replace the
// entry can read it; the list and agent endpoints keep returning the
// non-secret summary.
type WorkspaceMcpServerConfigResponse struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Transport string          `json:"transport"`
	Config    json.RawMessage `json:"config"`
	// Revision is passed back as base_revision to update only this version.
	Revision string `json:"revision"`
}

// GetWorkspaceMcpServerConfig returns the saved entry of one library server.
// Same gate as the writes (requireWorkspaceMcpWriter): a workspace owner or
// admin acting as themselves, never an agent run.
func (h *Handler) GetWorkspaceMcpServerConfig(w http.ResponseWriter, r *http.Request) {
	workspaceID := workspaceIDFromURL(r, "id")
	idUUID, ok := parseUUIDOrBadRequest(w, workspaceID, "workspace id")
	if !ok {
		return
	}
	if !h.requireWorkspaceMcpWriter(w, r, workspaceID) {
		return
	}
	serverUUID, ok := parseUUIDOrBadRequest(w, chi.URLParam(r, "serverId"), "server id")
	if !ok {
		return
	}

	server, err := h.Queries.GetWorkspaceMcpServer(r.Context(), db.GetWorkspaceMcpServerParams{
		ID:          serverUUID,
		WorkspaceID: idUUID,
	})
	if err != nil {
		// Only a missing row is "not found": the dialog must never mistake a
		// failed read for an entry it can start over from blank.
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "MCP server not found")
			return
		}
		slog.Warn("read workspace mcp server failed", append(logger.RequestAttrs(r), "error", err, "workspace_id", workspaceID)...)
		writeError(w, http.StatusInternalServerError, "failed to read the MCP server")
		return
	}
	config, err := h.workspaceMcpServerEntry(server)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to read the MCP server")
		return
	}

	// Name only, as for the writes: the log must not become a copy of the entry.
	slog.Info("workspace mcp server config read", append(logger.RequestAttrs(r),
		"workspace_id", workspaceID, "server_id", uuidToString(server.ID), "name", server.Name)...)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, WorkspaceMcpServerConfigResponse{
		ID:        uuidToString(server.ID),
		Name:      server.Name,
		Transport: mcpTransportOf(config),
		Config:    config,
		Revision:  workspaceMcpServerRevision(server),
	})
}
