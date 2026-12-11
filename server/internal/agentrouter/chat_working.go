// Added by the mouse9527/multica fork: a Super Agent chat's working panel (M-356).
// Modified for the mouse9527/multica fork: the chat list's working indicator (M-363), and issue trees left out of a subscription (M-802).

package agentrouter

import (
	"context"
	"time"
)

// chatScopeCTE resolves the issues covered by every subscription bound to
// the chats in $2 (a uuid array) in workspace $1, paused ones included: the
// panel shows who is working inside a chat's scopes, not what the chat is
// being sent. The tree walk is the one membersCTE uses, and as there a
// subscription's excluded trees are not in its scope (M-802). It defines
// chat_scope(chat_id, issue_id), one row per chat and issue however many of
// the chat's scopes cover it. Issues in projects listed in $3 are left out.
const chatScopeCTE = `
chat_subs AS (
    SELECT ca.chat_session_id AS chat_id, s.id AS sub_id, s.scope_type, s.scope_id
    FROM router_chat_anchor ca
    JOIN router_subscription s ON s.id = ca.subscription_id AND s.workspace_id = $1::uuid
    WHERE ca.workspace_id = $1::uuid AND ca.chat_session_id = ANY($2::uuid[])
),
chat_tree AS (
    SELECT s.chat_id, s.sub_id, i.id AS issue_id, 0 AS depth
    FROM chat_subs s
    JOIN issue i ON i.id = s.scope_id AND i.workspace_id = $1::uuid
    WHERE s.scope_type = 'issue_tree'
    UNION ALL
    SELECT t.chat_id, t.sub_id, c.id, t.depth + 1
    FROM chat_tree t
    JOIN issue c ON c.parent_issue_id = t.issue_id
    WHERE t.depth < 32
),
chat_excluded AS (
    SELECT s.sub_id, i.id AS issue_id, 0 AS depth
    FROM chat_subs s
    JOIN router_subscription_exclusion x ON x.subscription_id = s.sub_id
    JOIN issue i ON i.id = x.issue_id AND i.workspace_id = $1::uuid
    UNION ALL
    SELECT e.sub_id, c.id, e.depth + 1
    FROM chat_excluded e
    JOIN issue c ON c.parent_issue_id = e.issue_id
    WHERE e.depth < 32
),
chat_cand AS (
    SELECT u.chat_id, u.issue_id FROM (
        SELECT chat_id, sub_id, issue_id FROM chat_tree
        UNION ALL
        SELECT s.chat_id, s.sub_id, i.id
        FROM chat_subs s
        JOIN issue i ON i.project_id = s.scope_id AND i.workspace_id = $1::uuid
        WHERE s.scope_type = 'project'
    ) u
    WHERE NOT EXISTS (SELECT 1 FROM chat_excluded e WHERE e.sub_id = u.sub_id AND e.issue_id = u.issue_id)
    GROUP BY u.chat_id, u.issue_id
),
chat_scope AS (
    SELECT c.chat_id, c.issue_id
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
	byChat, err := s.ChatsWorking(ctx, workspaceID, []string{chatSessionID}, hiddenProjects)
	if err != nil {
		return nil, err
	}
	if issues := byChat[chatSessionID]; issues != nil {
		return issues, nil
	}
	return []WorkingIssue{}, nil
}

// ChatsWorking is ChatWorking for several chats at once, keyed by chat. A
// chat with no issue being worked on has no key.
func (s *Store) ChatsWorking(ctx context.Context, workspaceID string, chatSessionIDs, hiddenProjects []string) (map[string][]WorkingIssue, error) {
	if hiddenProjects == nil {
		hiddenProjects = []string{}
	}
	out := map[string][]WorkingIssue{}
	if len(chatSessionIDs) == 0 {
		return out, nil
	}
	rows, err := s.DB.Query(ctx, `
		WITH RECURSIVE `+chatScopeCTE+`
		SELECT cs.chat_id::text, i.id::text, w.issue_prefix || '-' || i.number, i.title, i.status,
		       t.id::text, t.agent_id::text, COALESCE(a.name, ''), t.status,
		       COALESCE(t.started_at, t.dispatched_at, t.created_at)
		FROM chat_scope cs
		JOIN issue i ON i.id = cs.issue_id
		JOIN workspace w ON w.id = i.workspace_id
		JOIN agent_task_queue t ON t.issue_id = i.id AND t.status = ANY($4::text[])
		LEFT JOIN agent a ON a.id = t.agent_id
		ORDER BY 1, 10, i.number, 6`, workspaceID, chatSessionIDs, hiddenProjects, WorkingRunStatuses)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type key struct{ chat, issue string }
	at := map[key]int{}
	for rows.Next() {
		var chatID string
		var wi WorkingIssue
		var run WorkingRun
		if err := rows.Scan(&chatID, &wi.IssueID, &wi.Identifier, &wi.Title, &wi.Status,
			&run.TaskID, &run.AgentID, &run.AgentName, &run.Status, &run.StartedAt); err != nil {
			return nil, err
		}
		k := key{chatID, wi.IssueID}
		if idx, ok := at[k]; ok {
			out[chatID][idx].Runs = append(out[chatID][idx].Runs, run)
			continue
		}
		wi.Runs = []WorkingRun{run}
		at[k] = len(out[chatID])
		out[chatID] = append(out[chatID], wi)
	}
	return out, rows.Err()
}

// ChatScopeIssueIDs returns the ids of every issue in chat's scopes outside
// hiddenProjects, so a client can tell which run events concern the chat.
func (s *Store) ChatScopeIssueIDs(ctx context.Context, workspaceID, chatSessionID string, hiddenProjects []string) ([]string, error) {
	return s.ChatsScopeIssueIDs(ctx, workspaceID, []string{chatSessionID}, hiddenProjects)
}

// ChatsScopeIssueIDs returns, once each, the ids of every issue in the
// scopes of any of the chats, outside hiddenProjects.
func (s *Store) ChatsScopeIssueIDs(ctx context.Context, workspaceID string, chatSessionIDs, hiddenProjects []string) ([]string, error) {
	if hiddenProjects == nil {
		hiddenProjects = []string{}
	}
	out := []string{}
	if len(chatSessionIDs) == 0 {
		return out, nil
	}
	rows, err := s.DB.Query(ctx, `
		WITH RECURSIVE `+chatScopeCTE+`
		SELECT DISTINCT issue_id::text FROM chat_scope ORDER BY 1`, workspaceID, chatSessionIDs, hiddenProjects)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// CreatorChatIDs returns the Super Agent chats userID started in the
// workspace: the chats with at least one bound subscription.
func (s *Store) CreatorChatIDs(ctx context.Context, workspaceID, userID string) ([]string, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT DISTINCT ca.chat_session_id::text
		FROM router_chat_anchor ca
		JOIN chat_session c ON c.id = ca.chat_session_id AND c.workspace_id = $1::uuid
		WHERE ca.workspace_id = $1::uuid AND c.creator_id = $2::uuid
		ORDER BY 1`, workspaceID, userID)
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
