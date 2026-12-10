// Added by the mouse9527/multica fork: the owner's to-do book in every Super Agent chat, approval cards and recorded choices (M-714).

package agentrouter

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/multica-ai/multica/server/internal/testutil"
)

func (e *env) bookOf(chat string, scope OwnerTodoScope) bool {
	e.t.Helper()
	in, err := ChatHasOwnerTodoBook(e.ctx, pool, e.ws, chat, scope)
	if err != nil {
		e.t.Fatalf("book of %s: %v", chat, err)
	}
	return in
}

func (e *env) rulesOf(chat string, scope OwnerTodoScope) bool {
	e.t.Helper()
	in, err := ChatHasOwnerTodoRules(e.ctx, pool, e.ws, chat, scope)
	if err != nil {
		e.t.Fatalf("rules of %s: %v", chat, err)
	}
	return in
}

// ownerSays writes a message of the chat's owner sent without a submission
// id, as a client that reports no to-do bar sends it.
func (e *env) ownerSays(chat, content string) string {
	e.t.Helper()
	return e.fx.Insert(e.t, "chat_message", testutil.Cols{
		"chat_session_id": chat, "role": "user", "content": content, "message_kind": "message",
	})
}

// ownerSends writes a message of the chat's owner sent under submission, with
// the acceptance receipt the send stores in the same transaction.
func (e *env) ownerSends(chat, content, submission string) string {
	e.t.Helper()
	id := e.ownerSays(chat, content)
	e.fx.Exec(e.t, `
		INSERT INTO chat_submission_receipt (chat_session_id, workspace_id, initiator_user_id, actor_type, actor_id, submission_id, request_fingerprint, response)
		VALUES ($1, $2, $3, 'member', $3, $4, convert_to('test', 'UTF8'), jsonb_build_object('message_id', $5::text))`,
		chat, e.ws, e.user, submission, id)
	return id
}

// barOf is cards as the owner's to-do bar shows them; confirmed says each
// was on the bar, unchanged, from when the owner began writing until the
// send.
func barOf(confirmed bool, cards ...OwnerTodo) []OwnerTodoViewCard {
	out := make([]OwnerTodoViewCard, 0, len(cards))
	for _, c := range cards {
		keys := make([]string, 0, len(c.Options))
		for _, o := range c.Options {
			keys = append(keys, o.Key)
		}
		out = append(out, OwnerTodoViewCard{ID: c.ID, Number: c.Number, Revision: c.Revision, Keys: keys, Confirmed: confirmed})
	}
	return out
}

// reportBar reports the owner's to-do bar under a new submission id, as the
// web client does right before a send, and returns the id.
func (e *env) reportBar(chat OwnerTodoChat, content string, bar []OwnerTodoViewCard) string {
	e.t.Helper()
	submission := uuid.NewString()
	if err := e.store.RecordOwnerTodoView(e.ctx, chat, submission, content, bar); err != nil {
		e.t.Fatalf("record the owner's to-do view: %v", err)
	}
	return submission
}

// ownerSendsSeeing reports the bar and sends the message under the same
// submission id, as the web client does.
func (e *env) ownerSendsSeeing(chat OwnerTodoChat, content string, bar []OwnerTodoViewCard) string {
	e.t.Helper()
	return e.ownerSends(chat.ChatSessionID, content, e.reportBar(chat, content, bar))
}

// ownerSaysSeeing sends the owner's message with a report in which every
// card on the bar is confirmed.
func (e *env) ownerSaysSeeing(chat OwnerTodoChat, content string, bar ...OwnerTodo) string {
	e.t.Helper()
	return e.ownerSendsSeeing(chat, content, barOf(true, bar...))
}

