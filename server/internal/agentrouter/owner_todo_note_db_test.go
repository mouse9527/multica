// Added by the mouse9527/multica fork: the owner's own words with a choice in the to-do book (M-795).

package agentrouter

import (
	"errors"
	"strings"
	"testing"
)

// noteOf reads the card's note row directly, whatever the card's state.
func (e *env) noteOf(id string) (string, bool) {
	e.t.Helper()
	var note string
	err := pool.QueryRow(e.ctx, `SELECT note FROM router_owner_todo_note WHERE todo_id = $1`, id).Scan(&note)
	if err != nil {
		return "", false
	}
	return note, true
}

// A note goes with the owner's choice on the card: hidden from the agent
// while the owner can undo the choice, read with it once it settled, taken
// back with an undo, replaced or dropped by the next choice, and kept when
// the agent acknowledges the decision.
func TestOwnerTodoNoteGoesWithTheChoice(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	todo := e.addTodo(chat, "Merge the release PR?")

	// Kept as written: leading spaces and the closing line break too.
	chosen, err := e.store.DecideOwnerTodoWithNote(e.ctx, chat, todo.ID, "A", 1, "  选 A，但周末再做 \n")
	if err != nil {
		t.Fatal(err)
	}
	if chosen.OwnerNote == nil || *chosen.OwnerNote != "  选 A，但周末再做 \n" || chosen.ChoseOther() {
		t.Fatalf("decided = %+v, want the note on option A as written", chosen)
	}
	if seen := chosen.ForAgent(); seen.Status != TodoSettling || seen.OwnerNote != nil {
		t.Fatalf("agent's view while settling = %+v, want no note", seen)
	}

	// Undone, the note goes back with the choice.
	undone, err := e.store.UndoOwnerTodoDecision(e.ctx, chat, todo.ID, *chosen.DecidedAt)
	if err != nil {
		t.Fatal(err)
	}
	if undone.OwnerNote != nil {
		t.Fatalf("undone = %+v, want no note", undone)
	}
	if note, ok := e.noteOf(todo.ID); ok {
		t.Fatalf("the note %q outlived the undo", note)
	}

	// Chosen again without words: nothing of the first note comes back.
	again, err := e.store.DecideOwnerTodo(e.ctx, chat, todo.ID, "B", 1)
	if err != nil {
		t.Fatal(err)
	}
	if again.OwnerNote != nil {
		t.Fatalf("second choice = %+v, want no note", again)
	}
	if _, err := e.store.UndoOwnerTodoDecision(e.ctx, chat, todo.ID, *again.DecidedAt); err != nil {
		t.Fatal(err)
	}

	// Chosen with a note, settled: the agent reads it and it stays once acknowledged.
	third, err := e.store.DecideOwnerTodoWithNote(e.ctx, chat, todo.ID, "B", 1, "等复审完再合")
	if err != nil {
		t.Fatal(err)
	}
	e.settle(third.ID)
	got, err := e.store.GetOwnerTodo(e.ctx, chat.WorkspaceID, chat.ChatSessionID, todo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if seen := got.ForAgent(); seen.Status != TodoDecided || seen.ChosenKey == nil || *seen.ChosenKey != "B" ||
		seen.OwnerNote == nil || *seen.OwnerNote != "等复审完再合" {
		t.Fatalf("agent's view once settled = %+v", seen)
	}
	list, err := e.store.ListOwnerTodos(e.ctx, chat.WorkspaceID, chat.ChatSessionID, false)
	if err != nil || len(list) != 1 || list[0].OwnerNote == nil || *list[0].OwnerNote != "等复审完再合" {
		t.Fatalf("list = %+v (%v)", list, err)
	}
	acked, err := e.store.AckOwnerTodo(e.ctx, chat, todo.ID)
	if err != nil || acked.OwnerNote == nil || *acked.OwnerNote != "等复审完再合" {
		t.Fatalf("acked = %+v (%v)", acked, err)
	}
}

// "Other, I write it myself": the owner's own answer instead of an option.
// It needs words; a card cannot offer the key as an option of its own.
func TestOwnerTodoOtherIsTheOwnersOwnAnswer(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	todo := e.addTodo(chat, "Deploy the fix?")

	for _, empty := range []string{"", "   \n"} {
		if _, err := e.store.DecideOwnerTodoWithNote(e.ctx, chat, todo.ID, OwnerTodoOtherKey, 1, empty); !errors.Is(err, ErrTodoInvalid) {
			t.Fatalf("other with %q: %v, want ErrTodoInvalid", empty, err)
		}
	}
	if len(OwnerTodoOtherKey) <= maxTodoKeyLen {
		t.Fatalf("the own answer's key %q fits an option key", OwnerTodoOtherKey)
	}
	if _, err := e.store.DecideOwnerTodoWithNote(e.ctx, chat, todo.ID, "A", 1, strings.Repeat("长", MaxOwnerTodoNoteLen+1)); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("a note over the limit: %v, want ErrTodoInvalid", err)
	}
	if got, err := e.store.GetOwnerTodo(e.ctx, chat.WorkspaceID, chat.ChatSessionID, todo.ID); err != nil || got.Status != TodoOpen {
		t.Fatalf("after the refusals = %+v (%v), want it open", got, err)
	}
	// An option key that is not the card's is still refused.
	if _, err := e.store.DecideOwnerTodoWithNote(e.ctx, chat, todo.ID, "Z", 1, "whatever"); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("an unknown option: %v, want ErrTodoInvalid", err)
	}
	// The other key on a stale revision is refused like any choice.
	if _, err := e.store.DecideOwnerTodoWithNote(e.ctx, chat, todo.ID, OwnerTodoOtherKey, 2, "先只发 staging"); !errors.Is(err, ErrTodoStale) {
		t.Fatalf("other on a stale revision: %v, want ErrTodoStale", err)
	}

	own, err := e.store.DecideOwnerTodoWithNote(e.ctx, chat, todo.ID, OwnerTodoOtherKey, 1, "先只发 staging，下周再上 prod")
	if err != nil {
		t.Fatal(err)
	}
	if !own.ChoseOther() || own.OwnerNote == nil || *own.OwnerNote != "先只发 staging，下周再上 prod" {
		t.Fatalf("own answer = %+v", own)
	}
	if option, ok := own.Chosen(); !ok || option.Key != OwnerTodoOtherKey || option.Label != "" {
		t.Fatalf("chosen = %+v, %v", option, ok)
	}
	e.settle(todo.ID)
	got, err := e.store.GetOwnerTodo(e.ctx, chat.WorkspaceID, chat.ChatSessionID, todo.ID)
	if err != nil || !got.ForAgent().ChoseOther() || got.ForAgent().OwnerNote == nil {
		t.Fatalf("agent's view of the own answer = %+v (%v)", got.ForAgent(), err)
	}

	// No card can have an option keyed like the owner's own answer: it is
	// longer than any option key.
	in := sampleTodo("Uses the own answer's key")
	in.Options = append(in.Options, OwnerTodoOption{Key: OwnerTodoOtherKey, Label: "Something else"})
	if _, err := e.store.AddOwnerTodo(e.ctx, chat, "", in); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("a card with option %q: %v, want ErrTodoInvalid", OwnerTodoOtherKey, err)
	}
}

