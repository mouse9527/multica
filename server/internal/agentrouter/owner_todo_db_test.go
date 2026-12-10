// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700).

package agentrouter

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/multica-ai/multica/server/internal/testutil"
)

func (e *env) todoChat(agentID string, over ...testutil.Cols) OwnerTodoChat {
	e.t.Helper()
	chat := e.fx.ChatSession(e.t, agentID, over...)
	return OwnerTodoChat{WorkspaceID: e.ws, ChatSessionID: chat, AgentID: agentID, OwnerUserID: e.user}
}

func strp(s string) *string { return &s }

func sampleTodo(title string) OwnerTodoInput {
	return OwnerTodoInput{
		Title: strp(title), Why: strp("the release waits on it"),
		Options: []OwnerTodoOption{
			{Key: "A", Label: "Merge now", Consequence: "ships today"},
			{Key: "B", Label: "Wait", Consequence: "ships next week"},
		},
		Recommendation: strp("A: the checks are green"), NotCovered: strp("deploying"), Scope: strp("HEAD abc123"),
	}
}

func (e *env) addTodo(chat OwnerTodoChat, title string) OwnerTodo {
	e.t.Helper()
	t, err := e.store.AddOwnerTodo(e.ctx, chat, "", sampleTodo(title))
	if err != nil {
		e.t.Fatalf("add to-do: %v", err)
	}
	return t
}

// The agent writes a card, the owner picks an option on the revision they
// saw, and the agent acknowledges it once it acted on it.
func TestOwnerTodoLifecycle(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	issue := e.issue("todo issue")
	in := sampleTodo("Merge the release PR?")
	in.IssueID = &issue
	todo, err := e.store.AddOwnerTodo(e.ctx, chat, "", in)
	if err != nil {
		t.Fatal(err)
	}
	if todo.Status != TodoOpen || todo.Revision != 1 || len(todo.Options) != 2 || todo.IssueID == nil || *todo.IssueID != issue ||
		todo.IssueIdentifier == nil || *todo.IssueIdentifier == "" || todo.OwnerUserID != e.user || todo.AgentID != e.agentA {
		t.Fatalf("added to-do = %+v", todo)
	}

	open, decided, _, err := e.store.OwnerTodoCounts(e.ctx, e.ws, chat.ChatSessionID)
	if err != nil || open != 1 || decided != 0 {
		t.Fatalf("counts = %d open, %d decided (%v)", open, decided, err)
	}
	if _, err := e.store.AckOwnerTodo(e.ctx, chat, todo.ID); !errors.Is(err, ErrTodoNotDecided) {
		t.Fatalf("ack before a decision: %v, want ErrTodoNotDecided", err)
	}

	got, err := e.store.DecideOwnerTodo(e.ctx, chat, todo.ID, "B", 1)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != TodoDecided || got.ChosenKey == nil || *got.ChosenKey != "B" || got.ChosenRevision == nil || *got.ChosenRevision != 1 ||
		got.DecidedBy == nil || *got.DecidedBy != e.user || got.DecidedAt == nil {
		t.Fatalf("decided to-do = %+v", got)
	}
	if option, ok := got.Chosen(); !ok || option.Label != "Wait" {
		t.Fatalf("chosen option = %+v", option)
	}
	// A choice on the card settles after the undo window (M-741).
	if open, decided, settling, _ := e.store.OwnerTodoCounts(e.ctx, e.ws, chat.ChatSessionID); open != 0 || decided != 0 || settling != 1 {
		t.Fatalf("after the decision: %d open, %d decided, %d settling", open, decided, settling)
	}
	e.settle(todo.ID)
	if open, decided, settling, _ := e.store.OwnerTodoCounts(e.ctx, e.ws, chat.ChatSessionID); open != 0 || decided != 1 || settling != 0 {
		t.Fatalf("once settled: %d open, %d decided, %d settling", open, decided, settling)
	}

	acked, err := e.store.AckOwnerTodo(e.ctx, chat, todo.ID)
	if err != nil || acked.Status != TodoAcked || acked.AckedAt == nil {
		t.Fatalf("ack = %+v (%v)", acked, err)
	}
	if again, err := e.store.AckOwnerTodo(e.ctx, chat, todo.ID); err != nil || again.Status != TodoAcked {
		t.Fatalf("a second ack must return the item unchanged: %+v (%v)", again, err)
	}
	if list, _ := e.store.ListOwnerTodos(e.ctx, e.ws, chat.ChatSessionID, false); len(list) != 0 {
		t.Fatalf("acked items stay out of the default list: %+v", list)
	}
	if list, _ := e.store.ListOwnerTodos(e.ctx, e.ws, chat.ChatSessionID, true); len(list) != 1 || list[0].ID != todo.ID {
		t.Fatalf("the full list keeps acked items: %+v", list)
	}
}

