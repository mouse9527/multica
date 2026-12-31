// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), approval cards and choices the agent records for the owner (M-714), undoing a choice on the card within a few seconds (M-741), the owner's own words with a choice (M-795), choices made together in one message (M-794).

package agentrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/multica-ai/multica/server/pkg/redact"
)

// The owner's to-do book: the decisions an agent asks of the owner in one
// chat, written by the agent (AddOwnerTodo), decided by the owner with one
// choice (DecideOwnerTodo) and acknowledged by the agent once it acted on the
// choice (AckOwnerTodo). When the owner answers a card by typing in the chat
// instead, the agent records that choice for them (RecordOwnerTodoChoice).
//
// A choice made on the card settles OwnerTodoUndoWindow after it was made.
// Until then the owner can take it back (UndoOwnerTodoDecision), the agent's
// reads show the card as settling without the choice (OwnerTodo.ForAgent),
// and the turn note does not count it as a decision; the server writes the
// decision into the chat only once it settled. A choice the agent recorded
// from the owner's words settles at once: the turn that recorded it already
// read the owner's message.
// Each chat has its own book; a chat iteration moves the book to the new chat
// (MoveOwnerTodos).
//
// Every write names the chat it acts in and only matches rows of that chat,
// so an item can never be read or decided through another chat: after an
// iteration, a card still open in the old chat is refused.

// Owner to-do statuses.
const (
	TodoOpen      = "open"
	TodoDecided   = "decided"
	TodoAcked     = "acked"
	TodoWithdrawn = "withdrawn"
	// TodoSettling is never stored: the agent's reads show a decided item
	// the owner can still undo with this status and without the choice.
	TodoSettling = "settling"
)

// OwnerTodoUndoWindow is how long after a choice on the card the owner can
// undo it, and how long the agent waits for it. ownerTodoUndoInterval is the
// same span in SQL.
const (
	OwnerTodoUndoWindow   = 10 * time.Second
	ownerTodoUndoInterval = "interval '10 seconds'"
)

// Kinds of to-do. A merge or deploy approval names its issue and the HEAD it
// approves.
const (
	TodoKindDecision = "decision"
	TodoKindMerge    = "merge"
	TodoKindDeploy   = "deploy"
)

// How a decision was made: the owner chose on the card, or the agent recorded
// a choice the owner typed in the chat.
const (
	TodoDecidedByOwner = "owner"
	TodoDecidedByAgent = "agent"
)

// OwnerTodoOtherKey is the choice the owner makes when no option fits:
// "other, I write it myself" on the to-do bar, after every card's options.
// The owner's words (OwnerTodo.OwnerNote) are then the answer itself. It is
// longer than any option key can be (maxTodoKeyLen, enforced on every card
// since M-700), so it never names an option a card has, written before or
// after it existed.
const OwnerTodoOtherKey = "_owner_own_answer"

// MaxOwnerTodoNoteLen caps, in characters, what the owner writes with a
// choice on the to-do bar. The words are kept as written, leading and
// trailing spaces and line breaks included.
const MaxOwnerTodoNoteLen = 2000

// Limits on what an agent writes into a to-do.
const (
	MaxTodoOptions   = 10
	maxTodoKeyLen    = 16
	maxTodoTitleLen  = 500
	maxTodoTextBytes = 8000
	// closedTodoLimit caps the acked and withdrawn items a full list returns.
	closedTodoLimit = 30
)

var (
	ErrTodoNotFound = errors.New("to-do not found in this chat")
	// ErrTodoStale: the item changed since the revision the caller saw.
	ErrTodoStale = errors.New("the to-do changed since you read it; read it again")
	// ErrTodoNotOpen: the item was already decided or withdrawn.
	ErrTodoNotOpen = errors.New("the to-do is no longer open")
	// ErrTodoNotDecided: only a decided item can be acknowledged.
	ErrTodoNotDecided = errors.New("the to-do has not been decided")
	// ErrTodoUndoClosed: the choice can no longer be undone: it settled, the
	// agent acknowledged it, the agent recorded it from the owner's words, or
	// the item is not decided.
	ErrTodoUndoClosed = errors.New("the choice can no longer be undone: it was already handed to the agent")
	// ErrTodoSettling: the owner can still undo the choice, so the agent can
	// neither act on it nor acknowledge it yet.
	ErrTodoSettling = errors.New("the owner can still undo this choice for a few seconds; " +
		"do not act on it: it comes into the chat as the owner's message once it settles")
	// ErrTodoChatInactive: the chat is archived (or iterated into a new chat).
	ErrTodoChatInactive = errors.New("the chat is archived; to-dos live in the chat it continues in")
	// ErrTodoNoOwnerAnswer: no message of the owner's in this chat answers
	// the card with a plain choice.
	ErrTodoNoOwnerAnswer = errors.New("no message the owner wrote in this chat since the card was written answers it with a plain choice " +
		"(\"3B\", or \"选 B\" while it was the only open card); record nothing and ask the owner to choose on the card")
	// ErrTodoChoiceUnclear: the owner's latest message about the card is not
	// a plain choice, names another option, or was sent without a record of
	// the to-do bar they saw.
	ErrTodoChoiceUnclear = errors.New("the owner's latest message does not choose exactly this option on this card; " +
		"record nothing and ask the owner to choose on the card")
	// ErrTodoInvalid wraps a to-do that fails validation.
	ErrTodoInvalid = errors.New("invalid to-do")
)

// OwnerTodoOption is one choice of a to-do.
type OwnerTodoOption struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Consequence string `json:"consequence"`
}

