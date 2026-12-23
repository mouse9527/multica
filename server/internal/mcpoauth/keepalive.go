// Added by the mouse9527/multica fork: background refresh of idle OAuth MCP connections (M-1063).

package mcpoauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/multica-ai/multica/server/pkg/remotemcp"
)

// Authorization servers expire a refresh token that goes unused for some time
// (RFC 9700 §4.14.2), and a connection is otherwise refreshed only when a
// task uses it. So a connection left idle overnight would need its user to
// connect again. The server therefore refreshes idle connections itself, once
// half of the idle limit has passed (ListKeepAliveDue, KeepAlive); the other
// half is left for retries and downtime. Whose connections still deserve it
// is the caller's to decide (handler.mcpOAuthKeepAliveTarget).
//
// The idle limit is what the last token response stated or what was set for
// the entry, the smaller when both are known, and DefaultIdleLimit otherwise.
const (
	DefaultIdleLimit = 8 * time.Hour
	// MinIdleLimit and MaxIdleLimit bound the limit that can be set for an
	// entry.
	MinIdleLimit = 30 * time.Minute
	MaxIdleLimit = 365 * 24 * time.Hour
	// KeepAliveRetryEvery is the pause after a failed refresh. The first
	// retry comes sooner (KeepAliveRetrySoon).
	KeepAliveRetryEvery = 15 * time.Minute
	// KeepAliveGiveUpAfter is how long a connection may keep failing before it
	// is left for its next use to decide on.
	KeepAliveGiveUpAfter = 24 * time.Hour
)

// ReportedIdleLimit is the idle limit a token response stated, or 0. The two
// non-standard fields may be the total lifetime left instead of the idle
// limit; the smallest is the one that ends the refresh token first. A value
// that is absent, not a number, zero or negative counts as not stated: some
// servers send 0 for "does not expire".
func ReportedIdleLimit(lifetimes remotemcp.OAuthLifetimes) time.Duration {
	var limit time.Duration
	for _, field := range []string{remotemcp.FieldRefreshTokenTimeout, remotemcp.FieldRefreshTokenExpiresIn, remotemcp.FieldRefreshExpiresIn} {
		seconds := lifetimes[field]
		if seconds == nil || *seconds <= 0 {
			continue
		}
		stated := time.Duration(min(*seconds, int64(MaxIdleLimit/time.Second))) * time.Second
		if limit == 0 || stated < limit {
			limit = stated
		}
	}
	return limit
}

// IdleLimit is the idle limit to work with, given the reported and the
// configured one (0 when unknown).
func IdleLimit(reported, configured time.Duration) time.Duration {
	switch {
	case reported <= 0 && configured <= 0:
		return DefaultIdleLimit
	case reported <= 0:
		return configured
	case configured <= 0:
		return reported
	}
	return min(reported, configured)
}

// KeepAliveDue is a connection whose refresh token has been unused for half
// of its idle limit.
type KeepAliveDue struct {
	WorkspaceID string
	Ref         string
	UserID      string
	// IssuedAt is when its refresh token was last used or issued. KeepAlive
	// takes it back to tell whether someone refreshed the connection since.
	IssuedAt time.Time

	limit        time.Duration
	failedAt     *time.Time
	failingSince *time.Time
}

func (d KeepAliveDue) due(now time.Time) bool {
	if now.Sub(d.IssuedAt) < d.limit/2 {
		return false
	}
	if d.failedAt == nil || d.failedAt.Before(d.IssuedAt) {
		return true
	}
	if d.failingSince != nil && now.Sub(*d.failingSince) >= KeepAliveGiveUpAfter {
		return false
	}
	return now.Sub(*d.failedAt) >= KeepAliveRetryEvery
}

