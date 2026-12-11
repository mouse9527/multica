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
// gives the same answer on every side: the narrowest of them keeps the
// issue and the others drop it. A tree root nearer the issue is narrower,
// any issue tree is narrower than a project (as in pickNarrowest), and of
// equally narrow ones the subscription created first keeps it. A side that
// drops it excludes the tree from its own subscription (`multica router
// exclude add`) and writes in its chat what it excluded and why; once it
// has, the mark is gone from both sides' batches.
//
// A side keeps the issue instead when excluding its tree would leave a
// sub-issue it receives with no Super Agent: one no other agent's Super
// Agent receives once the sides that drop the issue have dropped it, as when
// the narrower side excluded that sub-issue. Only Super Agents that dispatch
// count: chat-bound, enabled, not paused, with an anchor issue and an active
// chat with their agent (as dueSubscriptions and chatPendingSubs read them);
// a subscription without a chat or a paused one neither gets nor causes the
// mark. Subscriptions of the same agent never overlap this way: the
// narrowest one receives the issue (pickNarrowest).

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
	// it cannot be told.
	OwnRank, OtherRank *int
	// KeeperID is the Super Agent that keeps the issue: the narrowest of all
	// that receive it, the earliest created of equally narrow ones.
	KeeperID string
	// OwnStrands: excluding the issue's tree from the batch's subscription
	// would leave a sub-issue with no Super Agent; OwnStrandKey names it
	// ("" when the batch's owner cannot see it). OtherStrands is the same
	// for the other subscription.
	OwnStrands   bool
	OwnStrandKey string
	OtherStrands bool
}

// overlapCall is what the rule asks of the batch's side for one overlap.
type overlapCall int

const (
	callUnknown      overlapCall = iota // the scopes cannot be compared
	callYouDrop                         // the other side keeps it, you drop it
	callYouKeep                         // you would drop it, but that strands a sub-issue
	callItDrops                         // you keep it, the other side drops it
	callItKeeps                         // it would drop it, but that strands a sub-issue
	callNeitherKeeps                    // a third Super Agent keeps it
)

