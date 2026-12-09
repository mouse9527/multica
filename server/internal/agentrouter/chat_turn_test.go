// Added by the mouse9527/multica fork: the Super Agent note on every chat turn (M-175), the reply format (M-206), wakeups on issues in scope (M-208), its short form (M-423), lettered options (M-686), and numbering 需要你处理 from 1 in every reply (M-696).

package agentrouter

import (
	"strings"
	"testing"
)

func TestChatTurnNoteNamesScopesAndWhatSubscribedMeans(t *testing.T) {
	if got := buildChatTurnNote(nil, false); got != "" {
		t.Fatalf("no bound subscription: note = %q, want none", got)
	}
	rate := "rate"
	note := buildChatTurnNote([]chatTurnScope{
		{SubscriptionID: "sub-1", Label: "issue tree M-45", Enabled: true},
		{SubscriptionID: "sub-2", Label: "project multica", Enabled: false, PausedReason: &rate},
		{SubscriptionID: "sub-3", Label: "issue tree M-90", Enabled: false},
	}, false)
	for _, want := range []string{
		"## Super Agent",
		"This chat is a Super Agent (technical name: router)",
		"- issue tree M-45 (subscription sub-1, running)",
		"- project multica (subscription sub-2, paused: rate)",
		"- issue tree M-90 (subscription sub-3, paused)",
		"\"subscribed\" (订阅) means only a scope of this Super Agent",
		"in scope only under a subscribed issue tree or in a subscribed project",
		"`multica router scope <subscription-id>`",
		"`multica issue create` prints a \"Super Agent:\" warning",
		"the automatic `creator` one",
		"chat wakeups are not subscriptions",
		"ask the owner whether to add it",
		"only after they agree",
		"`multica router subscribe --issue <id> --anchor-chat current`",
		"`multica router guide`",
		"\"自己新建的 issue 在不在范围里\"",
	} {
		if !strings.Contains(note, want) {
			t.Errorf("note lacks %q:\n%s", want, note)
		}
	}
}

// ownerDecisionLetterRules are in both the long and the short owner-decision
// rule: options start with a letter so the owner can reply "1A", and a reply
// a renumbered list makes ambiguous is asked about, never acted on (M-686).
var ownerDecisionLetterRules = []string{
	"each option with a letter (A:, B:, C:; 「A：」 in Chinese)",
	"recommend by letter (推荐 A)",
	"\"1A\" or \"1A 2B\"",
	// The boundary is the owner message before this reply, not the reply
	// itself, and a changed approval scope is a different option.
	"names the same option with the same approval scope",
	"from the last one you sent before the owner's previous message (not this reply) through the latest one",
	"otherwise act on nothing and ask which they meant",
	// M-696: a "1A" is read against the latest reply's list first.
	"\"1A\" or \"1A 2B\", read against the list in your latest reply",
}

// A turn the owner starts answers the owner directly, so it gets the reply
// format and the owner-decision rule the batches carry (M-206), lettered
// options included (M-686).
func TestChatTurnNoteStatesReplyFormat(t *testing.T) {
	note := buildChatTurnNote([]chatTurnScope{{SubscriptionID: "sub-1", Label: "issue tree M-45", Enabled: true}}, false)
	wants := append([]string{"Every decision you ask of the owner must stand on its own"}, ownerDecisionLetterRules...)
	for _, want := range append(wants, turnReplyFormatRules...) {
		if !strings.Contains(note, want) {
			t.Errorf("note lacks %q:\n%s", want, note)
		}
	}
	// A chat turn replies in the chat; pointing it at notify would send the
	// owner a second copy through another channel.
	if strings.Contains(note, "multica notify owner") {
		t.Errorf("chat turn note names `multica notify owner`:\n%s", note)
	}
}

// A chat wakeup starts a turn in the chat, so this note is where the wakeup
// rules reach it: say what kind a wakeup on an issue in scope is, and read
// current state when it fires (M-208).
func TestChatTurnNoteStatesWakeupRules(t *testing.T) {
	note := buildChatTurnNote([]chatTurnScope{{SubscriptionID: "sub-1", Label: "issue tree M-45", Enabled: true}}, false)
	for _, want := range []string{
		"do not create a chat wakeup (`--until-*` condition or `--every` check) for an issue in scope",
		"a timed retry or reminder on one is fine if your reply says which it is",
		"read its current status and latest comments, in a turn a wakeup starts too",
		"\"chat wakeup 和事件批次的分工\"",
	} {
		if !strings.Contains(note, want) {
			t.Errorf("note lacks %q:\n%s", want, note)
		}
	}
}

