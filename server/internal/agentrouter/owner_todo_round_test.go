// Added by the mouse9527/multica fork: the owner's choices made close together on the to-do bar reach the agent in one message (M-794).

package agentrouter

import (
	"testing"
	"time"
)

// A round's submission names the round (its chat and start), whatever cards
// a hand-over claimed, so every hand-over of it shares one; another round or
// another chat does not, nor does a single card's own claim.
func TestOwnerTodoHandOverRoundSubmission(t *testing.T) {
	const chat = "0190f0aa-0000-7000-8000-0000000000c1"
	at := time.Date(2026, 12, 11, 6, 0, 0, 0, time.UTC)
	round := OwnerTodoHandOverRoundSubmission(chat, at)
	if round != OwnerTodoHandOverRoundSubmission(chat, at.In(time.FixedZone("UTC+8", 8*3600))) {
		t.Fatal("the round's submission depends on the time zone its start was read in")
	}
	for name, got := range map[string]string{
		"a later round":      OwnerTodoHandOverRoundSubmission(chat, at.Add(time.Microsecond)),
		"another chat":       OwnerTodoHandOverRoundSubmission("0190f0aa-0000-7000-8000-0000000000c2", at),
		"a card's own claim": OwnerTodoHandOverSubmission("0190f0aa-0000-7000-8000-00000000000a", chat, at),
	} {
		if got == round {
			t.Errorf("%s shares the round's submission", name)
		}
	}
}

// A choice made q whole milliseconds into a round that started on a 10 ms
// boundary is decided at start + q ms + floor(q/10) µs, which reads back as
// the round's start for every q, in any time zone.
func TestOwnerTodoRoundAt(t *testing.T) {
	start := time.Date(2026, 12, 11, 6, 0, 0, 120_000_000, time.UTC)
	for q := int64(0); q < 10000; q++ {
		at := start.Add(time.Duration(q)*time.Millisecond + time.Duration(q/10)*time.Microsecond)
		if got := OwnerTodoRoundAt(at.In(time.FixedZone("UTC+8", 8*3600))); !got.Equal(start) {
			t.Fatalf("q=%d: decided at %v reads as the round started at %v, want %v", q, at, got, start)
		}
	}
	// The next round's first choice reads as the next round.
	if next := start.Add(OwnerTodoUndoWindow); !OwnerTodoRoundAt(next).Equal(next) {
		t.Fatalf("the next round's start reads as %v", OwnerTodoRoundAt(next))
	}
}

// What is left of a round goes under a submission that names the cards in
// any order, and only those cards of that round.
func TestOwnerTodoHandOverRestSubmission(t *testing.T) {
	const a, b = "0190f0aa-0000-7000-8000-00000000000a", "0190f0aa-0000-7000-8000-00000000000b"
	round := OwnerTodoHandOverRoundSubmission("0190f0aa-0000-7000-8000-0000000000c1", time.Date(2026, 12, 11, 6, 0, 0, 0, time.UTC))
	rest := OwnerTodoHandOverRestSubmission(round, []string{a, b})
	if rest != OwnerTodoHandOverRestSubmission(round, []string{b, a}) {
		t.Fatal("the rest's submission depends on the order of its cards")
	}
	for name, got := range map[string]string{
		"the round's":         round,
		"fewer cards":         OwnerTodoHandOverRestSubmission(round, []string{a}),
		"another round's":     OwnerTodoHandOverRestSubmission(OwnerTodoHandOverRoundSubmission("0190f0aa-0000-7000-8000-0000000000c2", time.Date(2026, 12, 11, 6, 0, 0, 0, time.UTC)), []string{a, b}),
		"the rest's own rest": OwnerTodoHandOverRestSubmission(rest, []string{a, b}),
	} {
		if got == rest {
			t.Errorf("%s submission is the rest's", name)
		}
	}
}