// With owner_todo_all every Super Agent chat has the book and other chats do
// not; a chat keeps it while its book has open items; the pilot still names
// its own chats; and with nothing in scope no chat has it.
func TestOwnerTodoBookInEverySuperAgentChat(t *testing.T) {
	e := newEnv(t)
	sub := e.subscribe(e.agentA, ScopeIssueTree, e.issue("book root"))
	chat := e.bindChat(sub)
	plain := e.todoChat(e.agentA)
	all := OwnerTodoScope{All: true}

	if !e.bookOf(chat, all) {
		t.Fatal("a Super Agent chat has no book with owner_todo_all on")
	}
	if e.bookOf(plain.ChatSessionID, all) {
		t.Fatal("a chat without a subscription has the book")
	}
	if e.bookOf(chat, OwnerTodoScope{}) || e.bookOf(chat, OwnerTodoScope{Pilot: nil}) {
		t.Fatal("with nothing in scope a chat has the book")
	}
	if !e.bookOf(plain.ChatSessionID, OwnerTodoScope{Pilot: []string{plain.ChatSessionID}}) ||
		e.bookOf(chat, OwnerTodoScope{Pilot: []string{plain.ChatSessionID}}) {
		t.Fatal("the pilot alone does not name exactly its chats")
	}
	// The book's rules come with owner_todo_all only: a pilot chat keeps the
	// pilot's rules while it is off, and gets the book's once it is on.
	if !e.rulesOf(chat, all) || e.rulesOf(plain.ChatSessionID, all) {
		t.Fatal("with owner_todo_all on the rules do not follow the book")
	}
	if e.rulesOf(plain.ChatSessionID, OwnerTodoScope{Pilot: []string{plain.ChatSessionID}}) {
		t.Fatal("a pilot chat runs on the book's rules with owner_todo_all off")
	}
	if !e.rulesOf(plain.ChatSessionID, OwnerTodoScope{All: true, Pilot: []string{plain.ChatSessionID}}) {
		t.Fatal("a pilot chat lacks the book's rules with owner_todo_all on")
	}

	// Unbinding the last subscription keeps the book while it has open items.
	todo := e.addTodo(OwnerTodoChat{WorkspaceID: e.ws, ChatSessionID: chat, AgentID: e.agentA, OwnerUserID: e.user}, "Still open")
	e.fx.Exec(t, `DELETE FROM router_chat_anchor WHERE chat_session_id = $1`, chat)
	if !e.bookOf(chat, all) {
		t.Fatal("an unbound chat with an open item lost its book")
	}
	e.fx.Exec(t, `UPDATE router_owner_todo SET status = 'acked' WHERE id = $1`, todo.ID)
	if e.bookOf(chat, all) {
		t.Fatal("an unbound chat with nothing open keeps the book")
	}
}