func (o batchOverlap) call(ownID string) overlapCall {
	switch {
	case o.OwnRank == nil || o.OtherRank == nil:
		return callUnknown
	case o.KeeperID == o.SubscriptionID && o.OwnStrands:
		return callYouKeep
	case o.KeeperID == o.SubscriptionID:
		return callYouDrop
	case o.KeeperID == ownID && o.OtherStrands:
		return callItKeeps
	case o.KeeperID == ownID:
		return callItDrops
	}
	return callNeitherKeeps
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
// Super Agents of agents other than sub's agent that receive their events
// now (membersCTE, so excluded trees are left out, and only those that
// dispatch), with what the overlap rule needs. Names the batch's owner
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
	// live: the Super Agents that dispatch. holders: those receiving a batch
	// issue, ranked; keeper: the one the rule keeps it with. held: who
	// receives each issue of the batch issues' trees; stays: who still does
	// once the holders other than the keeper drop the batch issue's tree. A
	// side strands a sub-issue when it receives one that nothing of another
	// agent stays on.
	strands := func(h string) string {
		return `SELECT 1 FROM held d WHERE d.issue_id = ` + h + `.issue_id AND d.sub_id = ` + h + `.sub_id
		    AND NOT EXISTS (SELECT 1 FROM stays st WHERE st.issue_id = d.issue_id AND st.d_id = d.d_id AND st.agent_id <> ` + h + `.agent_id)`
	}
	rows, err := q.Query(ctx, `
		WITH RECURSIVE `+membersCTE+`,
		live AS (
		    SELECT s.id, s.agent_id, s.scope_type, s.scope_id, s.created_at,
		           ca.chat_session_id, cs.title AS chat_title, cs.creator_id AS chat_creator
		    FROM router_subscription s
		    JOIN router_chat_anchor ca ON ca.subscription_id = s.id
		    JOIN chat_session cs ON cs.id = ca.chat_session_id AND cs.status = 'active' AND cs.agent_id = s.agent_id
		    WHERE s.workspace_id = $1::uuid AND s.enabled AND s.paused_reason IS NULL AND s.anchor_issue_id IS NOT NULL
		),
		anc AS (
		    SELECT i.id AS issue_id, i.id AS anc_id, 0 AS depth
		    FROM issue i WHERE i.id = ANY($2::uuid[]) AND i.workspace_id = $1::uuid
		    UNION ALL
		    SELECT a.issue_id, p.parent_issue_id, a.depth + 1
		    FROM anc a JOIN issue p ON p.id = a.anc_id
		    WHERE p.parent_issue_id IS NOT NULL AND a.depth < 32
		),
		des AS (
		    SELECT i.id AS issue_id, i.id AS d_id, 0 AS depth
		    FROM issue i WHERE i.id = ANY($2::uuid[]) AND i.workspace_id = $1::uuid
		    UNION ALL
		    SELECT d.issue_id, c.id, d.depth + 1
		    FROM des d JOIN issue c ON c.parent_issue_id = d.d_id
		    WHERE d.depth < 32
		),
		reader AS (
		    SELECT `+subscriptionOwnerSQL+` AS user_id FROM router_subscription s WHERE s.id = $4::uuid
		),
		holders AS (
		    SELECT m.issue_id, l.id AS sub_id, l.agent_id, l.created_at, `+overlapRankSQL("l")+` AS rank
		    FROM members m
		    JOIN live l ON l.id = m.sub_id
		    JOIN issue i ON i.id = m.issue_id
		    WHERE m.issue_id = ANY($2::uuid[])
		),
		keeper AS (
		    SELECT DISTINCT ON (issue_id) issue_id, sub_id
		    FROM holders ORDER BY issue_id, rank NULLS LAST, created_at, sub_id
		),
		held AS (
		    SELECT d.issue_id, d.d_id, d.depth, m.sub_id, m.agent_id
		    FROM des d JOIN members m ON m.issue_id = d.d_id
		),
		stays AS (
		    SELECT h.issue_id, h.d_id, h.agent_id
		    FROM held h JOIN live l ON l.id = h.sub_id
		    WHERE EXISTS (SELECT 1 FROM keeper k WHERE k.issue_id = h.issue_id AND k.sub_id = h.sub_id)
		       OR NOT EXISTS (SELECT 1 FROM holders x WHERE x.issue_id = h.issue_id AND x.sub_id = h.sub_id)
		)
		SELECT w.issue_prefix || '-' || i.number, s.id::text, COALESCE(a.name, ''), s.scope_type,
		       COALESCE(CASE WHEN s.scope_type = 'issue_tree'
		            THEN (SELECT rw.issue_prefix || '-' || r.number FROM issue r JOIN workspace rw ON rw.id = r.workspace_id
		                  WHERE r.id = s.scope_id AND `+overlapReaderSees("r.project_id")+`)
		            ELSE (SELECT p.title FROM project p WHERE p.id = s.scope_id AND `+overlapReaderSees("p.id")+`) END, ''),
		       s.chat_session_id::text,
		       CASE WHEN s.chat_creator = (SELECT user_id FROM reader) THEN COALESCE(s.chat_title, '') END,
		       hm.rank, ho.rank, k.sub_id::text,
		       own.d_id IS NOT NULL, COALESCE(own.key, ''),
		       EXISTS (`+strands("ho")+`)
		FROM holders hm
		JOIN holders ho ON ho.issue_id = hm.issue_id AND ho.agent_id <> $3::uuid
		JOIN live s ON s.id = ho.sub_id
		JOIN keeper k ON k.issue_id = hm.issue_id
		JOIN issue i ON i.id = hm.issue_id
		JOIN workspace w ON w.id = i.workspace_id
		LEFT JOIN agent a ON a.id = s.agent_id
		LEFT JOIN LATERAL (
		    SELECT d.d_id, CASE WHEN `+overlapReaderSees("di.project_id")+`
		                        THEN dw.issue_prefix || '-' || di.number END AS key
		    FROM held d
		    JOIN issue di ON di.id = d.d_id
		    JOIN workspace dw ON dw.id = di.workspace_id
		    WHERE d.issue_id = hm.issue_id AND d.sub_id = hm.sub_id
		      AND NOT EXISTS (SELECT 1 FROM stays st WHERE st.issue_id = d.issue_id AND st.d_id = d.d_id AND st.agent_id <> hm.agent_id)
		    ORDER BY d.depth, di.number
		    LIMIT 1
		) own ON true
		WHERE hm.sub_id = $4::uuid
		ORDER BY i.number, a.name, s.id`, sub.WorkspaceID, issues, sub.AgentID, sub.ID, projectRank)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (batchOverlap, error) {
		var o batchOverlap
		err := r.Scan(&o.IssueKey, &o.SubscriptionID, &o.AgentName, &o.ScopeType, &o.ScopeName, &o.ChatSessionID, &o.ChatTitle,
			&o.OwnRank, &o.OtherRank, &o.KeeperID, &o.OwnStrands, &o.OwnStrandKey, &o.OtherStrands)
		return o, err
	})
}

