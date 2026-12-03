// Added by the mouse9527/multica fork: tell the owner in the new chat where it came from (M-492).

package chatiterate

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Origin is where a continued chat came from, for its owner: the head of the
// carryover that opened it, and whether the owner has written in it since.
// The web reads the head the way it reads the carryover in the message list
// (parseChatIterationCarryover), so a chat whose carryover is pages back in
// its history still tells the owner where it came from.
type Origin struct {
	CarryoverID pgtype.UUID
	// Head is the carryover up to its first section after the source: the
	// label, the line that says where the chat came from and why, and the
	// source section with the old chat and the turns that moved along.
	Head string
	// OwnerReplied reports whether the owner has sent a message in this chat
	// since it was created. Messages that moved along with the iteration were
	// sent before, in the old chat, and do not count.
	OwnerReplied bool
}

// maxOriginHeadBytes caps a head whose sections cannot be found.
const maxOriginHeadBytes = 4000

// OriginOf returns where a chat came from, and false for a chat that was not
// continued from another one.
func OriginOf(ctx context.Context, q Querier, chatSessionID pgtype.UUID) (Origin, bool, error) {
	var o Origin
	var content string
	err := q.QueryRow(ctx, `
		SELECT m.id, m.content,
		       EXISTS (
		           SELECT 1 FROM chat_message u
		           JOIN agent_task_queue t ON t.id = u.task_id
		           WHERE u.chat_session_id = cs.id AND u.role = 'user' AND u.message_kind = 'message'
		             AND t.created_at > cs.created_at)
		FROM chat_session cs
		JOIN chat_message m ON m.chat_session_id = cs.id AND m.role = 'assistant' AND m.message_kind = $2
		WHERE cs.id = $1
		ORDER BY m.created_at DESC, m.id DESC
		LIMIT 1`, chatSessionID, KindCarryover).Scan(&o.CarryoverID, &content, &o.OwnerReplied)
	if errors.Is(err, pgx.ErrNoRows) {
		return Origin{}, false, nil
	}
	if err != nil {
		return Origin{}, false, fmt.Errorf("load chat origin: %w", err)
	}
	o.Head = carryoverHead(content)
	return o, true, nil
}

// carryoverHead cuts a carryover after its source section ("## 来源"), so the
// recent conversation and open items, which can run to tens of kilobytes, are
// not sent along.
func carryoverHead(content string) string {
	if source := strings.Index(content, "\n## 来源\n"); source >= 0 {
		rest := content[source+1:]
		if next := strings.Index(rest, "\n## "); next >= 0 {
			return content[:source+1+next+1]
		}
		return content
	}
	return truncateBytes(content, maxOriginHeadBytes)
}
