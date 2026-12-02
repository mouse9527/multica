// Added by the mouse9527/multica fork: workspace chat iteration thresholds (M-425).
//
// UpdateWorkspace's hook for the threshold settings: settings that name a
// threshold outside the accepted range are refused before they are saved.

package handler

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/chatiterate"
)

// forkValidateChatIterateSettings checks the chat iteration thresholds in the
// settings an UpdateWorkspace call is about to save. The stored settings are
// read only when a value fails, so an invalid value saved before this check
// existed can be echoed back unchanged with the workspace's other settings.
func (h *Handler) forkValidateChatIterateSettings(ctx context.Context, workspaceID pgtype.UUID, settings []byte) error {
	err := chatiterate.ValidateSettings(settings, nil)
	if err == nil {
		return nil
	}
	ws, loadErr := h.Queries.GetWorkspace(ctx, workspaceID)
	if loadErr != nil {
		return err
	}
	return chatiterate.ValidateSettings(settings, ws.Settings)
}
