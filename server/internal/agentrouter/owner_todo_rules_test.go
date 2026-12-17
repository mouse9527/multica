// Added by the mouse9527/multica fork: the rules of a chat with the owner's to-do book (M-714), with every step that is the owner's turn as a card (M-963).

package agentrouter

import (
	"context"
	"sort"
	"strings"
	"testing"
)

// bookRules are what a chat with the book is told, in its turn note and in a
// full chat batch alike.
var bookRules = []string{
	// Decisions go into the book, approvals included, never only in a reply.
	"This chat has the owner's to-do book",
	"merging and deploying included",
	"`multica todo add`",
	"one matter per card, never only in a reply",
	// Every decision or approval stays a card wherever it comes from, issue
	// or not; on top of that every step in the issues followed that is the
	// owner's turn is a card too, and an issue comment does not reach the
	// owner; steps waiting on someone else get none (M-963).
	"every decision or approval you ask of the owner, merging and deploying included, goes into it as a card",
	"So does everything in the issues you follow that is the owner's turn now, steps only the owner can take included",
	"doing something themselves, giving missing information or confirming that an issue can be closed: never only in a reply or an issue comment",
	"what the owner decides or does and why it is theirs",
	"Steps that are not the owner's turn yet, while they wait on another agent, another issue or someone else, get no card until they are",
	"each option with its consequence (never bare letters)",
	"what the approval does not cover",
	"`--kind merge` or `--kind deploy` with the HEAD it approves (`--head`)",
	// The owner's typed answer is recorded on its card, with its revision.
	"`multica todo record <id> --option <key> --revision <revision you read>`",
	"typing a plain choice in this chat",
	// The number is the card's current place, read against the owner's bar (M-746).
	"the card's place among the open cards",
	"reads it against the bar the owner saw while writing",
	"or \"选 B\" while it is the only open card",
	"refuses a message that says more than a plain choice",
	"record nothing and ask them to choose on the card",
	// Every card takes a typed plain choice, approvals included, at its
	// current version, with no second confirmation (M-732).
	"merge and deploy approvals and cards you changed included",
	"recorded at the card's current version",
	"nothing asks them to confirm it again",
	"「## 已定决定」",
	"`multica todo ack <id>`",
	// No 需要你处理 list; quiet is judged by cards and decisions.
	"Do not end a reply with a 「需要你处理」",
	"no new or changed card and brings no new decision of the owner's must not alert them",
	"in the owner's time zone",
	"Merged is not fixed",
	// The owner hears of to-dos by what they decide, never of card numbers
	// or of a decision's entry number (M-746).
	"To the owner these are 「待办」 (to-dos), never 「卡」 (cards)",
	"name each by its title or the matter it decides",
	"never by its number on the to-do bar",
	"say which issue, never which entry",
	"read its current status and latest comments",
}

// The earlier rules a chat with the book must no longer get: the numbered
// list, the "1A" check against earlier lists, and quiet replies that still
// list every open item.
var needsYouRules = []string{
	"numbered from 1 in every reply",
	"read against the list in your latest reply",
	"names the same option with the same approval scope in every list",
	"still ends with all open items",
	"then end it with every open item",
	"\"每次回复的格式\"",
}

// The M-714 rule that kept typed approvals and changed cards for the owner to
// confirm above the input: gone since M-732, which records them directly.
var typedConfirmRules = []string{
	"Never record a merge or deploy approval from their words",
	"to confirm themselves",
	"their confirmation reaches you as a decision",
}

func TestTurnNoteOfAChatWithTheBook(t *testing.T) {
	scopes := []chatTurnScope{{SubscriptionID: "sub-1", Label: "issue tree M-45", Enabled: true}}
	book := buildChatTurnNote(scopes, true)
	for _, want := range append(bookRules, "## Super Agent", turnSubscribedMeans, turnWakeupSplit, "\"Owner 待办账本\"") {
		if !strings.Contains(book, want) {
			t.Errorf("turn note with the book lacks %q:\n%s", want, book)
		}
	}
	for _, banned := range append(needsYouRules, typedConfirmRules...) {
		if strings.Contains(book, banned) {
			t.Errorf("turn note with the book still says %q", banned)
		}
	}
	// Without the book the chat keeps the earlier rules, byte for byte.
	off := buildChatTurnNote(scopes, false)
	if !strings.Contains(off, turnOwnerDecisions+turnReplyFormat+turnGuidePointer) || strings.Contains(off, "to-do book") {
		t.Errorf("turn note without the book changed:\n%s", off)
	}
	if strings.Replace(off, turnOwnerDecisions+turnReplyFormat+turnGuidePointer, turnOwnerDecisionsBook+turnReplyFormatBook+turnGuidePointerBook, 1) != book {
		t.Error("the book changes more of the turn note than its decision and reply rules")
	}
	if buildChatTurnNote(nil, true) != "" {
		t.Error("a chat no subscription is bound to gets a Super Agent note")
	}
}

