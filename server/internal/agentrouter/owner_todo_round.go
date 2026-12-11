// Added by the mouse9527/multica fork: the owner's choices made close together on the to-do bar reach the agent in one message (M-794).

package agentrouter

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// A round is the owner's choices on a chat's cards that reach the agent in
// one decision message, so the agent starts one turn on them instead of one
// per choice. The first choice made while none of the chat's choices can be
// undone starts a round; every choice made while that one can still be
// undone (OwnerTodoUndoWindow from the first) joins it. Every choice of a
// round can be undone until the round's window ends, ten seconds after the
// first, settles then, and goes out then in one message. A choice undone
// meanwhile is open again and stays out; one made after the window starts the
// next round. A round of one choice is the hand-over of a single choice as
// before.
//
// Each choice keeps its own decided_at, the time it was made, which an undo
// names; the start of its round is kept apart, in router_owner_todo_round
// (migration 9034), with the decided_at it belongs to. Every check of the
// undo window (undo, ack, the agent's settling view, undo_left_ms, the
// hand-over) reads the round's start (ownerTodoRoundOf*). A choice without
// a row there (made before rounds, or by a server without them) is a round
// of its own that started at its decided_at, so its window is what it was.

// ownerTodoRoundOf* is the start of the round of the choice t, or r, holds.
const (
	ownerTodoRoundOfT = `COALESCE((SELECT ro.round_at FROM router_owner_todo_round ro WHERE ro.todo_id = t.id AND ro.decided_at = t.decided_at), t.decided_at)`
	ownerTodoRoundOfR = `COALESCE((SELECT ro.round_at FROM router_owner_todo_round ro WHERE ro.todo_id = r.id AND ro.decided_at = r.decided_at), r.decided_at)`
)

// joinOwnerTodoRound records, in tx, the round of the choice the owner makes
// now on card id of chat, and returns its decided_at: the chat's round whose
// choices can still be undone, or a new round starting with this choice when
// there is none. Callers hold lockOwnerTodoRounds, so two choices made at once
// never start two rounds, and then write the choice with this decided_at in
// the same transaction.
func joinOwnerTodoRound(ctx context.Context, tx pgx.Tx, chat OwnerTodoChat, id string) (time.Time, error) {
	var at time.Time
	err := tx.QueryRow(ctx, `
		INSERT INTO router_owner_todo_round (todo_id, workspace_id, decided_at, round_at)
		SELECT $3::uuid, $1::uuid, c.at, COALESCE(c.open, c.at)
		FROM (
			SELECT clock_timestamp() AS at, (
				SELECT min(`+ownerTodoRoundOfR+`) FROM router_owner_todo r
				WHERE r.workspace_id = $1::uuid AND r.chat_session_id = $2::uuid AND r.id <> $3::uuid
				  AND r.status = 'decided' AND `+ownerTodoRoundOfR+` > clock_timestamp() - `+ownerTodoUndoInterval+`
				  AND NOT EXISTS (SELECT 1 FROM router_owner_todo_detail rd WHERE rd.todo_id = r.id AND rd.owner_words IS NOT NULL)
			) AS open
		) c
		ON CONFLICT (todo_id) DO UPDATE SET decided_at = EXCLUDED.decided_at, round_at = EXCLUDED.round_at, created_at = now()
		RETURNING decided_at`,
		chat.WorkspaceID, chat.ChatSessionID, id).Scan(&at)
	return at, err
}

