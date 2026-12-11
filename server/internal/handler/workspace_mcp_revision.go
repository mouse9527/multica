// Added by the mouse9527/multica fork: compare-and-swap updates of workspace MCP entries (M-820).

package handler

import (
	"context"
	"errors"
	"time"

	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// errWorkspaceMcpServerChanged: the entry was written after the revision an
// update was based on, so the update would overwrite that write.
var errWorkspaceMcpServerChanged = errors.New("the MCP server was changed since it was read; read it again and retry")

// workspaceMcpServerRevision identifies one stored version of an entry. Every
// write of a row sets updated_at, so a changed revision means it was written.
// Opaque to clients: GetWorkspaceMcpServerConfig returns it, an update passes
// it back as base_revision.
func workspaceMcpServerRevision(server db.WorkspaceMcpServer) string {
	if !server.UpdatedAt.Valid {
		return ""
	}
	return server.UpdatedAt.Time.UTC().Format(time.RFC3339Nano)
}

// updateWorkspaceMcpServer writes params. With a base revision it writes only
// if the entry is still at that revision, checked and written under the row
// lock in one transaction, and returns errWorkspaceMcpServerChanged otherwise:
// a read-edit-write client (the CLI's header-only update) cannot silently
// overwrite another admin's change made in between. Without one it is the
// plain update, as upstream.
func (h *Handler) updateWorkspaceMcpServer(ctx context.Context, params db.UpdateWorkspaceMcpServerParams, baseRevision string) (db.WorkspaceMcpServer, error) {
	if baseRevision == "" {
		return h.Queries.UpdateWorkspaceMcpServer(ctx, params)
	}
	tx, err := h.TxStarter.Begin(ctx)
	if err != nil {
		return db.WorkspaceMcpServer{}, err
	}
	defer tx.Rollback(ctx)
	qtx := h.Queries.WithTx(tx)
	if _, err := qtx.LockWorkspaceMcpServerForUpdate(ctx, db.LockWorkspaceMcpServerForUpdateParams{
		ID:          params.ID,
		WorkspaceID: params.WorkspaceID,
	}); err != nil {
		return db.WorkspaceMcpServer{}, err
	}
	current, err := qtx.GetWorkspaceMcpServer(ctx, db.GetWorkspaceMcpServerParams{
		ID:          params.ID,
		WorkspaceID: params.WorkspaceID,
	})
	if err != nil {
		return db.WorkspaceMcpServer{}, err
	}
	if workspaceMcpServerRevision(current) != baseRevision {
		return db.WorkspaceMcpServer{}, errWorkspaceMcpServerChanged
	}
	server, err := qtx.UpdateWorkspaceMcpServer(ctx, params)
	if err != nil {
		return db.WorkspaceMcpServer{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return db.WorkspaceMcpServer{}, err
	}
	return server, nil
}