// OwnerTodo is one item of a chat's book.
type OwnerTodo struct {
	ID              string            `json:"id"`
	ChatSessionID   string            `json:"chat_session_id"`
	AgentID         string            `json:"agent_id"`
	OwnerUserID     string            `json:"owner_user_id"`
	Title           string            `json:"title"`
	Why             string            `json:"why"`
	Options         []OwnerTodoOption `json:"options"`
	Recommendation  string            `json:"recommendation"`
	NotCovered      string            `json:"not_covered"`
	Scope           string            `json:"scope"`
	IssueID         *string           `json:"issue_id"`
	IssueIdentifier *string           `json:"issue_identifier"`
	// Number is an open card's place among the chat's open cards, oldest
	// first, from 1: what the owner's to-do bar and `multica todo list` show,
	// and what a "2B" the owner types names. It changes as cards close or
	// arrive, so a typed choice is read against the bar the owner saw while
	// writing (RecordOwnerTodoView), never against the current number. 0 for
	// a card that is not open (M-746).
	Number int `json:"number"`
	// Kind is decision, merge or deploy; Head the commit an approval is for.
	Kind           string     `json:"kind"`
	Head           *string    `json:"head"`
	Revision       int        `json:"revision"`
	Status         string     `json:"status"`
	ChosenKey      *string    `json:"chosen_key"`
	ChosenRevision *int       `json:"chosen_revision"`
	DecidedBy      *string    `json:"decided_by"`
	DecidedAt      *time.Time `json:"decided_at"`
	// DecidedVia is owner (chosen on the card) or agent (the agent recorded
	// what the owner typed, quoted in OwnerWords); nil until decided.
	DecidedVia *string `json:"decided_via"`
	OwnerWords *string `json:"owner_words"`
	// OwnerNote is what the owner wrote on the to-do bar with their choice on
	// the card: a note to the option they chose, or, when ChosenKey is
	// OwnerTodoOtherKey, their own answer instead of an option (M-795). nil
	// when they wrote nothing, and until the card is decided.
	OwnerNote       *string    `json:"owner_note"`
	AckedAt         *time.Time `json:"acked_at"`
	WithdrawnReason *string    `json:"withdrawn_reason"`
	WithdrawnAt     *time.Time `json:"withdrawn_at"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	// UndoLeftMs is how many milliseconds were left, when the item was read,
	// for the owner to undo the choice they made on the card; 0 once it
	// settled, and for every item not decided on the card.
	UndoLeftMs int64 `json:"undo_left_ms"`
}

// Settling reports whether the owner can still undo the choice.
func (t OwnerTodo) Settling() bool { return t.Status == TodoDecided && t.UndoLeftMs > 0 }

// ForAgent is the item as the agent reads it: a choice the owner can still
// undo shows as settling, without the option chosen, so no run acts on a
// choice that may be taken back. The server writes the decision into the
// chat once it settles.
func (t OwnerTodo) ForAgent() OwnerTodo {
	if !t.Settling() {
		return t
	}
	t.Status = TodoSettling
	t.ChosenKey, t.ChosenRevision, t.DecidedBy, t.DecidedAt, t.DecidedVia = nil, nil, nil, nil, nil
	t.OwnerNote = nil
	return t
}

// ChoseOther reports whether the owner wrote their own answer instead of
// choosing one of the options.
func (t OwnerTodo) ChoseOther() bool {
	return t.ChosenKey != nil && *t.ChosenKey == OwnerTodoOtherKey
}

// Chosen returns the option the owner picked, if any: for their own answer
// (ChoseOther), an option with OwnerTodoOtherKey and no label.
func (t OwnerTodo) Chosen() (OwnerTodoOption, bool) {
	if t.ChosenKey == nil {
		return OwnerTodoOption{}, false
	}
	for _, o := range t.Options {
		if o.Key == *t.ChosenKey {
			return o, true
		}
	}
	return OwnerTodoOption{Key: *t.ChosenKey}, true
}

// OwnerTodoInput is what an agent writes. On an update, nil fields keep
// their value.
type OwnerTodoInput struct {
	Title          *string           `json:"title"`
	Why            *string           `json:"why"`
	Options        []OwnerTodoOption `json:"options"`
	Recommendation *string           `json:"recommendation"`
	NotCovered     *string           `json:"not_covered"`
	Scope          *string           `json:"scope"`
	// IssueID is the resolved issue UUID; "" clears it on an update.
	IssueID *string `json:"issue_id"`
	// Kind is decision, merge or deploy; "" means decision.
	Kind *string `json:"kind"`
	// Head is the commit SHA an approval is for; "" clears it on an update.
	Head *string `json:"head"`
}

// masked returns in with the credentials in the text an agent wrote replaced,
// so neither the row nor any copy of the card holds them. Option keys, the
// kind, the issue and the HEAD are identifiers and stay as they are; what the
// owner writes (a note, their words) is never changed.
func (in OwnerTodoInput) masked() OwnerTodoInput {
	for _, field := range []**string{&in.Title, &in.Why, &in.Recommendation, &in.NotCovered, &in.Scope} {
		if *field != nil {
			text := redact.Comment(**field)
			*field = &text
		}
	}
	if in.Options != nil {
		options := make([]OwnerTodoOption, len(in.Options))
		for i, o := range in.Options {
			o.Label, o.Consequence = redact.Comment(o.Label), redact.Comment(o.Consequence)
			options[i] = o
		}
		in.Options = options
	}
	return in
}

// OwnerTodoChat is who a chat's book belongs to.
type OwnerTodoChat struct {
	WorkspaceID   string
	ChatSessionID string
	AgentID       string
	OwnerUserID   string
}

// ownerTodoColumns reads an item of alias t. Its number is its place among
// the chat's open items, oldest first; the item itself always counts, since
// a data-modifying CTE's t is not yet visible to the subquery.
const ownerTodoColumns = `
	t.id::text, t.chat_session_id::text, t.agent_id::text, t.owner_user_id::text,
	t.title, t.why, t.options, t.recommendation, t.not_covered, t.scope,
	t.issue_id::text,
	(SELECT w.issue_prefix || '-' || i.number FROM issue i JOIN workspace w ON w.id = i.workspace_id
	  WHERE i.id = t.issue_id AND i.workspace_id = t.workspace_id),
	t.revision, t.status, t.chosen_key, t.chosen_revision, t.decided_by::text,
	t.decided_at, t.acked_at, t.withdrawn_reason, t.withdrawn_at, t.created_at, t.updated_at,
	COALESCE((SELECT d.kind FROM router_owner_todo_detail d WHERE d.todo_id = t.id), 'decision'),
	(SELECT d.head_sha FROM router_owner_todo_detail d WHERE d.todo_id = t.id),
	(SELECT d.owner_words FROM router_owner_todo_detail d WHERE d.todo_id = t.id),
	CASE WHEN t.status = 'open' THEN (SELECT count(*) FROM router_owner_todo o
		WHERE o.workspace_id = t.workspace_id AND o.chat_session_id = t.chat_session_id
		  AND (o.status = 'open' OR o.id = t.id) AND (o.created_at, o.id) <= (t.created_at, t.id))::int ELSE 0 END,
	CASE WHEN ` + ownerTodoUndoable + `
		THEN GREATEST(0, ceil(extract(epoch FROM ` + ownerTodoRoundOfT + ` + ` + ownerTodoUndoInterval + ` - clock_timestamp()) * 1000))::bigint
		ELSE 0 END,
	CASE WHEN t.decided_at IS NOT NULL THEN (SELECT n.note FROM router_owner_todo_note n WHERE n.todo_id = t.id) END`

// ownerTodoUndoable holds for an item of alias t the owner chose on the card
// in a round that started less than OwnerTodoUndoWindow ago (ownerTodoRoundOfT,
// M-794): decided, not acknowledged, and not
// recorded by the agent from the owner's words. It reads the database's
// clock as it runs (clock_timestamp, not the transaction's start), so an
// undo that waited on a lock is judged when it runs, after the hand-over
// that settled the choice (SettleOwnerTodoDecision).
const ownerTodoUndoable = `(t.status = 'decided' AND ` + ownerTodoRoundOfT + ` > clock_timestamp() - ` + ownerTodoUndoInterval + `
	AND NOT EXISTS (SELECT 1 FROM router_owner_todo_detail d WHERE d.todo_id = t.id AND d.owner_words IS NOT NULL))`

func scanOwnerTodo(row pgx.Row) (OwnerTodo, error) {
	var t OwnerTodo
	var options []byte
	err := row.Scan(&t.ID, &t.ChatSessionID, &t.AgentID, &t.OwnerUserID,
		&t.Title, &t.Why, &options, &t.Recommendation, &t.NotCovered, &t.Scope,
		&t.IssueID, &t.IssueIdentifier,
		&t.Revision, &t.Status, &t.ChosenKey, &t.ChosenRevision, &t.DecidedBy,
		&t.DecidedAt, &t.AckedAt, &t.WithdrawnReason, &t.WithdrawnAt, &t.CreatedAt, &t.UpdatedAt,
		&t.Kind, &t.Head, &t.OwnerWords, &t.Number, &t.UndoLeftMs, &t.OwnerNote)
	if err != nil {
		return OwnerTodo{}, err
	}
	if t.DecidedAt != nil {
		via := TodoDecidedByOwner
		if t.OwnerWords != nil {
			via = TodoDecidedByAgent
		}
		t.DecidedVia = &via
	}
	if err := json.Unmarshal(options, &t.Options); err != nil {
		return OwnerTodo{}, fmt.Errorf("decode to-do options: %w", err)
	}
	if t.Options == nil {
		t.Options = []OwnerTodoOption{}
	}
	return t, nil
}

// ListOwnerTodos returns the chat's book: open items oldest first, then
// decided items not yet acknowledged, then (with all) the latest acked and
// withdrawn ones.
func (s *Store) ListOwnerTodos(ctx context.Context, workspaceID, chatSessionID string, all bool) ([]OwnerTodo, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT `+ownerTodoColumns+` FROM (
			SELECT * FROM router_owner_todo
			WHERE workspace_id = $1::uuid AND chat_session_id = $2::uuid AND status IN ('open', 'decided')
			UNION ALL
			(SELECT * FROM router_owner_todo
			 WHERE $3 AND workspace_id = $1::uuid AND chat_session_id = $2::uuid AND status IN ('acked', 'withdrawn')
			 ORDER BY updated_at DESC, id DESC LIMIT $4)
		) t
		ORDER BY CASE t.status WHEN 'open' THEN 0 WHEN 'decided' THEN 1 ELSE 2 END,
		         CASE WHEN t.status IN ('open', 'decided') THEN t.created_at END ASC,
		         CASE WHEN t.status IN ('open', 'decided') THEN t.id END ASC,
		         t.updated_at DESC, t.id`, workspaceID, chatSessionID, all, closedTodoLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OwnerTodo{}
	for rows.Next() {
		t, err := scanOwnerTodo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetOwnerTodo returns one item of the chat's book.
func (s *Store) GetOwnerTodo(ctx context.Context, workspaceID, chatSessionID, id string) (OwnerTodo, error) {
	t, err := scanOwnerTodo(s.DB.QueryRow(ctx, `
		SELECT `+ownerTodoColumns+` FROM router_owner_todo t
		WHERE t.workspace_id = $1::uuid AND t.chat_session_id = $2::uuid AND t.id = $3::uuid`,
		workspaceID, chatSessionID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return OwnerTodo{}, ErrTodoNotFound
	}
	return t, err
}

// OwnerTodoCounts returns how many items of the chat's book are open, how
// many were decided but not acknowledged yet, and how many of the owner's
// choices can still be undone (settling, not counted as decided).
func (s *Store) OwnerTodoCounts(ctx context.Context, workspaceID, chatSessionID string) (open, decided, settling int, err error) {
	err = s.DB.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE t.status = 'open'),
		       count(*) FILTER (WHERE t.status = 'decided' AND NOT `+ownerTodoUndoable+`),
		       count(*) FILTER (WHERE `+ownerTodoUndoable+`)
		FROM router_owner_todo t
		WHERE t.workspace_id = $1::uuid AND t.chat_session_id = $2::uuid AND t.status IN ('open', 'decided')`,
		workspaceID, chatSessionID).Scan(&open, &decided, &settling)
	return open, decided, settling, err
}

// AddOwnerTodo writes a new open item into the chat's book. The chat row is
// held FOR SHARE until the item commits, so a chat iteration (which locks
// the chat FOR UPDATE before it moves the book) either moves the new item
// along or runs first and leaves the chat archived, which refuses the write.
// The detail row's stored number is assigned here under a per-chat advisory
// lock held to the commit, so two items written at once never share one; it
// is no longer shown (OwnerTodo.Number is the card's place among the open
// ones, M-746).
func (s *Store) AddOwnerTodo(ctx context.Context, chat OwnerTodoChat, taskID string, in OwnerTodoInput) (OwnerTodo, error) {
	in = in.masked()
	title, options, err := validateNewTodo(in)
	if err != nil {
		return OwnerTodo{}, err
	}
	err = validateTodoApproval(normalizeTodoKind(in.Kind), todoText(in.IssueID), normalizeTodoHead(in.Head))
	if err != nil {
		return OwnerTodo{}, err
	}
	encoded, err := json.Marshal(options)
	if err != nil {
		return OwnerTodo{}, err
	}
	tx, err := s.Tx.Begin(ctx)
	if err != nil {
		return OwnerTodo{}, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := lockTodoChat(ctx, tx, chat); err != nil {
		return OwnerTodo{}, err
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('router_owner_todo_number:' || $1::text, 0))`,
		chat.ChatSessionID); err != nil {
		return OwnerTodo{}, err
	}
	var task any
	if taskID != "" {
		task = taskID
	}
	var id string
	err = tx.QueryRow(ctx, `
		INSERT INTO router_owner_todo (workspace_id, chat_session_id, agent_id, owner_user_id,
			title, why, options, recommendation, not_covered, scope, issue_id, status, created_by_task)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $6, $7::jsonb, $8, $9, $10, NULLIF($11, '')::uuid, 'open', $12::uuid)
		RETURNING id::text`,
		chat.WorkspaceID, chat.ChatSessionID, chat.AgentID, chat.OwnerUserID,
		title, todoText(in.Why), encoded, todoText(in.Recommendation), todoText(in.NotCovered), todoText(in.Scope),
		todoText(in.IssueID), task).Scan(&id)
	if err != nil {
		return OwnerTodo{}, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO router_owner_todo_detail (todo_id, workspace_id, number, kind, head_sha)
		SELECT $1::uuid, $2::uuid, COALESCE(max(d.number), 0) + 1, $4, NULLIF($5, '')
		FROM router_owner_todo t JOIN router_owner_todo_detail d ON d.todo_id = t.id
		WHERE t.workspace_id = $2::uuid AND t.chat_session_id = $3::uuid`,
		id, chat.WorkspaceID, chat.ChatSessionID, normalizeTodoKind(in.Kind), normalizeTodoHead(in.Head)); err != nil {
		return OwnerTodo{}, err
	}
	t, err := readOwnerTodo(ctx, tx, id)
	if err != nil {
		return OwnerTodo{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return OwnerTodo{}, err
	}
	return t, nil
}

// UpdateOwnerTodo changes an open item of the agent's chat and bumps its
// revision, so a choice the owner makes on the card they saw before is
// refused. expectedRevision 0 skips the agent's own revision check.
func (s *Store) UpdateOwnerTodo(ctx context.Context, chat OwnerTodoChat, id string, expectedRevision int, in OwnerTodoInput) (OwnerTodo, error) {
	in = in.masked()
	if err := validateTodoPatch(in); err != nil {
		return OwnerTodo{}, err
	}
	var options any
	if in.Options != nil {
		normalized, err := normalizeTodoOptions(in.Options)
		if err != nil {
			return OwnerTodo{}, err
		}
		encoded, err := json.Marshal(normalized)
		if err != nil {
			return OwnerTodo{}, err
		}
		options = string(encoded)
	}
	var title any
	if in.Title != nil {
		title = strings.TrimSpace(*in.Title)
	}
	tx, err := s.Tx.Begin(ctx)
	if err != nil {
		return OwnerTodo{}, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	err = tx.QueryRow(ctx, `
		UPDATE router_owner_todo SET
			title = COALESCE($6, title),
			why = COALESCE($7, why),
			options = COALESCE($8::jsonb, options),
			recommendation = COALESCE($9, recommendation),
			not_covered = COALESCE($10, not_covered),
			scope = COALESCE($11, scope),
			issue_id = CASE WHEN $12::text IS NULL THEN issue_id ELSE NULLIF($12, '')::uuid END,
			revision = revision + 1,
			updated_at = now()
		WHERE workspace_id = $1::uuid AND chat_session_id = $2::uuid AND agent_id = $3::uuid AND id = $4::uuid
		  AND status = 'open' AND ($5 = 0 OR revision = $5)
		RETURNING id::text`,
		chat.WorkspaceID, chat.ChatSessionID, chat.AgentID, id, expectedRevision,
		title, in.Why, options, in.Recommendation, in.NotCovered, in.Scope, in.IssueID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.Rollback(ctx); err != nil {
			return OwnerTodo{}, err
		}
		return OwnerTodo{}, s.whyTodoUnchanged(ctx, chat, id, expectedRevision, TodoOpen)
	}
	if err != nil {
		return OwnerTodo{}, err
	}
	if err := upsertTodoDetail(ctx, tx, chat.WorkspaceID, id, in.Kind, in.Head); err != nil {
		return OwnerTodo{}, err
	}
	t, err := readOwnerTodo(ctx, tx, id)
	if err != nil {
		return OwnerTodo{}, err
	}
	// Judged on the card as it now stands: the patch may change the kind, the
	// issue or the HEAD alone.
	issueID := ""
	if t.IssueID != nil {
		issueID = *t.IssueID
	}
	head := ""
	if t.Head != nil {
		head = *t.Head
	}
	if err := validateTodoApproval(t.Kind, issueID, head); err != nil {
		return OwnerTodo{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return OwnerTodo{}, err
	}
	return t, nil
}

// WithdrawOwnerTodo closes an open item of the agent's chat without a
// decision: the question went away, or was answered elsewhere.
func (s *Store) WithdrawOwnerTodo(ctx context.Context, chat OwnerTodoChat, id, reason string) (OwnerTodo, error) {
	reason = redact.Comment(strings.TrimSpace(reason))
	if len(reason) > maxTodoTextBytes {
		return OwnerTodo{}, fmt.Errorf("%w: reason is longer than %d bytes", ErrTodoInvalid, maxTodoTextBytes)
	}
	t, err := scanOwnerTodo(s.DB.QueryRow(ctx, `
		WITH t AS (
			UPDATE router_owner_todo SET status = 'withdrawn', withdrawn_reason = NULLIF($5, ''),
				withdrawn_at = now(), updated_at = now()
			WHERE workspace_id = $1::uuid AND chat_session_id = $2::uuid AND agent_id = $3::uuid AND id = $4::uuid
			  AND status = 'open'
			RETURNING *
		)
		SELECT `+ownerTodoColumns+` FROM t`,
		chat.WorkspaceID, chat.ChatSessionID, chat.AgentID, id, reason))
	if errors.Is(err, pgx.ErrNoRows) {
		return OwnerTodo{}, s.whyTodoUnchanged(ctx, chat, id, 0, TodoOpen)
	}
	return t, err
}

// DecideOwnerTodo records the owner's choice on an open item of their chat.
// It is one conditional update: the item must still be open, at the revision
// the owner saw, in this chat, with the chosen option. Of two concurrent
// choices exactly one lands; the other gets ErrTodoNotOpen.
//
// The chat must be active: a choice in an archived chat would have no turn
// to act on it. The chat row is held FOR SHARE until the choice commits, so
// an archive (or a chat iteration) that runs at the same time either waits
// for the choice or goes first and the choice is refused.
//
// A choice made while another of the chat's choices can still be undone
// joins that round (joinOwnerTodoRound, M-794): it can be undone, and is
// handed over, until the round's window ends, with the round's other choices
// in one message.
func (s *Store) DecideOwnerTodo(ctx context.Context, chat OwnerTodoChat, id, key string, revision int) (OwnerTodo, error) {
	return s.DecideOwnerTodoWithNote(ctx, chat, id, key, revision, "")
}

// DecideOwnerTodoWithNote is DecideOwnerTodo with what the owner wrote on the
// to-do bar along with the choice (M-795): a note to the option, kept with
// the choice (OwnerTodo.OwnerNote), or, with key OwnerTodoOtherKey, their own
// answer instead of an option, which needs words. The note is kept as the
// owner wrote it; only blank words count as none. It is written in the
// choice's transaction and goes with it: an undo deletes it, a later choice
// replaces it.
func (s *Store) DecideOwnerTodoWithNote(ctx context.Context, chat OwnerTodoChat, id, key string, revision int, note string) (OwnerTodo, error) {
	key = strings.TrimSpace(key)
	if strings.TrimSpace(note) == "" {
		note = ""
	}
	switch {
	case key == "" || revision <= 0:
		return OwnerTodo{}, fmt.Errorf("%w: an option key and the revision you saw are required", ErrTodoInvalid)
	case key == OwnerTodoOtherKey && note == "":
		return OwnerTodo{}, fmt.Errorf("%w: write your own answer to choose \"other\"", ErrTodoInvalid)
	case utf8.RuneCountInString(note) > MaxOwnerTodoNoteLen:
		return OwnerTodo{}, fmt.Errorf("%w: what you wrote is longer than %d characters", ErrTodoInvalid, MaxOwnerTodoNoteLen)
	}
	tx, err := s.Tx.Begin(ctx)
	if err != nil {
		return OwnerTodo{}, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var status string
	err = tx.QueryRow(ctx, `
		SELECT status FROM chat_session
		WHERE id = $2::uuid AND workspace_id = $1::uuid AND creator_id = $3::uuid
		FOR SHARE`, chat.WorkspaceID, chat.ChatSessionID, chat.OwnerUserID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return OwnerTodo{}, ErrTodoNotFound
	}
	if err != nil {
		return OwnerTodo{}, err
	}
	if status != "active" {
		return OwnerTodo{}, ErrTodoChatInactive
	}
	// The choice joins the chat's open round, if any (M-794).
	if err := lockOwnerTodoRounds(ctx, tx, chat.ChatSessionID); err != nil {
		return OwnerTodo{}, err
	}
	decidedAt, err := joinOwnerTodoRound(ctx, tx, chat, id)
	if err != nil {
		return OwnerTodo{}, err
	}
	var decided string
	err = tx.QueryRow(ctx, `
		UPDATE router_owner_todo SET status = 'decided', chosen_key = $5, chosen_revision = revision,
			decided_by = $3::uuid, decided_at = $8, updated_at = now()
		WHERE workspace_id = $1::uuid AND chat_session_id = $2::uuid AND owner_user_id = $3::uuid AND id = $4::uuid
		  AND status = 'open' AND revision = $6
		  AND ($5::text = $7::text OR options @> jsonb_build_array(jsonb_build_object('key', $5::text)))
		RETURNING id::text`,
		chat.WorkspaceID, chat.ChatSessionID, chat.OwnerUserID, id, key, revision, OwnerTodoOtherKey, decidedAt).Scan(&decided)
	if err == nil {
		if err := writeOwnerTodoNote(ctx, tx, chat.WorkspaceID, decided, note); err != nil {
			return OwnerTodo{}, err
		}
		t, err := readOwnerTodo(ctx, tx, decided)
		if err != nil {
			return OwnerTodo{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return OwnerTodo{}, err
		}
		return t, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return OwnerTodo{}, err
	}
	// Nothing was written: end the transaction, releasing the chat lock and
	// its connection, before reading why the choice was refused.
	if err := tx.Rollback(ctx); err != nil {
		return OwnerTodo{}, err
	}
	current, getErr := s.GetOwnerTodo(ctx, chat.WorkspaceID, chat.ChatSessionID, id)
	switch {
	case getErr != nil:
		return OwnerTodo{}, getErr
	case current.OwnerUserID != chat.OwnerUserID:
		return OwnerTodo{}, ErrTodoNotFound
	case current.Status != TodoOpen:
		return OwnerTodo{}, ErrTodoNotOpen
	case current.Revision != revision:
		return OwnerTodo{}, ErrTodoStale
	}
	return OwnerTodo{}, fmt.Errorf("%w: option %q is not one of this to-do's options", ErrTodoInvalid, key)
}

// UndoOwnerTodoDecision takes back the owner's choice on the card while it
// settles: the item is open again at the same revision, with no choice. It
// is one conditional update on the database clock, the one that decides
// when the choice settled, so an undo and the decision message the server
// writes once the choice settles never both happen. A choice that settled,
// that the agent acknowledged or that the agent recorded from the owner's
// words is refused with ErrTodoUndoClosed. Like a choice, it needs the chat
// to be active and holds it FOR SHARE until it commits.
//
// decidedAt is the choice the owner takes back, as their client read it: an
// undo sent from a tab that still showed an earlier choice, since undone and
// made again, does not take the new one (ErrTodoStale).
func (s *Store) UndoOwnerTodoDecision(ctx context.Context, chat OwnerTodoChat, id string, decidedAt time.Time) (OwnerTodo, error) {
	tx, err := s.Tx.Begin(ctx)
	if err != nil {
		return OwnerTodo{}, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var status string
	err = tx.QueryRow(ctx, `
		SELECT status FROM chat_session
		WHERE id = $2::uuid AND workspace_id = $1::uuid AND creator_id = $3::uuid
		FOR SHARE`, chat.WorkspaceID, chat.ChatSessionID, chat.OwnerUserID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return OwnerTodo{}, ErrTodoNotFound
	}
	if err != nil {
		return OwnerTodo{}, err
	}
	if status != "active" {
		return OwnerTodo{}, ErrTodoChatInactive
	}
	// The conditions sit in the UPDATE itself, so after a concurrent ack or
	// hand-over (SettleOwnerTodoDecision) changed the row it checks them
	// again on the row as it then stands, on the clock as it then reads.
	var undone string
	err = tx.QueryRow(ctx, `
		UPDATE router_owner_todo t SET status = 'open', chosen_key = NULL, chosen_revision = NULL,
			decided_by = NULL, decided_at = NULL, updated_at = now()
		WHERE t.workspace_id = $1::uuid AND t.chat_session_id = $2::uuid AND t.owner_user_id = $3::uuid AND t.id = $4::uuid
		  AND t.decided_at = $5 AND `+ownerTodoUndoable+`
		RETURNING t.id::text`,
		chat.WorkspaceID, chat.ChatSessionID, chat.OwnerUserID, id, decidedAt).Scan(&undone)
	if err == nil {
		// The owner's words go back with the choice: nothing of them reaches
		// the agent.
		if err := writeOwnerTodoNote(ctx, tx, chat.WorkspaceID, undone, ""); err != nil {
			return OwnerTodo{}, err
		}
		t, err := readOwnerTodo(ctx, tx, undone)
		if err != nil {
			return OwnerTodo{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return OwnerTodo{}, err
		}
		return t, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return OwnerTodo{}, err
	}
	if err := tx.Rollback(ctx); err != nil {
		return OwnerTodo{}, err
	}
	current, getErr := s.GetOwnerTodo(ctx, chat.WorkspaceID, chat.ChatSessionID, id)
	switch {
	case getErr != nil:
		return OwnerTodo{}, getErr
	case current.OwnerUserID != chat.OwnerUserID:
		return OwnerTodo{}, ErrTodoNotFound
	case current.Settling() && (current.DecidedAt == nil || !current.DecidedAt.Equal(decidedAt)):
		return OwnerTodo{}, ErrTodoStale
	}
	return OwnerTodo{}, ErrTodoUndoClosed
}

// SettleOwnerTodoDecision takes, for the message that hands it to the
// agent, the choice the owner made on the card at decidedAt, once the owner
// can no longer undo it. It is one conditional update that changes nothing
// (status = status) but writes a new row version: an undo running at the
// same time either commits first, and the item is no longer this decision,
// or waits on the row and then checks its conditions again on the database
// clock, past the window, and is refused. It returns:
//
//   - the item, once the choice settled and is still the one made at
//     decidedAt;
//   - how long to wait, while the owner can still undo it;
//   - ErrTodoUndoClosed when there is nothing to hand over: the choice was
//     undone (and maybe made again, which hands itself over), acknowledged,
//     or the item left the chat.
func (s *Store) SettleOwnerTodoDecision(ctx context.Context, chat OwnerTodoChat, id string, decidedAt time.Time) (OwnerTodo, time.Duration, error) {
	t, err := scanOwnerTodo(s.DB.QueryRow(ctx, `
		WITH t AS (
			UPDATE router_owner_todo t SET status = t.status
			WHERE t.workspace_id = $1::uuid AND t.chat_session_id = $2::uuid AND t.id = $3::uuid
			  AND t.status = 'decided' AND t.decided_at = $4
			  AND `+ownerTodoRoundOfT+` <= clock_timestamp() - `+ownerTodoUndoInterval+`
			  AND NOT EXISTS (SELECT 1 FROM router_owner_todo_detail d WHERE d.todo_id = t.id AND d.owner_words IS NOT NULL)
			RETURNING *
		)
		SELECT `+ownerTodoColumns+` FROM t`,
		chat.WorkspaceID, chat.ChatSessionID, id, decidedAt))
	if err == nil {
		return t, 0, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return OwnerTodo{}, 0, err
	}
	current, err := s.GetOwnerTodo(ctx, chat.WorkspaceID, chat.ChatSessionID, id)
	switch {
	case errors.Is(err, ErrTodoNotFound):
		return OwnerTodo{}, 0, ErrTodoUndoClosed
	case err != nil:
		return OwnerTodo{}, 0, err
	case current.Status != TodoDecided || current.DecidedAt == nil || !current.DecidedAt.Equal(decidedAt) || current.OwnerWords != nil:
		return OwnerTodo{}, 0, ErrTodoUndoClosed
	}
	// Still this choice, still settling; the window may also have closed
	// between the two statements, so wait at least a moment and try again.
	return OwnerTodo{}, max(time.Duration(current.UndoLeftMs)*time.Millisecond, 100*time.Millisecond), nil
}

// OwnerTodoHandOver is a settled choice of the owner's on a card that may not
// have reached the agent yet.
type OwnerTodoHandOver struct {
	WorkspaceID   string
	ChatSessionID string
	TodoID        string
	DecidedAt     time.Time
}

// OwnerTodoHandOverQuery pages through the choices ListOwnerTodoHandOvers
// returns: from a page of up to Limit of those made within the last Within,
// after After (the zero value starts at the oldest). WorkspaceID, when set,
// keeps to one workspace.
type OwnerTodoHandOverQuery struct {
	Within      time.Duration
	Limit       int
	After       OwnerTodoHandOver
	WorkspaceID string
}

// OwnerTodoHandOverPage is one page of ListOwnerTodoHandOvers: the choices
// due on it, and where the next page starts (Next, for the query's After)
// when the page was full (More).
type OwnerTodoHandOverPage struct {
	Due  []OwnerTodoHandOver
	Next OwnerTodoHandOver
	More bool
}

// ListOwnerTodoHandOvers returns, across workspaces, the choices the owner
// made on a card that settled, are not acknowledged, sit in an active chat
// whose agent is not archived, and were not handed over yet: the hand-overs a
// server that stopped inside the undo window never ran. Oldest first, in
// pages (OwnerTodoHandOverQuery).
//
// A hand-over claims the card before it sends anything
// (ClaimOwnerTodoHandOver), so the claim moves with the card on a chat
// iteration and outlives the deletion of the chat the message went to. A card
// claimed for the chat it sits in is listed until the message is marked sent:
// handing it over again sends under the same submission, which sends the
// message if the claim was all that was written and writes nothing if it was
// sent. A card claimed for another chat, or marked sent, is not listed. The
// message is also looked for in every chat of the card's agent and owner.
func (s *Store) ListOwnerTodoHandOvers(ctx context.Context, q OwnerTodoHandOverQuery) (OwnerTodoHandOverPage, error) {
	afterID := q.After.TodoID
	if afterID == "" {
		afterID = "00000000-0000-0000-0000-000000000000"
	}
	rows, err := s.DB.Query(ctx, `
		SELECT t.workspace_id::text, t.chat_session_id::text, t.id::text, t.decided_at, COALESCE(d.owner_message_id::text, '')
		FROM router_owner_todo t
		JOIN chat_session cs ON cs.id = t.chat_session_id AND cs.workspace_id = t.workspace_id AND cs.status = 'active'
		JOIN agent a ON a.id = cs.agent_id AND a.archived_at IS NULL
		LEFT JOIN router_owner_todo_detail d ON d.todo_id = t.id
		WHERE t.status = 'decided'
		  AND ($6::text = '' OR t.workspace_id = NULLIF($6::text, '')::uuid)
		  AND `+ownerTodoRoundOfT+` <= clock_timestamp() - `+ownerTodoUndoInterval+`
		  AND t.decided_at > clock_timestamp() - make_interval(secs => $1::float8)
		  AND (t.decided_at, t.id) > ($4::timestamptz, $5::uuid)
		  AND d.owner_words IS NULL
		  AND NOT EXISTS (
			SELECT 1 FROM chat_session prior
			JOIN chat_message m ON m.chat_session_id = prior.id
			WHERE prior.creator_id = t.owner_user_id AND prior.workspace_id = t.workspace_id AND prior.agent_id = t.agent_id
			  AND m.role = 'user' AND m.created_at >= t.decided_at
			  AND left(m.content, length($2::text)) = $2::text AND strpos(m.content, '(to-do ' || t.id::text || ', revision ') > 0)
		ORDER BY t.decided_at, t.id
		LIMIT $3::int`, q.Within.Seconds(), OwnerTodoDecisionMessagePrefix, q.Limit, q.After.DecidedAt, afterID, q.WorkspaceID)
	if err != nil {
		return OwnerTodoHandOverPage{}, err
	}
	defer rows.Close()
	page := OwnerTodoHandOverPage{Due: []OwnerTodoHandOver{}}
	n := 0
	for rows.Next() {
		var h OwnerTodoHandOver
		var mark string
		if err := rows.Scan(&h.WorkspaceID, &h.ChatSessionID, &h.TodoID, &h.DecidedAt, &mark); err != nil {
			return OwnerTodoHandOverPage{}, err
		}
		n++
		page.Next = h
		if mark == "" || mark == OwnerTodoHandOverSubmission(h.TodoID, h.ChatSessionID, h.DecidedAt) {
			page.Due = append(page.Due, h)
		}
	}
	page.More = n >= q.Limit
	return page, rows.Err()
}

// ClaimOwnerTodoHandOver claims, before anything is sent, the hand-over of
// the owner's choice made at decidedAt on a card of chat: it writes the
// submission the decision message goes under
// (OwnerTodoHandOverSubmission) into the card's detail row as
// owner_message_id, and returns it. Only a hand-over that claimed the card
// sends, and only into the chat it claimed it for, so the message is written
// once even when the chat it went to is iterated and deleted, its receipt
// with it. It claims a card again for the same chat (a hand-over that
// stopped after the claim, or after the send but before MarkOwnerTodoHandedOver):
// the same submission then writes the message once. It returns "" for a card
// claimed for another chat or marked sent, a choice recorded by the agent,
// acknowledged, undone, made again, or still settling.
func (s *Store) ClaimOwnerTodoHandOver(ctx context.Context, workspaceID, chatSessionID, id string, decidedAt time.Time) (string, error) {
	claim := OwnerTodoHandOverSubmission(id, chatSessionID, decidedAt)
	var got string
	err := s.DB.QueryRow(ctx, `
		INSERT INTO router_owner_todo_detail (todo_id, workspace_id, owner_message_id)
		SELECT t.id, t.workspace_id, $5::uuid FROM router_owner_todo t
		WHERE t.workspace_id = $1::uuid AND t.chat_session_id = $2::uuid AND t.id = $3::uuid AND t.decided_at = $4
		  AND t.status = 'decided' AND NOT `+ownerTodoUndoable+`
		ON CONFLICT (todo_id) DO UPDATE SET owner_message_id = EXCLUDED.owner_message_id, updated_at = now()
		WHERE router_owner_todo_detail.owner_words IS NULL
		  AND (router_owner_todo_detail.owner_message_id IS NULL OR router_owner_todo_detail.owner_message_id = EXCLUDED.owner_message_id)
		RETURNING owner_message_id::text`, workspaceID, chatSessionID, id, decidedAt, claim).Scan(&got)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return got, nil
}

// MarkOwnerTodoHandedOver marks the hand-over claimed under claim sent, in
// messageID: the detail row's owner_message_id, which for a choice the agent
// recorded is the owner's typed message (with owner_words) and for a choice
// on the card is the decision message (without). The sweep then no longer
// lists the card. It writes nothing unless the card still holds that claim.
// Without the mark the claim alone still keeps the message to one: it names
// the chat the message went to, so once the card left that chat nothing is
// sent again.
func (s *Store) MarkOwnerTodoHandedOver(ctx context.Context, workspaceID, id, claim, messageID string) error {
	_, err := s.DB.Exec(ctx, `
		UPDATE router_owner_todo_detail SET owner_message_id = $4::uuid, updated_at = now()
		WHERE workspace_id = $1::uuid AND todo_id = $2::uuid AND owner_message_id = $3::uuid AND owner_words IS NULL`,
		workspaceID, id, claim, messageID)
	return err
}

// ownerTodoHandOverNamespace names the submissions of decision messages.
var ownerTodoHandOverNamespace = uuid.MustParse("6f0c2b8e-4d1a-5e7b-9c3f-0a7d41e2b6c5")

// OwnerTodoHandOverSubmission is the submission id the decision message for
// the choice made at decidedAt is sent under into chat chatSessionID, and the
// claim on the card (ClaimOwnerTodoHandOver). It is the same for every
// hand-over of that choice into that chat, so the chat's submission receipt
// lets one message through however many servers or passes hand it over.
func OwnerTodoHandOverSubmission(todoID, chatSessionID string, decidedAt time.Time) string {
	return uuid.NewSHA1(ownerTodoHandOverNamespace, []byte(todoID+"/"+chatSessionID+"/"+strconv.FormatInt(decidedAt.UnixMicro(), 10))).String()
}

// RecordOwnerTodoChoice records a choice the owner typed in the chat on the
// card it answers, for them: the agent calls it from a turn of the chat. The
// server reads the owner's messages itself and records only a choice it can
// pin to this card, at the revision the owner saw, and to one option:
//
//   - The owner's message is a plain choice and nothing else (parseOwnerChoices):
//     "3B", "3 选 B", "3B 5A", or "选 B" while the bar showed one open card.
//     A message with anything more ("别执行 3A", "3B 但先等复审") is not, and
//     neither is one sent from a client that did not report its to-do bar.
//   - The card's number (its place on the bar, M-746) and revision are read
//     from the to-do bar the owner's client showed while they wrote it, reported before that very send
//     (RecordOwnerTodoView, bound to the message by its submission). The
//     card must have been on the bar, unchanged, from when they began
//     writing until the send (confirmed), and be at that revision now: an
//     answer written while the card changed, or against a card that has
//     changed since, is not recorded.
//   - Any card: an ordinary decision, or a merge or deploy approval. The
//     choice is recorded at the card's current revision, which is the one
//     the owner's bar showed, unchanged, while they wrote (M-732: a typed
//     plain choice takes no second confirmation). A card that changed
//     while they wrote or since is refused (the point above), and the owner chooses on
//     the card.
//   - The owner's latest message since the card was written that is not a
//     plain choice for other cards is that answer, so a later message that
//     takes it back, or says anything else, leaves the card open.
//
// key and revision are what the agent read; they must match the answer and
// the card as it stands. Anything short of that leaves the card open for the
// owner to choose on. The decision is the owner's (decided_by); the detail
// row says the agent recorded it, from which message, in which run.
func (s *Store) RecordOwnerTodoChoice(ctx context.Context, chat OwnerTodoChat, id, key string, revision int, taskID string) (OwnerTodo, error) {
	key = strings.TrimSpace(key)
	if key == "" || revision <= 0 {
		return OwnerTodo{}, fmt.Errorf("%w: an option key and the revision of the card you read are required", ErrTodoInvalid)
	}
	tx, err := s.Tx.Begin(ctx)
	if err != nil {
		return OwnerTodo{}, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := lockTodoChat(ctx, tx, chat); err != nil {
		return OwnerTodo{}, err
	}
	// Hold the card until the decision commits: a concurrent edit, choice or
	// withdrawal waits, and is refused or refuses this one.
	var agentID string
	err = tx.QueryRow(ctx, `
		SELECT agent_id::text FROM router_owner_todo
		WHERE workspace_id = $1::uuid AND chat_session_id = $2::uuid AND id = $3::uuid
		FOR UPDATE`, chat.WorkspaceID, chat.ChatSessionID, id).Scan(&agentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return OwnerTodo{}, ErrTodoNotFound
	}
	if err != nil {
		return OwnerTodo{}, err
	}
	if agentID != chat.AgentID {
		return OwnerTodo{}, ErrTodoNotFound
	}
	card, err := readOwnerTodo(ctx, tx, id)
	if err != nil {
		return OwnerTodo{}, err
	}
	switch {
	case card.Status != TodoOpen:
		return OwnerTodo{}, ErrTodoNotOpen
	case card.Revision != revision:
		return OwnerTodo{}, fmt.Errorf("%w: the card is at revision %d, you read revision %d", ErrTodoStale, card.Revision, revision)
	case !card.hasOption(key):
		return OwnerTodo{}, fmt.Errorf("%w: option %q is not one of this to-do's options", ErrTodoInvalid, key)
	}
	answer, err := ownerAnswerTo(ctx, tx, card)
	if err != nil {
		return OwnerTodo{}, err
	}
	switch {
	case !answer.confirmed:
		return OwnerTodo{}, fmt.Errorf("%w: the card changed or appeared on their to-do bar while they were writing; "+
			"ask them to choose on the current card", ErrTodoChoiceUnclear)
	case answer.revision != card.Revision:
		return OwnerTodo{}, fmt.Errorf("%w: the owner answered revision %d of the card as their to-do bar showed it, and it is at revision %d now; "+
			"ask them to choose on the current card", ErrTodoStale, answer.revision, card.Revision)
	case answer.key != key:
		return OwnerTodo{}, fmt.Errorf("%w: they chose %s", ErrTodoChoiceUnclear, answer.key)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE router_owner_todo SET status = 'decided', chosen_key = $2, chosen_revision = revision,
			decided_by = owner_user_id, decided_at = now(), updated_at = now()
		WHERE id = $1::uuid`, id, key); err != nil {
		return OwnerTodo{}, err
	}
	var task any
	if taskID != "" {
		task = taskID
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO router_owner_todo_detail (todo_id, workspace_id, owner_words, owner_message_id, recorded_by_task)
		VALUES ($1::uuid, $2::uuid, $3, $4::uuid, $5::uuid)
		ON CONFLICT (todo_id) DO UPDATE SET owner_words = EXCLUDED.owner_words, owner_message_id = EXCLUDED.owner_message_id,
			recorded_by_task = EXCLUDED.recorded_by_task, updated_at = now()`,
		id, chat.WorkspaceID, answer.content, answer.messageID, task); err != nil {
		return OwnerTodo{}, err
	}
	t, err := readOwnerTodo(ctx, tx, id)
	if err != nil {
		return OwnerTodo{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return OwnerTodo{}, err
	}
	return t, nil
}

// OwnerTodoDecisionMessagePrefix starts the message a choice on the card
// writes into the chat as the owner's; it is not a typed answer.
const OwnerTodoDecisionMessagePrefix = "Decided in the to-do book: "

// ownerAnswerScan caps how many of the owner's messages since the card was
// written are read for its answer, newest first.
const ownerAnswerScan = 50

// ownerAnswer is the owner's typed answer to one card.
type ownerAnswer struct {
	messageID, content, key string
	// revision is the card's revision on the owner's to-do bar while they
	// wrote the message; confirmed says it was there, unchanged, from before
	// they began writing until they sent it.
	revision  int
	confirmed bool
}

// ownerMessage is one of the owner's chat messages read for an answer.
type ownerMessage struct{ id, content string }

// ownerAnswerTo finds the owner's answer to the card: going back from their
// latest message, past plain choices for other cards and the messages their
// choices on cards write, the first message must be a plain choice for this
// card, sent with a report of the bar they saw. Anything else refuses.
func ownerAnswerTo(ctx context.Context, tx pgx.Tx, card OwnerTodo) (ownerAnswer, error) {
	rows, err := tx.Query(ctx, `
		SELECT m.id::text, m.content FROM chat_message m
		WHERE m.chat_session_id = $1::uuid AND m.role = 'user' AND m.message_kind = 'message' AND m.created_at >= $2
		ORDER BY m.created_at DESC, m.id DESC
		LIMIT $3`, card.ChatSessionID, card.CreatedAt, ownerAnswerScan)
	if err != nil {
		return ownerAnswer{}, err
	}
	var msgs []ownerMessage
	for rows.Next() {
		var m ownerMessage
		if err := rows.Scan(&m.id, &m.content); err != nil {
			rows.Close()
			return ownerAnswer{}, err
		}
		msgs = append(msgs, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return ownerAnswer{}, err
	}
	for _, m := range msgs {
		if strings.HasPrefix(m.content, OwnerTodoDecisionMessagePrefix) {
			continue
		}
		view, err := ownerViewFor(ctx, tx, m.id)
		if err != nil {
			return ownerAnswer{}, err
		}
		if view == nil {
			return ownerAnswer{}, fmt.Errorf("%w: their latest message was sent without a report of the to-do bar they saw", ErrTodoChoiceUnclear)
		}
		choices, ok := parseOwnerChoices(m.content, view)
		if !ok {
			return ownerAnswer{}, fmt.Errorf("%w: their latest message is not a plain choice (\"3B\", or \"选 B\" with one open card)", ErrTodoChoiceUnclear)
		}
		if c, mine := choices[card.ID]; mine {
			return ownerAnswer{messageID: m.id, content: m.content, key: c.key, revision: c.revision, confirmed: c.confirmed}, nil
		}
	}
	return ownerAnswer{}, ErrTodoNoOwnerAnswer
}

// ownerViewFor reads the to-do bar the owner's client reported for a message.
// The client reports under a fresh submission id right before it sends the
// message with that id, and the send stores the id in the message's
// chat_submission_receipt in the same transaction. So the report belongs to
// that one message: a failed send leaves a report no message can take, a
// retry or another tab sends under its own id, and a message sent without
// one (an older client, a tab that could not tell what the owner saw) has no
// report. The report must also carry the message's text and be written
// before it. Anything else, and it returns nil.
func ownerViewFor(ctx context.Context, tx pgx.Tx, messageID string) ([]OwnerTodoViewCard, error) {
	rows, err := tx.Query(ctx, `
		SELECT v.cards FROM chat_message m
		JOIN chat_submission_receipt r ON r.chat_session_id = m.chat_session_id AND r.response->>'message_id' = m.id::text
		JOIN router_owner_todo_view v ON v.submission_id = r.submission_id AND v.chat_session_id = m.chat_session_id
		WHERE m.id = $1::uuid AND v.content = m.content AND v.created_at <= m.created_at
		LIMIT 2`, messageID)
	if err != nil {
		return nil, err
	}
	var found [][]byte
	for rows.Next() {
		var cards []byte
		if err := rows.Scan(&cards); err != nil {
			rows.Close()
			return nil, err
		}
		found = append(found, cards)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(found) != 1 {
		return nil, nil
	}
	view := []OwnerTodoViewCard{}
	if err := json.Unmarshal(found[0], &view); err != nil {
		return nil, fmt.Errorf("decode the owner's to-do view: %w", err)
	}
	return view, nil
}

// OwnerTodoViewCard is a card as the owner's to-do bar showed it while they
// wrote a chat message: its number there (its place among the open cards,
// 0 when the bar showed none), its revision and option keys, and whether it
// is confirmed: on the bar, unchanged and at the same place, from when they
// began writing until they sent it.
type OwnerTodoViewCard struct {
	ID        string   `json:"id"`
	Number    int      `json:"number"`
	Revision  int      `json:"revision"`
	Keys      []string `json:"keys"`
	Confirmed bool     `json:"confirmed"`
}

// maxTodoViewCards caps the cards one report records.
const maxTodoViewCards = 100

// maxTodoViewContent is the longest message text a report is kept for: a
// longer message is never a plain choice.
const maxTodoViewContent = 200

// ownerTodoViewKeep is how long reports are kept, for a message whose turn
// starts late (queued behind a long one).
const ownerTodoViewKeep = 7 * 24 * time.Hour

var todoIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// RecordOwnerTodoView records what the owner's to-do bar showed while they
// wrote a chat message, as their client reports it right before sending the
// message with that text under submissionID. It commits before the send
// starts, so the report is there before the message's turn can run;
// ownerViewFor finds it through the message's submission. The first report
// for a submission stands. Cards of other chats are dropped; each card keeps
// the number the owner's bar showed, since a card's place changes as others
// close or arrive (M-746). A text too long to be a plain choice is not kept.
func (s *Store) RecordOwnerTodoView(ctx context.Context, chat OwnerTodoChat, submissionID, content string, cards []OwnerTodoViewCard) error {
	if !todoIDPattern.MatchString(submissionID) {
		return fmt.Errorf("%w: submission_id is the UUID the message will be sent with", ErrTodoInvalid)
	}
	if strings.TrimSpace(content) == "" {
		return fmt.Errorf("%w: content is the message about to be sent", ErrTodoInvalid)
	}
	if len(cards) > maxTodoViewCards {
		return fmt.Errorf("%w: at most %d cards", ErrTodoInvalid, maxTodoViewCards)
	}
	ids := make([]string, 0, len(cards))
	shown := map[int]bool{}
	for _, c := range cards {
		if !todoIDPattern.MatchString(c.ID) || c.Revision <= 0 || len(c.Keys) == 0 || len(c.Keys) > MaxTodoOptions {
			return fmt.Errorf("%w: every card needs its id, revision and option keys", ErrTodoInvalid)
		}
		if c.Number < 0 || c.Number > maxTodoViewCards || (c.Number > 0 && shown[c.Number]) {
			return fmt.Errorf("%w: each card's number is its own place on the bar, 1-%d", ErrTodoInvalid, maxTodoViewCards)
		}
		shown[c.Number] = c.Number > 0
		for _, k := range c.Keys {
			if k == "" || utf8.RuneCountInString(k) > maxTodoKeyLen {
				return fmt.Errorf("%w: option keys are 1-%d characters", ErrTodoInvalid, maxTodoKeyLen)
			}
		}
		ids = append(ids, c.ID)
	}
	if utf8.RuneCountInString(content) > maxTodoViewContent {
		return nil
	}
	mine := map[string]bool{}
	rows, err := s.DB.Query(ctx, `
		SELECT t.id::text FROM router_owner_todo t
		WHERE t.workspace_id = $1::uuid AND t.chat_session_id = $2::uuid AND t.id = ANY($3::uuid[])`,
		chat.WorkspaceID, chat.ChatSessionID, ids)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		mine[strings.ToLower(id)] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	view := make([]OwnerTodoViewCard, 0, len(cards))
	for _, c := range cards {
		if !mine[strings.ToLower(c.ID)] {
			continue
		}
		view = append(view, OwnerTodoViewCard{ID: strings.ToLower(c.ID), Number: c.Number, Revision: c.Revision, Keys: c.Keys, Confirmed: c.Confirmed})
	}
	encoded, err := json.Marshal(view)
	if err != nil {
		return err
	}
	if _, err := s.DB.Exec(ctx, `
		WITH purge AS (
			DELETE FROM router_owner_todo_view WHERE created_at < now() - make_interval(secs => $5)
		)
		INSERT INTO router_owner_todo_view (submission_id, workspace_id, chat_session_id, content, cards)
		VALUES ($6::uuid, $1::uuid, $2::uuid, $3, $4::jsonb)
		ON CONFLICT (submission_id) DO NOTHING`,
		chat.WorkspaceID, chat.ChatSessionID, content, encoded, ownerTodoViewKeep.Seconds(), submissionID); err != nil {
		return err
	}
	return nil
}

// ownerChoice is the option a typed answer chose on one card, and the card
// as the owner's bar showed it.
type ownerChoice struct {
	key       string
	revision  int
	confirmed bool
}

// ownerChoicePrefixes may open a plain choice ("好的，3B").
var ownerChoicePrefixes = []string{"好的", "那就", "确认", "好", "就", "行", "ok"}

// parseOwnerChoices reads a message that is a plain choice and nothing else:
// one or more of "3B", "#3 B", "3. B", "3：B", "3 选 B" (a card's number on
// the owner's bar as they saw it, then one of its option keys, case aside), separated by
// spaces or commas, or "B" / "选 B" when the bar showed exactly one open card;
// optionally opened by 好的 / 那就 / 确认 / ok and closed by 吧 and
// punctuation. Anything else in the message, a token that names no card on
// the bar or more than one, or two options for one card, and it is not a
// plain choice. It returns the choice for each card it names.
func parseOwnerChoices(content string, view []OwnerTodoViewCard) (map[string]ownerChoice, bool) {
	s := strings.TrimSpace(content)
	for _, p := range ownerChoicePrefixes {
		if len(s) >= len(p) && strings.EqualFold(s[:len(p)], p) {
			s = s[len(p):]
			break
		}
	}
	s = strings.TrimRightFunc(s, isChoiceTail)
	s = strings.TrimRightFunc(strings.TrimSuffix(s, "吧"), isChoiceTail)
	tokens := ownerChoiceTokens(view)
	out := map[string]ownerChoice{}
	for {
		s = strings.TrimLeftFunc(s, isChoiceSep)
		if s == "" {
			break
		}
		hits, end := 0, 0
		var hit ownerChoiceToken
		for _, tok := range tokens {
			loc := tok.re.FindStringIndex(s)
			if loc == nil {
				continue
			}
			if loc[1] < len(s) {
				if r, _ := utf8.DecodeRuneInString(s[loc[1]:]); !isChoiceSep(r) {
					continue
				}
			}
			hits, hit, end = hits+1, tok, loc[1]
		}
		if hits != 1 {
			return nil, false
		}
		if prev, seen := out[hit.card.ID]; seen && prev.key != hit.key {
			return nil, false
		}
		out[hit.card.ID] = ownerChoice{key: hit.key, revision: hit.card.Revision, confirmed: hit.card.Confirmed}
		s = s[end:]
	}
	return out, len(out) > 0
}

type ownerChoiceToken struct {
	re   *regexp.Regexp
	card OwnerTodoViewCard
	key  string
}

// ownerChoiceTokens are the ways to name an option of a card on the bar.
func ownerChoiceTokens(view []OwnerTodoViewCard) []ownerChoiceToken {
	var tokens []ownerChoiceToken
	for _, c := range view {
		for _, k := range c.Keys {
			if c.Number > 0 {
				tokens = append(tokens, ownerChoiceToken{
					re:   regexp.MustCompile(`(?i)^#?` + strconv.Itoa(c.Number) + `\s*[.:：、)）-]?\s*(?:选择|选)?\s*` + regexp.QuoteMeta(k)),
					card: c, key: k,
				})
			}
			if len(view) == 1 {
				tokens = append(tokens, ownerChoiceToken{re: regexp.MustCompile(`(?i)^(?:选择|选)?\s*` + regexp.QuoteMeta(k)), card: c, key: k})
			}
		}
	}
	return tokens
}

