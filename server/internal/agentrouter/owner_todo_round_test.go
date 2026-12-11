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
