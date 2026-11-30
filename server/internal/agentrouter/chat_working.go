// Added by the mouse9527/multica fork: a Super Agent chat's working panel (M-356).

package agentrouter

import (
	"context"
	"time"
)

// chatScopeCTE resolves the issues covered by every subscription bound to
// chat $2 in workspace $1, paused ones included: the panel shows who is
// working inside the chat's scopes, not what the chat is being sent. The
// tree walk is the one membersCTE uses. It defines chat_scope(issue_id),
// one row per issue however many scopes cover it. Issues in projects listed
// in $3 are left out.
const chatScopeCTE = `
chat_subs AS (
    SELECT s.id, s.scope_type, s.scope_id
    FROM router_chat_anchor ca
    JOIN router_subscription s ON s.id = ca.subscription_id AND s.workspace_id = $1::uuid
    WHERE ca.workspace_id = $1::uuid AND ca.chat_session_id = $2::uuid
),
chat_tree AS (
    SELECT i.id AS issue_id, 0 AS depth
    FROM chat_subs s
    JOIN issue i ON i.id = s.scope_id AND i.workspace_id = $1::uuid
    WHERE s.scope_type = 'issue_tree'
    UNION ALL
    SELECT c.id, t.depth + 1
    FROM chat_tree t
    JOIN issue c ON c.parent_issue_id = t.issue_id
    WHERE t.depth < 32
),
chat_cand AS (
    SELECT issue_id FROM chat_tree
    UNION
    SELECT i.id
    FROM chat_subs s
    JOIN issue i ON i.project_id = s.scope_id AND i.workspace_id = $1::uuid
    WHERE s.scope_type = 'project'
),
chat_scope AS (
    SELECT c.issue_id
    FROM chat_cand c
    JOIN issue i ON i.id = c.issue_id
    WHERE i.project_id IS NULL OR NOT (i.project_id = ANY($3::uuid[]))
)`

// WorkingRunStatuses are the run states the panel counts as an agent at
// work: claimed by a daemon (dispatched) or executing (running). A queued
// run has no agent on it yet.
var WorkingRunStatuses = []string{"dispatched", "running"}

// WorkingIssue is one issue of a Super Agent chat's scopes with at least one
// run in WorkingRunStatuses.
type WorkingIssue struct {
	IssueID    string       `json:"issue_id"`
	Identifier string       `json:"identifier"`
	Title      string       `json:"title"`
	Status     string       `json:"status"`
	Runs       []WorkingRun `json:"runs"`
}

// WorkingRun is one run on a WorkingIssue. StartedAt is when the daemon
// started it, or claimed it while it has not started yet.
type WorkingRun struct {
	TaskID    string    `json:"task_id"`
	AgentID   string    `json:"agent_id"`
	AgentName string    `json:"agent_name"`
	Status    string    `json:"status"`
	StartedAt time.Time `json:"started_at"`
}

// ChatWorking returns the issues in chat's scopes an agent is working on,
// longest-running first. hiddenProjects are the projects the reader cannot
// see; their issues are left out.
func (s *Store) ChatWorking(ctx context.Context, workspaceID, chatSessionID string, hiddenProjects []string) ([]WorkingIssue, error) {
	if hiddenProjects == nil {
		hiddenProjects = []string{}
	}
	rows, err := s.DB.Query(ctx, `
		WITH RECURSIVE `+chatScopeCTE+`
		SELECT i.id::text, w.issue_prefix || '-' || i.number, i.title, i.status,
		       t.id::text, t.agent_id::text, COALESCE(a.name, ''), t.status,
		       COALESCE(t.started_at, t.dispatched_at, t.created_at)
		FROM chat_scope cs
		JOIN issue i ON i.id = cs.issue_id
		JOIN workspace w ON w.id = i.workspace_id
		JOIN agent_task_queue t ON t.issue_id = i.id AND t.status = ANY($4::text[])
		LEFT JOIN agent a ON a.id = t.agent_id
		ORDER BY 9, i.number, 5`, workspaceID, chatSessionID, hiddenProjects, WorkingRunStatuses)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkingIssue{}
	at := map[string]int{}
	for rows.Next() {
		var wi WorkingIssue
		var run WorkingRun
		if err := rows.Scan(&wi.IssueID, &wi.Identifier, &wi.Title, &wi.Status,
			&run.TaskID, &run.AgentID, &run.AgentName, &run.Status, &run.StartedAt); err != nil {
			return nil, err
		}
		if idx, ok := at[wi.IssueID]; ok {
			out[idx].Runs = append(out[idx].Runs, run)
			continue
		}
		wi.Runs = []WorkingRun{run}
		at[wi.IssueID] = len(out)
		out = append(out, wi)
	}
	return out, rows.Err()
}

// ChatScopeIssueIDs returns the ids of every issue in chat's scopes outside
// hiddenProjects, so a client can tell which run events concern the chat.
func (s *Store) ChatScopeIssueIDs(ctx context.Context, workspaceID, chatSessionID string, hiddenProjects []string) ([]string, error) {
	if hiddenProjects == nil {
		hiddenProjects = []string{}
	}
	rows, err := s.DB.Query(ctx, `
		WITH RECURSIVE `+chatScopeCTE+`
		SELECT issue_id::text FROM chat_scope ORDER BY 1`, workspaceID, chatSessionID, hiddenProjects)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
