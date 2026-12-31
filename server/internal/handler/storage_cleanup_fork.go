// Added by the mouse9527/multica fork: storage cleanup also reads the fork's
// own tables before it calls an attachment unused.

package handler

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// forkReferencedAttachmentsQuery is upstream's ListReferencedAttachments over
// the fork's tables: a decision card, a note on one, or a configuration
// Evolution can roll back to may be the only place that mentions a file, and
// the cleanup deletes for good.
//
// It is not a sqlc query because sqlc cannot see these tables: their
// migrations create them inside DO blocks. The tables are small, so most have
// no index that leads with workspace_id.
//
// Each source is one line of the same form as upstream's, which
// TestStorageCleanupCoversEveryContentColumn reads: a new content column of a
// fork table must be added here or excluded there.
const forkReferencedAttachmentsQuery = `-- name: ForkReferencedAttachments
WITH body AS (
  SELECT concat_ws(' ', router_owner_todo.title, router_owner_todo.why, router_owner_todo.options, router_owner_todo.recommendation, router_owner_todo.not_covered, router_owner_todo.scope, router_owner_todo.withdrawn_reason) AS content FROM router_owner_todo WHERE router_owner_todo.workspace_id = $1
  UNION ALL SELECT concat_ws(' ', router_owner_todo_detail.owner_words) FROM router_owner_todo_detail WHERE router_owner_todo_detail.workspace_id = $1
  UNION ALL SELECT concat_ws(' ', router_owner_todo_note.note) FROM router_owner_todo_note WHERE router_owner_todo_note.workspace_id = $1
  UNION ALL SELECT concat_ws(' ', router_owner_todo_view.content, router_owner_todo_view.cards) FROM router_owner_todo_view WHERE router_owner_todo_view.workspace_id = $1
  UNION ALL SELECT concat_ws(' ', router_subscription.state) FROM router_subscription WHERE router_subscription.workspace_id = $1
  UNION ALL SELECT concat_ws(' ', router_subscription_exclusion.reason) FROM router_subscription_exclusion WHERE router_subscription_exclusion.workspace_id = $1
  UNION ALL SELECT concat_ws(' ', router_hold.item, router_hold.decision_note) FROM router_hold WHERE router_hold.workspace_id = $1
  UNION ALL SELECT concat_ws(' ', owner_notice.body, owner_notice.refs) FROM owner_notice WHERE owner_notice.workspace_id = $1
  UNION ALL SELECT concat_ws(' ', evolution_proposal.change_before, evolution_proposal.change_after, evolution_proposal.base_value, evolution_proposal.proposed_value) FROM evolution_proposal WHERE evolution_proposal.workspace_id = $1
  UNION ALL SELECT concat_ws(' ', evolution_config_version.before_snapshot, evolution_config_version.after_snapshot) FROM evolution_config_version WHERE evolution_config_version.workspace_id = $1
), mentioned AS (
  SELECT DISTINCT lower(m.match[1])::uuid AS id
  FROM body
  CROSS JOIN LATERAL regexp_matches(body.content, '[0-9a-f]{8}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{12}', 'gi') AS m(match)
)
SELECT mentioned.id FROM mentioned
WHERE mentioned.id IN (SELECT unnest($2::uuid[]))`

// forkReferencedAttachments adds to used the ids the fork's tables mention.
// An error means unknown, and the caller must keep every file.
func (h *Handler) forkReferencedAttachments(ctx context.Context, workspaceID pgtype.UUID, ids []pgtype.UUID, used map[pgtype.UUID]bool) error {
	rows, err := h.DB.Query(ctx, forkReferencedAttachmentsQuery, workspaceID, ids)
	if err != nil {
		return err
	}
	referenced, err := pgx.CollectRows(rows, pgx.RowTo[pgtype.UUID])
	if err != nil {
		return err
	}
	for _, id := range referenced {
		used[id] = true
	}
	return nil
}