func isChoiceSep(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(",，;；、", r) }

func isChoiceTail(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("。.!！~～", r) }

func (t OwnerTodo) hasOption(key string) bool {
	for _, o := range t.Options {
		if o.Key == key {
			return true
		}
	}
	return false
}

// lockTodoChat holds the agent's chat FOR SHARE until the caller's
// transaction ends and requires it to be active, as AddOwnerTodo does.
func lockTodoChat(ctx context.Context, tx pgx.Tx, chat OwnerTodoChat) error {
	var status, agentID, creatorID string
	err := tx.QueryRow(ctx, `
		SELECT status, agent_id::text, creator_id::text FROM chat_session
		WHERE id = $2::uuid AND workspace_id = $1::uuid
		FOR SHARE`, chat.WorkspaceID, chat.ChatSessionID).Scan(&status, &agentID, &creatorID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrTodoNotFound
	}
	if err != nil {
		return err
	}
	if agentID != chat.AgentID || creatorID != chat.OwnerUserID {
		return ErrTodoNotFound
	}
	if status != "active" {
		return ErrTodoChatInactive
	}
	return nil
}

// writeOwnerTodoNote keeps note as the owner's words with the card's current
// choice, inside the transaction that made or undid it; "" deletes any.
func writeOwnerTodoNote(ctx context.Context, tx pgx.Tx, workspaceID, id, note string) error {
	if note == "" {
		_, err := tx.Exec(ctx, `DELETE FROM router_owner_todo_note WHERE todo_id = $1::uuid`, id)
		return err
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO router_owner_todo_note (todo_id, workspace_id, note)
		VALUES ($1::uuid, $2::uuid, $3)
		ON CONFLICT (todo_id) DO UPDATE SET note = EXCLUDED.note, created_at = now()`, id, workspaceID, note)
	return err
}

// readOwnerTodo reads one item inside the writer's transaction, after the
// statements that changed it and its detail row.
func readOwnerTodo(ctx context.Context, tx pgx.Tx, id string) (OwnerTodo, error) {
	return scanOwnerTodo(tx.QueryRow(ctx, `SELECT `+ownerTodoColumns+` FROM router_owner_todo t WHERE t.id = $1::uuid`, id))
}

// upsertTodoDetail writes the kind and HEAD of an item when the agent set
// either; nil leaves each as it is.
func upsertTodoDetail(ctx context.Context, tx pgx.Tx, workspaceID, id string, kind, head *string) error {
	if kind == nil && head == nil {
		return nil
	}
	var k, h any
	if kind != nil {
		k = normalizeTodoKind(kind)
	}
	if head != nil {
		h = normalizeTodoHead(head)
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO router_owner_todo_detail (todo_id, workspace_id, kind, head_sha)
		VALUES ($1::uuid, $2::uuid, COALESCE($3::text, 'decision'), NULLIF($4::text, ''))
		ON CONFLICT (todo_id) DO UPDATE SET
			kind = COALESCE($3::text, router_owner_todo_detail.kind),
			head_sha = CASE WHEN $4::text IS NULL THEN router_owner_todo_detail.head_sha ELSE NULLIF($4::text, '') END,
			updated_at = now()`, id, workspaceID, k, h)
	return err
}

