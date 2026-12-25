// Added by the mouse9527/multica fork: chat batches without what the session already has, and a batch's events for the chat carryover (M-1113).

package agentrouter

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

const (
	deltaSub       = "00000000-0000-7000-8000-000000000001"
	deltaStateLine = "- RT-101 waits on review; next step is the merge.\n"
)

// deltaInput is a chat batch of a busy subscription: one event, 30 open
// issues and a 7 KB state, with the quiet, slim and to-do book rules on.
func deltaInput(revision int64) noteInput {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	agent := "agent"
	in := noteInput{
		sub:       dispatchSub{ID: deltaSub, State: strings.Repeat(deltaStateLine, 140), StateRevision: revision},
		anchorKey: "RT-1", scopeLabel: "project Example", now: now,
		chat: true, quiet: true, slim: true, book: true, inflightTotal: 30,
		batch: batch{events: []batchEvent{{ID: "1", Kind: KindStatusChanged, IssueKey: "RT-101", IssueTitle: "Example issue 101",
			ActorType: &agent, ActorName: "Builder", Payload: map[string]any{"from": "todo", "to": "in_progress"}, OccurredAt: now}}},
	}
	for i := 1; i <= 30; i++ {
		in.inflight = append(in.inflight, inFlightIssue{Key: fmt.Sprintf("RT-%d", 100+i), Title: fmt.Sprintf("Example issue %d with a title of usual length", 100+i),
			Status: "in_progress", AssigneeType: &agent, AssigneeName: "Builder", UpdatedAt: now.Add(-time.Duration(i) * time.Hour)})
	}
	return in
}

func mustSlim(t *testing.T, content, last, previous string) string {
	t.Helper()
	slim, ok := slimChatBatch(content, last, previous)
	if !ok {
		t.Fatalf("batch was not shortened:\n%s", content)
	}
	return slim
}

func TestSplitChatBatchLosesNothing(t *testing.T) {
	note := buildNote(deltaInput(3))
	s, ok := splitChatBatch(note)
	if !ok || s.subscriptionID != deltaSub {
		t.Fatalf("split = %+v, %v", s, ok)
	}
	if s.head+s.rules+s.events+s.issues+s.state != note {
		t.Fatal("the sections are not the batch")
	}
	anchor := deltaInput(3)
	anchor.chat = false
	for name, content := range map[string]string{"anchor run": buildNote(anchor), "owner message": "hello", "label only": RouterBatchLabel + "\nhello"} {
		if _, ok := splitChatBatch(content); ok {
			t.Errorf("%s was read as a chat batch", name)
		}
	}
}

// Nothing changed since the previous batch: the rules, the issues and the
// state are not repeated, and what a turn must not miss still is.
func TestSlimChatBatchUnchanged(t *testing.T) {
	prev := buildNote(deltaInput(3))
	next := deltaInput(3)
	next.now = next.now.Add(2 * time.Hour) // only the ages move
	slim := mustSlim(t, buildNote(next), prev, prev)
	for _, want := range []string{
		RouterBatchLabel + "\n" + batchHeadPrefix + deltaSub,
		"the owner did not",
		"`" + QuietReplyMarker + "`",
		"`multica todo add`",
		"`multica router guide`",
		"RT-101 status_changed todo -> in_progress by agent Builder",
		"Open issues in scope (30 of 30)",
		"- no change\n",
		"`multica router scope " + deltaSub + "`",
		"State (revision 3)",
		"`multica router state set " + deltaSub + " --expect-revision 3 --state-file <path>`",
		"`multica router state get " + deltaSub + "`",
	} {
		if !strings.Contains(slim, want) {
			t.Errorf("slim batch lacks %q:\n%s", want, slim)
		}
	}
	for _, gone := range []string{deltaStateLine, routerBoundaryCore, "- RT-102 ["} {
		if strings.Contains(slim, gone) {
			t.Errorf("slim batch repeats %q", gone)
		}
	}
}

