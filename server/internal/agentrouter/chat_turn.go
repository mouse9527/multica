// Added by the mouse9527/multica fork: the Super Agent note on every chat turn (M-175), the create warning (M-194), the reply format (M-206), wakeups on issues in scope (M-208), its short form (M-423), lettered options (M-686), numbering 需要你处理 from 1 in every reply (M-696), the owner's to-do book in place of 需要你处理 (M-714), the owner's own words with a choice (M-795), and a card for every step that is the owner's turn (M-963).

package agentrouter

import (
	"context"
	"fmt"
	"strings"
)

// routerSubscribedMeans: an agent that creates an issue is its `creator`
// subscriber at once, and the upstream chat prompt asks for a chat wakeup on
// handed-off work, so a Super Agent told the owner it "subscribed" to issues
// no batch would ever report (M-175). The rule and its examples are in
// `multica router guide`.
const routerSubscribedMeans = "In this chat, \"subscribed\" (订阅) means only a scope of this Super Agent: " +
	"an issue you create is in scope only under a subscribed issue tree or in a subscribed project " +
	"(`multica issue create` prints a \"Super Agent:\" warning when the new issue is not; " +
	"check others with `multica router scope <subscription-id>`). " +
	"Issue subscribers (the automatic `creator` one included) and chat wakeups are not subscriptions. " +
	"When it is out of scope, say so and ask the owner whether to add it " +
	"(`multica router subscribe --issue <id> --anchor-chat current`, only after they agree). " +
	"See \"自己新建的 issue 在不在范围里\" in `multica router guide`.\n"

// chatTurnScope is one subscription bound to a chat, as the turn note names it.
type chatTurnScope struct {
	SubscriptionID string
	Label          string
	Enabled        bool
	PausedReason   *string
}