// ChatInOwnerTodoPilot reports whether the chat holds a pilot: it is a
// listed chat that was never iterated, or the chat a listed chat's pilot
// moved to (CarryOwnerTodoPilot). A pilot has one holder, so a listed chat
// restored from the archive after its iteration is outside it, and so are
// the agent's other chats whatever their Router subscriptions are bound to.
func (s *Store) ChatInOwnerTodoPilot(ctx context.Context, workspaceID, chatSessionID string, pilotChats []string) (bool, error) {
	return ChatHasOwnerTodoBook(ctx, s.DB, workspaceID, chatSessionID, OwnerTodoScope{Pilot: pilotChats})
}

// CarryOwnerTodoPilot runs inside a chat iteration, next to MoveOwnerTodos:
// a pilot the old chat holds moves to the new chat. A pilot already carried
// moves on whatever is listed now; a listed chat's first iteration records
// its pilot, unless the chat no longer holds it (restored after an earlier
// iteration). It reports whether a pilot moved.
func CarryOwnerTodoPilot(ctx context.Context, tx pgx.Tx, workspaceID, fromChatID, toChatID string, listedChats []string) (bool, error) {
	var n int
	err := tx.QueryRow(ctx, `
		WITH moved AS (
			UPDATE router_owner_todo_pilot SET chat_session_id = $3::uuid, updated_at = now()
			WHERE workspace_id = $1::uuid AND chat_session_id = $2::uuid
			RETURNING 1
		), seeded AS (
			INSERT INTO router_owner_todo_pilot (pilot_chat_session_id, workspace_id, chat_session_id)
			SELECT $2::uuid, $1::uuid, $3::uuid
			WHERE $2::uuid = ANY($4::uuid[]) AND NOT EXISTS (SELECT 1 FROM moved)
			ON CONFLICT (pilot_chat_session_id) DO NOTHING
			RETURNING 1
		)
		SELECT (SELECT count(*) FROM moved) + (SELECT count(*) FROM seeded)`,
		workspaceID, fromChatID, toChatID, listedChats).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("carry the owner to-do pilot: %w", err)
	}
	return n > 0, nil
}

