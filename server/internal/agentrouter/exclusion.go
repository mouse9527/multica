// Added by the mouse9527/multica fork: issue trees left out of a Super Agent subscription (M-802).

package agentrouter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/multica-ai/multica/server/pkg/redact"
)

// An exclusion takes an issue and all of its descendants out of one
// subscription's scope. Capture, reconcile and dispatch read the scope as the
// project or tree minus its excluded trees (scopeRank, membersCTE), so the
// tree's events stop reaching the subscription's chat; when the same agent
// has a wider subscription that covers the tree, that one receives them, as
// the narrowest-scope rule says. Other agents' subscriptions are not
// affected. Removing the exclusion takes the tree back in.
//
// It is how two Super Agents of different agents settle an overlap (M-802):
// the platform marks the overlap in both chats' batches (overlap.go) and
// never picks a side. Each side applies the rule in `multica router guide`
// on its own, and the one it names excludes the shared tree from its own
// subscription.

// ErrExclusionNotFound: the subscription does not exclude that issue.
var ErrExclusionNotFound = errors.New("the subscription does not exclude this issue")

// MaxExclusionReason bounds the reason stored with an exclusion.
const MaxExclusionReason = 500

// Exclusion is one excluded tree of a subscription.
type Exclusion struct {
	SubscriptionID string `json:"subscription_id"`
	IssueID        string `json:"issue_id"`
	// Identifier and Title name the tree's root; both are "" when the reader
	// cannot see the issue, and Identifier is "" when it no longer exists.
	Identifier    string    `json:"identifier"`
	Title         string    `json:"title"`
	Reason        string    `json:"reason"`
	CreatedByType string    `json:"created_by_type"`
	CreatedByID   *string   `json:"created_by_id"`
	CreatedAt     time.Time `json:"created_at"`
}

