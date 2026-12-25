// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700).

package agentrouter

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestOwnerTodoCountsLine(t *testing.T) {
	const label = "[Owner to-dos · added by the platform, not written by the owner] "
	quiet := OwnerTodoCountsLine(2, 0, 0)
	if quiet != label+"This chat's to-do book has 2 open item(s) and 0 new decision(s) from the owner." {
		t.Errorf("line without decisions = %q", quiet)
	}
	withDecision := OwnerTodoCountsLine(0, 1, 0)
	for _, want := range []string{label, "0 open item(s) and 1 new decision(s)", "`multica todo list`", "`multica todo ack <id>`"} {
		if !strings.Contains(withDecision, want) {
			t.Errorf("line with a decision lacks %q: %q", want, withDecision)
		}
	}
	settling := OwnerTodoCountsLine(1, 0, 2)
	for _, want := range []string{"1 open item(s) and 0 new decision(s)", "2 more choice(s)", "`settling`", "do not act on them"} {
		if !strings.Contains(settling, want) {
			t.Errorf("line with settling choices lacks %q: %q", want, settling)
		}
	}
}

func TestOwnerTodoTurnNote(t *testing.T) {
	note := OwnerTodoTurnNote(false)
	for _, want := range []string{"## Owner to-dos", "Each turn's message opens with a line from the platform", "`multica todo list`", "`multica todo ack <id>`",
		"`settling`", "do not act on it", "choices made together in one message", "Owner 待办账本"} {
		if !strings.Contains(note, want) {
			t.Errorf("note lacks %q: %q", want, note)
		}
	}
	if strings.Contains(note, "todo record") {
		t.Errorf("a pilot chat's note mentions recording: %q", note)
	}
}

// A choice the owner can still undo reaches the agent as settling, without
// the option; once settled, and for any other item, the agent sees it as is.
func TestOwnerTodoForAgent(t *testing.T) {
	key, rev, by, via := "A", 2, "owner-1", TodoDecidedByOwner
	at := time.Now()
	decided := OwnerTodo{Status: TodoDecided, ChosenKey: &key, ChosenRevision: &rev, DecidedBy: &by, DecidedAt: &at, DecidedVia: &via, UndoLeftMs: 4000}
	seen := decided.ForAgent()
	if seen.Status != TodoSettling || seen.ChosenKey != nil || seen.ChosenRevision != nil || seen.DecidedBy != nil || seen.DecidedAt != nil || seen.DecidedVia != nil {
		t.Fatalf("settling choice as the agent sees it = %+v", seen)
	}
	if decided.ChosenKey == nil || decided.Status != TodoDecided {
		t.Fatal("ForAgent changed the owner's item")
	}
	decided.UndoLeftMs = 0
	if seen := decided.ForAgent(); seen.Status != TodoDecided || seen.ChosenKey == nil {
		t.Fatalf("settled choice as the agent sees it = %+v", seen)
	}
	if seen := (OwnerTodo{Status: TodoOpen, UndoLeftMs: 4000}).ForAgent(); seen.Status != TodoOpen {
		t.Fatalf("open item as the agent sees it = %+v", seen)
	}
}

// The window in Go and in SQL are the same span.
func TestOwnerTodoUndoWindowMatchesSQL(t *testing.T) {
	if want := fmt.Sprintf("interval '%d seconds'", int(OwnerTodoUndoWindow/time.Second)); ownerTodoUndoInterval != want {
		t.Fatalf("ownerTodoUndoInterval = %q, want %q", ownerTodoUndoInterval, want)
	}
}

func TestNormalizeTodoOptions(t *testing.T) {
	got, err := normalizeTodoOptions([]OwnerTodoOption{{Key: " A ", Label: " Merge ", Consequence: " ships "}, {Key: "B", Label: "Wait"}})
	if err != nil || len(got) != 2 || got[0] != (OwnerTodoOption{Key: "A", Label: "Merge", Consequence: "ships"}) {
		t.Fatalf("normalized = %+v (%v)", got, err)
	}
	many := make([]OwnerTodoOption, MaxTodoOptions+1)
	for i := range many {
		many[i] = OwnerTodoOption{Key: string(rune('A' + i)), Label: "x"}
	}
	if _, err := normalizeTodoOptions(many); !errors.Is(err, ErrTodoInvalid) {
		t.Errorf("%d options: %v, want ErrTodoInvalid", len(many), err)
	}
}

func TestOwnerTodoChosen(t *testing.T) {
	key := "B"
	todo := OwnerTodo{Options: []OwnerTodoOption{{Key: "A", Label: "Yes"}, {Key: "B", Label: "No"}}, ChosenKey: &key}
	if o, ok := todo.Chosen(); !ok || o.Label != "No" {
		t.Fatalf("chosen = %+v %v", o, ok)
	}
	if _, ok := (OwnerTodo{}).Chosen(); ok {
		t.Fatal("an undecided to-do has no choice")
	}
}