// A merge or deploy approval names its issue and HEAD; changing the HEAD bumps the
// revision, so a choice on the old HEAD is refused; a patch that leaves the
// approval without its issue is refused and changes nothing.
func TestOwnerTodoApprovalCards(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	issue := e.issue("approval issue")
	merge, deploy, empty, bad, head := "merge", "deploy", "", "not-a-sha", "3F2A9C1"

	in := sampleTodo("Merge M-12?")
	in.Kind = &merge
	if _, err := e.store.AddOwnerTodo(e.ctx, chat, "", in); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("merge approval without an issue: %v, want ErrTodoInvalid", err)
	}
	in.IssueID = &issue
	if _, err := e.store.AddOwnerTodo(e.ctx, chat, "", in); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("merge approval without a HEAD: %v, want ErrTodoInvalid", err)
	}
	in.Head = &bad
	if _, err := e.store.AddOwnerTodo(e.ctx, chat, "", in); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("merge approval with %q as HEAD: %v, want ErrTodoInvalid", bad, err)
	}
	in.Head = &head
	card, err := e.store.AddOwnerTodo(e.ctx, chat, "", in)
	if err != nil {
		t.Fatal(err)
	}
	if card.Kind != TodoKindMerge || card.Head == nil || *card.Head != "3f2a9c1" || card.Revision != 1 {
		t.Fatalf("merge approval = kind %q head %v revision %d", card.Kind, card.Head, card.Revision)
	}

	newHead := "0123456789abcdef0123456789abcdef01234567"
	moved, err := e.store.UpdateOwnerTodo(e.ctx, chat, card.ID, 1, OwnerTodoInput{Head: &newHead})
	if err != nil {
		t.Fatal(err)
	}
	if moved.Revision != 2 || moved.Head == nil || *moved.Head != newHead || moved.Kind != TodoKindMerge {
		t.Fatalf("after a new HEAD = revision %d head %v kind %q", moved.Revision, moved.Head, moved.Kind)
	}
	if _, err := e.store.DecideOwnerTodo(e.ctx, chat, card.ID, "A", 1); !errors.Is(err, ErrTodoStale) {
		t.Fatalf("a choice on the old HEAD: %v, want ErrTodoStale", err)
	}
	if _, err := e.store.UpdateOwnerTodo(e.ctx, chat, card.ID, 2, OwnerTodoInput{IssueID: &empty}); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("dropping the issue of a merge approval: %v, want ErrTodoInvalid", err)
	}
	if got, err := e.store.GetOwnerTodo(e.ctx, e.ws, chat.ChatSessionID, card.ID); err != nil || got.Revision != 2 || got.IssueID == nil {
		t.Fatalf("a refused patch changed the card: %+v (%v)", got, err)
	}

	// A typed "1A" on an approval that stayed unchanged on the bar while the
	// owner wrote is recorded at the card's current revision (M-732): no
	// second confirmation, and the HEAD is the one the bar showed.
	e.ownerSaysSeeing(chat, "1A", moved)
	decided, err := e.store.RecordOwnerTodoChoice(e.ctx, chat, card.ID, "A", 2, "")
	if err != nil {
		t.Fatalf("recording a typed merge approval: %v", err)
	}
	if decided.Status != TodoDecided || decided.ChosenRevision == nil || *decided.ChosenRevision != 2 ||
		decided.Head == nil || *decided.Head != newHead ||
		decided.DecidedVia == nil || *decided.DecidedVia != TodoDecidedByAgent || decided.OwnerWords == nil || *decided.OwnerWords != "1A" {
		t.Fatalf("the recorded merge approval = %+v", decided)
	}

	// A deploy approval names its issue and HEAD too, and keeps them; a
	// plain card stays a decision with no HEAD.
	dep := sampleTodo("Deploy main?")
	dep.Kind, dep.IssueID = &deploy, &issue
	if _, err := e.store.AddOwnerTodo(e.ctx, chat, "", dep); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("deploy approval without a HEAD: %v, want ErrTodoInvalid", err)
	}
	dep.Head = &head
	depCard, err := e.store.AddOwnerTodo(e.ctx, chat, "", dep)
	if err != nil || depCard.Kind != TodoKindDeploy || depCard.Head == nil || *depCard.Head != "3f2a9c1" {
		t.Fatalf("deploy approval = %+v (%v)", depCard, err)
	}
	if _, err := e.store.UpdateOwnerTodo(e.ctx, chat, depCard.ID, 1, OwnerTodoInput{Head: &empty}); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("dropping the HEAD of a deploy approval: %v, want ErrTodoInvalid", err)
	}
	// The merge approval is decided, so the deploy approval is the only open
	// card: number 1 on the bar (M-746).
	if depCard.Number != 1 {
		t.Fatalf("deploy approval number = %d, want 1", depCard.Number)
	}
	// A deploy approval whose HEAD changed while the owner wrote is not
	// recorded: they answered the HEAD they began with. The number matches
	// the card, so only the change keeps it from being recorded.
	e.ownerSendsSeeing(chat, "1B", barOf(false, depCard))
	if _, err := e.store.RecordOwnerTodoChoice(e.ctx, chat, depCard.ID, "B", 1, ""); !errors.Is(err, ErrTodoChoiceUnclear) {
		t.Fatalf("recording a deploy approval that changed while the owner wrote: %v, want ErrTodoChoiceUnclear", err)
	}
	e.ownerSaysSeeing(chat, "1B", depCard)
	if got, err := e.store.RecordOwnerTodoChoice(e.ctx, chat, depCard.ID, "B", 1, ""); err != nil || got.ChosenKey == nil || *got.ChosenKey != "B" {
		t.Fatalf("recording a typed deploy approval = %+v (%v)", got, err)
	}
	plain := e.addTodo(chat, "Plain")
	if plain.Kind != TodoKindDecision || plain.Head != nil || plain.DecidedVia != nil {
		t.Fatalf("plain card = kind %q head %v via %v", plain.Kind, plain.Head, plain.DecidedVia)
	}
	// A choice the owner makes on the bar reads as theirs, with no words.
	chosen, err := e.store.DecideOwnerTodo(e.ctx, chat, plain.ID, "A", 1)
	if err != nil {
		t.Fatal(err)
	}
	if chosen.DecidedVia == nil || *chosen.DecidedVia != TodoDecidedByOwner || chosen.OwnerWords != nil {
		t.Fatalf("the owner's own choice reads as decided via %v, words %v", chosen.DecidedVia, chosen.OwnerWords)
	}
}