// AckOwnerTodo records that the agent read the owner's choice and acted on
// it. Acknowledging an item already acked returns it unchanged. A choice the
// owner can still undo is refused with ErrTodoSettling: the agent's reads do
// not show it yet, and an acknowledgement would take the undo away from the
// owner and the decision message from the agent. The condition sits in the
// UPDATE, on the database clock, like the undo's.
func (s *Store) AckOwnerTodo(ctx context.Context, chat OwnerTodoChat, id string) (OwnerTodo, error) {
	t, err := scanOwnerTodo(s.DB.QueryRow(ctx, `
		WITH t AS (
			UPDATE router_owner_todo t SET status = 'acked', acked_at = now(), updated_at = now()
			WHERE t.workspace_id = $1::uuid AND t.chat_session_id = $2::uuid AND t.agent_id = $3::uuid AND t.id = $4::uuid
			  AND t.status = 'decided' AND NOT `+ownerTodoUndoable+`
			RETURNING *
		)
		SELECT `+ownerTodoColumns+` FROM t`,
		chat.WorkspaceID, chat.ChatSessionID, chat.AgentID, id))
	if !errors.Is(err, pgx.ErrNoRows) {
		return t, err
	}
	current, getErr := s.GetOwnerTodo(ctx, chat.WorkspaceID, chat.ChatSessionID, id)
	switch {
	case getErr != nil:
		return OwnerTodo{}, getErr
	case current.AgentID != chat.AgentID:
		return OwnerTodo{}, ErrTodoNotFound
	case current.Status == TodoAcked:
		return current, nil
	case current.Settling():
		return OwnerTodo{}, ErrTodoSettling
	}
	return OwnerTodo{}, ErrTodoNotDecided
}