// ChatTurnNote is what every turn in a Super Agent chat is told about it,
// owner turns included: batch turns carry the boundary in the batch itself,
// but a turn the owner starts would otherwise not know the chat is a Super
// Agent at all. The turns a chat wakeup starts get it too, which is where the
// wakeup rules have to reach. It is "" for a chat no subscription is bound to.
// book says the chat runs on the owner's to-do book's rules
// (ChatHasOwnerTodoRules): its turns ask the owner through the book instead
// of the 「需要你处理」 list.
func (s *Store) ChatTurnNote(ctx context.Context, workspaceID, chatSessionID string, book bool) (string, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT s.id::text, s.enabled, s.paused_reason,
		       CASE WHEN s.scope_type = 'issue_tree' THEN 'issue tree ' || COALESCE(
		                (SELECT w.issue_prefix || '-' || i.number FROM issue i JOIN workspace w ON w.id = i.workspace_id
		                 WHERE i.id = s.scope_id AND i.workspace_id = s.workspace_id), s.scope_id::text)
		            ELSE 'project ' || COALESCE(
		                (SELECT p.title FROM project p WHERE p.id = s.scope_id AND p.workspace_id = s.workspace_id), s.scope_id::text)
		       END
		FROM router_chat_anchor ca
		JOIN router_subscription s ON s.id = ca.subscription_id AND s.workspace_id = $1::uuid
		WHERE ca.workspace_id = $1::uuid AND ca.chat_session_id = $2::uuid
		ORDER BY s.created_at, s.id`, workspaceID, chatSessionID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var scopes []chatTurnScope
	for rows.Next() {
		var sc chatTurnScope
		if err := rows.Scan(&sc.SubscriptionID, &sc.Enabled, &sc.PausedReason, &sc.Label); err != nil {
			return "", err
		}
		scopes = append(scopes, sc)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return buildChatTurnNote(scopes, book), nil
}

func buildChatTurnNote(scopes []chatTurnScope, book bool) string {
	if len(scopes) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Super Agent\n\n")
	b.WriteString("This chat is a Super Agent (technical name: router). Batches report events on the issues in its scopes:\n")
	for _, sc := range scopes {
		state := "running"
		switch {
		case sc.PausedReason != nil:
			state = "paused: " + *sc.PausedReason
		case !sc.Enabled:
			state = "paused"
		}
		fmt.Fprintf(&b, "- %s (subscription %s, %s)\n", sc.Label, sc.SubscriptionID, state)
	}
	b.WriteString(turnSubscribedMeans)
	b.WriteString(turnWakeupSplit)
	if book {
		b.WriteString(turnOwnerDecisionsBook)
		b.WriteString(turnReplyFormatBook)
		b.WriteString(turnGuidePointerBook)
		return b.String()
	}
	b.WriteString(turnOwnerDecisions)
	b.WriteString(turnReplyFormat)
	b.WriteString(turnGuidePointer)
	return b.String()
}

// The turn note states the four batch rules (routerSubscribedMeans,
// routerWakeupSplit, routerOwnerDecisions, routerReplyFormat) in short form:
// it is in the instructions of every turn, so in a long-lived chat its size
// is paid on every new session, while the rules' reasons and examples are in
// `multica router guide` (M-423). Each keeps the rule; only repetition and
// examples are cut. Batches outside a chat get no turn note and keep the
// long form.
const (
	turnSubscribedMeans = "\"subscribed\" (订阅) means only a scope of this Super Agent: an issue is in scope only under a subscribed issue tree or in a subscribed project; " +
		"issue subscribers (the automatic `creator` one included) and chat wakeups are not subscriptions. " +
		"When an issue is out of scope (`multica issue create` prints a \"Super Agent:\" warning; check others with `multica router scope <subscription-id>`), " +
		"ask the owner whether to add it (`multica router subscribe --issue <id> --anchor-chat current`, only after they agree).\n"

	turnWakeupSplit = "Batches already report every issue in scope: do not create a chat wakeup (`--until-*` condition or `--every` check) for an issue in scope; " +
		"a timed retry or reminder on one is fine if your reply says which it is.\n"

	turnOwnerDecisions = "Every decision you ask of the owner must stand on its own: what it is and why they decide, " +
		"each option with its consequence (never bare letters), your recommendation in one sentence, and what the approval does not cover. " +
		"Start each option with a letter (A:, B:, C:; 「A：」 in Chinese) and recommend by letter (推荐 A), so the owner can reply \"1A\" or \"1A 2B\", read against the list in your latest reply; " +
		"act on such a reply only if it names the same option with the same approval scope in every list from the last one you sent before the owner's previous message (not this reply) through the latest one, otherwise act on nothing and ask which they meant.\n"

	turnReplyFormat = "Reply in the owner's language and end every reply with a separate, numbered section titled in that language (「需要你处理」 in Chinese), " +
		"numbered from 1 in every reply, never continuing an earlier list's numbers, listing every open item each time: only what the owner can do or decide now, \"none for now\" (目前没有) when there is none. " +
		"Leave out steps that are not the owner's turn yet. Notices never go in that section. " +
		"A batch with nothing new for the owner must not alert them (the batch says how, e.g. a first line `" + QuietReplyMarker + "`); " +
		"every reply you do write, a quiet one included, still ends with all open items. " +
		"Write times in the owner's time zone. Merged is not fixed: until it is deployed, say so and list deploying as an item. " +
		"Before relaying an issue, read its current status and latest comments, in a turn a wakeup starts too.\n"

	turnGuidePointer = "Reasons and examples for these rules, what a Super Agent does itself and what it hands off, and the commands for its settings are in `multica router guide` " +
		"(\"自己新建的 issue 在不在范围里\", \"chat wakeup 和事件批次的分工\", \"请 Owner 决定的事\", \"没事可报的批次\", \"每次回复的格式\")."
)

// In a chat on the owner's to-do book's rules (M-714) the book is where the
// owner decides: the to-do bar above the chat input lists every open card,
// so a reply no longer ends with the numbered 「需要你处理」 list, a "2B" names
// the second open card on the owner's bar instead of an item of such a list, and a batch is quiet when it
// brings no new card and no new decision. A reply names a to-do by what it
// decides, not by its number on the bar, which tells the owner nothing (M-746). Every step that is the
// owner's turn gets a card, not only decisions: a step left in an issue
// comment never reached the owner, who saw the work stop (M-963). These replace turnOwnerDecisions
// and turnReplyFormat there; off the book's rules the chat gets those again.
const (
	turnOwnerDecisionsBook = "This chat has the owner's to-do book: every decision or approval you ask of the owner, merging and deploying included, " +
		"goes into it as a card (`multica todo add`), one matter per card, never only in a reply. " +
		"So does everything in the issues you follow that is the owner's turn now, steps only the owner can take included, " +
		"such as doing something themselves, giving missing information or confirming that an issue can be closed: never only in a reply or an issue comment. " +
		"Each card stands on its own: what the owner decides or does and why it is theirs, each option with its consequence (never bare letters), " +
		"your recommendation, what the approval does not cover, and its scope; name the issue (`--issue`), " +
		"and make a merge or deploy approval `--kind merge` or `--kind deploy` with the HEAD it approves (`--head`). " +
		"When the owner answers by typing a plain choice in this chat (\"2B\": the card's place among the open cards, 1, 2, 3 as the to-do bar and `multica todo list` show it, " +
		"which shifts as cards close or arrive, so the server reads it against the bar the owner saw while writing; " +
		"or \"选 B\" while it is the only open card), record it on that card for them: `multica todo record <id> --option <key> --revision <revision you read>`. " +
		"The server reads their message and the to-do bar they saw while they wrote it, and refuses a message that says more than a plain choice " +
		"(\"别执行 3A\", \"部署那张选 B\"), or answers a card that changed while they wrote or since: then record nothing and ask them to choose on the card. " +
		"This holds for every card, merge and deploy approvals and cards you changed included: the choice is recorded at the card's current version, " +
		"the one their to-do bar showed while they wrote, and nothing asks them to confirm it again. " +
		"A choice on the to-do bar may carry the owner's own words (`owner_note`, quoted in the decision message): a note to the option, which you follow too, " +
		"or, with `chosen_key` `_owner_own_answer`, their own answer instead of an option; when either is unclear or goes beyond the card, ask them in the chat before acting, never guess. " +
		"Act on each decision, write it into the issue's 「## 已定决定」 when the card names an issue, with the owner's words word for word, then `multica todo ack <id>`.\n"

	turnReplyFormatBook = "Reply in the owner's language. Do not end a reply with a 「需要你处理」 (\"Needs you\") section or any numbered list of open items: " +
		"the to-do bar shows every open card; say in one line of the body when you add, change or withdraw one. " +
		"To the owner these are 「待办」 (to-dos), never 「卡」 (cards): name each by its title or the matter it decides (「prod 换镜像这条待办」), " +
		"never by its number on the to-do bar; when you write a decision into an issue's 「## 已定决定」, say which issue, never which entry. " +
		"Steps that are not the owner's turn yet, while they wait on another agent, another issue or someone else, get no card until they are; notices belong in the body. " +
		"A batch that leads to no new or changed card and brings no new decision of the owner's must not alert them (the batch says how, e.g. a first line `" + QuietReplyMarker + "`). " +
		"Write times in the owner's time zone. Merged is not fixed: until it is deployed, say so and ask for deploying with a card. " +
		"Before relaying an issue, read its current status and latest comments, in a turn a wakeup starts too.\n"

	turnGuidePointerBook = "Reasons and examples for these rules, what a Super Agent does itself and what it hands off, and the commands for its settings are in `multica router guide` " +
		"(\"自己新建的 issue 在不在范围里\", \"chat wakeup 和事件批次的分工\", \"Owner 待办账本\", \"没事可报的批次\")."
)
