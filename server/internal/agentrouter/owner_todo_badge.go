// Added by the mouse9527/multica fork: open owner to-do cards keep a chat's badge lit (M-733).

package agentrouter

import "context"

// OpenOwnerTodoCounts returns, for each of the chats that has open items in
// its book, how many are open. Chats with none are absent. Decided items
// waiting for the agent's ack, acked and withdrawn ones are not counted:
// only an item still waiting for the owner's choice keeps the chat's badge.
//
// It reads the book whatever the scope; the caller decides whether the
// counts apply (OwnerTodoBadgeApplies).
func OpenOwnerTodoCounts(ctx context.Context, q Querier, workspaceID string, chatSessionIDs []string) (map[string]int, error) {
	out := map[string]int{}
	if len(chatSessionIDs) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `
		SELECT chat_session_id::text, count(*)::int
		FROM router_owner_todo
		WHERE workspace_id = $1::uuid AND chat_session_id = ANY($2::uuid[]) AND status = 'open'
		GROUP BY chat_session_id`,
		workspaceID, chatSessionIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// OwnerTodoBadgeApplies reports whether open items light the chat badge:
// only on the book's rules (owner_todo_all), where every open item is a
// decision the owner has not made and replies no longer list them. With
// owner_todo_all off every chat, the pilot's included, keeps the badge it
// had before. Under owner_todo_all a chat with an open item always has the
// book (ChatHasOwnerTodoBook keeps it while items are open), so the scope
// alone settles it and no per-chat check is needed.
func OwnerTodoBadgeApplies(scope OwnerTodoScope) bool { return scope.All }