// whyTodoUnchanged explains why an agent's write matched no row.
func (s *Store) whyTodoUnchanged(ctx context.Context, chat OwnerTodoChat, id string, expectedRevision int, wantStatus string) error {
	current, err := s.GetOwnerTodo(ctx, chat.WorkspaceID, chat.ChatSessionID, id)
	switch {
	case err != nil:
		return err
	case current.AgentID != chat.AgentID:
		return ErrTodoNotFound
	case current.Status != wantStatus:
		return ErrTodoNotOpen
	case expectedRevision != 0 && current.Revision != expectedRevision:
		return ErrTodoStale
	}
	return ErrTodoNotFound
}

// MoveOwnerTodos moves the whole book of chat fromChatID to chat toChatID
// inside the caller's transaction and returns how many items moved. The chat
// iteration calls it after it locked the old chat FOR UPDATE: an AddOwnerTodo
// that holds the chat FOR SHARE has committed by then and its item moves too.
// A choice the owner makes on the old chat's card after the move matches no
// row and is refused.
func MoveOwnerTodos(ctx context.Context, tx pgx.Tx, workspaceID, fromChatID, toChatID string) (int64, error) {
	tag, err := tx.Exec(ctx, `
		UPDATE router_owner_todo SET chat_session_id = $3::uuid, updated_at = now()
		WHERE workspace_id = $1::uuid AND chat_session_id = $2::uuid`,
		workspaceID, fromChatID, toChatID)
	if err != nil {
		return 0, fmt.Errorf("move owner to-dos: %w", err)
	}
	return tag.RowsAffected(), nil
}