// A choice made on a card the agent changed since is refused, and so is an
// option the card does not have.
func TestOwnerTodoRefusesAStaleCard(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	todo := e.addTodo(chat, "Deploy?")

	updated, err := e.store.UpdateOwnerTodo(e.ctx, chat, todo.ID, 1, OwnerTodoInput{
		Options: []OwnerTodoOption{{Key: "A", Label: "Deploy to staging only", Consequence: "no prod"}, {Key: "B", Label: "Wait"}},
	})
	if err != nil || updated.Revision != 2 || updated.Options[0].Label != "Deploy to staging only" || updated.Title != "Deploy?" {
		t.Fatalf("update = %+v (%v)", updated, err)
	}
	if _, err := e.store.UpdateOwnerTodo(e.ctx, chat, todo.ID, 1, OwnerTodoInput{Title: strp("x")}); !errors.Is(err, ErrTodoStale) {
		t.Fatalf("agent update on an old revision: %v, want ErrTodoStale", err)
	}
	if _, err := e.store.DecideOwnerTodo(e.ctx, chat, todo.ID, "A", 1); !errors.Is(err, ErrTodoStale) {
		t.Fatalf("choice on revision 1: %v, want ErrTodoStale", err)
	}
	if _, err := e.store.DecideOwnerTodo(e.ctx, chat, todo.ID, "C", 2); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("unknown option: %v, want ErrTodoInvalid", err)
	}
	if got, _ := e.store.GetOwnerTodo(e.ctx, e.ws, chat.ChatSessionID, todo.ID); got.Status != TodoOpen {
		t.Fatalf("refused choices changed the item: %+v", got)
	}
	if _, err := e.store.DecideOwnerTodo(e.ctx, chat, todo.ID, "A", 2); err != nil {
		t.Fatalf("choice on the current revision: %v", err)
	}
	if _, err := e.store.UpdateOwnerTodo(e.ctx, chat, todo.ID, 0, OwnerTodoInput{Title: strp("x")}); !errors.Is(err, ErrTodoNotOpen) {
		t.Fatalf("update after the decision: %v, want ErrTodoNotOpen", err)
	}
	if _, err := e.store.WithdrawOwnerTodo(e.ctx, chat, todo.ID, "gone"); !errors.Is(err, ErrTodoNotOpen) {
		t.Fatalf("withdraw after the decision: %v, want ErrTodoNotOpen", err)
	}
}

// Two concurrent choices on the same card land once.
func TestOwnerTodoConcurrentChoicesLandOnce(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	todo := e.addTodo(chat, "Pick one")

	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			key := "A"
			if i%2 == 1 {
				key = "B"
			}
			_, errs[i] = e.store.DecideOwnerTodo(e.ctx, chat, todo.ID, key, 1)
		}(i)
	}
	close(start)
	wg.Wait()
	landed := 0
	for _, err := range errs {
		switch {
		case err == nil:
			landed++
		case !errors.Is(err, ErrTodoNotOpen):
			t.Errorf("a losing choice failed with %v, want ErrTodoNotOpen", err)
		}
	}
	if landed != 1 {
		t.Fatalf("%d choices landed, want exactly 1", landed)
	}
}

