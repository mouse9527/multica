// Added by the mouse9527/multica fork: background refresh of idle OAuth MCP connections (M-1063).

package mcpoauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/multica-ai/multica/server/pkg/remotemcp"
)

// Authorization servers expire a refresh token that goes unused for some time
// (RFC 9700 §4.14.2), and a connection is otherwise refreshed only when a
// task uses it. So a connection left idle overnight would need its user to
// connect again. The server therefore refreshes idle connections itself, once
// half of the idle limit has passed (ListKeepAliveDue, KeepAlive); the other
// half is left for retries and downtime. Whose connections still deserve it
// is the caller's to decide (KeepAliveTarget).
//
// The idle limit is what the last token response stated or what was set for
// the entry, the smaller when both are known, and DefaultIdleLimit otherwise.
const (
	DefaultIdleLimit = 8 * time.Hour
	// MinIdleLimit and MaxIdleLimit bound the limit that can be set for an
	// entry.
	MinIdleLimit = 30 * time.Minute
	MaxIdleLimit = 365 * 24 * time.Hour
	// ShortestKeptIdleLimit is the shortest stated limit the schedule is made
	// for: it leaves a minute between the refresh and the limit. A shorter one
	// is still tried at its half, and logged as not reliable.
	ShortestKeptIdleLimit = 2 * time.Minute
	// KeepAliveRetryEvery is the pause after a failed refresh; for when it is
	// only DefaultRetryAfterFailure see recordFailure.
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
	// Limit is its idle limit.
	Limit time.Duration

	// The last failed refresh, as recordFailure left it.
	failedAt     *time.Time
	failingSince *time.Time
	retrySoon    bool
}

// failing reports whether the last refresh since the token was issued failed.
func (d KeepAliveDue) failing() bool {
	return d.failedAt != nil && !d.failedAt.Before(d.IssuedAt)
}

// QuickRetryPending reports whether the connection waits for the quick retry
// of a failed refresh, which has little time. After KeepAliveRetryEvery that
// time is long over, and the retry is one like any other.
func (d KeepAliveDue) QuickRetryPending(now time.Time) bool {
	return d.failing() && d.retrySoon && now.Before(d.failedAt.Add(KeepAliveRetryEvery))
}

// dueAt is when the connection is to be refreshed, or tried again after a
// failure; false when it has been failing for too long. It depends only on
// what is stored, so every server, and one that was just restarted, comes to
// the same answer.
//
// A quick retry does not wait for half of the limit: a refresh on use can
// fail long before that, and the time the server still accepts the old
// refresh token runs from then.
func (d KeepAliveDue) dueAt(now time.Time) (time.Time, bool) {
	at := d.IssuedAt.Add(d.Limit / 2)
	if !d.failing() {
		return at, true
	}
	if d.failingSince != nil && now.Sub(*d.failingSince) >= KeepAliveGiveUpAfter {
		return time.Time{}, false
	}
	if d.retrySoon {
		return d.failedAt.Add(DefaultRetryAfterFailure), true
	}
	if retry := d.failedAt.Add(KeepAliveRetryEvery); retry.After(at) {
		at = retry
	}
	return at, true
}

// keepAliveSchedule selects the connections that have a refresh token, with
// what decides when each is due (scanKeepAliveDue).
const keepAliveSchedule = `
	SELECT c.workspace_id::text, c.server_ref, c.user_id::text, COALESCE(c.refreshed_at, c.connected_at),
		COALESCE(entry.idle_limit_seconds, 0),
		-- Lifetimes belong to the token response they came with.
		CASE WHEN own.lifetimes_at >= COALESCE(c.refreshed_at, c.connected_at) THEN own.lifetimes::text ELSE '{}' END,
		own.failed_at, own.failing_since, COALESCE(own.retry_soon, FALSE)
	FROM mcp_oauth_connection c
	LEFT JOIN mcp_oauth_keepalive entry
		ON entry.server_ref = c.server_ref AND entry.workspace_id = c.workspace_id AND entry.user_id IS NULL
	LEFT JOIN mcp_oauth_keepalive own
		ON own.server_ref = c.server_ref AND own.user_id = c.user_id
	WHERE c.status = 'connected' AND c.refresh_token_ciphertext IS NOT NULL`

