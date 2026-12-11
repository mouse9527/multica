// Added by the mouse9527/multica fork: overlaps between Super Agents of different agents, marked in batches (M-802).

package agentrouter

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// When an issue is in the scope of Super Agents of two or more agents, each
// of them receives its events: the platform never picks one and excludes
// nothing. Every batch that reports such an issue marks it and names the
// other Super Agents; it does not say which side should drop the issue.
// Each Super Agent decides that on its own with the rule in `multica router
// guide` ("多个 Super Agent 的范围重叠") and, if it drops the issue, excludes
// the tree from its own subscription (`multica router exclude add`); once
// it has, the mark is gone from both sides' batches.
//
// Only Super Agents that dispatch count: chat-bound, enabled, not paused,
// with an anchor issue and an active chat with their agent (as
// dueSubscriptions and chatPendingSubs read them); a subscription without a
// chat or a paused one neither gets nor causes the mark. Subscriptions of
// the same agent never overlap this way: the narrowest one receives the
// issue (pickNarrowest).

// batchOverlap is one other agent's Super Agent that also receives an issue
// reported in the batch.
type batchOverlap struct {
	IssueKey       string
	SubscriptionID string
	AgentName      string
	ScopeType      string
	// ScopeName is the other side's tree root key or project title; "" when
	// the batch's owner cannot see it.
	ScopeName     string
	ChatSessionID string
	// ChatTitle is set only when the chat's creator owns the batch's
	// subscription: a chat's title is shown only to whoever started it.
	ChatTitle *string
}

const maxNoteOverlapBytes = 3 * 1024

// overlapReaderSees is a predicate: the batch's owner (CTE reader) may see an
// object in project expr, by the private-project rule of projectaccess: a
// private project is visible to its members only, and a guest sees only the
// projects it is a member of and nothing outside a project.
func overlapReaderSees(expr string) string {
	return `(CASE WHEN EXISTS (SELECT 1 FROM member mb JOIN reader rd ON rd.user_id = mb.user_id
	                          WHERE mb.workspace_id = $1::uuid AND mb.role <> 'guest')
	        THEN ` + expr + ` IS NULL OR NOT EXISTS (
	             SELECT 1 FROM project pv WHERE pv.id = ` + expr + ` AND pv.visibility = 'private'
	               AND NOT EXISTS (SELECT 1 FROM project_member pm JOIN reader rd ON rd.user_id = pm.user_id
	                               WHERE pm.project_id = pv.id))
	        ELSE EXISTS (SELECT 1 FROM project_member pm JOIN reader rd ON rd.user_id = pm.user_id
	                     WHERE pm.project_id = ` + expr + `) END)`
}

// loadBatchOverlaps lists, for the issues of the batch's events, the
// Super Agents of agents other than sub's agent that receive their events
// now (membersCTE, so excluded trees are left out, and only those that
// dispatch). Names the batch's owner cannot see are left out.
func loadBatchOverlaps(ctx context.Context, q Querier, sub dispatchSub, b batch) ([]batchOverlap, error) {
	seen := map[string]bool{}
	var issues []string
	for _, e := range b.events {
		if e.IssueID != "" && !seen[e.IssueID] {
			seen[e.IssueID] = true
			issues = append(issues, e.IssueID)
		}
	}
	if len(issues) == 0 {
		return nil, nil
	}
	rows, err := q.Query(ctx, `
		WITH RECURSIVE `+membersCTE+`,
		live AS (
		    SELECT s.id, s.agent_id, s.scope_type, s.scope_id,
		           ca.chat_session_id, cs.title AS chat_title, cs.creator_id AS chat_creator
		    FROM router_subscription s
		    JOIN router_chat_anchor ca ON ca.subscription_id = s.id
		    JOIN chat_session cs ON cs.id = ca.chat_session_id AND cs.status = 'active' AND cs.agent_id = s.agent_id
		    WHERE s.workspace_id = $1::uuid AND s.enabled AND s.paused_reason IS NULL AND s.anchor_issue_id IS NOT NULL
		),
		reader AS (
		    SELECT `+subscriptionOwnerSQL+` AS user_id FROM router_subscription s WHERE s.id = $4::uuid
		)
		SELECT w.issue_prefix || '-' || i.number, s.id::text, COALESCE(a.name, ''), s.scope_type,
		       COALESCE(CASE WHEN s.scope_type = 'issue_tree'
		            THEN (SELECT rw.issue_prefix || '-' || r.number FROM issue r JOIN workspace rw ON rw.id = r.workspace_id
		                  WHERE r.id = s.scope_id AND `+overlapReaderSees("r.project_id")+`)
		            ELSE (SELECT p.title FROM project p WHERE p.id = s.scope_id AND `+overlapReaderSees("p.id")+`) END, ''),
		       s.chat_session_id::text,
		       CASE WHEN s.chat_creator = (SELECT user_id FROM reader) THEN COALESCE(s.chat_title, '') END
		FROM members m
		JOIN live s ON s.id = m.sub_id
		JOIN issue i ON i.id = m.issue_id
		JOIN workspace w ON w.id = i.workspace_id
		LEFT JOIN agent a ON a.id = s.agent_id
		WHERE m.issue_id = ANY($2::uuid[]) AND m.agent_id <> $3::uuid
		ORDER BY i.number, a.name, s.id`, sub.WorkspaceID, issues, sub.AgentID, sub.ID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (batchOverlap, error) {
		var o batchOverlap
		err := r.Scan(&o.IssueKey, &o.SubscriptionID, &o.AgentName, &o.ScopeType, &o.ScopeName, &o.ChatSessionID, &o.ChatTitle)
		return o, err
	})
}

// writeOverlaps adds the overlap section to a batch note: which other Super
// Agents receive each issue, and where the rule for settling it is. It does
// not say which side should drop an issue.
func writeOverlaps(b *strings.Builder, in noteInput) {
	if len(in.overlaps) == 0 {
		return
	}
	b.WriteString("\nOverlap with other Super Agents: these issues are also in the scope of another agent's Super Agent, " +
		"which receives their events too; the platform did not pick one and excludes nothing. " +
		"Decide on your own, without asking the owner first, whether you drop an issue, by the rule in " +
		"\"多个 Super Agent 的范围重叠\" in `multica router guide`; the other side decides by the same rule. " +
		"If you drop one, exclude it from your own subscription only (`multica router exclude add " + in.sub.ID +
		" --issue <KEY> --reason \"...\"`) and write one line in this chat saying what you excluded and why.\n")
	size, shown := 0, 0
	for _, o := range in.overlaps {
		line := overlapLine(o)
		if size+len(line) > maxNoteOverlapBytes {
			break
		}
		b.WriteString(line)
		size += len(line)
		shown++
	}
	if shown < len(in.overlaps) {
		fmt.Fprintf(b, "- ... %d more: `multica router covering <issue>` names every Super Agent of an issue\n", len(in.overlaps)-shown)
	}
}

func overlapLine(o batchOverlap) string {
	agent := o.AgentName
	if agent == "" {
		agent = "an agent"
	}
	scope := strings.ReplaceAll(o.ScopeType, "_", " ")
	if o.ScopeName != "" {
		scope += " " + o.ScopeName
	}
	chat := "chat " + o.ChatSessionID
	if o.ChatTitle != nil && *o.ChatTitle != "" {
		chat = fmt.Sprintf("chat %q %s", truncate(*o.ChatTitle, maxNoteTitle), o.ChatSessionID)
	}
	return fmt.Sprintf("- %s: also %s, subscription %s (%s), %s\n", o.IssueKey, agent, o.SubscriptionID, scope, chat)
}
