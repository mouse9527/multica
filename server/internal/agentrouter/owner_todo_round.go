// Added by the mouse9527/multica fork: the owner's choices made close together on the to-do bar reach the agent in one message (M-794).

package agentrouter

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// A round is the owner's choices on a chat's cards that reach the agent in
// one decision message, so the agent starts one turn on them instead of one
// per choice. The first choice made while none of the chat's choices can be
// undone starts a round; every choice made while that one can still be
// undone (OwnerTodoUndoWindow from the first) joins it and takes the round's
// start as its decided_at. So every choice of a round can be undone until
// the round's window ends, ten seconds after the first, settles then, and
// goes out then in one message. A choice undone meanwhile is open again and
// stays out; one made after the window starts the next round. A round of
// one choice is the hand-over of a single choice as before.
//
// decided_at is what binds a round: no new column, and every check of the
// undo window (undo, ack, the agent's settling view, the hand-over) reads the
// round's window from it unchanged.

// ownerTodoRoundStart is the decided_at of a choice the owner makes now on
// card $4 of chat ($1, $2): the start of the chat's round whose choices can
// still be undone, or now() when there is none. Callers hold
// lockOwnerTodoRounds, so two choices made at once never start two rounds.
const ownerTodoRoundStart = `COALESCE((
	SELECT min(r.decided_at) FROM router_owner_todo r
	WHERE r.workspace_id = $1::uuid AND r.chat_session_id = $2::uuid AND r.id <> $4::uuid
	  AND r.status = 'decided' AND r.decided_at > clock_timestamp() - ` + ownerTodoUndoInterval + `
	  AND NOT EXISTS (SELECT 1 FROM router_owner_todo_detail rd WHERE rd.todo_id = r.id AND rd.owner_words IS NOT NULL)
), now())`

// lockOwnerTodoRounds serializes, per chat, the choices that join or start a
// round with the reads of a round to hand over, until tx ends: a choice
// joins a round only while it is still open, and a hand-over reads the round
// only once it closed, so it never misses a choice that joined.
func lockOwnerTodoRounds(ctx context.Context, tx pgx.Tx, chatSessionID string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('router_owner_todo_round:' || $1::text, 0))`, chatSessionID)
	return err
}

// OwnerTodoHandOverRound returns the choices of chat's round started at
// decidedAt to hand over in one message, as their cards were written, each
// taken the way SettleOwnerTodoDecision takes one, or how long to wait while
// the database clock still has the round open. Callers settled one choice of
// the round first, so the round's window has ended.
//
// The round's choices are those made on the chat's cards at decidedAt that
// are not acknowledged, not recorded by the agent, and not handed over yet:
// the card holds no mark, or the claim of a hand-over into this chat that may
// have stopped before its message (the card's own
// OwnerTodoHandOverSubmission, as ClaimOwnerTodoHandOver writes it), and no
// chat of the card's agent and owner holds a decision message for it. A
// choice of an earlier or later round, even one due as well (a sweep after a
// restart), goes in its own round's message.
func (s *Store) OwnerTodoHandOverRound(ctx context.Context, chat OwnerTodoChat, decidedAt time.Time) ([]OwnerTodo, time.Duration, error) {
	tx, err := s.Tx.Begin(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := lockOwnerTodoRounds(ctx, tx, chat.ChatSessionID); err != nil {
		return nil, 0, err
	}
	rows, err := tx.Query(ctx, `
		SELECT t.id::text, COALESCE(od.owner_message_id::text, '')
		FROM router_owner_todo t
		LEFT JOIN router_owner_todo_detail od ON od.todo_id = t.id
		WHERE t.workspace_id = $1::uuid AND t.chat_session_id = $2::uuid AND t.status = 'decided' AND t.decided_at = $3
		  AND od.owner_words IS NULL
		  AND NOT EXISTS (
			SELECT 1 FROM chat_session prior
			JOIN chat_message m ON m.chat_session_id = prior.id
			WHERE prior.creator_id = t.owner_user_id AND prior.workspace_id = t.workspace_id AND prior.agent_id = t.agent_id
			  AND m.role = 'user' AND m.created_at >= t.decided_at
			  AND left(m.content, length($4::text)) = $4::text AND strpos(m.content, '(to-do ' || t.id::text || ', revision ') > 0)
		ORDER BY t.created_at, t.id`,
		chat.WorkspaceID, chat.ChatSessionID, decidedAt, OwnerTodoDecisionMessagePrefix)
	if err != nil {
		return nil, 0, err
	}
	var ids []string
	for rows.Next() {
		var id, mark string
		if err := rows.Scan(&id, &mark); err != nil {
			rows.Close()
			return nil, 0, err
		}
		if mark == "" || mark == OwnerTodoHandOverSubmission(id, chat.ChatSessionID, decidedAt) {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, 0, err
	}
	out := make([]OwnerTodo, 0, len(ids))
	for _, id := range ids {
		// Taken one by one as a single choice is: an undo that was running
		// on the card either committed first, and the card is no longer this
		// choice, or is refused (SettleOwnerTodoDecision).
		t, rest, err := s.SettleOwnerTodoDecision(ctx, chat, id, decidedAt)
		switch {
		case errors.Is(err, ErrTodoUndoClosed):
			continue
		case err != nil:
			return nil, 0, err
		case rest > 0:
			// The database clock says the round is still open: the caller
			// waits and reads it again.
			return nil, rest, nil
		}
		out = append(out, t)
	}
	return out, 0, nil
}

// OwnerTodoHandOverRoundSubmission is the submission id the decision message
// for the round started at decidedAt goes under into chat chatSessionID. It
// names the round, not the choices a hand-over happened to claim, so every
// hand-over of the round (the timers of its choices, the sweep, other
// servers, one that found a card already marked by another) lets one message
// through the chat's submission receipt.
func OwnerTodoHandOverRoundSubmission(chatSessionID string, decidedAt time.Time) string {
	return uuid.NewSHA1(ownerTodoHandOverNamespace, []byte("round/"+chatSessionID+"/"+strconv.FormatInt(decidedAt.UnixMicro(), 10))).String()
}