// A card whose agent named an option "_other", or "other", keeps it as an
// ordinary option: chosen without words, it is that option, never the
// owner's own answer.
func TestOwnerTodoOptionsNamedOtherStayOptions(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	in := sampleTodo("Which way?")
	in.Options = append(in.Options, OwnerTodoOption{Key: "_other", Label: "Something else"}, OwnerTodoOption{Key: "other", Label: "Anything"})
	todo, err := e.store.AddOwnerTodo(e.ctx, chat, "", in)
	if err != nil {
		t.Fatalf("a card with options _other and other: %v", err)
	}
	chosen, err := e.store.DecideOwnerTodo(e.ctx, chat, todo.ID, "_other", 1)
	if err != nil {
		t.Fatal(err)
	}
	if chosen.ChoseOther() || chosen.OwnerNote != nil {
		t.Fatalf("decided = %+v, want the option _other, not an own answer", chosen)
	}
	if option, ok := chosen.Chosen(); !ok || option.Label != "Something else" {
		t.Fatalf("chosen = %+v, %v", option, ok)
	}
}

// A chat iteration moves the card and the owner's words with it.
func TestOwnerTodoNoteMovesWithTheBook(t *testing.T) {
	e := newEnv(t)
	from := e.todoChat(e.agentA)
	to := e.todoChat(e.agentA)
	todo := e.addTodo(from, "Merge?")
	if _, err := e.store.DecideOwnerTodoWithNote(e.ctx, from, todo.ID, "A", 1, "合完告诉我"); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := MoveOwnerTodos(e.ctx, tx, e.ws, from.ChatSessionID, to.ChatSessionID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(e.ctx); err != nil {
		t.Fatal(err)
	}
	got, err := e.store.GetOwnerTodo(e.ctx, e.ws, to.ChatSessionID, todo.ID)
	if err != nil || got.OwnerNote == nil || *got.OwnerNote != "合完告诉我" {
		t.Fatalf("moved card = %+v (%v)", got, err)
	}
}

// The turn note of a chat with the book says how to read the owner's words
// with a choice; a chat without the book is unchanged.
func TestTurnNoteExplainsTheOwnersWords(t *testing.T) {
	scopes := []chatTurnScope{{SubscriptionID: "sub-1", Label: "issue tree M-45", Enabled: true}}
	book := buildChatTurnNote(scopes, true)
	for _, want := range []string{"`owner_note`", "`_owner_own_answer`", "ask them in the chat before acting, never guess", "with the owner's words word for word"} {
		if !strings.Contains(book, want) {
			t.Errorf("turn note with the book lacks %q", want)
		}
	}
	if off := buildChatTurnNote(scopes, false); strings.Contains(off, "owner_note") {
		t.Error("turn note without the book mentions the owner's words")
	}
}