// The agent records a choice the owner typed: only a message that is a plain
// choice, read against the to-do bar the owner's client showed while they
// wrote it, only on a card that stayed unchanged on the bar while they wrote,
// and only while the card is at the revision they saw. The owner's
// latest message about the card counts. The decision is the owner's, marked
// as recorded from their message.
func TestRecordOwnerTodoChoice(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	first := e.addTodo(chat, "Merge M-12?")
	card := e.addTodo(chat, "Deploy the fix?")
	if first.Number != 1 || card.Number != 2 {
		t.Fatalf("numbers = %d, %d, want 1, 2", first.Number, card.Number)
	}
	task := e.fx.Task(t, e.agentA, testutil.Cols{"runtime_id": e.runtimeOf(e.agentA), "chat_session_id": chat.ChatSessionID, "status": "running"})
	record := func(key string, revision int) (OwnerTodo, error) {
		return e.store.RecordOwnerTodoChoice(e.ctx, chat, card.ID, key, revision, task)
	}
	refused := func(what string, want error, key string, revision int) {
		t.Helper()
		if _, err := record(key, revision); !errors.Is(err, want) {
			t.Fatalf("%s: %v, want %v", what, err, want)
		}
		if got, err := e.store.GetOwnerTodo(e.ctx, e.ws, chat.ChatSessionID, card.ID); err != nil || got.Status != TodoOpen {
			t.Fatalf("%s: the card = %+v (%v), want it open", what, got, err)
		}
	}

	refused("no owner message", ErrTodoNoOwnerAnswer, "B", 1)
	e.fx.Insert(t, "chat_message", testutil.Cols{"chat_session_id": chat.ChatSessionID, "role": "assistant", "content": "2B？", "message_kind": "message"})
	e.fx.Insert(t, "chat_message", testutil.Cols{"chat_session_id": chat.ChatSessionID, "role": "user", "content": "2B", "message_kind": "router_batch"})
	refused("only the agent and a batch wrote it", ErrTodoNoOwnerAnswer, "B", 1)

	// A message sent without a record of the bar, or that says more than a
	// plain choice, is not recorded.
	e.ownerSays(chat.ChatSessionID, "2B")
	refused("a message without the bar it was sent from", ErrTodoChoiceUnclear, "B", 1)
	for _, words := range []string{"别执行 2A", "2B，但先等复审", "部署那张选 B", "选 B"} {
		e.ownerSaysSeeing(chat, words, first, card)
		refused(words, ErrTodoChoiceUnclear, "B", 1)
	}

	// A plain choice for another card is passed over; one for this card
	// with another option is not recorded as this one.
	e.ownerSaysSeeing(chat, "2A", first, card)
	e.ownerSaysSeeing(chat, "1A", first, card)
	refused("the owner chose A", ErrTodoChoiceUnclear, "B", 1)
	refused("the agent read an old revision", ErrTodoStale, "A", 2)

	// The card changed, or appeared, on the bar while the owner was writing:
	// the bar at the send shows the card's current revision, but the owner
	// began writing against another one, so the choice is not theirs to read.
	e.ownerSendsSeeing(chat, "2B", append(barOf(true, first), barOf(false, card)...))
	refused("a card that changed while the owner wrote", ErrTodoChoiceUnclear, "B", 1)
	// "选 B" against one confirmed card is not a plain choice when another
	// card turned up on the bar while the owner wrote.
	e.ownerSendsSeeing(chat, "选 B", append(barOf(true, card), barOf(false, first)...))
	refused("选 B with a card that turned up while writing", ErrTodoChoiceUnclear, "B", 1)

	// An answer typed against an earlier revision does not carry over: the
	// owner's bar still showed revision 1 when they sent it.
	e.ownerSaysSeeing(chat, "好的，2B 吧", first, card)
	scope := "only main at 3f2a9c1"
	moved, err := e.store.UpdateOwnerTodo(e.ctx, chat, card.ID, 1, OwnerTodoInput{Scope: &scope})
	if err != nil {
		t.Fatal(err)
	}
	refused("an answer to the revision the card left", ErrTodoStale, "B", 2)

	// The owner answers the current card; "1A 2B" chooses for both.
	e.ownerSaysSeeing(chat, "1A 2B", first, moved)
	refused("an option the card does not have", ErrTodoInvalid, "C", 2)
	other := e.todoChat(e.agentB)
	if _, err := e.store.RecordOwnerTodoChoice(e.ctx, other, card.ID, "B", 2, ""); !errors.Is(err, ErrTodoNotFound) {
		t.Fatalf("another agent's chat: %v, want ErrTodoNotFound", err)
	}
	// Card 1 never changed: the message records it.
	got, err := e.store.RecordOwnerTodoChoice(e.ctx, chat, first.ID, "A", 1, task)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != TodoDecided || got.ChosenKey == nil || *got.ChosenKey != "A" || got.ChosenRevision == nil || *got.ChosenRevision != 1 ||
		got.DecidedBy == nil || *got.DecidedBy != e.user || got.DecidedVia == nil || *got.DecidedVia != TodoDecidedByAgent ||
		got.OwnerWords == nil || *got.OwnerWords != "1A 2B" || got.Number != 0 {
		t.Fatalf("recorded = %+v", got)
	}
	var recordedBy string
	if err := pool.QueryRow(e.ctx, `SELECT recorded_by_task::text FROM router_owner_todo_detail WHERE todo_id = $1`, first.ID).Scan(&recordedBy); err != nil || recordedBy != task {
		t.Fatalf("recorded by task %q (%v), want %s", recordedBy, err, task)
	}
	if _, err := e.store.RecordOwnerTodoChoice(e.ctx, chat, first.ID, "A", 1, task); !errors.Is(err, ErrTodoNotOpen) {
		t.Fatalf("recording again: %v, want ErrTodoNotOpen", err)
	}
	if acked, err := e.store.AckOwnerTodo(e.ctx, chat, first.ID); err != nil || acked.Status != TodoAcked || acked.DecidedVia == nil || *acked.DecidedVia != TodoDecidedByAgent {
		t.Fatalf("ack of a recorded choice = %+v (%v)", acked, err)
	}
	// Card 2 changed before the owner began writing, and stayed at revision
	// 2 on their bar until the send: the same message records it at its
	// current revision, with no second confirmation (M-732).
	if got, err := record("B", 2); err != nil || got.ChosenRevision == nil || *got.ChosenRevision != 2 || got.ChosenKey == nil || *got.ChosenKey != "B" {
		t.Fatalf("recording a card changed before the owner wrote = %+v (%v)", got, err)
	}

	// "选 B" names the card when it was the only open one on the bar; the
	// message a choice on a card writes is not an answer. With the first two
	// decided, it is the first open card (M-746).
	only := e.addTodo(chat, "Close M-30?")
	if only.Number != 1 {
		t.Fatalf("the only open card's number = %d, want 1", only.Number)
	}
	e.ownerSaysSeeing(chat, "选 B", only)
	e.ownerSays(chat.ChatSessionID, OwnerTodoDecisionMessagePrefix+"Something else → A")
	if got, err := e.store.RecordOwnerTodoChoice(e.ctx, chat, only.ID, "B", 1, task); err != nil || got.ChosenKey == nil || *got.ChosenKey != "B" {
		t.Fatalf("选 B with one open card = %+v (%v)", got, err)
	}

	// An archived chat takes no recorded choice either.
	later := e.addTodo(chat, "Rename the flag?")
	e.ownerSaysSeeing(chat, "1A", later)
	e.fx.Exec(t, `UPDATE chat_session SET status = 'archived' WHERE id = $1`, chat.ChatSessionID)
	if _, err := e.store.RecordOwnerTodoChoice(e.ctx, chat, later.ID, "A", 1, task); !errors.Is(err, ErrTodoChatInactive) {
		t.Fatalf("archived chat: %v, want ErrTodoChatInactive", err)
	}
}

