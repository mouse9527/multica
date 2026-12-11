// Added by the mouse9527/multica fork: the owner's choices made close together on the to-do bar reach the agent in one message (M-794).

package agentrouter

import (
	"slices"
	"testing"
	"time"
)

func TestOwnerTodoRound(t *testing.T) {
	const chat = "0190f0aa-0000-7000-8000-0000000000c1"
	t0 := time.Date(2026, 12, 11, 6, 0, 0, 0, time.UTC)
	settled := func(id string, after time.Duration) ownerTodoRoundPending {
		return ownerTodoRoundPending{id: id, decidedAt: t0.Add(after)}
	}
	settling := func(id string, after, left time.Duration) ownerTodoRoundPending {
		return ownerTodoRoundPending{id: id, decidedAt: t0.Add(after), left: left}
	}
	ids := func(ps []ownerTodoRoundPending) []string {
		out := []string{}
		for _, p := range ps {
			out = append(out, p.id)
		}
		return out
	}
	claimedHere := settled("c", 2*time.Second)
	claimedHere.mark = OwnerTodoHandOverSubmission("c", chat, claimedHere.decidedAt)
	claimedElsewhere := settled("d", 3*time.Second)
	claimedElsewhere.mark = OwnerTodoHandOverSubmission("d", "0190f0aa-0000-7000-8000-0000000000c2", claimedElsewhere.decidedAt)
	sent := settled("e", 4*time.Second)
	sent.mark = "0190f0aa-0000-7000-8000-0000000000ee"

	for _, c := range []struct {
		name     string
		read     []ownerTodoRoundPending
		wantDue  []string
		wantWait time.Duration
	}{
		{"nothing", nil, []string{}, 0},
		{"only a choice still settling", []ownerTodoRoundPending{settling("a", 0, 3*time.Second)}, []string{}, 0},
		{"one settled choice goes alone", []ownerTodoRoundPending{settled("a", 0)}, []string{"a"}, 0},
		{"settled choices of the round go together", []ownerTodoRoundPending{settled("a", 0), settled("b", 9*time.Second)}, []string{"a", "b"}, 0},
		{"a choice of the round still settling is waited for",
			[]ownerTodoRoundPending{settled("a", 0), settling("b", 6*time.Second, 4*time.Second), settling("c", 9*time.Second, 7*time.Second)},
			[]string{}, 7 * time.Second},
		{"a choice after the round is not waited for",
			[]ownerTodoRoundPending{settled("a", 0), settling("b", 10*time.Second, 9*time.Second)}, []string{"a"}, 0},
		{"a card claimed for this chat is handed over again; one claimed elsewhere or sent is not",
			[]ownerTodoRoundPending{settled("a", 0), claimedHere, claimedElsewhere, sent}, []string{"a", "c"}, 0},
	} {
		due, wait := ownerTodoRound(chat, c.read)
		if got := ids(due); wait != c.wantWait || !slices.Equal(got, c.wantDue) {
			t.Errorf("%s: round = %v, wait %v; want %v, wait %v", c.name, got, wait, c.wantDue, c.wantWait)
		}
	}
}

func TestOwnerTodoHandOverRoundSubmission(t *testing.T) {
	const chat = "0190f0aa-0000-7000-8000-0000000000c1"
	at := time.Date(2026, 12, 11, 6, 0, 0, 0, time.UTC)
	later := at.Add(3 * time.Second)
	a := OwnerTodo{ID: "0190f0aa-0000-7000-8000-00000000000a", DecidedAt: &at}
	b := OwnerTodo{ID: "0190f0aa-0000-7000-8000-00000000000b", DecidedAt: &later}

	// One choice goes under its own submission, as before rounds.
	if got := OwnerTodoHandOverRoundSubmission(chat, []OwnerTodo{a}); got != OwnerTodoHandOverSubmission(a.ID, chat, at) {
		t.Fatalf("one choice's submission = %s, want its own", got)
	}
	// The same choices in any order share one; other choices, another time
	// or another chat do not.
	ab := OwnerTodoHandOverRoundSubmission(chat, []OwnerTodo{a, b})
	if ab != OwnerTodoHandOverRoundSubmission(chat, []OwnerTodo{b, a}) {
		t.Fatal("the round's submission depends on the order of its choices")
	}
	again := b
	other := later.Add(time.Microsecond)
	again.DecidedAt = &other
	for name, got := range map[string]string{
		"a single choice of it": OwnerTodoHandOverRoundSubmission(chat, []OwnerTodo{a}),
		"a choice made again":   OwnerTodoHandOverRoundSubmission(chat, []OwnerTodo{a, again}),
		"another chat":          OwnerTodoHandOverRoundSubmission("0190f0aa-0000-7000-8000-0000000000c2", []OwnerTodo{a, b}),
	} {
		if got == ab {
			t.Errorf("%s shares the round's submission", name)
		}
	}
}