// writeOverlaps adds the overlap section to a batch note. It states the
// rule and, on each line, what it asks of this side; a side that drops the
// issue excludes it from its own subscription without asking the owner first.
func writeOverlaps(b *strings.Builder, in noteInput) {
	if len(in.overlaps) == 0 {
		return
	}
	id := in.sub.ID
	b.WriteString("\nOverlap with other Super Agents: these issues are also in the scope of another agent's Super Agent, " +
		"which receives their events too; the platform did not pick one and excludes nothing. " +
		"Every side applies the same rule on its own, without asking the owner first: the side whose scope is narrowest for the issue keeps it " +
		"and the side whose scope is wider for the issue drops it " +
		"(an issue tree whose root is nearer the issue is narrower, and any issue tree is narrower than a project); " +
		"with equally wide scopes, the subscription created later drops it. " +
		"A side keeps the issue instead when dropping it would leave one of its sub-issues with no Super Agent. Each line below says what that means for you. " +
		"Exclude only from your own subscription: when you drop it, run `multica router exclude add " + id + " --issue <KEY> --reason \"...\"` " +
		"and write one line in this chat saying what you excluded and why; when the other side drops it, it does so in its own batch, and you keep the issue. " +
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
	c := o.call(ownID)
	if c == callUnknown {
		return line + fmt.Sprintf("; compare the two scopes with `multica router covering %s` and apply the rule\n", o.IssueKey)
	}
	if c == callNeitherKeeps {
		return line + fmt.Sprintf("; subscription %s holds it more narrowly than both of you and keeps it (see its line)\n", o.KeeperID)
	}
	// The keeper is one of the two: the other side, or this one.
	var why string
	switch {
	case (c == callYouDrop || c == callYouKeep) && *o.OwnRank > *o.OtherRank:
		why = "your scope is wider"
	case c == callYouDrop || c == callYouKeep:
		why = "the scopes are equally wide and yours was created later"
	case *o.OwnRank < *o.OtherRank:
		why = "its scope is wider"
	default:
		why = "the scopes are equally wide and its subscription was created later"
	}
	switch c {
	case callYouDrop:
		return line + fmt.Sprintf("; %s, so you drop it: `multica router exclude add %s --issue %s --reason \"...\"`\n", why, ownID, o.IssueKey)
	case callYouKeep:
		sub := "a sub-issue"
		if o.OwnStrandKey != "" {
			sub = o.OwnStrandKey
		}
		return line + fmt.Sprintf("; %s, but excluding %s would also take out %s, which no other Super Agent would receive, "+
			"so you keep it and exclude nothing\n", why, o.IssueKey, sub)
	case callItKeeps:
		return line + fmt.Sprintf("; %s, but dropping it would leave one of its sub-issues with no Super Agent, "+
			"so it keeps it too and you keep it\n", why)
	}
	return line + fmt.Sprintf("; %s, so it drops it and you keep it\n", why)
}
