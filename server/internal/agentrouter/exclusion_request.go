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
// drop the tree asks it. Dispatch delivers the request to the asked chat:
// with the next batch, or in a batch of its own once the subscription's
// debounce has passed, so it arrives even when the tree has no new events.
// The asked Super Agent excludes the tree from its own subscription, which
// settles the overlap and deletes the request, or declines it; a decline is
// delivered back to the asking chat the same way, and the asking side then
// drops the tree itself. Requests are kept per asking subscription, so two
// Super Agents asking a third are answered separately. A request never
// changes a scope by itself.

// ErrExclusionRequestNotFound: no request asks the subscription to drop that
// issue.
var ErrExclusionRequestNotFound = errors.New("no request asks this subscription to drop that issue")

// maxExclusionNotices bounds the requests and declines one batch delivers;
// the rest go with the next one.
const maxExclusionNotices = 20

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
	Delivered          bool       `json:"delivered"`
	DeclinedAt         *time.Time `json:"declined_at"`
}

// RequestExclusion asks target to exclude the tree rooted at p.IssueID, on
// behalf of from. Both must be Super Agents (chat-bound subscriptions) of
// different agents that receive the issue's events now, and target's owner
// must be able to see the issue, or the asked side could not act on it. A
// new request from the same side on the same tree replaces the earlier one,
// declined or not, and is delivered again.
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
	var visible bool
	err := s.DB.QueryRow(ctx, `
		WITH RECURSIVE `+membersCTE+`,
		reader AS (
		    SELECT `+subscriptionOwnerSQL+` AS user_id FROM router_subscription s WHERE s.id = $3::uuid
		)
		SELECT (SELECT count(DISTINCT m.sub_id) FROM members m
		        JOIN router_chat_anchor ca ON ca.subscription_id = m.sub_id
		        WHERE m.issue_id = $2::uuid AND m.sub_id IN ($3::uuid, $4::uuid)),
		       EXISTS (SELECT 1 FROM issue ri WHERE ri.id = $2::uuid AND `+overlapReaderSees("ri.project_id")+`)`,
		target.WorkspaceID, p.IssueID, target.ID, from.ID).Scan(&both, &visible)
	if err != nil {
		return ExclusionRequest{}, err
	}
	if both != 2 {
		return ExclusionRequest{}, fmt.Errorf("%w: %s does not reach both Super Agents now, so there is no overlap to settle; "+
			"`multica router covering %s` shows who receives it", ErrInvalid, p.Identifier, p.Identifier)
	}
	if !visible {
		return ExclusionRequest{}, fmt.Errorf("%w: the other Super Agent's owner cannot see %s, so it could not act on the request; "+
			"exclude it from your own subscription instead, or ask on an issue it can see", ErrInvalid, p.Identifier)
	}
	_, err = s.DB.Exec(ctx, `
		INSERT INTO router_exclusion_request
		    (subscription_id, issue_id, workspace_id, from_subscription_id, reason, created_by_type, created_by_id)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $6, NULLIF($7, '')::uuid)
		ON CONFLICT (subscription_id, issue_id, from_subscription_id) DO UPDATE
		SET reason = EXCLUDED.reason, created_by_type = EXCLUDED.created_by_type, created_by_id = EXCLUDED.created_by_id,
		    created_at = now(), delivered_task_id = NULL, declined_at = NULL, answer_task_id = NULL`,
		target.ID, p.IssueID, target.WorkspaceID, from.ID, reason, p.Change.ActorType, p.Change.ActorID)
	if err != nil {
		return ExclusionRequest{}, fmt.Errorf("insert exclusion request: %w", err)
	}
	out, err := s.listExclusionRequests(ctx, target, p.IssueID, from.ID)
	if err != nil {
		return ExclusionRequest{}, err
	}
	if len(out) == 0 {
		return ExclusionRequest{}, ErrExclusionRequestNotFound
	}
	return out[0], nil
}

