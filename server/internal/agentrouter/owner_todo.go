// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), approval cards and choices the agent records for the owner (M-714).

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
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// The owner's to-do book: the decisions an agent asks of the owner in one
// chat, written by the agent (AddOwnerTodo), decided by the owner with one
// choice (DecideOwnerTodo) and acknowledged by the agent once it acted on the
// choice (AckOwnerTodo). When the owner answers a card by typing in the chat
// instead, the agent records that choice for them (RecordOwnerTodoChoice).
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
	// ErrTodoChatInactive: the chat is archived (or iterated into a new chat).
	ErrTodoChatInactive = errors.New("the chat is archived; to-dos live in the chat it continues in")
	// ErrTodoNoOwnerWords: no message of the owner's in this chat, written
	// since the card's current revision, names the card by its number with
	// one of its options and contains the words the agent quoted.
	ErrTodoNoOwnerWords = errors.New("no message the owner wrote in this chat since this revision of the card names it by its number " +
		"with one of its options (\"3B\") and contains those words; record nothing and ask the owner to choose in the to-do bar " +
		"or to answer with the card's number and option")
	// ErrTodoChoiceUnclear: the owner's latest message naming the card names
	// another option than the one the agent records, or more than one.
	ErrTodoChoiceUnclear = errors.New("the owner's latest answer to this card does not name exactly the option you record; " +
		"record nothing and ask the owner which option they mean")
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
	// Number names the card in its chat: its place among all the chat's
	// cards in the order they were written, closed ones included. It never
	// changes, moves with the book on a chat iteration, and is never given to
	// another card, so a "3B" the owner typed names one card for good.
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
	DecidedVia      *string    `json:"decided_via"`
	OwnerWords      *string    `json:"owner_words"`
	AckedAt         *time.Time `json:"acked_at"`
	WithdrawnReason *string    `json:"withdrawn_reason"`
	WithdrawnAt     *time.Time `json:"withdrawn_at"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// Chosen returns the option the owner picked, if any.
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

// OwnerTodoChat is who a chat's book belongs to.
type OwnerTodoChat struct {
	WorkspaceID   string
	ChatSessionID string
	AgentID       string
	OwnerUserID   string
}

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
	(SELECT count(*)::int FROM router_owner_todo n
	  WHERE n.workspace_id = t.workspace_id AND n.chat_session_id = t.chat_session_id
	    AND (n.created_at, n.id) <= (t.created_at, t.id))`