// A report of the owner's to-do bar keeps the numbers the bar showed (M-746)
// and drops cards of other chats; a text too long to be a plain choice is not kept;
// the first report for a submission stands. A report belongs to the one
// message sent under its submission id, with its text, after it:
//   - a send that failed leaves a report no later message takes, even with
//     the same text (another tab's draft, a message from an older client);
//   - a retry is sent under its own id and reads its own report;
//   - another tab reads only its own report;
//   - a report that arrives after the message, or carries another text, or
//     comes from another chat, is not read.
func TestOwnerTodoReportBelongsToItsSend(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	card := e.addTodo(chat, "Merge M-12?")
	elsewhereChat := e.todoChat(e.agentA)
	elsewhere := e.addTodo(elsewhereChat, "Elsewhere")
	keys := []string{"A", "B"}
	viewOf := func(msg string) []OwnerTodoViewCard {
		t.Helper()
		tx, err := pool.Begin(e.ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(e.ctx) }()
		view, err := ownerViewFor(e.ctx, tx, msg)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	unread := func(what, msg string) {
		t.Helper()
		if got := viewOf(msg); got != nil {
			t.Errorf("%s: read a report %+v", what, got)
		}
	}

	// Sent under its report's id: read, with the number the bar showed and
	// without the other chat's card; a second report for the id is ignored.
	sub := e.reportBar(chat, "1A", []OwnerTodoViewCard{{ID: card.ID, Number: 1, Revision: 1, Keys: keys, Confirmed: true}, {ID: elsewhere.ID, Number: 2, Revision: 1, Keys: keys, Confirmed: true}})
	if err := e.store.RecordOwnerTodoView(e.ctx, chat, sub, "1A", barOf(false, card)); err != nil {
		t.Fatal(err)
	}
	msg := e.ownerSends(chat.ChatSessionID, "1A", sub)
	if got := viewOf(msg); len(got) != 1 || got[0].ID != card.ID || got[0].Number != 1 || got[0].Revision != 1 || !got[0].Confirmed {
		t.Fatalf("the message's view = %+v", got)
	}

	// A failed send: the report stays, and no message takes it.
	failed := e.reportBar(chat, "1B", barOf(true, card))
	unread("the same text from another tab, without a report", e.ownerSays(chat.ChatSessionID, "1B"))
	// The retry sends under its own id and reads its own report.
	retry := e.ownerSendsSeeing(chat, "1B", barOf(false, card))
	if got := viewOf(retry); len(got) != 1 || got[0].Confirmed {
		t.Fatalf("the retry read %+v, want its own unconfirmed report", got)
	}
	// Another tab sending the same text under its own id reads its own report.
	tabB := e.ownerSendsSeeing(chat, "1B", barOf(true, card))
	if got := viewOf(tabB); len(got) != 1 || !got[0].Confirmed {
		t.Fatalf("the other tab read %+v, want its own confirmed report", got)
	}
	if n := e.countViews(failed); n != 1 {
		t.Fatalf("the failed send's report: %d rows", n)
	}

	// A report that arrives after its message, or for another text, or from
	// another chat, is not read.
	late := uuid.NewString()
	lateMsg := e.ownerSends(chat.ChatSessionID, "1A 吧", late)
	if err := e.store.RecordOwnerTodoView(e.ctx, chat, late, "1A 吧", barOf(true, card)); err != nil {
		t.Fatal(err)
	}
	unread("a report sent after the message", lateMsg)
	otherText := e.reportBar(chat, "1B", barOf(true, card))
	unread("a report for another text", e.ownerSends(chat.ChatSessionID, "1 选 B", otherText))
	fromElsewhere := e.reportBar(elsewhereChat, "1A", barOf(true, elsewhere))
	unread("another chat's report", e.ownerSends(chat.ChatSessionID, "1A", fromElsewhere))

	var n int
	long := strings.Repeat("长", maxTodoViewContent+1)
	e.reportBar(chat, long, barOf(true, card))
	if err := pool.QueryRow(e.ctx, `SELECT count(*) FROM router_owner_todo_view WHERE content = $1`, long).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a long text's report kept: %d (%v)", n, err)
	}
	for name, call := range map[string]func() error{
		"a card without keys": func() error {
			return e.store.RecordOwnerTodoView(e.ctx, chat, uuid.NewString(), "1A", []OwnerTodoViewCard{{ID: card.ID, Revision: 1}})
		},
		"no text":          func() error { return e.store.RecordOwnerTodoView(e.ctx, chat, uuid.NewString(), " ", nil) },
		"no submission id": func() error { return e.store.RecordOwnerTodoView(e.ctx, chat, "", "1A", nil) },
		"a negative number": func() error {
			return e.store.RecordOwnerTodoView(e.ctx, chat, uuid.NewString(), "1A", []OwnerTodoViewCard{{ID: card.ID, Number: -1, Revision: 1, Keys: keys}})
		},
		"two cards at one place": func() error {
			return e.store.RecordOwnerTodoView(e.ctx, chat, uuid.NewString(), "1A", []OwnerTodoViewCard{
				{ID: card.ID, Number: 1, Revision: 1, Keys: keys}, {ID: uuid.NewString(), Number: 1, Revision: 1, Keys: keys},
			})
		},
	} {
		if err := call(); !errors.Is(err, ErrTodoInvalid) {
			t.Errorf("%s: %v, want ErrTodoInvalid", name, err)
		}
	}
}

