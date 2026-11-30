// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).

package agentrouter

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// MoveChatAnchors rebinds every subscription bound to chat fromChatID to chat
// toChatID inside the caller's transaction, records one update per
// subscription, and returns the subscriptions it moved. It is how a Super
// Agent follows its conversation when the chat is iterated into a new one: the
// subscription keeps its scope, batching and state, and the next batch is
// written into the new chat.
//
// Each subscription row is locked FOR UPDATE before its binding changes, the
// lock dispatch reads the binding under (see Dispatcher.dispatchOne), so a batch
// already being dispatched finishes against the old chat before the move and
// none can start against it after. The caller guarantees that toChatID
// satisfies what setChatAnchor checks: an active chat with the same agent and
// creator as fromChatID, which already satisfied it.
func MoveChatAnchors(ctx context.Context, tx pgx.Tx, workspaceID, fromChatID, toChatID string, c Change) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT s.id::text
		FROM router_subscription s
		JOIN router_chat_anchor ca ON ca.subscription_id = s.id
		WHERE ca.workspace_id = $1::uuid AND ca.chat_session_id = $2::uuid
		ORDER BY s.id
		FOR UPDATE OF s`, workspaceID, fromChatID)
	if err != nil {
		return nil, fmt.Errorf("lock chat-bound subscriptions: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("lock chat-bound subscriptions: %w", err)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE router_chat_anchor SET chat_session_id = $3::uuid, updated_at = now()
		WHERE workspace_id = $1::uuid AND chat_session_id = $2::uuid AND subscription_id = ANY($4::uuid[])`,
		workspaceID, fromChatID, toChatID, ids); err != nil {
		return nil, fmt.Errorf("move chat anchors: %w", err)
	}
	for _, id := range ids {
		change := c
		change.Action = ChangeUpdate
		change.Detail = map[string]any{
			"anchor_chat_session_id":       toChatID,
			"previous_anchor_chat_session": fromChatID,
			"reason":                       "chat_iteration",
		}
		if err := recordChange(ctx, tx, workspaceID, id, change); err != nil {
			return nil, err
		}
	}
	subscriptionGeneration.Add(1)
	return ids, nil
}