// The to-do rule stays in every combination of the rule flags for a chat with
// the book; a chat without one is never told to use it outright.
func TestSlimChatBatchKeepsTheToDoRule(t *testing.T) {
	const rule = "goes into the to-do book (`multica todo add`), never only in a reply."
	const conditional = "If this chat has the owner's to-do book, what the owner has to decide or do goes into it (`multica todo add`), never only in a reply."
	for _, quiet := range []bool{true, false} {
		for _, slimRules := range []bool{true, false} {
			for _, book := range []bool{true, false} {
				in := deltaInput(3)
				in.quiet, in.slim, in.book = quiet, slimRules, book
				note := buildNote(in)
				want := ""
				switch {
				case slimRules && !quiet:
					want = conditional // the batch itself does not say
				case book:
					want = rule
				}
				slim := mustSlim(t, note, note, note)
				if has := strings.Contains(slim, "`multica todo add`"); has != (want != "") || !strings.Contains(slim, want) {
					t.Errorf("quiet %v, slim %v, book %v: want to-do rule %q:\n%s", quiet, slimRules, book, want, slim)
				}
			}
		}
	}
}

func TestSlimChatBatchCarriesAChangedState(t *testing.T) {
	prev := buildNote(deltaInput(3))
	next := deltaInput(4)
	next.sub.State += "- new line\n"
	slim := mustSlim(t, buildNote(next), prev, prev)
	if !strings.Contains(slim, "State (revision 4)") || !strings.Contains(slim, next.sub.State) {
		t.Fatalf("a changed state must come whole:\n%s", slim)
	}
	// The same text at another revision is another state too.
	next = deltaInput(5)
	if slim := mustSlim(t, buildNote(next), prev, prev); !strings.Contains(slim, next.sub.State) {
		t.Fatal("a state at a new revision must come whole")
	}
}

// What was read decides, not the size: a state and an issue list shorter than
// the lines that stand in for them are not repeated either.
func TestSlimChatBatchLeavesOutShortSectionsToo(t *testing.T) {
	small := func(revision int64) noteInput {
		in := deltaInput(revision)
		in.sub.State = "等回复"
		in.inflight, in.inflightTotal = in.inflight[:1], 1
		return in
	}
	prev := buildNote(small(3))
	s, ok := splitChatBatch(mustSlim(t, buildNote(small(3)), prev, prev))
	if !ok {
		t.Fatal("a slim batch still splits")
	}
	if strings.Contains(s.issues, "- RT-101 [") || !strings.Contains(s.issues, "(1 of 1)") || !strings.Contains(s.issues, "- no change\n") {
		t.Errorf("the one unchanged issue is repeated:\n%s", s.issues)
	}
	if strings.Contains(s.state, "等回复") {
		t.Errorf("a short unchanged state is repeated:\n%s", s.state)
	}
	for _, want := range []string{
		"State (revision 3)",
		"`multica router state set " + deltaSub + " --expect-revision 3 --state-file <path>`",
		"`multica router state get " + deltaSub + "`",
	} {
		if !strings.Contains(s.state, want) {
			t.Errorf("state lacks %q:\n%s", want, s.state)
		}
	}

	s, _ = splitChatBatch(mustSlim(t, buildNote(small(4)), prev, prev))
	if !strings.Contains(s.state, "State (revision 4)") || !strings.Contains(s.state, "等回复") {
		t.Errorf("a short state at a new revision must come whole:\n%s", s.state)
	}
	next := small(3)
	next.inflight[0].Status = "in_review"
	s, _ = splitChatBatch(mustSlim(t, buildNote(next), prev, prev))
	if !strings.Contains(s.issues, "- RT-101 [in_review]") || strings.Contains(s.state, "等回复") {
		t.Errorf("want the changed issue and not the unchanged state:\n%s%s", s.issues, s.state)
	}
}

