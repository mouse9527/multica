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
// nothing. Every batch that reports such an issue marks it, names the other
// Super Agents, and applies a rule each side can apply on its own and that
// names the same side on both: the side whose scope is wider for the issue
// drops it (a tree root nearer the issue is narrower; any issue tree is
// narrower than a project, as in pickNarrowest), and with equally wide
// scopes the subscription created later drops it. That side excludes the
// tree from its own subscription (`multica router exclude add`) and writes
// in its chat what it excluded and why; once it has, the mark is gone from
// both sides' batches. Only chat-bound subscriptions are Super Agents: a
// subscription without a chat neither gets nor causes the mark.
// Subscriptions of the same agent never overlap this way: the narrowest one
// receives the issue (pickNarrowest).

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
	// OwnRank and OtherRank are how narrowly the batch's subscription and
	// the other one hold the issue (scopeReach: lower is narrower); nil when
	// it cannot be told. OwnFirst: the batch's subscription was created
	// first (pickNarrowest's tie order).
	OwnRank, OtherRank *int
	OwnFirst           bool
}

// dropsHere applies the overlap rule: whether the batch's side is the one
// that drops the issue, and whether the rule could be applied at all.
func (o batchOverlap) dropsHere() (here, known bool) {
	if o.OwnRank == nil || o.OtherRank == nil {
		return false, false
	}
	if *o.OwnRank != *o.OtherRank {
		return *o.OwnRank > *o.OtherRank, true
	}
	return !o.OwnFirst, true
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

// overlapRankSQL is how narrowly subscription x holds issue i, as
// scopeReach ranks it: the issue's depth below the tree's root, or $5
// (projectRank) for a project.
func overlapRankSQL(x string) string {
	return `CASE WHEN ` + x + `.scope_type = 'issue_tree'
	            THEN (SELECT min(an.depth) FROM anc an WHERE an.issue_id = i.id AND an.anc_id = ` + x + `.scope_id)
	            WHEN i.project_id = ` + x + `.scope_id THEN $5::int END`
}

// loadBatchOverlaps lists, for the issues of the batch's events, the
// chat-bound subscriptions of agents other than sub's agent that receive
// their events now (membersCTE, so excluded trees and paused subscriptions
// are left out), with what the overlap rule needs. Names the batch's owner
// cannot see are left out.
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
		       `+overlapRankSQL("me")+`, `+overlapRankSQL("s")+`,
		       (me.created_at, me.id) < (s.created_at, s.id)
		FROM members m
		JOIN router_subscription me ON me.id = $4::uuid
		JOIN router_subscription s ON s.id = m.sub_id
		JOIN router_chat_anchor ca ON ca.subscription_id = s.id
		JOIN issue i ON i.id = m.issue_id
		JOIN workspace w ON w.id = i.workspace_id
		LEFT JOIN agent a ON a.id = s.agent_id
		LEFT JOIN chat_session cs ON cs.id = ca.chat_session_id
		WHERE m.issue_id = ANY($2::uuid[]) AND m.agent_id <> $3::uuid
		ORDER BY i.number, a.name, s.id`, sub.WorkspaceID, issues, sub.AgentID, sub.ID, projectRank)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (batchOverlap, error) {
		var o batchOverlap
		err := r.Scan(&o.IssueKey, &o.SubscriptionID, &o.AgentName, &o.ScopeType, &o.ScopeName, &o.ChatSessionID, &o.ChatTitle,
			&o.OwnRank, &o.OtherRank, &o.OwnFirst)
		return o, err
	})
}

// writeOverlaps adds the overlap section to a batch note. It states the
// rule and, on each line, which side it names; the side it names excludes
// the issue from its own subscription without asking the owner first.
func writeOverlaps(b *strings.Builder, in noteInput) {
	if len(in.overlaps) == 0 {
		return
	}
	id := in.sub.ID
	b.WriteString("\nOverlap with other Super Agents: these issues are also in the scope of another agent's Super Agent, " +
		"which receives their events too; the platform did not pick one and excludes nothing. " +
		"Both sides apply the same rule on their own, without asking the owner first: the side whose scope is wider for the issue drops it " +
		"(an issue tree whose root is nearer the issue is narrower, and any issue tree is narrower than a project); " +
		"with equally wide scopes, the subscription created later drops it. Each line below says which side that is. " +
		"Exclude only from your own subscription: when it is you, run `multica router exclude add " + id + " --issue <KEY> --reason \"...\"` " +
		"and write one line in this chat saying what you excluded and why; when it is the other side, it does the same in its own batch, and you keep the issue. " +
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
	here, known := o.dropsHere()
	why := "its scope is wider"
	switch {
	case !known:
		return line + fmt.Sprintf("; compare the two scopes with `multica router covering %s` and apply the rule\n", o.IssueKey)
	case here && *o.OwnRank > *o.OtherRank:
		why = "your scope is wider"
	case here:
		why = "the scopes are equally wide and yours was created later"
	case *o.OwnRank == *o.OtherRank:
		why = "the scopes are equally wide and its subscription was created later"
	}
	if here {
		return line + fmt.Sprintf("; %s, so you drop it: `multica router exclude add %s --issue %s --reason \"...\"`\n", why, ownID, o.IssueKey)
	}
	return line + fmt.Sprintf("; %s, so it drops it and you keep it\n", why)
}