func bookBatch(quiet, slim, book bool) string {
	in := slimTestInput(true, quiet, slim)
	in.book = book
	return buildNote(in)
}

func TestChatBatchOfAChatWithTheBook(t *testing.T) {
	for _, quiet := range []bool{false, true} {
		full := bookBatch(quiet, false, true)
		for _, want := range bookRules {
			if !strings.Contains(full, want) {
				t.Errorf("quiet=%v: full batch with the book lacks %q", quiet, want)
			}
		}
		for _, want := range []string{routerBoundaryCore, routerSubscribedMeans, routerWakeupSplit, ownerTodoGuidePointer, chatBatchReplyRuleBook(quiet)} {
			if !strings.Contains(full, want) {
				t.Errorf("quiet=%v: full batch with the book lacks %q", quiet, want)
			}
		}
		slim := bookBatch(quiet, true, true)
		if !strings.Contains(slim, chatBatchRulesPointer) || strings.Contains(slim, "This chat has the owner's to-do book") {
			t.Errorf("quiet=%v: slim batch with the book does not leave the rules to the turn note:\n%s", quiet, slim)
		}
		for _, note := range []string{full, slim} {
			for _, banned := range append(append(needsYouRules, typedConfirmRules...), routerOwnerDecisions, routerReplyFormat) {
				if strings.Contains(note, banned) {
					t.Errorf("quiet=%v: batch with the book still says %q", quiet, banned)
				}
			}
		}
		// Without the book a batch is the one before the book existed.
		if bookBatch(quiet, false, false) != buildNote(slimTestInput(true, quiet, false)) {
			t.Errorf("quiet=%v: a batch without the book changed", quiet)
		}
	}
	quiet := chatBatchReplyRuleBook(true)
	for _, want := range []string{
		"`" + QuietReplyMarker + "`",
		"add, change or withdraw no card in the to-do book and brings no new decision of the owner's",
		"When you add or change a card, or act on a new decision, never use that line",
		"Do not end the reply with a list of open items",
	} {
		if !strings.Contains(quiet, want) {
			t.Errorf("quiet rule with the book lacks %q", want)
		}
	}
	if chatBatchReplyRuleBook(false) != chatBatchReplyRule(false) {
		t.Error("without quiet replies the book changes the reply rule")
	}
	// Anchor runs have no chat, so no book.
	anchor := slimTestInput(false, false, false)
	anchor.book = true
	if buildNote(anchor) != buildNote(slimTestInput(false, false, false)) {
		t.Error("the book changed an anchor run's note")
	}
}

func TestOwnerTodoTurnNoteMentionsRecording(t *testing.T) {
	note := OwnerTodoTurnNote(1, 0, 0, true)
	if !strings.Contains(note, "`multica todo record`") || !strings.Contains(note, "the card's place on their to-do bar while they wrote, and the option") {
		t.Errorf("to-do line does not say how to record a typed choice: %q", note)
	}
	// A pilot chat off the book's rules gets the line it had before.
	if OwnerTodoTurnNote(1, 0, 0, false) != strings.Replace(note, " A plain choice the owner types in the chat instead (\"2B\": the card's place on their to-do bar while they wrote, and the option) goes on its card with `multica todo record`.", "", 1) {
		t.Error("the record sentence is not the only difference of the pilot's to-do line")
	}
}

// Without owner_todo_all no chat runs on the book's rules, pilot or not, and
// nothing is read.
func TestOwnerTodoRulesNeedAll(t *testing.T) {
	in, err := ChatHasOwnerTodoRules(context.Background(), nil, "ws", "chat", OwnerTodoScope{Pilot: []string{"chat"}})
	if in || err != nil {
		t.Fatalf("rules of a pilot chat with owner_todo_all off = %v (%v)", in, err)
	}
}