// OwnerTodoTurnNote is what the instructions of every turn of a chat with the
// book say about it. It takes no counts on purpose: the instructions must read
// the same on every turn of a session (M-1112), and OwnerTodoCountsLine, ahead
// of the turn's message, says how the book stands. record says the chat runs
// on the book's rules (OwnerTodoScope.All), where the agent records the
// choices the owner types; a pilot chat is not told to.
func OwnerTodoTurnNote(record bool) string {
	var b strings.Builder
	b.WriteString("## Owner to-dos\n\n")
	b.WriteString("Each turn's message opens with a line from the platform, not from the owner, that says how many items of this chat's to-do book are open " +
		"and how many decisions of the owner's are new. " +
		"Read them with `multica todo list`, act on each new decision, then `multica todo ack <id>`. " +
		"A choice with status `settling` can still be undone for a few seconds: " +
		"do not act on it; it comes into the chat as the owner's message once it settles, choices made together in one message.")
	if record {
		b.WriteString(" A plain choice the owner types in the chat instead (\"2B\": the card's place on their to-do bar while they wrote, and the option) goes on its card with `multica todo record`.")
	}
	b.WriteString(" How to write and read the book: \"Owner 待办账本\" in `multica router guide`.")
	return b.String()
}

// OwnerTodoCountsLine opens the message of every turn of a chat with the book,
// so a decision is read even when the message that announced it never started
// a turn. settling counts the owner's choices that can still be undone, which
// are not decisions yet. The label keeps it from reading as the owner's words.
func OwnerTodoCountsLine(open, decided, settling int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Owner to-dos · added by the platform, not written by the owner] This chat's to-do book has %d open item(s) and %d new decision(s) from the owner.", open, decided)
	if decided > 0 {
		b.WriteString(" Read the new decision(s) with `multica todo list`, act on each, then `multica todo ack <id>`.")
	}
	if settling > 0 {
		fmt.Fprintf(&b, " %d more choice(s) the owner just made can still be undone for a few seconds (status `settling`): do not act on them yet.", settling)
	}
	return b.String()
}