// DeclineExclusionRequest records that target keeps the tree rooted at
// issueID that fromSubscriptionID asked it to drop, or, with
// fromSubscriptionID "", that every subscription asked it. Each decline is
// delivered back to the asking chat. It returns the requests it answered.
func (s *Store) DeclineExclusionRequest(ctx context.Context, target Subscription, issueID, fromSubscriptionID string) ([]ExclusionRequest, error) {
	if _, err := s.DB.Exec(ctx, `
		UPDATE router_exclusion_request SET declined_at = now(), answer_task_id = NULL
		WHERE workspace_id = $1::uuid AND subscription_id = $2::uuid AND issue_id = $3::uuid
		  AND ($4 = '' OR from_subscription_id = NULLIF($4, '')::uuid) AND declined_at IS NULL`,
		target.WorkspaceID, target.ID, issueID, fromSubscriptionID); err != nil {
		return nil, err
	}
	out, err := s.listExclusionRequests(ctx, target, issueID, fromSubscriptionID)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrExclusionRequestNotFound
	}
	return out, nil
}

// listExclusionRequests returns the requests to target on the tree rooted
// at issueID, from fromSubscriptionID or, with "", from anyone.
func (s *Store) listExclusionRequests(ctx context.Context, target Subscription, issueID, fromSubscriptionID string) ([]ExclusionRequest, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT subscription_id::text, issue_id::text, from_subscription_id::text, reason,
		       created_by_type, created_by_id::text, created_at, delivered_task_id IS NOT NULL, declined_at
		FROM router_exclusion_request
		WHERE workspace_id = $1::uuid AND subscription_id = $2::uuid AND issue_id = $3::uuid
		  AND ($4 = '' OR from_subscription_id = NULLIF($4, '')::uuid)
		ORDER BY created_at, from_subscription_id`,
		target.WorkspaceID, target.ID, issueID, fromSubscriptionID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (ExclusionRequest, error) {
		var x ExclusionRequest
		err := r.Scan(&x.SubscriptionID, &x.IssueID, &x.FromSubscriptionID, &x.Reason,
			&x.CreatedByType, &x.CreatedByID, &x.CreatedAt, &x.Delivered, &x.DeclinedAt)
		return x, err
	})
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

// undeliveredNoticesSQL is a predicate on request r: it still has something
// to deliver to subscription subExpr, a request asking it or a decline of
// its own request. Requests whose tree root was deleted are left out.
func undeliveredNoticesSQL(subExpr string) string {
	return `((r.subscription_id = ` + subExpr + ` AND r.delivered_task_id IS NULL AND r.declined_at IS NULL)
	      OR (r.from_subscription_id = ` + subExpr + ` AND r.declined_at IS NOT NULL AND r.answer_task_id IS NULL))
	     AND EXISTS (SELECT 1 FROM issue ri0 WHERE ri0.id = r.issue_id)`
}

// exclusionNotice is a request or a decline a batch delivers.
type exclusionNotice struct {
	// The request's key.
	SubscriptionID, IssueID, FromSubscriptionID string
	// Answer: a decline of the batch's own request; otherwise a request
	// asking the batch's subscription.
	Answer bool
	// The other side.
	OtherSubscriptionID string
	OtherAgent          string
	// RootKey and Reason are "" when the batch's owner cannot see the root.
	RootKey string
	Reason  string
}

// loadExclusionNotices reads what sub has to be told about requests: the
// undelivered requests asking it, and the undelivered declines of its own.
func loadExclusionNotices(ctx context.Context, q Querier, sub dispatchSub) ([]exclusionNotice, error) {
	rows, err := q.Query(ctx, `
		WITH reader AS (
		    SELECT `+subscriptionOwnerSQL+` AS user_id FROM router_subscription s WHERE s.id = $2::uuid
		)
		SELECT r.subscription_id::text, r.issue_id::text, r.from_subscription_id::text,
		       r.subscription_id <> $2::uuid, os.id::text, COALESCE(a.name, ''),
		       CASE WHEN `+overlapReaderSees("ri.project_id")+` THEN rw.issue_prefix || '-' || ri.number ELSE '' END,
		       CASE WHEN `+overlapReaderSees("ri.project_id")+` THEN r.reason ELSE '' END
		FROM router_exclusion_request r
		JOIN issue ri ON ri.id = r.issue_id
		JOIN workspace rw ON rw.id = ri.workspace_id
		JOIN router_subscription os
		  ON os.id = CASE WHEN r.subscription_id = $2::uuid THEN r.from_subscription_id ELSE r.subscription_id END
		LEFT JOIN agent a ON a.id = os.agent_id
		WHERE r.workspace_id = $1::uuid AND `+undeliveredNoticesSQL("$2::uuid")+`
		ORDER BY COALESCE(r.declined_at, r.created_at), r.issue_id, r.from_subscription_id
		LIMIT $3`, sub.WorkspaceID, sub.ID, maxExclusionNotices)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (exclusionNotice, error) {
		var n exclusionNotice
		err := r.Scan(&n.SubscriptionID, &n.IssueID, &n.FromSubscriptionID, &n.Answer,
			&n.OtherSubscriptionID, &n.OtherAgent, &n.RootKey, &n.Reason)
		return n, err
	})
}

// markExclusionNoticesDelivered records that the batch run taskID carries
// the notices. A failed run hands them back (releaseExclusionNotices).
func markExclusionNoticesDelivered(ctx context.Context, q Querier, notices []exclusionNotice, taskID string) error {
	for _, n := range notices {
		col := "delivered_task_id"
		if n.Answer {
			col = "answer_task_id"
		}
		if _, err := q.Exec(ctx, `
			UPDATE router_exclusion_request SET `+col+` = $4::uuid
			WHERE subscription_id = $1::uuid AND issue_id = $2::uuid AND from_subscription_id = $3::uuid AND `+col+` IS NULL`,
			n.SubscriptionID, n.IssueID, n.FromSubscriptionID, taskID); err != nil {
			return fmt.Errorf("mark exclusion notice delivered: %w", err)
		}
	}
	return nil
}

// releaseExclusionNotices hands back the requests and declines a failed
// batch run carried, so the next batch delivers them again.
func releaseExclusionNotices(ctx context.Context, q Querier, taskID string) error {
	for _, col := range []string{"delivered_task_id", "answer_task_id"} {
		if _, err := q.Exec(ctx, `UPDATE router_exclusion_request SET `+col+` = NULL WHERE `+col+` = $1::uuid`, taskID); err != nil {
			return fmt.Errorf("hand back exclusion notices: %w", err)
		}
	}
	return nil
}

// writeExclusionNotices adds the requests and declines the batch delivers.
// Each names only actions the reader can take on the exact tree requested.
func writeExclusionNotices(b *strings.Builder, in noteInput) {
	if len(in.notices) == 0 {
		return
	}
	own := in.sub.ID
	b.WriteString("\nExclusion requests from other Super Agents (shown once; see \"多个 Super Agent 的范围重叠\" in `multica router guide`). " +
		"Act on each now, without asking the owner first, and write one line in this chat saying what you did and why:\n")
	for _, n := range in.notices {
		agent := n.OtherAgent
		if agent == "" {
			agent = "an agent"
		}
		who := fmt.Sprintf("%s (subscription %s)", agent, n.OtherSubscriptionID)
		switch {
		case n.Answer && n.RootKey != "":
			fmt.Fprintf(b, "- %s declined your request that it drop %s: it keeps the tree, so drop it here with "+
				"`multica router exclude add %s --issue %s --reason \"...\"`\n", who, n.RootKey, own, n.RootKey)
		case n.Answer:
			fmt.Fprintf(b, "- %s declined your request on issue %s, which you can no longer see: there is nothing to run here; "+
				"tell the owner if it still matters\n", who, n.IssueID)
		case n.RootKey != "":
			line := fmt.Sprintf("- %s asks you to drop %s and its sub-issues", who, n.RootKey)
			if n.Reason != "" {
				line += fmt.Sprintf(" (%q)", truncate(n.Reason, maxNoteTitle))
			}
			line += fmt.Sprintf(": agree with `multica router exclude add %s --issue %s --reason \"...\"`, "+
				"or keep it with `multica router exclude decline %s --issue %s --from %s`\n",
				own, n.RootKey, own, n.RootKey, n.OtherSubscriptionID)
			b.WriteString(line)
		default:
			fmt.Fprintf(b, "- %s asks you to drop the tree of issue %s, which you cannot see, so you cannot exclude it: "+
				"decline with `multica router exclude decline %s --issue %s --from %s` and tell the owner\n",
				who, n.IssueID, own, n.IssueID, n.OtherSubscriptionID)
		}
	}
}