func scanKeepAliveDue(row pgx.Row) (KeepAliveDue, error) {
	var (
		d          KeepAliveDue
		configured int64
		stated     string
		lifetimes  remotemcp.OAuthLifetimes
	)
	if err := row.Scan(&d.WorkspaceID, &d.Ref, &d.UserID, &d.IssuedAt, &configured, &stated, &d.failedAt, &d.failingSince, &d.retrySoon); err != nil {
		return KeepAliveDue{}, err
	}
	if err := json.Unmarshal([]byte(stated), &lifetimes); err != nil {
		lifetimes = nil
	}
	d.Limit = IdleLimit(ReportedIdleLimit(lifetimes), time.Duration(configured)*time.Second)
	return d, nil
}

// ListKeepAliveDue returns the connections due for a background refresh:
// first those whose quick retry is pending, which has the least time, then
// the one closest to its idle limit. next is when the first of the others
// will be due, zero when there is none.
func (s *Store) ListKeepAliveDue(ctx context.Context) (due []KeepAliveDue, next time.Time, err error) {
	rows, err := s.db.Query(ctx, keepAliveSchedule)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer rows.Close()
	now := s.now()
	for rows.Next() {
		d, err := scanKeepAliveDue(rows)
		if err != nil {
			return nil, time.Time{}, err
		}
		at, ok := d.dueAt(now)
		switch {
		case !ok:
		case !now.Before(at):
			due = append(due, d)
		case next.IsZero() || at.Before(next):
			next = at
		}
	}
	if err := rows.Err(); err != nil {
		return nil, time.Time{}, err
	}
	sort.SliceStable(due, func(i, j int) bool {
		a, b := due[i], due[j]
		if soonA, soonB := a.failing() && a.retrySoon, b.failing() && b.retrySoon; soonA != soonB {
			return soonA
		}
		return a.IssuedAt.Add(a.Limit).Before(b.IssuedAt.Add(b.Limit))
	})
	return due, next, nil
}

// KeepAliveOutcome is what KeepAlive did.
type KeepAliveOutcome int

const (
	// KeepAliveSkipped: someone else refreshed it, or just tried, or is busy
	// with it; or the connection is gone.
	KeepAliveSkipped KeepAliveOutcome = iota
	// KeepAliveUnfit: the connection is not worth refreshing (any more), no
	// longer fits its entry, or its tokens cannot be opened.
	KeepAliveUnfit
	KeepAliveRenewed
	// KeepAliveRejected: the authorization server no longer accepts the
	// refresh token; the connection is marked as needing a reconnect.
	KeepAliveRejected
	// KeepAliveFailed: it stays scheduled; see recordFailure for when.
	KeepAliveFailed
)

// KeepAliveTarget says whether a connection is still worth refreshing, and
// for which entry as it is now. It reads through tx, the transaction that
// holds the connection's row: taking another database connection here could
// leave several refreshes waiting for each other's.
type KeepAliveTarget func(ctx context.Context, tx pgx.Tx, due KeepAliveDue) (Target, bool, error)

// keepAliveCheckTimeout bounds KeepAliveTarget while the row lock is held.
const keepAliveCheckTimeout = 5 * time.Second