// lockOwnerTodoRounds serializes, per chat, the choices that join or start a
// round with the reads of a round to hand over, until tx ends: a choice
// joins a round only while it is still open, and a hand-over reads the round
// only once it closed, so it never misses a choice that joined.
func lockOwnerTodoRounds(ctx context.Context, tx pgx.Tx, chatSessionID string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('router_owner_todo_round:' || $1::text, 0))`, chatSessionID)
	return err
}

// OwnerTodoHandOverRound returns the choices of chat's round of the choice
// decided at decidedAt on card id, to hand over in one message, as their
// cards were written, each taken the way SettleOwnerTodoDecision takes one,
// with the round's start; or how long to wait while the database clock still
// has the round open. Callers settled that choice first, so the round's
// window has ended; nothing is returned once the card holds another choice.
//
// The round's choices are those made on the chat's cards in that round that
// are not acknowledged, not recorded by the agent, and not handed over yet:
// the card holds no mark, or the claim of a hand-over into this chat that may
// have stopped before its message (the card's own
// OwnerTodoHandOverSubmission, as ClaimOwnerTodoHandOver writes it), and no
// chat of the card's agent and owner holds a decision message for it. A
// choice of an earlier or later round, even one due as well (a sweep after a
// restart), goes in its own round's message.
func (s *Store) OwnerTodoHandOverRound(ctx context.Context, chat OwnerTodoChat, id string, decidedAt time.Time) ([]OwnerTodo, time.Time, time.Duration, error) {
	tx, err := s.Tx.Begin(ctx)
	if err != nil {
		return nil, time.Time{}, 0, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := lockOwnerTodoRounds(ctx, tx, chat.ChatSessionID); err != nil {
		return nil, time.Time{}, 0, err
	}
	var roundAt time.Time
	err = tx.QueryRow(ctx, `
		SELECT `+ownerTodoRoundOfT+` FROM router_owner_todo t
		WHERE t.workspace_id = $1::uuid AND t.chat_session_id = $2::uuid AND t.id = $3::uuid AND t.decided_at = $4`,
		chat.WorkspaceID, chat.ChatSessionID, id, decidedAt).Scan(&roundAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, time.Time{}, 0, nil
	}
	if err != nil {
		return nil, time.Time{}, 0, err
	}
	rows, err := tx.Query(ctx, `
		SELECT t.id::text, t.decided_at, COALESCE(od.owner_message_id::text, '')
		FROM router_owner_todo t
		LEFT JOIN router_owner_todo_detail od ON od.todo_id = t.id
		WHERE t.workspace_id = $1::uuid AND t.chat_session_id = $2::uuid AND t.status = 'decided' AND `+ownerTodoRoundOfT+` = $3
		  AND od.owner_words IS NULL
		  AND NOT EXISTS (
			SELECT 1 FROM chat_session prior
			JOIN chat_message m ON m.chat_session_id = prior.id
			WHERE prior.creator_id = t.owner_user_id AND prior.workspace_id = t.workspace_id AND prior.agent_id = t.agent_id
			  AND m.role = 'user' AND m.created_at >= t.decided_at
			  AND left(m.content, length($4::text)) = $4::text AND strpos(m.content, '(to-do ' || t.id::text || ', revision ') > 0)
		ORDER BY t.created_at, t.id`,
		chat.WorkspaceID, chat.ChatSessionID, roundAt, OwnerTodoDecisionMessagePrefix)
	if err != nil {
		return nil, time.Time{}, 0, err
	}
	type choice struct {
		id string
		at time.Time
	}
	var due []choice
	for rows.Next() {
		var c choice
		var mark string
		if err := rows.Scan(&c.id, &c.at, &mark); err != nil {
			rows.Close()
			return nil, time.Time{}, 0, err
		}
		if mark == "" || mark == OwnerTodoHandOverSubmission(c.id, chat.ChatSessionID, c.at) {
			due = append(due, c)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, time.Time{}, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, time.Time{}, 0, err
	}
	out := make([]OwnerTodo, 0, len(due))
	for _, c := range due {
		// Taken one by one as a single choice is: an undo that was running
		// on the card either committed first, and the card is no longer this
		// choice, or is refused (SettleOwnerTodoDecision).
		t, rest, err := s.SettleOwnerTodoDecision(ctx, chat, c.id, c.at)
		switch {
		case errors.Is(err, ErrTodoUndoClosed):
			continue
		case err != nil:
			return nil, time.Time{}, 0, err
		case rest > 0:
			// The database clock says the round is still open: the caller
			// waits and reads it again.
			return nil, time.Time{}, rest, nil
		}
		out = append(out, t)
	}
	return out, roundAt, 0, nil
}

// OwnerTodoHandOverRoundSubmission is the submission id the decision message
// for the round started at roundAt goes under into chat chatSessionID. It
// names the round, not the choices a hand-over happened to claim, so every
// hand-over of the round (the timers of its choices, the sweep, other
// servers, one that found a card already marked by another) lets one message
// through the chat's submission receipt.
func OwnerTodoHandOverRoundSubmission(chatSessionID string, roundAt time.Time) string {
	return uuid.NewSHA1(ownerTodoHandOverNamespace, []byte("round/"+chatSessionID+"/"+strconv.FormatInt(roundAt.UnixMicro(), 10))).String()
}

// OwnerTodoHandOverRestSubmission is the submission id for the cards todoIDs
// of a round that the message sent under submission does not hold: a
// hand-over that claimed them after another hand-over's message for the
// round went out sends them under it. It names the cards, in any order, so
// hand-overs left with the same cards share one message.
func OwnerTodoHandOverRestSubmission(submission string, todoIDs []string) string {
	ids := slices.Clone(todoIDs)
	slices.Sort(ids)
	return uuid.NewSHA1(ownerTodoHandOverNamespace, []byte("rest/"+submission+"/"+strings.Join(ids, ","))).String()
}
