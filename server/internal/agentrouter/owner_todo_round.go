// Added by the mouse9527/multica fork: the owner's choices made close together on the to-do bar reach the agent in one message (M-794).

package agentrouter

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// A round is the owner's choices on a chat's cards that reach the agent in
// one decision message, so the agent starts one turn on them instead of one
// per choice. It starts with the oldest settled choice of the chat not handed
// over yet; every choice made within OwnerTodoUndoWindow of it joins. Each
// choice keeps its own undo window, so the round goes out once the last of
// its choices settled: at most 2 × OwnerTodoUndoWindow after the first. A
// choice undone meanwhile is open again and stays out; one made later starts
// the next round. A round of one choice is the hand-over of a single choice
// as before, under the same submission.

// ownerTodoRoundPending is one choice OwnerTodoHandOverRound read.
type ownerTodoRoundPending struct {
	id        string
	decidedAt time.Time
	// mark is the card's owner_message_id: "", a hand-over's claim, or the
	// message it was handed over in.
	mark string
	// left is how long the owner can still undo it; 0 once it settled.
	left time.Duration
}

// OwnerTodoHandOverRound returns the choices to hand over now in one message
// into chat, oldest first, each taken the way SettleOwnerTodoDecision takes
// one, or how long to wait while a choice of the round can still be undone.
// It returns neither when the chat has nothing to hand over.
//
// It reads the owner's choices on the chat's cards made within the last
// within that are not acknowledged, not recorded by the agent, and not handed
// over yet: the card holds no mark, or the claim of a hand-over into this
// chat that may have stopped before its message (the claim is the card's own
// OwnerTodoHandOverSubmission, as ClaimOwnerTodoHandOver writes it), and no
// chat of the card's agent and owner holds a decision message for it.
// Whatever they settle to, every hand-over of the same choices sends them
// under one submission (OwnerTodoHandOverRoundSubmission), so the timers of
// a round's choices, the sweep and other servers write the message once.
func (s *Store) OwnerTodoHandOverRound(ctx context.Context, chat OwnerTodoChat, within time.Duration) ([]OwnerTodo, time.Duration, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT t.id::text, t.decided_at, COALESCE(od.owner_message_id::text, ''),
		       CASE WHEN t.decided_at > clock_timestamp() - `+ownerTodoUndoInterval+`
		            THEN GREATEST(1, ceil(extract(epoch FROM t.decided_at + `+ownerTodoUndoInterval+` - clock_timestamp()) * 1000))::bigint
		            ELSE 0 END
		FROM router_owner_todo t
		LEFT JOIN router_owner_todo_detail od ON od.todo_id = t.id
		WHERE t.workspace_id = $1::uuid AND t.chat_session_id = $2::uuid AND t.status = 'decided'
		  AND od.owner_words IS NULL
		  AND t.decided_at > clock_timestamp() - make_interval(secs => $3::float8)
		  AND NOT EXISTS (
			SELECT 1 FROM chat_session prior
			JOIN chat_message m ON m.chat_session_id = prior.id
			WHERE prior.creator_id = t.owner_user_id AND prior.workspace_id = t.workspace_id AND prior.agent_id = t.agent_id
			  AND m.role = 'user' AND m.created_at >= t.decided_at
			  AND left(m.content, length($4::text)) = $4::text AND strpos(m.content, '(to-do ' || t.id::text || ', revision ') > 0)
		ORDER BY t.decided_at, t.id`,
		chat.WorkspaceID, chat.ChatSessionID, within.Seconds(), OwnerTodoDecisionMessagePrefix)
	if err != nil {
		return nil, 0, err
	}
	var read []ownerTodoRoundPending
	for rows.Next() {
		var p ownerTodoRoundPending
		var leftMs int64
		if err := rows.Scan(&p.id, &p.decidedAt, &p.mark, &leftMs); err != nil {
			rows.Close()
			return nil, 0, err
		}
		p.left = time.Duration(leftMs) * time.Millisecond
		read = append(read, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	due, wait := ownerTodoRound(chat.ChatSessionID, read)
	if wait > 0 || len(due) == 0 {
		return nil, wait, nil
	}
	out := make([]OwnerTodo, 0, len(due))
	for _, p := range due {
		// Taken one by one as a single choice is: an undo that was running
		// on the card either committed first, and the card is no longer this
		// choice, or is refused (SettleOwnerTodoDecision).
		t, rest, err := s.SettleOwnerTodoDecision(ctx, chat, p.id, p.decidedAt)
		switch {
		case errors.Is(err, ErrTodoUndoClosed):
			continue
		case err != nil:
			return nil, 0, err
		case rest > 0:
			return nil, rest, nil
		}
		out = append(out, t)
	}
	return out, 0, nil
}

// ownerTodoRound picks, from the choices read oldest first, the round to hand
// over into chat now, or how long to wait while one of its choices settles.
func ownerTodoRound(chatSessionID string, read []ownerTodoRoundPending) ([]ownerTodoRoundPending, time.Duration) {
	var due, settling []ownerTodoRoundPending
	for _, p := range read {
		switch {
		case p.left > 0:
			settling = append(settling, p)
		case p.mark == "" || p.mark == OwnerTodoHandOverSubmission(p.id, chatSessionID, p.decidedAt):
			due = append(due, p)
		}
	}
	if len(due) == 0 {
		return nil, 0
	}
	ends := due[0].decidedAt.Add(OwnerTodoUndoWindow)
	var wait time.Duration
	for _, p := range settling {
		if p.decidedAt.Before(ends) && p.left > wait {
			wait = p.left
		}
	}
	if wait > 0 {
		return nil, wait
	}
	return due, 0
}

// OwnerTodoHandOverRoundSubmission is the submission id the decision message
// for the choices of a round goes under into chat chatSessionID. For one
// choice it is that choice's own (OwnerTodoHandOverSubmission), as before
// rounds; for more it is derived from all of them, in any order, so every
// hand-over of the same choices lets one message through the chat's
// submission receipt.
func OwnerTodoHandOverRoundSubmission(chatSessionID string, todos []OwnerTodo) string {
	parts := make([]string, 0, len(todos))
	for _, t := range todos {
		var at int64
		if t.DecidedAt != nil {
			at = t.DecidedAt.UnixMicro()
		}
		parts = append(parts, t.ID+"/"+strconv.FormatInt(at, 10))
	}
	if len(todos) == 1 && todos[0].DecidedAt != nil {
		return OwnerTodoHandOverSubmission(todos[0].ID, chatSessionID, *todos[0].DecidedAt)
	}
	sort.Strings(parts)
	return uuid.NewSHA1(ownerTodoHandOverNamespace, []byte(chatSessionID+"/round/"+strings.Join(parts, ","))).String()
}