func (e *env) countViews(submission string) int {
	e.t.Helper()
	var n int
	if err := pool.QueryRow(e.ctx, `SELECT count(*) FROM router_owner_todo_view WHERE submission_id = $1`, submission).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// A card's number is its place among the chat's open cards, oldest first,
// from 1 (M-746): closing a card moves the later ones up, a decided card has
// none and an undone one gets its place back, a new card comes last, and a
// chat iteration keeps the places. Cards written at the same time read as
// 1..n with no gaps.
func TestOwnerTodoNumbersArePlacesAmongOpenCards(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	places := func(what string, c OwnerTodoChat, want ...OwnerTodo) {
		t.Helper()
		list, err := e.store.ListOwnerTodos(e.ctx, e.ws, c.ChatSessionID, false)
		if err != nil {
			t.Fatal(err)
		}
		var open []OwnerTodo
		for _, l := range list {
			if l.Status == TodoOpen {
				open = append(open, l)
			} else if l.Number != 0 {
				t.Errorf("%s: %s card %q has number %d, want 0", what, l.Status, l.Title, l.Number)
			}
		}
		if len(open) != len(want) {
			t.Fatalf("%s: %d open cards, want %d", what, len(open), len(want))
		}
		for i, w := range want {
			if open[i].ID != w.ID || open[i].Number != i+1 {
				t.Fatalf("%s: open card %d = %q number %d, want %q number %d", what, i, open[i].Title, open[i].Number, w.Title, i+1)
			}
			got, err := e.store.GetOwnerTodo(e.ctx, e.ws, c.ChatSessionID, w.ID)
			if err != nil || got.Number != i+1 {
				t.Fatalf("%s: %q read alone has number %d (%v), want %d", what, w.Title, got.Number, err, i+1)
			}
		}
	}
	one := e.addTodo(chat, "One")
	two := e.addTodo(chat, "Two")
	three := e.addTodo(chat, "Three")
	if one.Number != 1 || two.Number != 2 || three.Number != 3 {
		t.Fatalf("numbers as written = %d, %d, %d, want 1, 2, 3", one.Number, two.Number, three.Number)
	}
	places("three open", chat, one, two, three)

	if _, err := e.store.WithdrawOwnerTodo(e.ctx, chat, one.ID, "no longer needed"); err != nil {
		t.Fatal(err)
	}
	places("after closing the first", chat, two, three)

	decided, err := e.store.DecideOwnerTodo(e.ctx, chat, two.ID, "A", 1)
	if err != nil {
		t.Fatal(err)
	}
	if decided.Number != 0 {
		t.Fatalf("a decided card's number = %d, want 0", decided.Number)
	}
	places("after deciding the first open one", chat, three)
	undone, err := e.store.UndoOwnerTodoDecision(e.ctx, chat, two.ID, *decided.DecidedAt)
	if err != nil {
		t.Fatal(err)
	}
	if undone.Number != 1 {
		t.Fatalf("an undone card's number = %d, want its place back, 1", undone.Number)
	}
	places("after the undo", chat, two, three)
	four := e.addTodo(chat, "Four")
	if four.Number != 3 {
		t.Fatalf("a new card's number = %d, want 3", four.Number)
	}

	next := e.todoChat(e.agentA)
	tx, err := pool.Begin(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := MoveOwnerTodos(e.ctx, tx, e.ws, chat.ChatSessionID, next.ChatSessionID); err != nil {
		_ = tx.Rollback(e.ctx)
		t.Fatal(err)
	}
	if err := tx.Commit(e.ctx); err != nil {
		t.Fatal(err)
	}
	places("after the iteration", next, two, three, four)

	const n = 8
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.store.AddOwnerTodo(e.ctx, next, "", sampleTodo("At once")); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	list, err := e.store.ListOwnerTodos(e.ctx, e.ws, next.ChatSessionID, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3+n {
		t.Fatalf("%d cards, want %d", len(list), 3+n)
	}
	for i, c := range list {
		if c.Number != i+1 {
			t.Fatalf("card %d of the list has number %d, want %d", i, c.Number, i+1)
		}
	}
}

// A chat batch in a chat on the book's rules carries them, not the numbered
// 「需要你处理」 list; the same subscription's batch with the book out of scope,
// or with the chat in the pilot while owner_todo_all is off, keeps the
// earlier rules.
func TestChatBatchCarriesTheBookRules(t *testing.T) {
	e, d, runs := newDispatchEnv(t)
	d.Chat, d.Quiet = true, true
	root := e.issue("book batch root")
	sub := e.subscribe(e.agentA, ScopeIssueTree, root)
	chat := e.bindChat(sub)

	for i, scope := range []OwnerTodoScope{{All: true}, {}, {Pilot: []string{chat}}} {
		d.OwnerTodo = scope
		e.publishComment(e.comment(root))
		e.age(sub.ID)
		e.tick(d)
		if len(runs.calls) != i+1 {
			t.Fatalf("scope %+v: runs = %d, want %d", scope, len(runs.calls), i+1)
		}
		note := runs.calls[i].note
		if runs.calls[i].chat != chat {
			t.Fatalf("scope %+v: run went to %q", scope, runs.calls[i].chat)
		}
		book := strings.Contains(note, "This chat has the owner's to-do book") && strings.Contains(note, "add, change or withdraw no card")
		old := strings.Contains(note, "numbered from 1 in every reply") || strings.Contains(note, "then end it with every open item")
		if scope.All && (!book || old) {
			t.Errorf("batch of a chat on the book's rules: book rules %v, earlier rules %v:\n%s", book, old, note)
		}
		if !scope.All && (book || !old) {
			t.Errorf("batch of a chat off the book's rules: book rules %v, earlier rules %v:\n%s", book, old, note)
		}
		e.setTask(runs.calls[i].task, "completed")
	}
}
