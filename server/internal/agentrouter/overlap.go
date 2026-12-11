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
// says how to settle it: one side excludes the shared tree from its own
// subscription (`multica router exclude add`), or asks the other side to
// (`multica router exclude request`), and writes in its chat what it did and
// why. Once one side has excluded it, the mark is gone from both sides'
// batches. Only chat-bound subscriptions are Super Agents: a subscription
// without a chat neither gets nor causes the mark. Subscriptions of the same
// agent never overlap this way: the narrowest one receives the issue
// (pickNarrowest).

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
	// Asked is the other side's request that this subscription drop a tree
	// holding the issue; Mine is this subscription's request that the other
	// side drop one.
	Asked *overlapRequest
	Mine  *overlapRequest
}

// overlapRequest is an exclusion request as a batch shows it.
type overlapRequest struct {
	RootID string
	// RootKey is the requested tree's root; "" when the batch's owner cannot
	// see it, and the batch then offers only what can be run on RootID.
	RootKey string
	// Reason is "" when the batch's owner cannot see the tree's root.
	Reason   string
	Declined bool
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

// overlapRequestSQL selects, for issue i and the other side's subscription
// s, the request nearest the issue on its chain from subscription toExpr on
// behalf of fromExpr.
func overlapRequestSQL(toExpr, fromExpr string) string {
	return `SELECT ri.id::text AS root_id,
	           CASE WHEN ` + overlapReaderSees("ri.project_id") + ` THEN rw.issue_prefix || '-' || ri.number ELSE '' END AS root_key,
	           CASE WHEN ` + overlapReaderSees("ri.project_id") + ` THEN r.reason ELSE '' END AS reason,
	           r.declined_at IS NOT NULL AS declined
	    FROM anc
	    JOIN router_exclusion_request r ON r.issue_id = anc.anc_id
	    JOIN issue ri ON ri.id = r.issue_id
	    JOIN workspace rw ON rw.id = ri.workspace_id
	    WHERE anc.issue_id = i.id AND r.subscription_id = ` + toExpr + ` AND r.from_subscription_id = ` + fromExpr + `
	    ORDER BY anc.depth LIMIT 1`
}

// loadBatchOverlaps lists, for the issues of the batch's events, the
// chat-bound subscriptions of agents other than sub's agent that receive
// their events now (membersCTE, so excluded trees and paused subscriptions
// are left out), with the exclusion requests between the two sides. Names
// the batch's owner cannot see are left out.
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
		anc AS (
		    SELECT i.id AS issue_id, i.id AS anc_id, 0 AS depth
		    FROM issue i WHERE i.id = ANY($2::uuid[]) AND i.workspace_id = $1::uuid
		    UNION ALL
		    SELECT a.issue_id, p.parent_issue_id, a.depth + 1
		    FROM anc a JOIN issue p ON p.id = a.anc_id
		    WHERE p.parent_issue_id IS NOT NULL AND a.depth < 32
		),
		reader AS (
		    SELECT `+subscriptionOwnerSQL+` AS user_id FROM router_subscription s WHERE s.id = $4::uuid
		)
		SELECT w.issue_prefix || '-' || i.number, s.id::text, COALESCE(a.name, ''), s.scope_type,
		       COALESCE(CASE WHEN s.scope_type = 'issue_tree'
		            THEN (SELECT rw.issue_prefix || '-' || r.number FROM issue r JOIN workspace rw ON rw.id = r.workspace_id
		                  WHERE r.id = s.scope_id AND `+overlapReaderSees("r.project_id")+`)
		            ELSE (SELECT p.title FROM project p WHERE p.id = s.scope_id AND `+overlapReaderSees("p.id")+`) END, ''),
		       ca.chat_session_id::text,
		       CASE WHEN cs.creator_id = (SELECT user_id FROM reader) THEN COALESCE(cs.title, '') END,
		       asked.root_id, asked.root_key, asked.reason, asked.declined,
		       mine.root_id, mine.root_key, mine.reason, mine.declined
		FROM members m
		JOIN router_subscription s ON s.id = m.sub_id
		JOIN router_chat_anchor ca ON ca.subscription_id = s.id
		JOIN issue i ON i.id = m.issue_id
		JOIN workspace w ON w.id = i.workspace_id
		LEFT JOIN agent a ON a.id = s.agent_id
		LEFT JOIN chat_session cs ON cs.id = ca.chat_session_id
		LEFT JOIN LATERAL (`+overlapRequestSQL("$4::uuid", "s.id")+`) asked ON true
		LEFT JOIN LATERAL (`+overlapRequestSQL("s.id", "$4::uuid")+`) mine ON true
		WHERE m.issue_id = ANY($2::uuid[]) AND m.agent_id <> $3::uuid
		ORDER BY i.number, a.name, s.id`, sub.WorkspaceID, issues, sub.AgentID, sub.ID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (batchOverlap, error) {
		var o batchOverlap
		var askedID, askedKey, askedReason, mineID, mineKey, mineReason *string
		var askedDeclined, mineDeclined *bool
		err := r.Scan(&o.IssueKey, &o.SubscriptionID, &o.AgentName, &o.ScopeType, &o.ScopeName, &o.ChatSessionID, &o.ChatTitle,
			&askedID, &askedKey, &askedReason, &askedDeclined, &mineID, &mineKey, &mineReason, &mineDeclined)
		o.Asked = toOverlapRequest(askedID, askedKey, askedReason, askedDeclined)
		o.Mine = toOverlapRequest(mineID, mineKey, mineReason, mineDeclined)
		return o, err
	})
}

func toOverlapRequest(id, key, reason *string, declined *bool) *overlapRequest {
	if declined == nil || id == nil {
		return nil
	}
	r := &overlapRequest{RootID: *id, Declined: *declined}
	if key != nil {
		r.RootKey = *key
	}
	if reason != nil {
		r.Reason = *reason
	}
	return r
}

// writeOverlaps adds the overlap section to a batch note. It asks the Super
// Agent to settle each overlap itself, by excluding the tree here or asking
// the other side to; the owner need not approve each one.
func writeOverlaps(b *strings.Builder, in noteInput) {
	if len(in.overlaps) == 0 {
		return
	}
	id := in.sub.ID
	b.WriteString("\nOverlap with other Super Agents: these issues are also in the scope of another agent's Super Agent, " +
		"which receives their events too; the platform did not pick one. Decide which side keeps each shared tree " +
		"(usually the narrower scope, or the side already following the issue) and settle it yourself, without asking the owner first: " +
		"to drop it here, run `multica router exclude add " + id + " --issue <KEY> --reason \"...\"`; " +
		"for the other side to drop it, ask it with `multica router exclude request <its subscription> --from " + id +
		" --issue <KEY> --reason \"...\"`: it drops the tree from its own subscription or declines. " +
		"Then write one line in this chat saying what you excluded or asked for, and why. " +
		"See \"多个 Super Agent 的范围重叠\" in `multica router guide`.\n")
	size, shown := 0, 0
	for _, o := range in.overlaps {
		line := overlapLine(id, o)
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

func overlapLine(ownID string, o batchOverlap) string {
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
	line := fmt.Sprintf("- %s: also %s, subscription %s (%s), %s", o.IssueKey, agent, o.SubscriptionID, scope, chat)
	if r := o.Asked; r != nil {
		switch {
		case r.Declined && r.RootKey != "":
			line += fmt.Sprintf("; you declined its request that you drop %s", r.RootKey)
		case r.Declined:
			line += "; you declined its request on a tree you cannot see"
		case r.RootKey != "":
			line += fmt.Sprintf("; it asks you to drop %s", r.RootKey)
			if r.Reason != "" {
				line += fmt.Sprintf(" (%q)", truncate(r.Reason, maxNoteTitle))
			}
			line += fmt.Sprintf(": run `multica router exclude add %s --issue %s`, or `multica router exclude decline %s --issue %s --from %s` to keep it",
				ownID, r.RootKey, ownID, r.RootKey, o.SubscriptionID)
		default:
			// The tree it asks about is not one the reader can name or
			// exclude: only declining that exact request can be run.
			line += fmt.Sprintf("; it asks you to drop the tree of issue %s, which you cannot see: "+
				"decline with `multica router exclude decline %s --issue %s --from %s` and tell the owner",
				r.RootID, ownID, r.RootID, o.SubscriptionID)
		}
	}
	if r := o.Mine; r != nil {
		switch {
		case r.Declined && r.RootKey != "":
			line += fmt.Sprintf("; it declined your request that it drop %s, so drop it here: `multica router exclude add %s --issue %s`",
				r.RootKey, ownID, r.RootKey)
		case r.Declined:
			line += "; it declined your request on a tree you can no longer see"
		case r.RootKey != "":
			line += fmt.Sprintf("; you asked it to drop %s, and it has not answered yet", r.RootKey)
		default:
			line += "; you asked it to drop a tree you can no longer see, and it has not answered yet"
		}
	}
	return line + "\n"
}