// turnReplyFormatRules are the M-206, M-288 and M-696 rules in the turn
// note's short form (M-423).
var turnReplyFormatRules = []string{
	"in the owner's language",
	"end every reply with a separate, numbered section titled in that language",
	"(「需要你处理」 in Chinese)",
	// M-696: some agents kept counting across replies (11, 12, 13).
	"numbered from 1 in every reply, never continuing an earlier list's numbers, listing every open item each time",
	"only what the owner can do or decide now",
	"\"none for now\" (目前没有)",
	"Leave out steps that are not the owner's turn yet",
	"Notices never go in that section",
	"A batch with nothing new for the owner must not alert them",
	"a first line `" + QuietReplyMarker + "`",
	"every reply you do write, a quiet one included, still ends with all open items",
	"in the owner's time zone",
	"Merged is not fixed",
	"list deploying as an item",
	"read its current status and latest comments",
	"\"每次回复的格式\"",
}

// The turn note is in every turn's instructions, so it carries the rules in
// short form and leaves reasons and examples to the guide: none of the long
// batch rules is in it, and it stays well under their size (M-423).
func TestChatTurnNoteIsShort(t *testing.T) {
	note := buildChatTurnNote([]chatTurnScope{{SubscriptionID: "sub-1", Label: "issue tree M-45", Enabled: true}}, false)
	long := routerSubscribedMeans + routerWakeupSplit + routerOwnerDecisions + routerReplyFormat
	for name, rule := range map[string]string{
		"routerSubscribedMeans": routerSubscribedMeans,
		"routerWakeupSplit":     routerWakeupSplit,
		"routerOwnerDecisions":  routerOwnerDecisions,
		"routerReplyFormat":     routerReplyFormat,
	} {
		if strings.Contains(note, rule) {
			t.Errorf("turn note carries the long %s", name)
		}
	}
	short := turnSubscribedMeans + turnWakeupSplit + turnOwnerDecisions + turnReplyFormat
	if !strings.Contains(note, short+turnGuidePointer) {
		t.Errorf("turn note lacks the short rules and the guide pointer:\n%s", note)
	}
	if len(short) > len(long)*2/3 {
		t.Errorf("short rules are %d bytes, the long ones %d: want at most two thirds", len(short), len(long))
	}
}

// replyNumberingRules are in the long batch rules and in the short turn
// rules alike: 「需要你处理」 starts at 1 in every reply, a "1A" is read
// against the latest reply's list, and the cross-list check stays (M-696).
var replyNumberingRules = map[string][]string{
	"reply format": {
		"(「需要你处理」 in Chinese), numbered from 1 in every reply, never continuing an earlier list's numbers",
	},
	"owner decisions": {
		"\"1A\" or \"1A 2B\", read against the list in your latest reply",
		"names the same option with the same approval scope in every list",
		"otherwise act on nothing and ask which they meant",
	},
}

// Some Super Agents kept numbering 「需要你处理」 on from their previous reply
// (11, 12, 13), so the owner could not answer "1A" from the reply in front of
// them. Both the batch rules and the turn note now say each reply starts at 1,
// and the "1A" check against earlier lists is kept (M-696).
func TestRulesNumberNeedsYouFromOneInEveryReply(t *testing.T) {
	carriers := map[string]map[string]string{
		"batch rules": {"reply format": routerReplyFormat, "owner decisions": routerOwnerDecisions},
		"turn rules":  {"reply format": turnReplyFormat, "owner decisions": turnOwnerDecisions},
	}
	for carrier, rules := range carriers {
		for rule, wants := range replyNumberingRules {
			for _, want := range wants {
				if !strings.Contains(rules[rule], want) {
					t.Errorf("%s: %s lacks %q", carrier, rule, want)
				}
			}
		}
	}
	note := buildChatTurnNote([]chatTurnScope{{SubscriptionID: "sub-1", Label: "issue tree M-45", Enabled: true}}, false)
	for _, wants := range replyNumberingRules {
		for _, want := range wants {
			if !strings.Contains(note, want) {
				t.Errorf("chat turn note lacks %q", want)
			}
		}
	}
}