func scanOwnerTodo(row pgx.Row) (OwnerTodo, error) {
	var t OwnerTodo
	var options []byte
	err := row.Scan(&t.ID, &t.ChatSessionID, &t.AgentID, &t.OwnerUserID,
		&t.Title, &t.Why, &options, &t.Recommendation, &t.NotCovered, &t.Scope,
		&t.IssueID, &t.IssueIdentifier,
		&t.Revision, &t.Status, &t.ChosenKey, &t.ChosenRevision, &t.DecidedBy,
		&t.DecidedAt, &t.AckedAt, &t.WithdrawnReason, &t.WithdrawnAt, &t.CreatedAt, &t.UpdatedAt,
		&t.Kind, &t.Head, &t.OwnerWords, &t.Number)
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

// OwnerTodoCounts returns how many items of the chat's book are open and how
// many were decided but not acknowledged yet.
func (s *Store) OwnerTodoCounts(ctx context.Context, workspaceID, chatSessionID string) (open, decided int, err error) {
	err = s.DB.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status = 'open'), count(*) FILTER (WHERE status = 'decided')
		FROM router_owner_todo
		WHERE workspace_id = $1::uuid AND chat_session_id = $2::uuid AND status IN ('open', 'decided')`,
		workspaceID, chatSessionID).Scan(&open, &decided)
	return open, decided, err
}

// AddOwnerTodo writes a new open item into the chat's book. The chat row is
// held FOR SHARE until the item commits, so a chat iteration (which locks
// the chat FOR UPDATE before it moves the book) either moves the new item
// along or runs first and leaves the chat archived, which refuses the write.
// created_at is the time of the insert, not of the transaction's start, so
// the item's Number follows the order the items were written in.
func (s *Store) AddOwnerTodo(ctx context.Context, chat OwnerTodoChat, taskID string, in OwnerTodoInput) (OwnerTodo, error) {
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
	var task any
	if taskID != "" {
		task = taskID
	}
	var id string
	err = tx.QueryRow(ctx, `
		INSERT INTO router_owner_todo (workspace_id, chat_session_id, agent_id, owner_user_id,
			title, why, options, recommendation, not_covered, scope, issue_id, status, created_by_task, created_at)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $6, $7::jsonb, $8, $9, $10, NULLIF($11, '')::uuid, 'open', $12::uuid, clock_timestamp())
		RETURNING id::text`,
		chat.WorkspaceID, chat.ChatSessionID, chat.AgentID, chat.OwnerUserID,
		title, todoText(in.Why), encoded, todoText(in.Recommendation), todoText(in.NotCovered), todoText(in.Scope),
		todoText(in.IssueID), task).Scan(&id)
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
	if err := tx.Commit(ctx); err != nil {
		return OwnerTodo{}, err
	}
	return t, nil
}

// UpdateOwnerTodo changes an open item of the agent's chat and bumps its
// revision, so a choice the owner makes on the card they saw before is
// refused. expectedRevision 0 skips the agent's own revision check.
func (s *Store) UpdateOwnerTodo(ctx context.Context, chat OwnerTodoChat, id string, expectedRevision int, in OwnerTodoInput) (OwnerTodo, error) {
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
	reason = strings.TrimSpace(reason)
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
func (s *Store) DecideOwnerTodo(ctx context.Context, chat OwnerTodoChat, id, key string, revision int) (OwnerTodo, error) {
	key = strings.TrimSpace(key)
	if key == "" || revision <= 0 {
		return OwnerTodo{}, fmt.Errorf("%w: an option key and the revision you saw are required", ErrTodoInvalid)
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
	t, err := scanOwnerTodo(tx.QueryRow(ctx, `
		WITH t AS (
			UPDATE router_owner_todo SET status = 'decided', chosen_key = $5, chosen_revision = revision,
				decided_by = $3::uuid, decided_at = now(), updated_at = now()
			WHERE workspace_id = $1::uuid AND chat_session_id = $2::uuid AND owner_user_id = $3::uuid AND id = $4::uuid
			  AND status = 'open' AND revision = $6
			  AND options @> jsonb_build_array(jsonb_build_object('key', $5::text))
			RETURNING *
		)
		SELECT `+ownerTodoColumns+` FROM t`,
		chat.WorkspaceID, chat.ChatSessionID, chat.OwnerUserID, id, key, revision))
	if err == nil {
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

// RecordOwnerTodoChoice records a choice the owner typed in the chat ("3B",
// "3 选 B") on the card it answers, for them: the agent calls it from a turn
// of the chat. The owner's words must name the card by its Number together
// with the option, so the server can check what the agent records:
//
//   - the card is open, at the revision the agent read, and has the option;
//   - the latest message the owner wrote in this chat since the card's
//     current revision that names the card by its number with any of its
//     options names exactly this option, and contains the words the agent
//     quotes, which name it too.
//
// So an agent cannot record a choice nobody typed, apply an answer the owner
// gave to an earlier revision (an edit bumps the revision and the time) or to
// another card ("部署那张选 B" names no card: the agent asks again), nor a
// choice the owner took back in a later message. The numbers are the cards'
// own and are never reused, so a "1A" typed against a stale bar names the
// card the owner saw, which is refused if it is closed. Anything short of
// that leaves the card open for the owner to choose. The decision is the
// owner's (decided_by); the detail row says the agent recorded it, from
// which words, in which run.
func (s *Store) RecordOwnerTodoChoice(ctx context.Context, chat OwnerTodoChat, id, key string, revision int, ownerWords, taskID string) (OwnerTodo, error) {
	key = strings.TrimSpace(key)
	ownerWords = strings.TrimSpace(ownerWords)
	switch {
	case key == "" || revision <= 0:
		return OwnerTodo{}, fmt.Errorf("%w: an option key and the revision of the card the owner answered are required", ErrTodoInvalid)
	case ownerWords == "":
		return OwnerTodo{}, fmt.Errorf("%w: quote the owner's words you are recording", ErrTodoInvalid)
	case len(ownerWords) > maxTodoTextBytes:
		return OwnerTodo{}, fmt.Errorf("%w: the owner's words are longer than %d bytes; quote the part that answers the card", ErrTodoInvalid, maxTodoTextBytes)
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
		return OwnerTodo{}, fmt.Errorf("%w: the card is at revision %d, the owner answered revision %d; ask them again", ErrTodoStale, card.Revision, revision)
	case !card.hasOption(key):
		return OwnerTodo{}, fmt.Errorf("%w: option %q is not one of this to-do's options", ErrTodoInvalid, key)
	}
	choices := card.choices()
	if named := choices.named(ownerWords); len(named) != 1 || named[0] != key {
		return OwnerTodo{}, fmt.Errorf("%w: quote the owner's words that name card %d with option %s (\"%d%s\")",
			ErrTodoInvalid, card.Number, key, card.Number, key)
	}
	answer, err := latestOwnerAnswer(ctx, tx, card, choices)
	if err != nil {
		return OwnerTodo{}, err
	}
	switch named := choices.named(answer); {
	case answer == "":
		return OwnerTodo{}, ErrTodoNoOwnerWords
	case len(named) != 1 || named[0] != key:
		return OwnerTodo{}, fmt.Errorf("%w: their latest message naming card %d names %s", ErrTodoChoiceUnclear, card.Number, strings.Join(named, ", "))
	case !strings.Contains(answer, ownerWords):
		return OwnerTodo{}, ErrTodoNoOwnerWords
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
		INSERT INTO router_owner_todo_detail (todo_id, workspace_id, owner_words, recorded_by_task)
		VALUES ($1::uuid, $2::uuid, $3, $4::uuid)
		ON CONFLICT (todo_id) DO UPDATE SET owner_words = EXCLUDED.owner_words,
			recorded_by_task = EXCLUDED.recorded_by_task, updated_at = now()`,
		id, chat.WorkspaceID, ownerWords, task); err != nil {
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

// ownerAnswerScan caps how many of the owner's messages since the card's
// current revision are searched for an answer to it, newest first.
const ownerAnswerScan = 200

// latestOwnerAnswer returns the latest message the owner wrote in the card's
// chat since its current revision that names the card by its number with
// one of its options, or "" when there is none.
func latestOwnerAnswer(ctx context.Context, tx pgx.Tx, card OwnerTodo, choices todoChoices) (string, error) {
	rows, err := tx.Query(ctx, `
		SELECT m.content FROM chat_message m
		WHERE m.chat_session_id = $1::uuid AND m.role = 'user' AND m.message_kind = 'message' AND m.created_at >= $2
		ORDER BY m.created_at DESC, m.id DESC
		LIMIT $3`, card.ChatSessionID, card.UpdatedAt, ownerAnswerScan)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var content string
		if err := rows.Scan(&content); err != nil {
			return "", err
		}
		if len(choices.named(content)) > 0 {
			return content, nil
		}
	}
	return "", rows.Err()
}