// KeepAlive refreshes a connection although nobody needs an access token now,
// and even when the current one is still valid. It takes the same row lock as
// a refresh on use, and everything that decides on the refresh is read again
// once it holds the lock, since any of it can have changed in the wait: that
// nobody refreshed the connection, that it is due (another server may have
// tried and failed), and, by asking target, that its user may still use it.
// So however many servers and tasks refresh at once, a refresh token is used
// once.
//
// It never marks a connection because of its entry's settings, as a use
// would: a connection that no longer fits its entry is left as it is.
//
// Once the request is sent, it is detached from ctx, like a refresh on use:
// stopping halfway could lose a rotated refresh token. A ctx that has ended
// before that sends nothing.
func (s *TokenSource) KeepAlive(ctx context.Context, due KeepAliveDue, target KeepAliveTarget) (KeepAliveOutcome, error) {
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.LockTimeout+keepAliveCheckTimeout+s.RefreshTimeout+commitReserve)
	defer cancel()
	tx, err := s.store.db.Begin(work)
	if err != nil {
		return KeepAliveSkipped, err
	}
	defer func() { _ = tx.Rollback(work) }()
	row, err := s.lockConnection(work, tx, Target{WorkspaceID: due.WorkspaceID, Ref: due.Ref}, due.UserID)
	if errors.Is(err, ErrNotConnected) || isLockTimeout(err) {
		return KeepAliveSkipped, nil
	}
	if err != nil {
		return KeepAliveSkipped, err
	}
	current, err := scanKeepAliveDue(tx.QueryRow(work, keepAliveSchedule+` AND c.server_ref = $1 AND c.user_id = $2::uuid`, due.Ref, due.UserID))
	if errors.Is(err, pgx.ErrNoRows) {
		return KeepAliveSkipped, nil // needs a reconnect now
	}
	if err != nil {
		return KeepAliveSkipped, err
	}
	now := s.store.now()
	at, ok := current.dueAt(now)
	// recentlyFailed covers a failure whose record is not written yet.
	if !ok || now.Before(at) || !current.IssuedAt.Equal(due.IssuedAt) || row.recentlyFailed(now, DefaultRetryAfterFailure) {
		return KeepAliveSkipped, nil
	}
	check, cancelCheck := context.WithTimeout(ctx, keepAliveCheckTimeout)
	entry, ok, err := target(check, tx, due)
	cancelCheck()
	if ctx.Err() != nil {
		return KeepAliveSkipped, nil
	}
	if err != nil {
		return KeepAliveSkipped, err
	}
	if !ok || row.serverURL != entry.URL ||
		grantMismatch(entry.Client, entry.Server, row.clientID, row.authMethod, row.tokenEndpoint, row.resource) != "" {
		return KeepAliveUnfit, nil
	}
	refreshToken, err := s.store.open(row.refresh)
	if err != nil || refreshToken == "" {
		return KeepAliveUnfit, nil
	}
	clientSecret, err := s.store.open(row.clientSecret)
	if err != nil {
		return KeepAliveUnfit, nil
	}
	_, err = s.exchange(work, tx, entry, due.UserID, row, s.store.now(), refreshToken, clientSecret, true)
	var failed *refreshFailedError
	switch {
	case err == nil:
		return KeepAliveRenewed, nil
	case errors.Is(err, ErrNeedsReconnect):
		return KeepAliveRejected, nil
	case errors.As(err, &failed):
		return KeepAliveFailed, nil
	}
	return KeepAliveFailed, err
}

// A record is about one token: the one the connection had, or was given, when
// the request was made. It is written after that token was saved, so the user
// can have disconnected or connected again by then. Both writes below
// therefore lock the connection's row and check that it still has that token,
// known by when it was issued. FOR SHARE, not FOR KEY SHARE: it also holds
// off the update of a reconnect, which could otherwise save its token and its
// own record between the check and the write.