// ListExclusions returns a subscription's excluded trees, oldest first.
// hiddenProjects are the projects the reader cannot see (the nil UUID
// standing for "no project", as projectaccess.NoProject): an exclusion of
// an issue in one of them, or of an issue that no longer exists, whose
// visibility cannot be told, is listed without its identifier, title and
// reason.
func (s *Store) ListExclusions(ctx context.Context, workspaceID, subscriptionID string, hiddenProjects []string) ([]Exclusion, error) {
	if hiddenProjects == nil {
		hiddenProjects = []string{}
	}
	rows, err := s.DB.Query(ctx, `
		SELECT x.subscription_id::text, x.issue_id::text,
		       CASE WHEN i.id IS NOT NULL AND NOT (COALESCE(i.project_id, '00000000-0000-0000-0000-000000000000'::uuid) = ANY($3::uuid[]))
		            THEN COALESCE(w.issue_prefix || '-' || i.number, '') ELSE '' END,
		       CASE WHEN i.id IS NOT NULL AND NOT (COALESCE(i.project_id, '00000000-0000-0000-0000-000000000000'::uuid) = ANY($3::uuid[]))
		            THEN COALESCE(i.title, '') ELSE '' END,
		       CASE WHEN i.id IS NOT NULL AND NOT (COALESCE(i.project_id, '00000000-0000-0000-0000-000000000000'::uuid) = ANY($3::uuid[]))
		            THEN x.reason ELSE '' END,
		       x.created_by_type, x.created_by_id::text, x.created_at
		FROM router_subscription_exclusion x
		LEFT JOIN issue i ON i.id = x.issue_id AND i.workspace_id = x.workspace_id
		LEFT JOIN workspace w ON w.id = i.workspace_id
		WHERE x.workspace_id = $1::uuid AND x.subscription_id = $2::uuid
		ORDER BY x.created_at, x.issue_id`, workspaceID, subscriptionID, hiddenProjects)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Exclusion{}
	for rows.Next() {
		var x Exclusion
		if err := rows.Scan(&x.SubscriptionID, &x.IssueID, &x.Identifier, &x.Title,
			&x.Reason, &x.CreatedByType, &x.CreatedByID, &x.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// AddExclusionParams is a validated new exclusion.
type AddExclusionParams struct {
	IssueID string
	// Identifier names the issue in errors.
	Identifier string
	Reason     string
	Change     Change
}

// AddExclusion takes issueID and its descendants out of sub's scope. The
// issue must be in the scope's project or tree; it may be an issue-tree
// subscription's own root, which leaves the whole tree to the other Super
// Agents until the exclusion is removed. Excluding an issue already excluded returns the existing exclusion with
// created false. The subscription's pending events on the tree are dropped,
// so they never reach a batch.
func (s *Store) AddExclusion(ctx context.Context, sub Subscription, p AddExclusionParams) (Exclusion, bool, error) {
	reason := strings.TrimSpace(p.Reason)
	if len([]rune(reason)) > MaxExclusionReason {
		return Exclusion{}, false, fmt.Errorf("%w: reason is longer than %d characters", ErrInvalid, MaxExclusionReason)
	}
	place, err := loadIssuePlace(ctx, s.DB, sub.WorkspaceID, p.IssueID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Exclusion{}, false, fmt.Errorf("%w: issue %s not found", ErrInvalid, p.Identifier)
	}
	if err != nil {
		return Exclusion{}, false, err
	}
	scope := scopeSub{ScopeType: sub.ScopeType, ScopeID: sub.ScopeID}
	if scopeReach(scope, chainDepths(place.chain), place.projectID) < 0 {
		return Exclusion{}, false, fmt.Errorf("%w: %s is not in this subscription's %s, so there is nothing to exclude",
			ErrInvalid, p.Identifier, strings.ReplaceAll(sub.ScopeType, "_", " "))
	}

	tx, err := s.Tx.Begin(ctx)
	if err != nil {
		return Exclusion{}, false, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	// The subscription's row lock orders this against a concurrent delete,
	// which would otherwise leave the exclusion behind it.
	if err := lockSubscriptionRow(ctx, tx, sub); err != nil {
		return Exclusion{}, false, err
	}
	createdByType, createdByID := p.Change.ActorType, p.Change.ActorID
	tag, err := tx.Exec(ctx, `
		INSERT INTO router_subscription_exclusion (subscription_id, issue_id, workspace_id, reason, created_by_type, created_by_id)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, NULLIF($6, '')::uuid)
		ON CONFLICT (subscription_id, issue_id) DO NOTHING`,
		sub.ID, p.IssueID, sub.WorkspaceID, redact.Comment(reason), createdByType, createdByID)
	if err != nil {
		return Exclusion{}, false, fmt.Errorf("insert exclusion: %w", err)
	}
	created := tag.RowsAffected() > 0
	if created {
		// Events captured before the exclusion and not yet sent are dropped:
		// the tree is out of the scope, so no batch reports it any more.
		if err := dropExcludedEvents(ctx, tx, sub.ID); err != nil {
			return Exclusion{}, false, err
		}
		c := p.Change
		c.Action = ChangeUpdate
		// Only the id: the audit trail is read by members who may not see
		// the issue, and the reason stays with the exclusion (ListExclusions).
		c.Detail = map[string]any{"exclude_issue_id": p.IssueID}
		if err := recordChange(ctx, tx, sub.WorkspaceID, sub.ID, c); err != nil {
			return Exclusion{}, false, err
		}
		if err := syncSeen(ctx, tx, sub.WorkspaceID); err != nil {
			return Exclusion{}, false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Exclusion{}, false, err
	}
	if created {
		subscriptionGeneration.Add(1)
		s.announceChange(ctx, sub.ID, nil)
	}
	x, err := s.getExclusion(ctx, sub, p.IssueID)
	return x, created, err
}

// RemoveExclusion takes issueID's tree back into sub's scope. Its issues get
// a fresh baseline: what changed while the tree was excluded is not reported.
func (s *Store) RemoveExclusion(ctx context.Context, sub Subscription, issueID string, c Change) error {
	tx, err := s.Tx.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := lockSubscriptionRow(ctx, tx, sub); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		DELETE FROM router_subscription_exclusion
		WHERE workspace_id = $1::uuid AND subscription_id = $2::uuid AND issue_id = $3::uuid`,
		sub.WorkspaceID, sub.ID, issueID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrExclusionNotFound
	}
	c.Action = ChangeUpdate
	c.Detail = map[string]any{"include_issue_id": issueID}
	if err := recordChange(ctx, tx, sub.WorkspaceID, sub.ID, c); err != nil {
		return err
	}
	if err := syncSeen(ctx, tx, sub.WorkspaceID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	subscriptionGeneration.Add(1)
	s.announceChange(ctx, sub.ID, nil)
	return nil
}

// dropExcludedEvents deletes the subscription's unsent events on issues in
// its excluded trees. AddExclusion drops them once; events can still come
// back afterwards: a batch that was running when the tree was excluded fails
// and hands its events back, or a replica whose subscription cache predates
// the exclusion captures one more. Dispatch and the hand-back call this, so
// a batch only ever reports what the subscription's current scope holds.
func dropExcludedEvents(ctx context.Context, q Querier, subscriptionID string) error {
	_, err := q.Exec(ctx, `
		WITH RECURSIVE tree AS (
		    SELECT x.issue_id AS id, 0 AS depth
		    FROM router_subscription_exclusion x WHERE x.subscription_id = $1::uuid
		    UNION ALL
		    SELECT c.id, t.depth + 1 FROM tree t JOIN issue c ON c.parent_issue_id = t.id
		    WHERE t.depth < 32
		)
		DELETE FROM router_event e
		WHERE e.subscription_id = $1::uuid AND e.consumed_task_id IS NULL
		  AND e.issue_id IN (SELECT id FROM tree)`, subscriptionID)
	if err != nil {
		return fmt.Errorf("drop events of excluded trees: %w", err)
	}
	return nil
}

// lockSubscriptionRow locks the subscription's row, the lock Delete and
// Update take, and fails with ErrNotFound when it is gone.
func lockSubscriptionRow(ctx context.Context, tx pgx.Tx, sub Subscription) error {
	var id string
	err := tx.QueryRow(ctx, `
		SELECT id::text FROM router_subscription
		WHERE workspace_id = $1::uuid AND id = $2::uuid FOR UPDATE`, sub.WorkspaceID, sub.ID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s *Store) getExclusion(ctx context.Context, sub Subscription, issueID string) (Exclusion, error) {
	all, err := s.ListExclusions(ctx, sub.WorkspaceID, sub.ID, nil)
	if err != nil {
		return Exclusion{}, err
	}
	for _, x := range all {
		if x.IssueID == issueID {
			return x, nil
		}
	}
	return Exclusion{}, ErrExclusionNotFound
}