// todoChoices finds a card's options in what the owner typed.
type todoChoices struct {
	keys     []string
	patterns []*regexp.Regexp
}

// choices matches each option of the card together with the card's number:
// "3B", "#3 B", "3. B", "3：B", "3 选 B", case aside. Number and key must
// stand apart from other letters and digits, so "13B" names card 13 and
// "3Bx" no option B.
func (t OwnerTodo) choices() todoChoices {
	var c todoChoices
	if t.Number <= 0 {
		return c
	}
	for _, o := range t.Options {
		c.keys = append(c.keys, o.Key)
		c.patterns = append(c.patterns, ownerChoicePattern(t.Number, o.Key))
	}
	return c
}

// named returns the keys of the options text names with the card's number.
func (c todoChoices) named(text string) []string {
	var named []string
	for i, p := range c.patterns {
		if p.MatchString(text) {
			named = append(named, c.keys[i])
		}
	}
	return named
}

func ownerChoicePattern(number int, key string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)(?:^|[^0-9A-Za-z])#?` + strconv.Itoa(number) +
		`\s*[.:：、)）-]?\s*(?:选择|选)?\s*` + regexp.QuoteMeta(key) + `(?:$|[^0-9A-Za-z])`)
}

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
// it. Acknowledging an item already acked returns it unchanged.
func (s *Store) AckOwnerTodo(ctx context.Context, chat OwnerTodoChat, id string) (OwnerTodo, error) {
	t, err := scanOwnerTodo(s.DB.QueryRow(ctx, `
		WITH t AS (
			UPDATE router_owner_todo SET status = 'acked', acked_at = now(), updated_at = now()
			WHERE workspace_id = $1::uuid AND chat_session_id = $2::uuid AND agent_id = $3::uuid AND id = $4::uuid
			  AND status = 'decided'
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

// OwnerTodoTurnNote is the line every turn of a chat with the book gets, so
// a decision is read even when the message that announced it never started a
// turn. record says the chat runs on the book's rules (OwnerTodoScope.All),
// where the agent records the choices the owner types; a pilot chat without
// them gets the line it had before.
func OwnerTodoTurnNote(open, decided int, record bool) string {
	var b strings.Builder
	b.WriteString("## Owner to-dos\n\n")
	fmt.Fprintf(&b, "This chat's to-do book has %d open item(s) and %d new decision(s) from the owner.", open, decided)
	if decided > 0 {
		b.WriteString(" Read them with `multica todo list`, act on each decision, then `multica todo ack <id>`.")
	} else {
		b.WriteString(" Read them with `multica todo list`.")
	}
	if record {
		b.WriteString(" A choice the owner types in the chat instead (the card's number and option, \"3B\") goes on its card with `multica todo record`.")
	}
	b.WriteString(" How to write and read the book: \"Owner 待办账本\" in `multica router guide`.")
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