// A card is reachable only through its own chat: another chat of the same
// agent and owner, another agent and another owner all get not found.
func TestOwnerTodoIsBoundToItsChat(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	todo := e.addTodo(chat, "Only here")
	sameAgentOtherChat := e.todoChat(e.agentA)
	otherAgent := e.todoChat(e.agentB)
	otherOwner := chat
	otherOwner.OwnerUserID = e.fx.User(t, "someone else", "todo-other-"+todo.ID+"@example.test")

	for name, c := range map[string]OwnerTodoChat{"same agent, other chat": sameAgentOtherChat, "other agent's chat": otherAgent, "other owner": otherOwner} {
		if _, err := e.store.DecideOwnerTodo(e.ctx, c, todo.ID, "A", 1); !errors.Is(err, ErrTodoNotFound) {
			t.Errorf("%s: decide = %v, want ErrTodoNotFound", name, err)
		}
	}
	wrongAgent := chat
	wrongAgent.AgentID = e.agentB
	if _, err := e.store.WithdrawOwnerTodo(e.ctx, wrongAgent, todo.ID, ""); !errors.Is(err, ErrTodoNotFound) {
		t.Errorf("another agent withdraws: %v, want ErrTodoNotFound", err)
	}
	if _, err := e.store.AddOwnerTodo(e.ctx, wrongAgent, "", sampleTodo("not my chat")); !errors.Is(err, ErrTodoNotFound) {
		t.Errorf("another agent writes into the chat: %v, want ErrTodoNotFound", err)
	}
	if list, _ := e.store.ListOwnerTodos(e.ctx, e.ws, sameAgentOtherChat.ChatSessionID, true); len(list) != 0 {
		t.Errorf("another chat of the same agent lists %d items, want none", len(list))
	}
	if got, _ := e.store.GetOwnerTodo(e.ctx, e.ws, chat.ChatSessionID, todo.ID); got.Status != TodoOpen {
		t.Fatalf("refused writes changed the item: %+v", got)
	}
}

// MoveOwnerTodos carries the whole book to the new chat: open and decided
// items alike, and the old chat's card can no longer be decided.
func TestMoveOwnerTodosCarriesTheBook(t *testing.T) {
	e := newEnv(t)
	from := e.todoChat(e.agentA)
	to := e.todoChat(e.agentA)
	open := e.addTodo(from, "Still open")
	decided := e.addTodo(from, "Decided, not acked")
	if _, err := e.store.DecideOwnerTodo(e.ctx, from, decided.ID, "A", 1); err != nil {
		t.Fatal(err)
	}
	untouched := e.addTodo(e.todoChat(e.agentA), "Another chat's")

	tx, err := pool.Begin(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	n, err := MoveOwnerTodos(e.ctx, tx, e.ws, from.ChatSessionID, to.ChatSessionID)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(e.ctx); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("moved %d items, want 2", n)
	}
	if left, _ := e.store.ListOwnerTodos(e.ctx, e.ws, from.ChatSessionID, true); len(left) != 0 {
		t.Fatalf("the old chat keeps %d items", len(left))
	}
	if nOpen, nDecided, nSettling, _ := e.store.OwnerTodoCounts(e.ctx, e.ws, to.ChatSessionID); nOpen != 1 || nDecided+nSettling != 1 {
		t.Fatalf("new chat counts = %d open, %d decided, %d settling; want 1 open and 1 decided or settling", nOpen, nDecided, nSettling)
	}
	if _, err := e.store.DecideOwnerTodo(e.ctx, from, open.ID, "A", 1); !errors.Is(err, ErrTodoNotFound) {
		t.Fatalf("choice on the old chat's card: %v, want ErrTodoNotFound", err)
	}
	if _, err := e.store.DecideOwnerTodo(e.ctx, to, open.ID, "A", 1); err != nil {
		t.Fatalf("choice in the new chat: %v", err)
	}
	e.settle(decided.ID)
	if _, err := e.store.AckOwnerTodo(e.ctx, to, decided.ID); err != nil {
		t.Fatalf("ack in the new chat: %v", err)
	}
	if got, err := e.store.GetOwnerTodo(e.ctx, e.ws, untouched.ChatSessionID, untouched.ID); err != nil || got.Status != TodoOpen {
		t.Fatalf("another chat's item moved or changed: %+v (%v)", got, err)
	}
}

