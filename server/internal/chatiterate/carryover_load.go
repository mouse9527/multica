// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).

package chatiterate

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// CarryoverFor returns the carryover message that opened a chat, or "" for a
// chat that was not iterated from another one. A run that starts without a
// provider session to resume reads it first: the new chat's history lives in
// that message, not in any session.
func CarryoverFor(ctx context.Context, q Querier, chatSessionID pgtype.UUID) (string, error) {
	var content string
	err := q.QueryRow(ctx, `
		SELECT content FROM chat_message
		WHERE chat_session_id = $1 AND role = 'assistant' AND message_kind = $2
		ORDER BY created_at DESC, id DESC
		LIMIT 1`, chatSessionID, KindCarryover).Scan(&content)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("load chat carryover: %w", err)
	}
	return content, nil
}

// WithCarryover puts the carryover ahead of a run's input.
func WithCarryover(carryover, input string) string {
	switch {
	case carryover == "":
		return input
	case input == "":
		return carryover
	default:
		return carryover + "\n\n---\n\n" + input
	}
}
