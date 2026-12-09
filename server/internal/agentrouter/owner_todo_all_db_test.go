// Added by the mouse9527/multica fork: the owner's to-do book in every Super Agent chat, approval cards and recorded choices (M-714).

package agentrouter

import (
	"errors"
	"strings"
	"testing"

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

// ownerSays writes a message of the chat's owner, as the chat input does.
func (e *env) ownerSays(chat, content string) {
	e.t.Helper()
	e.fx.Insert(e.t, "chat_message", testutil.Cols{
		"chat_session_id": chat, "role": "user", "content": content, "message_kind": "message",
	})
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

	decided, err := e.store.DecideOwnerTodo(e.ctx, chat, card.ID, "A", 2)
	if err != nil {
		t.Fatal(err)
	}
	if decided.DecidedVia == nil || *decided.DecidedVia != TodoDecidedByOwner || decided.OwnerWords != nil {
		t.Fatalf("the owner's own choice reads as decided via %v, words %v", decided.DecidedVia, decided.OwnerWords)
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
	if plain := e.addTodo(chat, "Plain"); plain.Kind != TodoKindDecision || plain.Head != nil || plain.DecidedVia != nil {
		t.Fatalf("plain card = kind %q head %v via %v", plain.Kind, plain.Head, plain.DecidedVia)
	}
}

// The agent records a choice the owner typed: it lands only on an open card
// at the revision the owner answered, with an option of the card, and only
// when the owner's latest message since that revision naming the card by its
// number names that option and contains the quoted words, which name it too.
// The decision is the owner's, marked as recorded.
func TestRecordOwnerTodoChoice(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	first := e.addTodo(chat, "Merge M-12?")
	card := e.addTodo(chat, "Deploy the fix?")
	if first.Number != 1 || card.Number != 2 {
		t.Fatalf("numbers = %d, %d, want 1, 2", first.Number, card.Number)
	}
	task := e.fx.Task(t, e.agentA, testutil.Cols{"runtime_id": e.runtimeOf(e.agentA), "chat_session_id": chat.ChatSessionID, "status": "running"})

	record := func(key string, revision int, words string) (OwnerTodo, error) {
		return e.store.RecordOwnerTodoChoice(e.ctx, chat, card.ID, key, revision, words, task)
	}

	// Words nobody wrote, or only the agent or a batch wrote, are refused.
	if _, err := record("B", 1, "2B"); !errors.Is(err, ErrTodoNoOwnerWords) {
		t.Fatalf("no owner message: %v, want ErrTodoNoOwnerWords", err)
	}
	e.fx.Insert(t, "chat_message", testutil.Cols{"chat_session_id": chat.ChatSessionID, "role": "assistant", "content": "2B 吗？", "message_kind": "message"})
	e.fx.Insert(t, "chat_message", testutil.Cols{"chat_session_id": chat.ChatSessionID, "role": "user", "content": "batch: 2B", "message_kind": "router_batch"})
	if _, err := record("B", 1, "2B"); !errors.Is(err, ErrTodoNoOwnerWords) {
		t.Fatalf("words only the agent and a batch wrote: %v, want ErrTodoNoOwnerWords", err)
	}

	// Words that do not name the card by its number, or name another card,
	// are not recorded: the agent asks again.
	e.ownerSays(chat.ChatSessionID, "部署那张选 B")
	for _, words := range []string{"部署那张选 B", "1B", "12B"} {
		if _, err := record("B", 1, words); !errors.Is(err, ErrTodoInvalid) {
			t.Fatalf("words %q: %v, want ErrTodoInvalid", words, err)
		}
	}

	// An answer to an earlier revision does not carry over to the new one.
	e.ownerSays(chat.ChatSessionID, "2B")
	scope := "only main at 3f2a9c1"
	if _, err := e.store.UpdateOwnerTodo(e.ctx, chat, card.ID, 1, OwnerTodoInput{Scope: &scope}); err != nil {
		t.Fatal(err)
	}
	if _, err := record("B", 1, "2B"); !errors.Is(err, ErrTodoStale) {
		t.Fatalf("revision the owner answered is gone: %v, want ErrTodoStale", err)
	}
	if _, err := record("B", 2, "2B"); !errors.Is(err, ErrTodoNoOwnerWords) {
		t.Fatalf("words written before the current revision: %v, want ErrTodoNoOwnerWords", err)
	}

	// The owner's latest answer to the card counts: one that took the
	// choice back, or names two options, is not recorded as either.
	e.ownerSays(chat.ChatSessionID, "好的，2B，今晚上线")
	e.ownerSays(chat.ChatSessionID, "不对，2 选 A")
	if _, err := record("B", 2, "2B"); !errors.Is(err, ErrTodoChoiceUnclear) {
		t.Fatalf("a choice taken back: %v, want ErrTodoChoiceUnclear", err)
	}
	e.ownerSays(chat.ChatSessionID, "2A 还是 2B？我再想想")
	if _, err := record("A", 2, "2A"); !errors.Is(err, ErrTodoChoiceUnclear) {
		t.Fatalf("two options in the latest answer: %v, want ErrTodoChoiceUnclear", err)
	}

	e.ownerSays(chat.ChatSessionID, "就 2B 吧，今晚上线")
	if _, err := record("C", 2, "2C"); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("an option the card does not have: %v, want ErrTodoInvalid", err)
	}
	if _, err := record("B", 2, "  "); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("no owner words: %v, want ErrTodoInvalid", err)
	}
	if _, err := record("B", 2, "2B，今晚"); !errors.Is(err, ErrTodoNoOwnerWords) {
		t.Fatalf("words the latest answer does not contain: %v, want ErrTodoNoOwnerWords", err)
	}
	other := e.todoChat(e.agentB)
	if _, err := e.store.RecordOwnerTodoChoice(e.ctx, other, card.ID, "B", 2, "就 2B 吧", ""); !errors.Is(err, ErrTodoNotFound) {
		t.Fatalf("another agent's chat: %v, want ErrTodoNotFound", err)
	}

	got, err := record("B", 2, "就 2B 吧")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != TodoDecided || got.ChosenKey == nil || *got.ChosenKey != "B" || got.ChosenRevision == nil || *got.ChosenRevision != 2 ||
		got.DecidedBy == nil || *got.DecidedBy != e.user || got.DecidedVia == nil || *got.DecidedVia != TodoDecidedByAgent ||
		got.OwnerWords == nil || *got.OwnerWords != "就 2B 吧" || got.Number != 2 {
		t.Fatalf("recorded = %+v", got)
	}
	var recordedBy string
	if err := pool.QueryRow(e.ctx, `SELECT recorded_by_task::text FROM router_owner_todo_detail WHERE todo_id = $1`, card.ID).Scan(&recordedBy); err != nil || recordedBy != task {
		t.Fatalf("recorded by task %q (%v), want %s", recordedBy, err, task)
	}
	if _, err := record("A", 2, "2A"); !errors.Is(err, ErrTodoNotOpen) {
		t.Fatalf("recording again: %v, want ErrTodoNotOpen", err)
	}
	if _, err := e.store.DecideOwnerTodo(e.ctx, chat, card.ID, "A", 2); !errors.Is(err, ErrTodoNotOpen) {
		t.Fatalf("the owner choosing after the record: %v, want ErrTodoNotOpen", err)
	}
	if acked, err := e.store.AckOwnerTodo(e.ctx, chat, card.ID); err != nil || acked.Status != TodoAcked || acked.DecidedVia == nil || *acked.DecidedVia != TodoDecidedByAgent {
		t.Fatalf("ack of a recorded choice = %+v (%v)", acked, err)
	}

	// Numbers are never reused: card 2 closed, the next card is 3, so a
	// "2A" typed against a bar that still showed card 2 names no other card.
	later := e.addTodo(chat, "Close M-30?")
	if later.Number != 3 {
		t.Fatalf("next card number = %d, want 3", later.Number)
	}
	e.ownerSays(chat.ChatSessionID, "2A")
	if _, err := e.store.RecordOwnerTodoChoice(e.ctx, chat, later.ID, "A", 1, "2A", task); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("an answer to the closed card 2 on card 3: %v, want ErrTodoInvalid", err)
	}

	// An archived chat takes no recorded choice either.
	e.ownerSays(chat.ChatSessionID, "3A")
	e.fx.Exec(t, `UPDATE chat_session SET status = 'archived' WHERE id = $1`, chat.ChatSessionID)
	if _, err := e.store.RecordOwnerTodoChoice(e.ctx, chat, later.ID, "A", 1, "3A", task); !errors.Is(err, ErrTodoChatInactive) {
		t.Fatalf("archived chat: %v, want ErrTodoChatInactive", err)
	}
}

// A card's number is its place among all the chat's cards in the order they
// were written: closing a card renumbers none, and a chat iteration moves
// the numbers with the book.
func TestOwnerTodoNumbersStay(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	one := e.addTodo(chat, "One")
	two := e.addTodo(chat, "Two")
	if _, err := e.store.WithdrawOwnerTodo(e.ctx, chat, one.ID, "no longer needed"); err != nil {
		t.Fatal(err)
	}
	list, err := e.store.ListOwnerTodos(e.ctx, e.ws, chat.ChatSessionID, false)
	if err != nil || len(list) != 1 || list[0].ID != two.ID || list[0].Number != 2 {
		t.Fatalf("open cards after closing card 1 = %+v (%v)", list, err)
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
	moved, err := e.store.GetOwnerTodo(e.ctx, e.ws, next.ChatSessionID, two.ID)
	if err != nil || moved.Number != 2 {
		t.Fatalf("card 2 after the iteration = %+v (%v)", moved, err)
	}
	if three := e.addTodo(next, "Three"); three.Number != 3 {
		t.Fatalf("first card written in the new chat = %d, want 3", three.Number)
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
