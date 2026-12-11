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
// decided_at carries both the choice and its round, with no new column:
//
//   - A round starts on a 10 ms boundary: the first choice's decided_at is
//     now() rounded down to it.
//   - A choice made q whole milliseconds (0 to 9999) after the round started
//     is decided at start + q ms + floor(q/10) µs. It stays within a
//     millisecond of when the owner chose, and its last four microsecond
//     digits, (q mod 10)·1000 + floor(q/10), give q back, hence the start
//     (OwnerTodoRoundAt, and ownerTodoRoundOf* in SQL).
//
// So each choice keeps its own decided_at, which an undo names, also for a
// card undone and chosen again (ownerTodoChoiceAt), while every check of the undo window (undo, ack, the agent's
// settling view, undo_left_ms, the hand-over) reads the round's start.
// A choice decided before rounds reads as a round of its own, starting up to
// 10 s before it: a choice still in its window when rounds come in may settle
// that much sooner.

// ownerTodoRoundCode* are the last four microsecond digits of a decided_at.
const (
	ownerTodoRoundCodeT = `((extract(epoch FROM t.decided_at) * 1000000)::bigint % 10000)`
	ownerTodoRoundCodeR = `((extract(epoch FROM r.decided_at) * 1000000)::bigint % 10000)`
	ownerTodoRoundCode3 = `((extract(epoch FROM $3::timestamptz) * 1000000)::bigint % 10000)`
)

// ownerTodoRoundOf* is the start of the round of a decided_at: of t's, r's,
// or of parameter $3.
const (
	ownerTodoRoundOfT = `(t.decided_at - (((` + ownerTodoRoundCodeT + ` % 1000) * 10 + ` + ownerTodoRoundCodeT + ` / 1000) * 1000 + ` +
		ownerTodoRoundCodeT + ` % 1000)::float8 * interval '1 microsecond')`
	ownerTodoRoundOfR = `(r.decided_at - (((` + ownerTodoRoundCodeR + ` % 1000) * 10 + ` + ownerTodoRoundCodeR + ` / 1000) * 1000 + ` +
		ownerTodoRoundCodeR + ` % 1000)::float8 * interval '1 microsecond')`
	ownerTodoRoundOf3 = `($3::timestamptz - (((` + ownerTodoRoundCode3 + ` % 1000) * 10 + ` + ownerTodoRoundCode3 + ` / 1000) * 1000 + ` +
		ownerTodoRoundCode3 + ` % 1000)::float8 * interval '1 microsecond')`
)

// ownerTodoChoiceAt is the decided_at of a choice the owner makes now on card
// cur ($4) of chat ($1, $2): in the chat's round whose choices can still be
// undone, or in a new round starting now when there is none. Callers hold
// lockOwnerTodoRounds, so two choices made at once never start two rounds.
//
// It is later than cur.updated_at, which an undo leaves at or after the
// decided_at it took back (UndoOwnerTodoDecision), so a choice undone and made
// again gets a decided_at of its own however soon after: a late undo of the
// first never takes the second. Only a card undone and chosen again within
// the last millisecond of a round's window could share it.
const ownerTodoChoiceAt = `(
	SELECT c.s + (c.q * 1000 + c.q / 10)::float8 * interval '1 microsecond'
	FROM (
		SELECT o.s, LEAST(9999, GREATEST(0,
			floor(extract(epoch FROM clock_timestamp() - o.s) * 1000),
			floor(extract(epoch FROM cur.updated_at - o.s) * 1000) + 1))::bigint AS q
		FROM (
			SELECT COALESCE((
				SELECT min(` + ownerTodoRoundOfR + `) FROM router_owner_todo r
				WHERE r.workspace_id = $1::uuid AND r.chat_session_id = $2::uuid AND r.id <> $4::uuid
				  AND r.status = 'decided' AND ` + ownerTodoRoundOfR + ` > clock_timestamp() - ` + ownerTodoUndoInterval + `
				  AND NOT EXISTS (SELECT 1 FROM router_owner_todo_detail rd WHERE rd.todo_id = r.id AND rd.owner_words IS NOT NULL)
			), now() - ((extract(epoch FROM now()) * 1000000)::bigint % 10000)::float8 * interval '1 microsecond') AS s
		) o
	) c
)`

// OwnerTodoRoundAt is the start of the round of a choice decided at
// decidedAt: what ownerTodoRoundOf* reads in SQL.
func OwnerTodoRoundAt(decidedAt time.Time) time.Time {
	m := decidedAt.UnixMicro() % 10000
	q := (m%1000)*10 + m/1000
	return decidedAt.Add(-time.Duration(q*1000+m%1000) * time.Microsecond)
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
// decided at decidedAt to hand over in one message, as their cards were
// written, each taken the way SettleOwnerTodoDecision takes one, or how long
// to wait while the database clock still has the round open. Callers settled
// one choice of the round first, so the round's window has ended.
//
// The round's choices are those made on the chat's cards in that round
// (OwnerTodoRoundAt) that are not acknowledged, not recorded by the agent, and not handed over yet:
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
		SELECT t.id::text, t.decided_at, COALESCE(od.owner_message_id::text, '')
		FROM router_owner_todo t
		LEFT JOIN router_owner_todo_detail od ON od.todo_id = t.id
		WHERE t.workspace_id = $1::uuid AND t.chat_session_id = $2::uuid AND t.status = 'decided' AND `+ownerTodoRoundOfT+` = `+ownerTodoRoundOf3+`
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
			return nil, 0, err
		}
		if mark == "" || mark == OwnerTodoHandOverSubmission(c.id, chat.ChatSessionID, c.at) {
			due = append(due, c)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, 0, err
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
