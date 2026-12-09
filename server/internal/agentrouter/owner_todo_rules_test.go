// Added by the mouse9527/multica fork: the rules of a chat with the owner's to-do book (M-714).

package agentrouter

import (
	"context"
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
	"each option with its consequence (never bare letters)",
	"what the approval does not cover",
	"`--kind merge` or `--kind deploy` with the HEAD it approves (`--head`)",
	// The owner's typed answer is recorded on its card, with its revision.
	"`multica todo record <id> --option <key> --revision <revision they answered> --owner-words",
	"typing its number and option in this chat",
	"Words that name no card number",
	"record nothing and ask which card and option they mean",
	"「## 已定决定」",
	"`multica todo ack <id>`",
	// No 需要你处理 list; quiet is judged by cards and decisions.
	"Do not end a reply with a 「需要你处理」",
	"no new or changed card and brings no new decision of the owner's must not alert them",
	"in the owner's time zone",
	"Merged is not fixed",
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

func TestTurnNoteOfAChatWithTheBook(t *testing.T) {
	scopes := []chatTurnScope{{SubscriptionID: "sub-1", Label: "issue tree M-45", Enabled: true}}
	book := buildChatTurnNote(scopes, true)
	for _, want := range append(bookRules, "## Super Agent", turnSubscribedMeans, turnWakeupSplit, "\"Owner 待办账本\"") {
		if !strings.Contains(book, want) {
			t.Errorf("turn note with the book lacks %q:\n%s", want, book)
		}
	}
	for _, banned := range needsYouRules {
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
			for _, banned := range append(needsYouRules, routerOwnerDecisions, routerReplyFormat) {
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
	note := OwnerTodoTurnNote(1, 0, true)
	if !strings.Contains(note, "`multica todo record`") || !strings.Contains(note, "the card's number and option") {
		t.Errorf("to-do line does not say how to record a typed choice: %q", note)
	}
	// A pilot chat off the book's rules gets the line it had before.
	if OwnerTodoTurnNote(1, 0, false) != strings.Replace(note, " A choice the owner types in the chat instead (the card's number and option, \"3B\") goes on its card with `multica todo record`.", "", 1) {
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

// What the owner types names a card's option only together with the card's
// number, standing apart from other letters and digits.
func TestOwnerTodoChoicesNamedIn(t *testing.T) {
	card := OwnerTodo{Number: 3, Options: []OwnerTodoOption{{Key: "A"}, {Key: "B"}, {Key: "合并"}}}
	choices := card.choices()
	for text, want := range map[string]string{
		"3B": "B", "#3 b": "B", "3. B": "B", "3：B": "B", "3、B": "B", "3 选 B": "B", "3选择B": "B", "就3B吧": "B",
		"好的 3A，今晚上线": "A", "1A 3B": "B", "3合并": "合并", "3A 还是 3B": "A,B",
		"13B": "", "23B": "", "3Bx": "", "3 B2": "", "选 B": "", "部署那张选 B": "", "B": "", "3": "",
	} {
		if got := strings.Join(choices.named(text), ","); got != want {
			t.Errorf("%q names %q, want %q", text, got, want)
		}
	}
	if got := (OwnerTodo{Options: card.Options}).choices().named("0B"); got != nil {
		t.Errorf("a card without a number is named by %q: %v", "0B", got)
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