// An archived chat takes no new items.
func TestOwnerTodoRefusesAnArchivedChat(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA, testutil.Cols{"status": "archived"})
	if _, err := e.store.AddOwnerTodo(e.ctx, chat, "", sampleTodo("too late")); !errors.Is(err, ErrTodoChatInactive) {
		t.Fatalf("add to an archived chat: %v, want ErrTodoChatInactive", err)
	}
}

func TestOwnerTodoValidation(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	for name, in := range map[string]OwnerTodoInput{
		"no title":      {Options: sampleTodo("").Options},
		"no options":    {Title: strp("t")},
		"duplicate key": {Title: strp("t"), Options: []OwnerTodoOption{{Key: "A", Label: "x"}, {Key: "A", Label: "y"}}},
		"no label":      {Title: strp("t"), Options: []OwnerTodoOption{{Key: "A"}}},
		"long key":      {Title: strp("t"), Options: []OwnerTodoOption{{Key: "AAAAAAAAAAAAAAAAA", Label: "x"}}},
	} {
		if _, err := e.store.AddOwnerTodo(e.ctx, chat, "", in); !errors.Is(err, ErrTodoInvalid) {
			t.Errorf("%s: %v, want ErrTodoInvalid", name, err)
		}
	}
}

// A chat is in the pilot when it is listed, or when an iteration carried the
// pilot to it from a listed chat; Router subscriptions play no part, so the
// agent's other chats stay outside it, also when the pilot chat's
// subscription is rebound to one of them.
func TestChatInOwnerTodoPilot(t *testing.T) {
	e := newEnv(t)
	sub := e.subscribe(e.agentA, ScopeIssueTree, e.issue("pilot root"))
	chat := e.bindChat(sub)
	otherChat := e.bindChat(e.subscribe(e.agentA, ScopeIssueTree, e.issue("other root")))
	plain := e.fx.ChatSession(t, e.agentA)
	pilot := []string{chat}

	inPilot := func(c string, list []string) bool {
		t.Helper()
		got, err := e.store.ChatInOwnerTodoPilot(e.ctx, e.ws, c, list)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if !inPilot(chat, pilot) || inPilot(otherChat, pilot) || inPilot(plain, pilot) || inPilot(chat, nil) {
		t.Fatal("only the listed chat is in the pilot")
	}
	if _, err := e.store.Update(e.ctx, e.ws, sub.ID, UpdateParams{AnchorChatSessionID: &otherChat, Change: testChange}); err != nil {
		t.Fatal(err)
	}
	if !inPilot(chat, pilot) || inPilot(otherChat, pilot) {
		t.Fatal("rebinding the pilot chat's subscription moved the pilot")
	}
}

// A pilot has one holder and moves with the book: a listed chat's first
// iteration hands it to the new chat, later iterations move it on also with
// nothing listed (the book switched off meanwhile), and the listed chat,
// restored from the archive, neither holds it nor takes it back by being
// iterated again. A chat outside the pilot carries nothing, and a pilot ends
// when its chat is no longer listed.
func TestCarryOwnerTodoPilot(t *testing.T) {
	e := newEnv(t)
	root := e.fx.ChatSession(t, e.agentA)
	second := e.fx.ChatSession(t, e.agentA)
	third := e.fx.ChatSession(t, e.agentA)
	again := e.fx.ChatSession(t, e.agentA)
	outside := e.fx.ChatSession(t, e.agentA)
	outsideNext := e.fx.ChatSession(t, e.agentA)
	pilot := []string{root}

	carry := func(from, to string, list []string) bool {
		t.Helper()
		tx, err := pool.Begin(e.ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		carried, err := CarryOwnerTodoPilot(e.ctx, tx, e.ws, from, to, list)
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(e.ctx); err != nil {
			t.Fatal(err)
		}
		return carried
	}
	holders := func() (got []string) {
		t.Helper()
		for _, c := range []string{root, second, third, again, outside, outsideNext} {
			in, err := e.store.ChatInOwnerTodoPilot(e.ctx, e.ws, c, pilot)
			if err != nil {
				t.Fatal(err)
			}
			if in {
				got = append(got, c)
			}
		}
		return got
	}
	want := func(step string, chats ...string) {
		t.Helper()
		if got := holders(); !reflect.DeepEqual(got, chats) {
			t.Fatalf("%s: pilot held by %v, want %v", step, got, chats)
		}
	}

	want("before any iteration", root)
	if carry(outside, outsideNext, pilot) {
		t.Fatal("the pilot was carried from a chat outside it")
	}
	want("after iterating a chat outside the pilot", root)
	if !carry(root, second, pilot) {
		t.Fatal("the listed chat's iteration did not carry its pilot")
	}
	want("after the first iteration", second)
	if !carry(second, third, nil) {
		t.Fatal("with nothing listed, the iteration did not move the pilot on")
	}
	want("after an iteration with the book off", third)
	// The listed chat is restored from the archive and iterated again.
	if carry(root, again, pilot) {
		t.Fatal("the restored listed chat took its pilot back")
	}
	want("after iterating the restored listed chat", third)
	if in, err := e.store.ChatInOwnerTodoPilot(e.ctx, e.ws, third, []string{outside}); err != nil || in {
		t.Fatalf("a pilot outlived its listing: %v (%v)", in, err)
	}
}

// A choice on an archived chat's card is refused and leaves the card open.
func TestOwnerTodoArchivedChatTakesNoDecision(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	todo := e.addTodo(chat, "Before archiving")
	e.fx.Exec(t, `UPDATE chat_session SET status = 'archived' WHERE id = $1`, chat.ChatSessionID)
	if _, err := e.store.DecideOwnerTodo(e.ctx, chat, todo.ID, "A", 1); !errors.Is(err, ErrTodoChatInactive) {
		t.Fatalf("choice on an archived chat: %v, want ErrTodoChatInactive", err)
	}
	if got, err := e.store.GetOwnerTodo(e.ctx, e.ws, chat.ChatSessionID, todo.ID); err != nil || got.Status != TodoOpen {
		t.Fatalf("card after the refused choice = %+v (%v), want it open", got, err)
	}
}

// A choice that arrives while the chat is being archived waits for the
// archive and is then refused: it never lands on an archived chat.
func TestOwnerTodoChoiceRacingAnArchive(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	todo := e.addTodo(chat, "Racing the archive")

	archive, err := pool.Begin(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = archive.Rollback(context.Background()) }()
	var archivePID int
	if err := archive.QueryRow(e.ctx, `SELECT pg_backend_pid()`).Scan(&archivePID); err != nil {
		t.Fatal(err)
	}
	if _, err := archive.Exec(e.ctx, `UPDATE chat_session SET status = 'archived', updated_at = now() WHERE id = $1`, chat.ChatSessionID); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := e.store.DecideOwnerTodo(e.ctx, chat, todo.ID, "A", 1)
		done <- err
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting int
		if err := pool.QueryRow(e.ctx, `SELECT count(*) FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid))`, archivePID).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("the choice did not wait for the archive: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the choice never waited for the archive")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := archive.Commit(e.ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, ErrTodoChatInactive) {
		t.Fatalf("choice racing the archive: %v, want ErrTodoChatInactive", err)
	}
	if got, err := e.store.GetOwnerTodo(e.ctx, e.ws, chat.ChatSessionID, todo.ID); err != nil || got.Status != TodoOpen {
		t.Fatalf("card after the race = %+v (%v), want it open", got, err)
	}
}

// A refused choice answers once the pool has a single connection: the
// transaction ends before the refusal is diagnosed, so it never waits for a
// second connection.
func TestOwnerTodoRefusalNeedsOneConnection(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	todo := e.addTodo(chat, "One connection")
	cfg := pool.Config().Copy()
	cfg.MaxConns, cfg.MinConns = 1, 0
	one, err := pgxpool.NewWithConfig(e.ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	store := NewStore(one, one)
	ctx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
	defer cancel()
	if _, err := store.DecideOwnerTodo(ctx, chat, todo.ID, "A", 2); !errors.Is(err, ErrTodoStale) {
		t.Fatalf("stale choice through one connection: %v, want ErrTodoStale", err)
	}
	if _, err := store.DecideOwnerTodo(ctx, chat, todo.ID, "A", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DecideOwnerTodo(ctx, chat, todo.ID, "B", 1); !errors.Is(err, ErrTodoNotOpen) {
		t.Fatalf("second choice through one connection: %v, want ErrTodoNotOpen", err)
	}
}
