// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700).

package agentrouter

import (
	"errors"
	"strings"
	"testing"
)

func TestOwnerTodoTurnNote(t *testing.T) {
	quiet := OwnerTodoTurnNote(2, 0, false)
	if !strings.Contains(quiet, "2 open item(s) and 0 new decision(s)") || strings.Contains(quiet, "todo ack") || strings.Contains(quiet, "todo record") {
		t.Errorf("note without decisions = %q", quiet)
	}
	withDecision := OwnerTodoTurnNote(0, 1, false)
	for _, want := range []string{"## Owner to-dos", "0 open item(s) and 1 new decision(s)", "`multica todo list`", "`multica todo ack <id>`", "Owner 待办账本"} {
		if !strings.Contains(withDecision, want) {
			t.Errorf("note with a decision lacks %q: %q", want, withDecision)
		}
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