// recordLifetimes notes, in the log and in mcp_oauth_keepalive, which
// lifetime fields a token response had and their seconds. issuedAt is when
// the token it gave was issued, as saved. Nothing else of the response is
// touched. It is best effort: the tokens are already saved.
func (s *Store) recordLifetimes(ctx context.Context, logger *slog.Logger, ref, userID, event string, response remotemcp.OAuthTokenResponse, issuedAt time.Time) {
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
	if limit := ReportedIdleLimit(lifetimes); limit > 0 && limit < ShortestKeptIdleLimit {
		logger.Warn("mcp oauth: the stated idle limit is too short to keep an idle connection reliably", "server_ref", ref,
			"user_id", userID, "idle_limit_seconds", int64(limit/time.Second))
	}
	if _, err := s.db.Exec(ctx, `
		INSERT INTO mcp_oauth_keepalive (server_ref, workspace_id, user_id, lifetimes, lifetimes_at, updated_at)
		SELECT c.server_ref, c.workspace_id, c.user_id, $3::jsonb, $4::timestamptz, $4::timestamptz
		FROM mcp_oauth_connection c
		WHERE c.server_ref = $1 AND c.user_id = $2::uuid AND COALESCE(c.refreshed_at, c.connected_at) = $4::timestamptz
		FOR SHARE OF c
		ON CONFLICT (server_ref, user_id) DO UPDATE SET
			workspace_id = EXCLUDED.workspace_id,
			lifetimes = EXCLUDED.lifetimes,
			lifetimes_at = EXCLUDED.lifetimes_at,
			updated_at = EXCLUDED.updated_at`, ref, userID, string(stated), issuedAt); err != nil {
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

// mayPass reports whether a failed refresh can succeed if just tried again:
// there was no usable answer, or the server said it is its own trouble or too
// busy. Anything else is about the request or the client, which only a change
// of settings fixes.
func mayPass(code string, status int) bool {
	return status == 0 || status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500 ||
		code == "server_error" || code == "temporarily_unavailable"
}

// recordFailure notes, in the log and in mcp_oauth_keepalive, why a refresh
// failed, how long the refresh token had been unused and how long ago the
// user connected: the last two tell an idle limit from a total one. The
// record is kept after a reconnect, until the next failure. Best effort.
//
// It also stores when to try again. The rule is every KeepAliveRetryEvery;
// retry_soon makes the next try come after DefaultRetryAfterFailure instead,
// once: after the first failure since the last refresh if it may pass
// (mayPass), and after any failure without an answer. In that case the server
// may have rotated the refresh token and its answer got lost, and servers
// that allow for that accept the old one only for a short while (often a
// minute). A quick retry that fails is not followed by another.
func (s *TokenSource) recordFailure(ctx context.Context, target Target, userID string, row connectionRow, refreshErr error, at time.Time, background bool) {
	if !s.Track {
		return
	}
	code, status := failureCode(refreshErr)
	idle, age := int64(at.Sub(row.issuedAt)/time.Second), int64(at.Sub(row.connectedAt)/time.Second)
	s.logger.Warn("mcp oauth: refresh attempt failed", "server_ref", target.Ref, "user_id", userID, "background", background,
		"error_code", code, "http_status", status, "idle_seconds", idle, "connected_seconds", age)
	// $8 is when the token was issued: an older streak of failures is over.
	if _, err := s.store.db.Exec(ctx, `
		INSERT INTO mcp_oauth_keepalive AS k (server_ref, workspace_id, user_id, failure_code, failure_status,
			failed_at, failing_since, retry_soon, failure_idle_seconds, failure_age_seconds, updated_at)
		SELECT c.server_ref, c.workspace_id, c.user_id, $3::text, NULLIF($4::integer, 0),
			$5::timestamptz, $5::timestamptz, $9::boolean, $6::bigint, $7::bigint, $5::timestamptz
		FROM mcp_oauth_connection c
		WHERE c.server_ref = $1 AND c.user_id = $2::uuid AND COALESCE(c.refreshed_at, c.connected_at) = $8::timestamptz
		FOR SHARE OF c
		ON CONFLICT (server_ref, user_id) DO UPDATE SET
			workspace_id = EXCLUDED.workspace_id,
			failure_code = EXCLUDED.failure_code,
			failure_status = EXCLUDED.failure_status,
			failed_at = EXCLUDED.failed_at,
			failing_since = CASE WHEN k.failing_since >= $8::timestamptz THEN k.failing_since ELSE EXCLUDED.failing_since END,
			retry_soon = CASE WHEN k.failing_since >= $8::timestamptz THEN $10::boolean AND NOT k.retry_soon ELSE EXCLUDED.retry_soon END,
			failure_idle_seconds = EXCLUDED.failure_idle_seconds,
			failure_age_seconds = EXCLUDED.failure_age_seconds,
			updated_at = EXCLUDED.updated_at
		WHERE k.failed_at IS NULL OR k.failed_at <= EXCLUDED.failed_at`,
		target.Ref, userID, code, status, at, idle, age, row.issuedAt, mayPass(code, status), status == 0); err != nil {
		s.logger.Warn("mcp oauth: recording a refresh failure failed", "server_ref", target.Ref, "user_id", userID, "error", err)
	}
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
