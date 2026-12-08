// Added by the mouse9527/multica fork (M-644): fork data in account deletion.

package handler

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/mcpoauth"
	"github.com/multica-ai/multica/server/internal/passwordauth"
)

// forkDeleteAccountData removes the fork's per-user secrets of a deleted
// account in every workspace: its password and its MCP OAuth connections.
// The "user" row stays as a tombstone, and these tables have no foreign keys,
// so nothing else removes them. It runs in the personal_data step of the
// account deletion cleanup and is safe to repeat.
func (h *Handler) forkDeleteAccountData(ctx context.Context, userID pgtype.UUID) error {
	if err := passwordauth.DeleteAccountData(ctx, h.DB, userID); err != nil {
		return err
	}
	if err := mcpoauth.DeleteAccountData(ctx, h.DB, userID); err != nil {
		return fmt.Errorf("mcp oauth: %w", err)
	}
	return nil
}
