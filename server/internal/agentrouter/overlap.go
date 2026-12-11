// Added by the mouse9527/multica fork: overlaps between Super Agents of different agents, marked in batches (M-802).

package agentrouter

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// When an issue is in the scope of Super Agents of two or more agents, each
// of them receives its events: the platform never picks one. Every batch
// that reports such an issue marks it, names the other Super Agents, and
// says how to settle it: one side excludes the shared tree
// (`multica router exclude add`), and writes in its chat what it excluded
// and why. Once one side has excluded it, the mark is gone from both
// sides' batches. Subscriptions of the same agent never overlap this way:
// the narrowest one receives the issue (pickNarrowest).

// batchOverlap is one other agent's subscription that also receives an
// issue reported in the batch.
type batchOverlap struct {
	IssueKey       string
	SubscriptionID string
	AgentName      string
	ScopeLabel     string
	ChatSessionID  *string
	// ChatTitle is set only when the chat's creator owns the batch's
	// subscription: a chat's title is shown only to whoever started it.
	ChatTitle *string
}

const maxNoteOverlapBytes = 3 * 1024

// loadBatchOverlaps lists, for the issues of the batch's events, the
// subscriptions of agents other than sub's agent that receive their events
// now (membersCTE, so excluded trees and paused subscriptions are left out).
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
		WITH RECURSIVE `+membersCTE+`
		SELECT w.issue_prefix || '-' || i.number, s.id::text, COALESCE(a.name, ''),
		       CASE WHEN s.scope_type = 'issue_tree'
		            THEN 'issue tree ' || COALESCE((SELECT rw.issue_prefix || '-' || r.number
		                 FROM issue r JOIN workspace rw ON rw.id = r.workspace_id WHERE r.id = s.scope_id), s.scope_id::text)
		            ELSE 'project ' || COALESCE((SELECT p.title FROM project p WHERE p.id = s.scope_id), s.scope_id::text) END,
		       ca.chat_session_id::text,
		       CASE WHEN cs.creator_id = (SELECT `+subscriptionOwnerSQL+` FROM router_subscription s WHERE s.id = $4::uuid)
		            THEN COALESCE(cs.title, '') END
		FROM members m
		JOIN router_subscription s ON s.id = m.sub_id
		JOIN issue i ON i.id = m.issue_id
		JOIN workspace w ON w.id = i.workspace_id
		LEFT JOIN agent a ON a.id = s.agent_id
		LEFT JOIN router_chat_anchor ca ON ca.subscription_id = s.id
		LEFT JOIN chat_session cs ON cs.id = ca.chat_session_id
		WHERE m.issue_id = ANY($2::uuid[]) AND m.agent_id <> $3::uuid
		ORDER BY i.number, a.name, s.id`, sub.WorkspaceID, issues, sub.AgentID, sub.ID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (batchOverlap, error) {
		var o batchOverlap
		err := r.Scan(&o.IssueKey, &o.SubscriptionID, &o.AgentName, &o.ScopeLabel, &o.ChatSessionID, &o.ChatTitle)
		return o, err
	})
}

// writeOverlaps adds the overlap section to a batch note. It asks the Super
// Agent to settle each overlap itself, by excluding on one side; the owner
// need not approve each one.
func writeOverlaps(b *strings.Builder, in noteInput) {
	if len(in.overlaps) == 0 {
		return
	}
	id := in.sub.ID
	b.WriteString("\nOverlap with other Super Agents: these issues are also in the scope of another agent's Super Agent, " +
		"which receives their events too; the platform did not pick one. Decide which side keeps each shared tree " +
		"(usually the narrower scope, or the side already following the issue) and settle it yourself, without asking the owner first: " +
		"to drop it here, run `multica router exclude add " + id + " --issue <KEY> --reason \"...\"`; " +
		"for the other side to drop it, run the same with its subscription id. " +
		"Then write one line in this chat saying what you excluded, from which Super Agent, and why. " +
		"See \"多个 Super Agent 的范围重叠\" in `multica router guide`.\n")
	size, shown := 0, 0
	for _, o := range in.overlaps {
		agent := o.AgentName
		if agent == "" {
			agent = "an agent"
		}
		chat := "no chat"
		if o.ChatSessionID != nil {
			chat = "chat " + *o.ChatSessionID
			if o.ChatTitle != nil && *o.ChatTitle != "" {
				chat = fmt.Sprintf("chat %q %s", truncate(*o.ChatTitle, maxNoteTitle), *o.ChatSessionID)
			}
		}
		line := fmt.Sprintf("- %s: also %s, subscription %s (%s), %s\n", o.IssueKey, agent, o.SubscriptionID, o.ScopeLabel, chat)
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