// Only a message that is a plain choice and nothing else names options:
// numbers and keys of the cards on the owner's bar, or the key alone while
// the bar showed one open card.
func TestParseOwnerChoices(t *testing.T) {
	three := OwnerTodoViewCard{ID: "c3", Number: 3, Revision: 2, Keys: []string{"A", "B", "合并"}, Confirmed: true}
	// Card 5 turned up on the bar while the owner wrote: it still counts
	// for the cards a choice could name.
	five := OwnerTodoViewCard{ID: "c5", Number: 5, Revision: 1, Keys: []string{"A", "B"}}
	two := []OwnerTodoViewCard{three, five}
	one := []OwnerTodoViewCard{three}
	for _, c := range []struct {
		text string
		view []OwnerTodoViewCard
		want string // "card:key" pairs, sorted; "" for not a plain choice
	}{
		{"3B", two, "c3:B"},
		{"#3 b", two, "c3:B"},
		{"3. B", two, "c3:B"},
		{"3：B", two, "c3:B"},
		{"3、B", two, "c3:B"},
		{"3 选 B", two, "c3:B"},
		{"3选择B", two, "c3:B"},
		{"好的，3B 吧。", two, "c3:B"},
		{"那就 3B", two, "c3:B"},
		{"ok 3B!", two, "c3:B"},
		{"3B 5A", two, "c3:B,c5:A"},
		{"3B，5A", two, "c3:B,c5:A"},
		{"3B 3B", two, "c3:B"},
		{"3合并", two, "c3:合并"},
		{"选 B", one, "c3:B"},
		{"B", one, "c3:B"},
		{"3B", one, "c3:B"},
		// Not a plain choice: anything more, unknown or ambiguous cards.
		{"选 B", two, ""},
		{"别执行 3A", two, ""},
		{"3A 先别", two, ""},
		{"不要3A", two, ""},
		{"3B，但先等复审", two, ""},
		{"部署那张选 B", two, ""},
		{"3A 3B", two, ""},
		{"13B", two, ""},
		{"3Bx", two, ""},
		{"4B", two, ""},
		{"3", two, ""},
		{"好的", two, ""},
		{"", two, ""},
		{"3B", nil, ""},
	} {
		got, ok := parseOwnerChoices(c.text, c.view)
		var pairs []string
		for id, ch := range got {
			pairs = append(pairs, id+":"+ch.key)
		}
		sort.Strings(pairs)
		if s := strings.Join(pairs, ","); s != c.want || ok != (c.want != "") {
			t.Errorf("%q with %d card(s) = %q (%v), want %q", c.text, len(c.view), s, ok, c.want)
		}
		if ch, named := got["c3"]; named && (ch.revision != 2 || !ch.confirmed) {
			t.Errorf("%q: revision %d confirmed %v, want the bar's 2, confirmed", c.text, ch.revision, ch.confirmed)
		}
		if ch, named := got["c5"]; named && ch.confirmed {
			t.Errorf("%q: card 5 reads as confirmed", c.text)
		}
	}
}

func TestValidateTodoApproval(t *testing.T) {
	for _, c := range []struct {
		kind, issue, head string
		ok                bool
	}{
		{TodoKindDecision, "", "", true},
		{TodoKindMerge, "i", "abc1234", true},
		{TodoKindMerge, "", "abc1234", false},
		{TodoKindMerge, "i", "", false},
		{TodoKindDeploy, "i", "abc1234", true},
		{TodoKindDeploy, "i", "", false},
		{TodoKindDeploy, "", "abc1234", false},
	} {
		if err := validateTodoApproval(c.kind, c.issue, c.head); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c, err)
		}
	}
	for head, ok := range map[string]bool{"abc1234": true, " ABC1234 ": true, "abc123": false, "xyz1234": false, strings.Repeat("a", 41): false, "": true} {
		h := head
		if err := validateTodoPatch(OwnerTodoInput{Head: &h}); (err == nil) != ok {
			t.Errorf("head %q: %v", head, err)
		}
	}
	for kind, ok := range map[string]bool{"merge": true, " Deploy ": true, "": true, "release": false} {
		k := kind
		if err := validateTodoPatch(OwnerTodoInput{Kind: &k}); (err == nil) != ok {
			t.Errorf("kind %q: %v", kind, err)
		}
	}
}
