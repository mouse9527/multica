// Added by the mouse9527/multica fork: the Super Agent note on every chat turn (M-175), the create warning (M-194), the reply format (M-206), wakeups on issues in scope (M-208), its short form (M-423), lettered options (M-686), and numbering 需要你处理 from 1 in every reply (M-696).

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
func (s *Store) ChatTurnNote(ctx context.Context, workspaceID, chatSessionID string) (string, error) {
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
	return buildChatTurnNote(scopes), nil
}

func buildChatTurnNote(scopes []chatTurnScope) string {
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