func validateNewTodo(in OwnerTodoInput) (string, []OwnerTodoOption, error) {
	if in.Title == nil || strings.TrimSpace(*in.Title) == "" {
		return "", nil, fmt.Errorf("%w: a title is required", ErrTodoInvalid)
	}
	if err := validateTodoPatch(in); err != nil {
		return "", nil, err
	}
	options, err := normalizeTodoOptions(in.Options)
	if err != nil {
		return "", nil, err
	}
	return strings.TrimSpace(*in.Title), options, nil
}

// todoHeadPattern is a commit SHA, abbreviated or whole.
var todoHeadPattern = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

func normalizeTodoKind(kind *string) string {
	if kind == nil {
		return TodoKindDecision
	}
	k := strings.ToLower(strings.TrimSpace(*kind))
	if k == "" {
		return TodoKindDecision
	}
	return k
}

func normalizeTodoHead(head *string) string {
	if head == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(*head))
}

// validateTodoApproval checks what an approval card must name: the issue it
// approves for and the HEAD it approves, so an approval is for one version
// that can be checked against the card before merging or deploying.
func validateTodoApproval(kind, issueID, head string) error {
	if kind == TodoKindDecision {
		return nil
	}
	if issueID == "" {
		return fmt.Errorf("%w: a %s approval names its issue (--issue)", ErrTodoInvalid, kind)
	}
	if head == "" {
		return fmt.Errorf("%w: a %s approval names the HEAD it approves (--head)", ErrTodoInvalid, kind)
	}
	return nil
}

func validateTodoPatch(in OwnerTodoInput) error {
	if in.Kind != nil {
		switch normalizeTodoKind(in.Kind) {
		case TodoKindDecision, TodoKindMerge, TodoKindDeploy:
		default:
			return fmt.Errorf("%w: kind is %s, %s or %s", ErrTodoInvalid, TodoKindDecision, TodoKindMerge, TodoKindDeploy)
		}
	}
	if head := normalizeTodoHead(in.Head); head != "" && !todoHeadPattern.MatchString(head) {
		return fmt.Errorf("%w: head is a commit SHA of 7-40 hex characters", ErrTodoInvalid)
	}
	if in.Title != nil {
		title := strings.TrimSpace(*in.Title)
		if title == "" {
			return fmt.Errorf("%w: the title cannot be empty", ErrTodoInvalid)
		}
		if utf8.RuneCountInString(title) > maxTodoTitleLen {
			return fmt.Errorf("%w: the title is longer than %d characters", ErrTodoInvalid, maxTodoTitleLen)
		}
	}
	for name, v := range map[string]*string{"why": in.Why, "recommendation": in.Recommendation, "not_covered": in.NotCovered, "scope": in.Scope} {
		if v != nil && len(*v) > maxTodoTextBytes {
			return fmt.Errorf("%w: %s is longer than %d bytes", ErrTodoInvalid, name, maxTodoTextBytes)
		}
	}
	return nil
}

func normalizeTodoOptions(options []OwnerTodoOption) ([]OwnerTodoOption, error) {
	if len(options) == 0 {
		return nil, fmt.Errorf("%w: at least one option is required", ErrTodoInvalid)
	}
	if len(options) > MaxTodoOptions {
		return nil, fmt.Errorf("%w: at most %d options", ErrTodoInvalid, MaxTodoOptions)
	}
	seen := make(map[string]bool, len(options))
	out := make([]OwnerTodoOption, 0, len(options))
	for _, o := range options {
		o.Key, o.Label, o.Consequence = strings.TrimSpace(o.Key), strings.TrimSpace(o.Label), strings.TrimSpace(o.Consequence)
		switch {
		case o.Key == "" || utf8.RuneCountInString(o.Key) > maxTodoKeyLen:
			return nil, fmt.Errorf("%w: every option needs a key of 1-%d characters", ErrTodoInvalid, maxTodoKeyLen)
		case seen[o.Key]:
			return nil, fmt.Errorf("%w: option key %q appears twice", ErrTodoInvalid, o.Key)
		case o.Label == "":
			return nil, fmt.Errorf("%w: option %q needs a label", ErrTodoInvalid, o.Key)
		case len(o.Label) > maxTodoTextBytes || len(o.Consequence) > maxTodoTextBytes:
			return nil, fmt.Errorf("%w: option %q is longer than %d bytes", ErrTodoInvalid, o.Key, maxTodoTextBytes)
		}
		seen[o.Key] = true
		out = append(out, o)
	}
	return out, nil
}

func todoText(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}
