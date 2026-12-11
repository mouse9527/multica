// Added by the mouse9527/multica fork: one Super Agent asking another to drop a shared issue tree (M-802).

package agentrouter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// When two Super Agents of different agents receive the same tree, each may
// only change its own subscription (unless a member with authority over the
// other started its run). A Super Agent that decides the other side should
// drop the tree asks it: the request is shown in the other side's batches
// that report the tree, and that Super Agent excludes the tree from its own
// subscription, which settles the overlap and deletes the request, or
// declines it. A declined request is shown in the asking side's batches, so
// it drops the tree itself. The request never changes a scope by itself.

// ErrExclusionRequestNotFound: no request asks the subscription to drop that
// issue.
var ErrExclusionRequestNotFound = errors.New("no request asks this subscription to drop that issue")

// ExclusionRequest asks SubscriptionID to exclude the tree rooted at IssueID,
// on behalf of FromSubscriptionID.
type ExclusionRequest struct {
	SubscriptionID     string     `json:"subscription_id"`
	IssueID            string     `json:"issue_id"`
	FromSubscriptionID string     `json:"from_subscription_id"`
	Reason             string     `json:"reason"`
	CreatedByType      string     `json:"created_by_type"`
	CreatedByID        *string    `json:"created_by_id"`
	CreatedAt          time.Time  `json:"created_at"`
	DeclinedAt         *time.Time `json:"declined_at"`
}

// RequestExclusion asks target to exclude the tree rooted at p.IssueID, on
// behalf of from. Both must be Super Agents (chat-bound subscriptions) of
// different agents that receive the issue's events now. A new request
// replaces an earlier one on the same tree, declined or not.
func (s *Store) RequestExclusion(ctx context.Context, target, from Subscription, p AddExclusionParams) (ExclusionRequest, error) {
	reason := strings.TrimSpace(p.Reason)
	if len([]rune(reason)) > MaxExclusionReason {
		return ExclusionRequest{}, fmt.Errorf("%w: reason is longer than %d characters", ErrInvalid, MaxExclusionReason)
	}
	if target.WorkspaceID != from.WorkspaceID {
		return ExclusionRequest{}, ErrNotFound
	}
	if target.AgentID == from.AgentID {
		return ExclusionRequest{}, fmt.Errorf("%w: both subscriptions are the same agent's, and only the narrowest one receives %s; "+
			"exclude it from the subscription that should drop it instead", ErrInvalid, p.Identifier)
	}
	var both int
	err := s.DB.QueryRow(ctx, `
		WITH RECURSIVE `+membersCTE+`
		SELECT count(DISTINCT m.sub_id) FROM members m
		JOIN router_chat_anchor ca ON ca.subscription_id = m.sub_id
		WHERE m.issue_id = $2::uuid AND m.sub_id IN ($3::uuid, $4::uuid)`,
		target.WorkspaceID, p.IssueID, target.ID, from.ID).Scan(&both)
	if err != nil {
		return ExclusionRequest{}, err
	}
	if both != 2 {
		return ExclusionRequest{}, fmt.Errorf("%w: %s does not reach both Super Agents now, so there is no overlap to settle; "+
			"`multica router covering %s` shows who receives it", ErrInvalid, p.Identifier, p.Identifier)
	}
	_, err = s.DB.Exec(ctx, `
		INSERT INTO router_exclusion_request
		    (subscription_id, issue_id, workspace_id, from_subscription_id, reason, created_by_type, created_by_id)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $6, NULLIF($7, '')::uuid)
		ON CONFLICT (subscription_id, issue_id) DO UPDATE
		SET from_subscription_id = EXCLUDED.from_subscription_id, reason = EXCLUDED.reason,
		    created_by_type = EXCLUDED.created_by_type, created_by_id = EXCLUDED.created_by_id,
		    created_at = now(), declined_at = NULL`,
		target.ID, p.IssueID, target.WorkspaceID, from.ID, reason, p.Change.ActorType, p.Change.ActorID)
	if err != nil {
		return ExclusionRequest{}, fmt.Errorf("insert exclusion request: %w", err)
	}
	return s.getExclusionRequest(ctx, target, p.IssueID)
}

// DeclineExclusionRequest records that target keeps the tree it was asked to
// drop. The asking side's batches then say so.
func (s *Store) DeclineExclusionRequest(ctx context.Context, target Subscription, issueID string) (ExclusionRequest, error) {
	tag, err := s.DB.Exec(ctx, `
		UPDATE router_exclusion_request SET declined_at = COALESCE(declined_at, now())
		WHERE workspace_id = $1::uuid AND subscription_id = $2::uuid AND issue_id = $3::uuid`,
		target.WorkspaceID, target.ID, issueID)
	if err != nil {
		return ExclusionRequest{}, err
	}
	if tag.RowsAffected() == 0 {
		return ExclusionRequest{}, ErrExclusionRequestNotFound
	}
	return s.getExclusionRequest(ctx, target, issueID)
}

func (s *Store) getExclusionRequest(ctx context.Context, target Subscription, issueID string) (ExclusionRequest, error) {
	var r ExclusionRequest
	err := s.DB.QueryRow(ctx, `
		SELECT subscription_id::text, issue_id::text, from_subscription_id::text, reason,
		       created_by_type, created_by_id::text, created_at, declined_at
		FROM router_exclusion_request
		WHERE workspace_id = $1::uuid AND subscription_id = $2::uuid AND issue_id = $3::uuid`,
		target.WorkspaceID, target.ID, issueID).Scan(&r.SubscriptionID, &r.IssueID, &r.FromSubscriptionID, &r.Reason,
		&r.CreatedByType, &r.CreatedByID, &r.CreatedAt, &r.DeclinedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ExclusionRequest{}, ErrExclusionRequestNotFound
	}
	return r, err
}

// dropSettledRequests deletes the requests an exclusion of the tree rooted
// at issueID from subscriptionID settles: the ones asking it to drop an
// issue in that tree, and its own ones on that tree, since it no longer
// receives the tree either way.
func dropSettledRequests(ctx context.Context, q Querier, subscriptionID, issueID string) error {
	_, err := q.Exec(ctx, `
		WITH RECURSIVE tree AS (
		    SELECT $2::uuid AS id, 0 AS depth
		    UNION ALL
		    SELECT c.id, t.depth + 1 FROM tree t JOIN issue c ON c.parent_issue_id = t.id
		    WHERE t.depth < 32
		)
		DELETE FROM router_exclusion_request r
		WHERE (r.subscription_id = $1::uuid OR r.from_subscription_id = $1::uuid)
		  AND r.issue_id IN (SELECT id FROM tree)`, subscriptionID, issueID)
	if err != nil {
		return fmt.Errorf("drop settled exclusion requests: %w", err)
	}
	return nil
}