// ListKeepAliveDue returns the connections due for a background refresh, the
// one closest to its idle limit first.
func (s *Store) ListKeepAliveDue(ctx context.Context) ([]KeepAliveDue, error) {
	rows, err := s.db.Query(ctx, `
		SELECT c.workspace_id::text, c.server_ref, c.user_id::text, COALESCE(c.refreshed_at, c.connected_at),
			COALESCE(entry.idle_limit_seconds, 0),
			-- Lifetimes belong to the token response they came with.
			CASE WHEN own.lifetimes_at >= COALESCE(c.refreshed_at, c.connected_at) THEN own.lifetimes::text ELSE '{}' END,
			own.failed_at, own.failing_since
		FROM mcp_oauth_connection c
		LEFT JOIN mcp_oauth_keepalive entry
			ON entry.server_ref = c.server_ref AND entry.workspace_id = c.workspace_id AND entry.user_id IS NULL
		LEFT JOIN mcp_oauth_keepalive own
			ON own.server_ref = c.server_ref AND own.user_id = c.user_id
		WHERE c.status = 'connected' AND c.refresh_token_ciphertext IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := s.now()
	var out []KeepAliveDue
	for rows.Next() {
		var (
			d          KeepAliveDue
			configured int64
			stated     string
			lifetimes  remotemcp.OAuthLifetimes
		)
		if err := rows.Scan(&d.WorkspaceID, &d.Ref, &d.UserID, &d.IssuedAt, &configured, &stated, &d.failedAt, &d.failingSince); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(stated), &lifetimes); err != nil {
			lifetimes = nil
		}
		d.limit = IdleLimit(ReportedIdleLimit(lifetimes), time.Duration(configured)*time.Second)
		if d.due(now) {
			out = append(out, d)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].IssuedAt.Add(out[i].limit).Before(out[j].IssuedAt.Add(out[j].limit))
	})
	return out, nil
}

// KeepAliveOutcome is what KeepAlive did.
type KeepAliveOutcome int

const (
	// KeepAliveSkipped: there was nothing to refresh: someone else just did,
	// or the connection is gone or no longer fits its entry.
	KeepAliveSkipped KeepAliveOutcome = iota
	KeepAliveRenewed
	// KeepAliveRejected: the authorization server no longer accepts the
	// refresh token; the connection is marked as needing a reconnect.
	KeepAliveRejected
	// KeepAliveFailed: try again after KeepAliveRetryEvery.
	KeepAliveFailed
	// KeepAliveRetrySoon: try again once RetryAfterFailure has passed. The
	// server may have rotated the refresh token and its answer got lost, and
	// servers that allow for that accept the old one only for a short while
	// (often a minute).
	KeepAliveRetrySoon
)

// KeepAlive refreshes userID's connection to target although nobody needs an
// access token now, and even when the current one is still valid. It takes
// the same row lock as a refresh on use, and does nothing when the
// connection was refreshed since issuedAt, so however many servers and tasks
// refresh at once, a refresh token is used once.
//
// It never marks a connection because of its entry's settings, as a use
// would: a connection that no longer fits its entry is left as it is.
//
// Like a refresh on use it is detached from ctx: stopping halfway could lose
// a rotated refresh token.
func (s *TokenSource) KeepAlive(ctx context.Context, target Target, userID string, issuedAt time.Time) (KeepAliveOutcome, error) {
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.LockTimeout+s.RefreshTimeout+commitReserve)
	defer cancel()
	tx, err := s.store.db.Begin(work)
	if err != nil {
		return KeepAliveSkipped, err
	}
	defer func() { _ = tx.Rollback(work) }()
	row, err := s.lockConnection(work, tx, target, userID)
	if errors.Is(err, ErrNotConnected) || isLockTimeout(err) {
		return KeepAliveSkipped, nil
	}
	if err != nil {
		return KeepAliveSkipped, err
	}
	now := s.store.now()
	if row.status != StatusConnected || !row.issuedAt.Equal(issuedAt) || row.recentlyFailed(now, s.RetryAfterFailure) ||
		row.serverURL != target.URL ||
		grantMismatch(target.Client, target.Server, row.clientID, row.authMethod, row.tokenEndpoint, row.resource) != "" {
		return KeepAliveSkipped, nil
	}
	refreshToken, err := s.store.open(row.refresh)
	if err != nil || refreshToken == "" {
		return KeepAliveSkipped, nil
	}
	clientSecret, err := s.store.open(row.clientSecret)
	if err != nil {
		return KeepAliveSkipped, nil
	}
	_, err = s.exchange(work, tx, target, userID, row, now, refreshToken, clientSecret, true)
	var failed *refreshFailedError
	switch {
	case err == nil:
		return KeepAliveRenewed, nil
	case errors.Is(err, ErrNeedsReconnect):
		return KeepAliveRejected, nil
	case errors.As(err, &failed) && failed.retrySoon:
		return KeepAliveRetrySoon, nil
	case errors.As(err, &failed):
		return KeepAliveFailed, nil
	}
	return KeepAliveFailed, err
}

// recordLifetimes notes, in the log and in mcp_oauth_keepalive, which
// lifetime fields a token response had and their seconds. Nothing else of the
// response is touched. It is best effort: the tokens are already saved.
func (s *Store) recordLifetimes(ctx context.Context, logger *slog.Logger, ref, userID, event string, response remotemcp.OAuthTokenResponse, at time.Time) {
	lifetimes := response.Lifetimes
	if lifetimes == nil {
		lifetimes = remotemcp.OAuthLifetimes{}
	}
	stated, err := json.Marshal(lifetimes)
	if err != nil {
		return
	}
	logger.Info("mcp oauth: token lifetimes", "server_ref", ref, "user_id", userID, "event", event,
		"expires_in", response.ExpiresIn, "refresh_lifetimes", string(stated))
	// Selecting from the connection keeps a disconnect in between from
	// leaving a row behind.
	if _, err := s.db.Exec(ctx, `
		INSERT INTO mcp_oauth_keepalive (server_ref, workspace_id, user_id, lifetimes, lifetimes_at, updated_at)
		SELECT c.server_ref, c.workspace_id, c.user_id, $3::jsonb, $4::timestamptz, $4::timestamptz
		FROM mcp_oauth_connection c WHERE c.server_ref = $1 AND c.user_id = $2::uuid
		ON CONFLICT (server_ref, user_id) DO UPDATE SET
			workspace_id = EXCLUDED.workspace_id,
			lifetimes = EXCLUDED.lifetimes,
			lifetimes_at = EXCLUDED.lifetimes_at,
			updated_at = EXCLUDED.updated_at`, ref, userID, string(stated), at); err != nil {
		logger.Warn("mcp oauth: recording token lifetimes failed", "server_ref", ref, "user_id", userID, "error", err)
	}
}

// recordedErrorCodes are the token endpoint error codes that are logged and
// stored as they are: RFC 6749 §5.2, its two server-side ones that some
// servers also use here (§4.1.2.1), and RFC 8707's invalid_target.
var recordedErrorCodes = map[string]bool{
	"invalid_request": true, "invalid_client": true, "invalid_grant": true, "unauthorized_client": true,
	"unsupported_grant_type": true, "invalid_scope": true, "invalid_target": true,
	"server_error": true, "temporarily_unavailable": true,
}

// failureCode is the error code to record for a failed refresh and the HTTP
// status, 0 when there was no answer. Any code not in recordedErrorCodes is
// "other": it is text from the network.
func failureCode(err error) (code string, status int) {
	var oauthErr *remotemcp.OAuthError
	if !errors.As(err, &oauthErr) {
		return "other", 0
	}
	if recordedErrorCodes[oauthErr.Code] {
		return oauthErr.Code, oauthErr.Status
	}
	return "other", oauthErr.Status
}

func isInvalidGrant(err error) bool {
	code, _ := failureCode(err)
	return code == "invalid_grant"
}

// recordFailure notes, in the log and in mcp_oauth_keepalive, why a refresh
// failed, how long the refresh token had been unused and how long ago the
// user connected: the last two tell an idle limit from a total one. The
// record is kept after a reconnect, until the next failure. Best effort.
//
// It reports whether to retry soon (KeepAliveRetrySoon): after the first
// failure since the last refresh, and whenever there was no answer.
func (s *TokenSource) recordFailure(ctx context.Context, target Target, userID string, row connectionRow, refreshErr error, at time.Time, background bool) bool {
	if !s.Track {
		return false
	}
	code, status := failureCode(refreshErr)
	idle, age := int64(at.Sub(row.issuedAt)/time.Second), int64(at.Sub(row.connectedAt)/time.Second)
	s.logger.Warn("mcp oauth: refresh attempt failed", "server_ref", target.Ref, "user_id", userID, "background", background,
		"error_code", code, "http_status", status, "idle_seconds", idle, "connected_seconds", age)
	first := true
	if err := s.store.db.QueryRow(ctx, `
		INSERT INTO mcp_oauth_keepalive AS k (server_ref, workspace_id, user_id, failure_code, failure_status,
			failed_at, failing_since, failure_idle_seconds, failure_age_seconds, updated_at)
		SELECT c.server_ref, c.workspace_id, c.user_id, $3::text, NULLIF($4::integer, 0),
			$5::timestamptz, $5::timestamptz, $6::bigint, $7::bigint, $5::timestamptz
		FROM mcp_oauth_connection c WHERE c.server_ref = $1 AND c.user_id = $2::uuid
		ON CONFLICT (server_ref, user_id) DO UPDATE SET
			workspace_id = EXCLUDED.workspace_id,
			failure_code = EXCLUDED.failure_code,
			failure_status = EXCLUDED.failure_status,
			failed_at = EXCLUDED.failed_at,
			failing_since = CASE WHEN k.failing_since >= $8::timestamptz THEN k.failing_since ELSE EXCLUDED.failing_since END,
			failure_idle_seconds = EXCLUDED.failure_idle_seconds,
			failure_age_seconds = EXCLUDED.failure_age_seconds,
			updated_at = EXCLUDED.updated_at
		RETURNING k.failing_since = k.failed_at`,
		target.Ref, userID, code, status, at, idle, age, row.issuedAt).Scan(&first); err != nil {
		s.logger.Warn("mcp oauth: recording a refresh failure failed", "server_ref", target.Ref, "user_id", userID, "error", err)
	}
	return first || status == 0
}

// ValidateIdleLimit checks an idle limit, in seconds, as it is set for an
// entry.
func ValidateIdleLimit(seconds int64) error {
	if seconds < int64(MinIdleLimit/time.Second) || seconds > int64(MaxIdleLimit/time.Second) {
		return fmt.Errorf("%w: idle_limit_seconds must be between %d and %d", ErrInvalidInput,
			int64(MinIdleLimit/time.Second), int64(MaxIdleLimit/time.Second))
	}
	return nil
}

// SetIdleLimit stores the idle limit of the entry ref names, for every
// connection to it. It needs no key, and changes no connection.
func SetIdleLimit(ctx context.Context, q Querier, workspaceID, ref string, seconds int64) error {
	if _, ok := ParseRef(ref); !ok {
		return errors.New("idle limit has an invalid server ref")
	}
	if err := ValidateIdleLimit(seconds); err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `
		INSERT INTO mcp_oauth_keepalive (server_ref, workspace_id, user_id, idle_limit_seconds)
		VALUES ($1, $2::uuid, NULL, $3)
		ON CONFLICT (server_ref, user_id) DO UPDATE SET
			idle_limit_seconds = EXCLUDED.idle_limit_seconds,
			updated_at = EXCLUDED.updated_at
		WHERE mcp_oauth_keepalive.workspace_id = EXCLUDED.workspace_id`, ref, workspaceID, seconds)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errors.New("idle limit belongs to another workspace")
	}
	return nil
}

// ClearIdleLimit removes the idle limit of the entry ref names, if any.
func ClearIdleLimit(ctx context.Context, q Querier, workspaceID, ref string) error {
	_, err := q.Exec(ctx, `
		DELETE FROM mcp_oauth_keepalive WHERE workspace_id = $1::uuid AND server_ref = $2 AND user_id IS NULL`, workspaceID, ref)
	return err
}

// IdleLimits returns the idle limits, in seconds, of those of refs that have
// one set.
func IdleLimits(ctx context.Context, q Querier, workspaceID string, refs []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(refs) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `
		SELECT server_ref, idle_limit_seconds FROM mcp_oauth_keepalive
		WHERE workspace_id = $1::uuid AND user_id IS NULL AND server_ref = ANY($2::text[])`, workspaceID, refs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			ref     string
			seconds int64
		)
		if err := rows.Scan(&ref, &seconds); err != nil {
			return nil, err
		}
		out[ref] = seconds
	}
	return out, rows.Err()
}