func TestSlimChatBatchListsOnlyChangedIssues(t *testing.T) {
	prev := buildNote(deltaInput(3))
	next := deltaInput(3)
	next.inflight[4].Status = "in_review"
	next.inflight[5].AssigneeType = nil
	next.inflight[6].Title = "Renamed"
	added := next.inflight[7]
	added.Key = "RT-200"
	next.inflight = append([]inFlightIssue{added}, append(next.inflight[:8:8], next.inflight[10:]...)...)
	next.inflightTotal = 29
	s, ok := splitChatBatch(mustSlim(t, buildNote(next), prev, prev))
	if !ok {
		t.Fatal("a slim batch still splits")
	}
	for _, want := range []string{"(29 of 29)", "- RT-105 [in_review]", "- RT-106 [in_progress] unassigned", ": Renamed\n", "- RT-200 [",
		"- no longer listed (closed, out of scope, or past the end of the list): RT-109, RT-110\n"} {
		if !strings.Contains(s.issues, want) {
			t.Errorf("changed issues lack %q:\n%s", want, s.issues)
		}
	}
	if n := strings.Count(s.issues, "\n- RT-"); n != 4 {
		t.Errorf("%d issues listed, want the 4 that changed:\n%s", n, s.issues)
	}
}

// Each part is left out only against a batch that carried it: rules against
// any subscription's, issues and state against the subscription's own.
func TestSlimChatBatchNeedsTheRightEarlierBatch(t *testing.T) {
	cur := buildNote(deltaInput(3))
	if _, ok := slimChatBatch(cur, "", ""); ok {
		t.Fatal("no earlier batch: the batch must come whole")
	}
	otherIn := deltaInput(3)
	otherIn.sub.ID = "00000000-0000-7000-8000-000000000002"
	other := buildNote(otherIn)
	for name, previous := range map[string]string{"none": "", "another subscription's": other} {
		slim := mustSlim(t, cur, other, previous)
		if strings.Contains(slim, routerBoundaryCore) || !strings.Contains(slim, deltaStateLine) || !strings.Contains(slim, "- RT-102 [") {
			t.Errorf("previous %s: want short rules, whole issues and state:\n%s", name, slim)
		}
	}
	oldRules := deltaInput(3)
	oldRules.book = false
	old := buildNote(oldRules)
	if slim := mustSlim(t, cur, old, old); !strings.Contains(slim, routerBoundaryCore) || strings.Contains(slim, deltaStateLine) {
		t.Errorf("the rules changed since the last batch and must come whole:\n%s", slim)
	}
}

// The same input before and after, in bytes. The PR quotes these numbers; the
// test pins them so CI proves them.
var wantDeltaSizes = [2]int{13118, 1696}

func TestSlimChatBatchSize(t *testing.T) {
	prev := buildNote(deltaInput(3))
	next := deltaInput(3)
	next.inflight[0].Status = "in_review"
	full := buildNote(next)
	got := [2]int{len(full), len(mustSlim(t, full, prev, prev))}
	if got != wantDeltaSizes {
		t.Fatalf("sizes (whole, slim) = %v, want %v", got, wantDeltaSizes)
	}
}

func TestChatBatchExcerpt(t *testing.T) {
	in := deltaInput(3)
	ev := in.batch.events[0]
	in.batch.events = nil
	for i := range 40 {
		ev.IssueKey = fmt.Sprintf("RT-%d", 500+i)
		in.batch.events = append(in.batch.events, ev)
	}
	note := buildNote(in)
	got, ok := ChatBatchExcerpt(note, 1500)
	if !ok || len(got) > 1500 {
		t.Fatalf("excerpt: %v, %d bytes:\n%s", ok, len(got), got)
	}
	for _, want := range []string{deltaSub, "40 new event(s)", "2026-12-25T12:00:00Z RT-539 status_changed todo -> in_progress", "条事件已省略"} {
		if !strings.Contains(got, want) {
			t.Errorf("excerpt lacks %q:\n%s", want, got)
		}
	}
	for _, gone := range []string{"RT-500 ", "You are the Super Agent", "Open issues in scope", deltaStateLine} {
		if strings.Contains(got, gone) {
			t.Errorf("excerpt carries %q:\n%s", gone, got)
		}
	}
	one := buildNote(deltaInput(3))
	got, ok = ChatBatchExcerpt(one, 1500)
	if !ok || !strings.HasSuffix(got, "Builder: Example issue 101") || strings.Contains(got, "已省略") {
		t.Errorf("one event: %v\n%s", ok, got)
	}
	if _, ok := ChatBatchExcerpt(RouterBatchLabel+"\nhello", 1500); ok {
		t.Error("free text is not a batch")
	}
}
