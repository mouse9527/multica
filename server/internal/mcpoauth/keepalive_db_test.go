// Added by the mouse9527/multica fork: background refresh of idle OAuth MCP connections (M-1063).

package mcpoauth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/multica-ai/multica/server/pkg/remotemcp"
)

// newKeepAliveHarness is newTokenHarness with recording on and the log kept.
func newKeepAliveHarness(t *testing.T, lifetime time.Duration) (*tokenHarness, *bytes.Buffer) {
	t.Helper()
	h := newTokenHarness(t, lifetime, "rt-1")
	logs := &bytes.Buffer{}
	h.source.logger = slog.New(slog.NewTextHandler(logs, nil))
	h.source.Track = true
	return h, logs
}

func (h *tokenHarness) due(t *testing.T) []KeepAliveDue {
	t.Helper()
	due, _, err := h.store.ListKeepAliveDue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return due
}

// always is a KeepAliveTarget that finds the connection worth refreshing for
// target.
func always(target Target) KeepAliveTarget {
	return func(context.Context, pgx.Tx, KeepAliveDue) (Target, bool, error) { return target, true, nil }
}

func (h *tokenHarness) mustDue(t *testing.T) KeepAliveDue {
	t.Helper()
	due := h.due(t)
	if len(due) != 1 || due[0].Ref != h.target.Ref || due[0].UserID != h.f.ownerID || due[0].WorkspaceID != h.f.workspaceID {
		t.Fatalf("due = %+v, want the fixture's connection", due)
	}
	return due[0]
}

func (h *tokenHarness) keepAlive(t *testing.T, due KeepAliveDue, want KeepAliveOutcome) {
	t.Helper()
	outcome, err := h.source.KeepAlive(context.Background(), due, always(h.target))
	if err != nil || outcome != want {
		t.Fatalf("outcome = %v, err = %v; want %v", outcome, err, want)
	}
}

type keepAliveRecord struct {
	lifetimes, code    string
	status             *int
	failedAt, since    *time.Time
	retrySoon          bool
	idleSecs, ageSecs  *int64
	wholeRowForSecrets string
}

func (h *tokenHarness) record(t *testing.T) keepAliveRecord {
	t.Helper()
	var r keepAliveRecord
	if err := h.pool.QueryRow(context.Background(), `
		SELECT lifetimes::text, failure_code, failure_status, failed_at, failing_since, retry_soon, failure_idle_seconds, failure_age_seconds, k::text
		FROM mcp_oauth_keepalive k WHERE server_ref = $1 AND user_id = $2`, h.target.Ref, h.f.ownerID).Scan(
		&r.lifetimes, &r.code, &r.status, &r.failedAt, &r.since, &r.retrySoon, &r.idleSecs, &r.ageSecs, &r.wholeRowForSecrets); err != nil {
		t.Fatal(err)
	}
	return r
}

// An idle connection is refreshed at half its idle limit, not before, even
// though its access token is still valid; that starts a new period.
func TestKeepAliveRefreshesWhenDue(t *testing.T) {
	h, _ := newKeepAliveHarness(t, 72*time.Hour)
	h.clock.Advance(4*time.Hour - time.Second)
	if due := h.due(t); len(due) != 0 {
		t.Fatalf("due before half the limit: %+v", due)
	}
	h.clock.Advance(time.Second)
	due := h.mustDue(t)
	h.mustToken(t, "at-1") // a use does not refresh it
	if n := h.auth.calls.Load(); n != 0 {
		t.Fatalf("%d refreshes on use of a valid token", n)
	}
	h.keepAlive(t, due, KeepAliveRenewed)
	h.mustToken(t, "at-2")
	if len(h.due(t)) != 0 {
		t.Fatal("still due right after the refresh")
	}
	h.clock.Advance(4 * time.Hour)
	h.keepAlive(t, h.mustDue(t), KeepAliveRenewed)
	h.mustToken(t, "at-3")
	if n := h.auth.calls.Load(); n != 2 {
		t.Fatalf("%d refreshes, want 2", n)
	}
}

// Several servers find the same connection due while a task needs a token:
// the refresh token is used once.
func TestKeepAliveAndUsesRefreshOnce(t *testing.T) {
	h, _ := newKeepAliveHarness(t, time.Hour)
	h.auth.gate = make(chan struct{})
	h.clock.Advance(5 * time.Hour)
	due := h.mustDue(t)

	var wg sync.WaitGroup
	outcomes := make([]KeepAliveOutcome, 4)
	errs := make([]error, len(outcomes)*2)
	for i := range outcomes {
		wg.Add(2)
		go func() {
			defer wg.Done()
			outcomes[i], errs[i] = h.source.KeepAlive(context.Background(), due, always(h.target))
		}()
		go func() {
			defer wg.Done()
			c, err := h.credentialNoFatal()
			if err == nil && c.AccessToken.Reveal() != "at-2" {
				err = fmt.Errorf("token %q", c.AccessToken.Reveal())
			}
			errs[len(outcomes)+i] = err
		}()
	}
	time.Sleep(300 * time.Millisecond) // let them reach the lock
	close(h.auth.gate)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("caller %d: %v", i, err)
		}
	}
	renewed := 0
	for _, outcome := range outcomes {
		switch outcome {
		case KeepAliveRenewed:
			renewed++
		case KeepAliveSkipped:
		default:
			t.Fatalf("outcomes = %v", outcomes)
		}
	}
	if n := h.auth.calls.Load(); n != 1 || renewed > 1 {
		t.Fatalf("%d refreshes, %d of them in the background, want one in all", n, renewed)
	}
	h.mustToken(t, "at-2")
}

func (h *tokenHarness) credentialNoFatal() (Credential, error) {
	return h.source.Credential(context.Background(), h.target, h.f.ownerID)
}

// Stopping the server while the authorization server answers does not lose
// the rotated refresh token.
func TestKeepAliveCancelledMidwaySavesTheRotatedToken(t *testing.T) {
	h, _ := newKeepAliveHarness(t, time.Hour)
	h.clock.Advance(5 * time.Hour)
	due := h.mustDue(t)
	ctx, cancel := context.WithCancel(context.Background())
	h.auth.during = cancel
	outcome, err := h.source.KeepAlive(ctx, due, always(h.target))
	if err != nil || outcome != KeepAliveRenewed {
		t.Fatalf("outcome = %v, err = %v", outcome, err)
	}
	h.auth.during = nil
	h.mustToken(t, "at-2")
	// The saved refresh token is the rotated one: it works.
	h.clock.Advance(5 * time.Hour)
	h.mustToken(t, "at-3")
}

// The idle limit comes from the token response, from the setting, or from
// the default, and a response's value counts only until the next response.
func TestKeepAliveIdleLimitSources(t *testing.T) {
	ctx := context.Background()
	h, _ := newKeepAliveHarness(t, time.Hour)
	inner := h.auth.refresh
	var stated remotemcp.OAuthLifetimes
	h.source.refresh = func(ctx context.Context, req RefreshRequest) (remotemcp.OAuthTokenResponse, error) {
		response, err := inner(ctx, req)
		response.Lifetimes = stated
		return response, err
	}
	dueAfter := func(want time.Duration) {
		t.Helper()
		h.clock.Advance(want - time.Second)
		if due := h.due(t); len(due) != 0 {
			t.Fatalf("due before %v", want)
		}
		h.clock.Advance(time.Second)
		h.keepAlive(t, h.mustDue(t), KeepAliveRenewed)
	}

	stated = lifetimesOf("refresh_token_timeout", 7200)
	dueAfter(4 * time.Hour) // nothing known yet; the answer states two hours
	dueAfter(time.Hour)
	if err := SetIdleLimit(ctx, h.pool, h.f.workspaceID, h.target.Ref, 3600); err != nil {
		t.Fatal(err)
	}
	dueAfter(30 * time.Minute) // set to one hour, the smaller
	if err := SetIdleLimit(ctx, h.pool, h.f.workspaceID, h.target.Ref, 100*3600); err != nil {
		t.Fatal(err)
	}
	stated = lifetimesOf("refresh_expires_in", 0)
	dueAfter(time.Hour) // still the stated two hours; the answer now states nothing usable
	dueAfter(50 * time.Hour)
	if err := ClearIdleLimit(ctx, h.pool, h.f.workspaceID, h.target.Ref); err != nil {
		t.Fatal(err)
	}
	dueAfter(4 * time.Hour)
	if got := h.record(t).lifetimes; got != `{"refresh_expires_in": 0}` {
		t.Fatalf("recorded lifetimes = %s", got)
	}
}

// What a connect states is recorded too, and a value left from an earlier
// authorization does not count for a new one.
func TestKeepAliveLifetimesBelongToTheirToken(t *testing.T) {
	h, _ := newKeepAliveHarness(t, time.Hour)
	ctx := context.Background()
	h.store.recordLifetimes(ctx, h.source.logger, h.target.Ref, h.f.ownerID, "connect",
		remotemcp.OAuthTokenResponse{Lifetimes: lifetimesOf("refresh_token_timeout", 3600)}, h.clock.Now())
	h.clock.Advance(30 * time.Minute)
	h.mustDue(t)
	if err := h.store.SaveGrant(ctx, h.f.grant(h.target.Ref, "at-new", "rt-new", 3600)); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(2 * time.Hour)
	if due := h.due(t); len(due) != 0 {
		t.Fatalf("the previous authorization's limit was used: %+v", due)
	}
}

func oauthRejection(status int, code string) error {
	return fmt.Errorf("%w: %w", ErrGrantRejected, &remotemcp.OAuthError{Status: status, Code: code})
}

// invalid_grant ends the connection, as on use, and leaves why.
func TestKeepAliveInvalidGrantNeedsReconnect(t *testing.T) {
	h, _ := newKeepAliveHarness(t, time.Hour)
	h.auth.fail = oauthRejection(400, "invalid_grant")
	h.clock.Advance(9 * time.Hour)
	h.keepAlive(t, h.mustDue(t), KeepAliveRejected)
	if status := h.status(t); status.Status != StatusNeedsReconnect || status.LastError != ReasonRefreshRejected {
		t.Fatalf("status = %+v", status)
	}
	if len(h.due(t)) != 0 {
		t.Fatal("a dead connection is still due")
	}
	r := h.record(t)
	if r.code != "invalid_grant" || r.status == nil || *r.status != 400 || r.idleSecs == nil || *r.idleSecs != 9*3600 || r.ageSecs == nil || *r.ageSecs != 9*3600 {
		t.Fatalf("record = %+v", r)
	}
	// Connecting again keeps the record: it is what explains the last failure.
	if err := h.store.SaveGrant(context.Background(), h.f.grant(h.target.Ref, "at-new", "rt-new", 3600)); err != nil {
		t.Fatal(err)
	}
	if r := h.record(t); r.code != "invalid_grant" {
		t.Fatalf("the reconnect dropped the record: %+v", r)
	}
	h.clock.Advance(4 * time.Hour)
	h.mustDue(t) // and it does not hold back the new connection
}

// Any other refusal keeps the refresh token in the background, and is
// decided on the next use as before.
func TestKeepAliveKeepsTheGrantOnOtherRefusals(t *testing.T) {
	for name, refusal := range map[string]error{
		"invalid_client":      oauthRejection(401, "invalid_client"),
		"unauthorized_client": oauthRejection(400, "unauthorized_client"),
		"a bare 401":          oauthRejection(401, ""),
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := newKeepAliveHarness(t, time.Hour)
			h.auth.fail = refusal
			h.clock.Advance(4 * time.Hour)
			h.keepAlive(t, h.mustDue(t), KeepAliveFailed)
			if status := h.status(t); status.Status != StatusConnected {
				t.Fatalf("status = %+v", status)
			}
			// Trying again at once cannot fix a setting: no quick retry, not
			// even the first time.
			h.clock.Advance(KeepAliveRetryEvery - time.Second)
			if due := h.due(t); len(due) != 0 {
				t.Fatalf("due again before a quarter of an hour: %+v", due)
			}
			h.clock.Advance(time.Second)
			h.mustDue(t)
			if _, err := h.credential(t); !errors.Is(err, ErrNeedsReconnect) {
				t.Fatalf("on use: err = %v, want ErrNeedsReconnect", err)
			}
		})
	}
}

// The first failure is retried soon, later ones every quarter of an hour, and
// after a day of failures the connection is left alone; a failure without any
// answer gets its own quick retry.
func TestKeepAliveRetries(t *testing.T) {
	h, _ := newKeepAliveHarness(t, time.Hour)
	failsAndWaits := func(fail error, pause time.Duration) {
		t.Helper()
		h.auth.fail = fail
		h.keepAlive(t, h.mustDue(t), KeepAliveFailed)
		h.clock.Advance(pause - time.Second)
		if due := h.due(t); len(due) != 0 {
			t.Fatalf("due again before %v", pause)
		}
		h.clock.Advance(time.Second)
		h.mustDue(t)
	}
	busy := &remotemcp.OAuthError{Status: 503}
	lost := errors.New("connection reset")
	h.clock.Advance(4 * time.Hour)
	failsAndWaits(busy, DefaultRetryAfterFailure)
	failsAndWaits(busy, KeepAliveRetryEvery)
	failsAndWaits(busy, KeepAliveRetryEvery)
	failsAndWaits(lost, DefaultRetryAfterFailure)
	failsAndWaits(lost, KeepAliveRetryEvery) // a quick retry is not followed by another
	failsAndWaits(lost, DefaultRetryAfterFailure)
	if r := h.record(t); r.code != "other" || r.status != nil {
		t.Fatalf("record of a failure without an answer = %+v", r)
	}

	h.clock.Advance(KeepAliveGiveUpAfter)
	if len(h.due(t)) != 0 {
		t.Fatal("still tried after a day of failures")
	}
	// A use still refreshes it, and that starts over.
	h.auth.fail = nil
	h.mustToken(t, "at-2")
	h.clock.Advance(4 * time.Hour)
	h.keepAlive(t, h.mustDue(t), KeepAliveRenewed)
}

// The quick retry is in the database: when the server that had the failure is
// gone, another one, or itself restarted, makes it in time.
func TestKeepAliveQuickRetrySurvivesARestart(t *testing.T) {
	h, _ := newKeepAliveHarness(t, time.Hour)
	h.auth.fail = errors.New("the answer got lost")
	h.clock.Advance(4 * time.Hour)
	h.keepAlive(t, h.mustDue(t), KeepAliveFailed)
	h.auth.fail = nil

	restarted := *h.store
	source := NewTokenSource(&restarted, h.auth.refresh, slog.New(slog.DiscardHandler))
	source.Track = true
	due, next, err := restarted.ListKeepAliveDue(context.Background())
	if err != nil || len(due) != 0 || !next.Equal(h.clock.Now().Add(DefaultRetryAfterFailure)) {
		t.Fatalf("after a restart: due %+v, next %v, err %v; want the retry in %v", due, next, err, DefaultRetryAfterFailure)
	}
	h.clock.Advance(DefaultRetryAfterFailure)
	if due, _, err = restarted.ListKeepAliveDue(context.Background()); err != nil || len(due) != 1 {
		t.Fatalf("due = %+v, err = %v", due, err)
	}
	if outcome, err := source.KeepAlive(context.Background(), due[0], always(h.target)); err != nil || outcome != KeepAliveRenewed {
		t.Fatalf("outcome = %v, err = %v", outcome, err)
	}
}

// A refresh on use whose answer got lost, long before half of the limit: the
// quick retry comes in time all the same, and if that fails too, the next
// try waits for half again.
func TestKeepAliveRetriesALostRefreshOnUse(t *testing.T) {
	for name, recovers := range map[string]bool{"recovers": true, "stays lost": false} {
		t.Run(name, func(t *testing.T) {
			h, _ := newKeepAliveHarness(t, time.Hour)
			h.auth.fail = errors.New("the answer got lost")
			h.clock.Advance(time.Hour)
			if _, err := h.credential(t); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("err = %v, want ErrUnavailable", err)
			}
			h.clock.Advance(DefaultRetryAfterFailure - time.Second)
			if due := h.due(t); len(due) != 0 {
				t.Fatalf("due too soon: %+v", due)
			}
			h.clock.Advance(time.Second)
			due := h.mustDue(t)
			if recovers {
				h.auth.fail = nil
				h.keepAlive(t, due, KeepAliveRenewed)
				return
			}
			h.keepAlive(t, due, KeepAliveFailed)
			_, next, err := h.store.ListKeepAliveDue(context.Background())
			if err != nil || !next.Equal(due.IssuedAt.Add(4*time.Hour)) {
				t.Fatalf("next = %v, err = %v; want half of the limit", next, err)
			}
		})
	}
}

// A server that listed the connection before another one tried and failed
// goes by that failure's pause, not by its own list.
func TestKeepAliveGoesByAnotherServersFailure(t *testing.T) {
	h, _ := newKeepAliveHarness(t, time.Hour)
	h.auth.fail = oauthRejection(401, "invalid_client")
	h.clock.Advance(4 * time.Hour)
	stale := h.mustDue(t)
	h.keepAlive(t, stale, KeepAliveFailed)
	h.keepAlive(t, stale, KeepAliveSkipped)
	h.clock.Advance(time.Minute)
	h.keepAlive(t, stale, KeepAliveSkipped)
	if n := h.auth.calls.Load(); n != 1 {
		t.Fatalf("%d requests, want 1", n)
	}
	h.clock.Advance(KeepAliveRetryEvery)
	h.keepAlive(t, stale, KeepAliveFailed)
}

// A quick retry goes before connections closer to their limit.
func TestKeepAliveListsQuickRetriesFirst(t *testing.T) {
	h, _ := newKeepAliveHarness(t, time.Hour)
	ctx := context.Background()
	h.clock.Advance(time.Hour)
	later := h.f.target("later")
	if err := h.store.SaveGrant(ctx, h.f.grant(later.Ref, "at-later", "rt-later", 3600)); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(4 * time.Hour)
	due := h.due(t)
	if len(due) != 2 || due[0].Ref != h.target.Ref || due[1].Ref != later.Ref {
		t.Fatalf("due = %+v, want the older one first", due)
	}
	h.auth.fail = errors.New("connection reset")
	if outcome, err := h.source.KeepAlive(ctx, due[1], always(later)); err != nil || outcome != KeepAliveFailed {
		t.Fatalf("outcome = %v, err = %v", outcome, err)
	}
	h.clock.Advance(DefaultRetryAfterFailure)
	if due := h.due(t); len(due) != 2 || due[0].Ref != later.Ref {
		t.Fatalf("due = %+v, want the quick retry first", due)
	}
}

// waitForBlocked waits until some session of the test's own database waits
// for another's lock.
func waitForBlocked(t *testing.T, h *tokenHarness) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var blocked bool
		if err := h.pool.QueryRow(context.Background(), `
			SELECT EXISTS (SELECT 1 FROM pg_stat_activity
				WHERE datname = current_database() AND cardinality(pg_blocking_pids(pid)) > 0)`).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("nothing waits for the lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Whether the connection may still be refreshed is asked once its row is
// held: what changed during the wait counts.
func TestKeepAliveAsksAgainOnceItHoldsTheConnection(t *testing.T) {
	h, _ := newKeepAliveHarness(t, time.Hour)
	ctx := context.Background()
	h.clock.Advance(4 * time.Hour)
	due := h.mustDue(t)

	tx, err := h.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM mcp_oauth_connection WHERE server_ref = $1 FOR UPDATE`, h.target.Ref); err != nil {
		t.Fatal(err)
	}
	var allowed atomic.Bool
	allowed.Store(true)
	type result struct {
		outcome KeepAliveOutcome
		err     error
	}
	done := make(chan result, 1)
	go func() {
		outcome, err := h.source.KeepAlive(ctx, due, func(context.Context, pgx.Tx, KeepAliveDue) (Target, bool, error) {
			return h.target, allowed.Load(), nil
		})
		done <- result{outcome, err}
	}()
	waitForBlocked(t, h)
	allowed.Store(false)
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if got := <-done; got.err != nil || got.outcome != KeepAliveUnfit {
		t.Fatalf("outcome = %v, err = %v; want unfit", got.outcome, got.err)
	}
	if n := h.auth.calls.Load(); n != 0 {
		t.Fatalf("%d requests for a connection that is not allowed any more", n)
	}
	if status := h.status(t); status.Status != StatusConnected {
		t.Fatalf("status = %+v", status)
	}

	// Nor is anything sent when the server is stopping, or cannot tell.
	stopping, stop := context.WithCancel(ctx)
	stop()
	if outcome, err := h.source.KeepAlive(stopping, due, always(h.target)); err != nil || outcome != KeepAliveSkipped {
		t.Fatalf("stopping: outcome = %v, err = %v", outcome, err)
	}
	unknown := errors.New("cannot tell")
	if _, err := h.source.KeepAlive(ctx, due, func(context.Context, pgx.Tx, KeepAliveDue) (Target, bool, error) {
		return Target{}, false, unknown
	}); !errors.Is(err, unknown) {
		t.Fatalf("err = %v", err)
	}
	if n := h.auth.calls.Load(); n != 0 {
		t.Fatalf("%d requests", n)
	}
}

// A disconnect while a refresh is in flight leaves no record of the
// connection, whether the refresh works or not.
func TestDisconnectDuringARefreshLeavesNoRecord(t *testing.T) {
	for name, fail := range map[string]error{
		"refreshed": nil, "failed": errors.New("connection reset"), "rejected": oauthRejection(400, "invalid_grant"),
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := newKeepAliveHarness(t, time.Hour)
			h.clock.Advance(4 * time.Hour)
			due := h.mustDue(t)
			h.auth.fail = fail
			disconnected := make(chan error, 1)
			h.auth.during = func() {
				go func() {
					disconnected <- h.store.DeleteConnection(context.Background(), h.f.workspaceID, h.target.Ref, h.f.ownerID)
				}()
				waitForBlocked(t, h)
			}
			if _, err := h.source.KeepAlive(context.Background(), due, always(h.target)); err != nil {
				t.Fatal(err)
			}
			if err := <-disconnected; err != nil {
				t.Fatalf("disconnect: %v", err)
			}
			for _, table := range []string{"mcp_oauth_connection", "mcp_oauth_keepalive"} {
				if n := rowCount(t, h.pool, table, h.target.Ref); n != 0 {
					t.Errorf("%s: %d rows left after the disconnect", table, n)
				}
			}
		})
	}
}

// The other order: a disconnect that has deleted the connection but not
// committed yet. The record waits for it, and is then not written.
func TestRecordWaitsForADisconnect(t *testing.T) {
	h, _ := newKeepAliveHarness(t, time.Hour)
	ctx := context.Background()
	row, err := loadConnection(ctx, h.pool, h.target, h.f.ownerID, false)
	if err != nil {
		t.Fatal(err)
	}
	for name, record := range map[string]func(){
		"lifetimes": func() {
			h.store.recordLifetimes(ctx, h.source.logger, h.target.Ref, h.f.ownerID, "refresh", remotemcp.OAuthTokenResponse{}, h.clock.Now())
		},
		"failure": func() {
			h.source.recordFailure(ctx, h.target, h.f.ownerID, row, errors.New("connection reset"), h.clock.Now(), true)
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := h.store.SaveGrant(ctx, h.f.grant(h.target.Ref, "at-1", "rt-1", 3600)); err != nil {
				t.Fatal(err)
			}
			tx, err := h.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if _, err := DeleteUserConnection(ctx, tx, h.f.workspaceID, h.target.Ref, h.f.ownerID); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				record()
			}()
			waitForBlocked(t, h)
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			<-done
			if n := rowCount(t, h.pool, "mcp_oauth_keepalive", h.target.Ref); n != 0 {
				t.Fatalf("%d records written after the disconnect", n)
			}
		})
	}
}

// A record that is late, because its user connected again after the token it
// is about was saved, does not replace what is known about the new token.
func TestLateRecordsDoNotReachANewConnection(t *testing.T) {
	h, _ := newKeepAliveHarness(t, time.Hour)
	ctx := context.Background()
	old, err := loadConnection(ctx, h.pool, h.target, h.f.ownerID, false)
	if err != nil {
		t.Fatal(err)
	}
	lateLifetimes := func(issuedAt time.Time) {
		h.store.recordLifetimes(ctx, h.source.logger, h.target.Ref, h.f.ownerID, "refresh",
			remotemcp.OAuthTokenResponse{Lifetimes: lifetimesOf("refresh_token_timeout", 86400)}, issuedAt)
	}
	h.clock.Advance(time.Minute)
	oldFailure := h.clock.Now()
	h.clock.Advance(time.Minute)
	connectedAt, err := h.store.saveGrant(ctx, h.f.grant(h.target.Ref, "at-new", "rt-1", 3600))
	if err != nil {
		t.Fatal(err)
	}
	h.store.recordLifetimes(ctx, h.source.logger, h.target.Ref, h.f.ownerID, "connect",
		remotemcp.OAuthTokenResponse{Lifetimes: lifetimesOf("refresh_token_timeout", 600)}, connectedAt)

	lateLifetimes(old.issuedAt)
	h.source.recordFailure(ctx, h.target, h.f.ownerID, old, errors.New("connection reset"), oldFailure, true)
	if r := h.record(t); r.lifetimes != `{"refresh_token_timeout": 600}` || r.failedAt != nil {
		t.Fatalf("record = %+v, want only the new connection's", r)
	}
	h.clock.Advance(5 * time.Minute)
	h.mustDue(t) // half of the new ten minutes

	// The same while the reconnect is being saved: the record waits for it
	// and is then not written.
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE mcp_oauth_connection SET connected_at = $2 WHERE server_ref = $1`, h.target.Ref, h.clock.Now()); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		lateLifetimes(connectedAt)
	}()
	waitForBlocked(t, h)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	<-done
	if r := h.record(t); r.lifetimes != `{"refresh_token_timeout": 600}` {
		t.Fatalf("record = %+v: the late one was written", r)
	}
}

// A stated limit of minutes is known, and its due time returned, as soon as
// the connection exists; one too short for the schedule is logged as such.
func TestKeepAliveShortStatedLimits(t *testing.T) {
	h, logs := newKeepAliveHarness(t, time.Hour)
	ctx := context.Background()
	stated := func(seconds int) {
		t.Helper()
		h.store.recordLifetimes(ctx, h.source.logger, h.target.Ref, h.f.ownerID, "connect",
			remotemcp.OAuthTokenResponse{Lifetimes: lifetimesOf("refresh_token_timeout", seconds)}, h.clock.Now())
	}
	const warning = "too short to keep"
	stated(240)
	due, next, err := h.store.ListKeepAliveDue(ctx)
	if err != nil || len(due) != 0 || !next.Equal(h.clock.Now().Add(2*time.Minute)) {
		t.Fatalf("due %+v, next %v, err %v; want next in two minutes", due, next, err)
	}
	stated(120)
	if strings.Contains(logs.String(), warning) {
		t.Fatalf("a limit that is kept is logged as too short:\n%s", logs)
	}
	h.clock.Advance(time.Minute)
	h.keepAlive(t, h.mustDue(t), KeepAliveRenewed)
	stated(119)
	if !strings.Contains(logs.String(), warning) || !strings.Contains(logs.String(), "idle_limit_seconds=119") {
		t.Fatalf("a limit that cannot be kept is not logged:\n%s", logs)
	}
}

// Nothing is refreshed, and nothing marked, for a connection that was
// refreshed since, no longer fits its entry, or is gone.
func TestKeepAliveSkips(t *testing.T) {
	h, _ := newKeepAliveHarness(t, time.Hour)
	ctx := context.Background()
	h.clock.Advance(5 * time.Hour)
	due := h.mustDue(t)

	moved := h.target
	moved.URL = "https://other.example.com/mcp"
	reclient := h.target
	reclient.Client = ClientConfig{ID: "another-client", Issuer: "https://auth.example.com"}
	for name, target := range map[string]Target{"another URL": moved, "another client": reclient} {
		if outcome, err := h.source.KeepAlive(ctx, due, always(target)); err != nil || outcome != KeepAliveUnfit {
			t.Errorf("%s: outcome = %v, err = %v", name, outcome, err)
		}
	}
	gone := due
	gone.Ref = h.f.target("missing").Ref
	h.keepAlive(t, gone, KeepAliveSkipped)
	if status := h.status(t); status.Status != StatusConnected {
		t.Fatalf("a skipped refresh marked the connection: %+v", status)
	}
	h.mustToken(t, "at-2")
	h.keepAlive(t, due, KeepAliveSkipped)
	if n := h.auth.calls.Load(); n != 1 {
		t.Fatalf("%d refreshes, want only the use's", n)
	}

	// Without a refresh token there is nothing to keep alive.
	if err := h.store.SaveGrant(ctx, h.f.grant(h.target.Ref, "at-x", "", 3600)); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(100 * time.Hour)
	if due := h.due(t); len(due) != 0 {
		t.Fatalf("due without a refresh token: %+v", due)
	}
}

// Neither the log nor the record has a token or text from the server.
func TestKeepAliveRecordsNoSecret(t *testing.T) {
	h, logs := newKeepAliveHarness(t, time.Hour)
	inner := h.auth.refresh
	h.source.refresh = func(ctx context.Context, req RefreshRequest) (remotemcp.OAuthTokenResponse, error) {
		response, err := inner(ctx, req)
		response.Lifetimes = lifetimesOf("refresh_token_timeout", 28800, "refresh_expires_in", nil)
		return response, err
	}
	h.clock.Advance(4 * time.Hour)
	h.keepAlive(t, h.mustDue(t), KeepAliveRenewed)
	h.clock.Advance(4 * time.Hour)
	h.auth.fail = &remotemcp.OAuthError{Status: 400, Code: "echo-rt-2-at-2"}
	h.keepAlive(t, h.mustDue(t), KeepAliveFailed)

	r := h.record(t)
	if r.code != "other" || r.lifetimes != `{"refresh_expires_in": null, "refresh_token_timeout": 28800}` {
		t.Fatalf("record = %+v", r)
	}
	for _, want := range []string{"refresh_token_timeout", "28800", "error_code=other", "http_status=400", "idle_seconds=14400", "connected_seconds=28800"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("the log lacks %q:\n%s", want, logs)
		}
	}
	for _, secret := range []string{"at-1", "at-2", "rt-1", "rt-2", "client-secret-1", "echo-"} {
		if strings.Contains(logs.String(), secret) || strings.Contains(r.wholeRowForSecrets, secret) {
			t.Errorf("%q leaked:\nlog: %s\nrow: %s", secret, logs, r.wholeRowForSecrets)
		}
	}
}

// Without Track (mcp_oauth_keepalive_v1 off) a refresh writes nothing new,
// whether it works or not.
func TestRefreshWithoutTrackRecordsNothing(t *testing.T) {
	h := newTokenHarness(t, time.Hour, "rt-1")
	h.clock.Advance(time.Hour)
	h.mustToken(t, "at-2")
	h.auth.fail = &remotemcp.OAuthError{Status: 503}
	h.clock.Advance(2 * time.Hour)
	if _, err := h.credential(t); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if n := rowCount(t, h.pool, "mcp_oauth_keepalive", h.target.Ref); n != 0 {
		t.Fatalf("%d rows recorded", n)
	}
}

// Failing to record must not lose the refresh token that was just saved.
func TestRefreshSurvivesAFailedRecord(t *testing.T) {
	h, _ := newKeepAliveHarness(t, time.Hour)
	if _, err := h.pool.Exec(context.Background(), `DROP TABLE mcp_oauth_keepalive`); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(time.Hour)
	h.mustToken(t, "at-2")
	h.clock.Advance(time.Hour)
	h.mustToken(t, "at-3")
}

// The limit is per entry and workspace, replaced and cleared; records go with
// the connection, the limit with the entry.
func TestIdleLimitStorage(t *testing.T) {
	h, _ := newKeepAliveHarness(t, time.Hour)
	ctx := context.Background()
	other := h.f.target("other").Ref
	limits := func() map[string]int64 {
		t.Helper()
		got, err := IdleLimits(ctx, h.pool, h.f.workspaceID, []string{h.target.Ref, other})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for _, seconds := range []int64{3600, 7200} {
		if err := SetIdleLimit(ctx, h.pool, h.f.workspaceID, h.target.Ref, seconds); err != nil {
			t.Fatal(err)
		}
		if got := limits(); len(got) != 1 || got[h.target.Ref] != seconds {
			t.Fatalf("limits = %v, want %d", got, seconds)
		}
	}
	if err := SetIdleLimit(ctx, h.pool, h.f.workspaceID, h.target.Ref, 60); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("a minute: err = %v", err)
	}
	if err := SetIdleLimit(ctx, h.pool, newFixture().workspaceID, h.target.Ref, 3600); err == nil {
		t.Fatal("another workspace replaced the limit")
	}
	if got := limits(); got[h.target.Ref] != 7200 {
		t.Fatalf("limits = %v", got)
	}

	h.clock.Advance(4 * time.Hour)
	h.keepAlive(t, h.mustDue(t), KeepAliveRenewed)
	if n := rowCount(t, h.pool, "mcp_oauth_keepalive", h.target.Ref); n != 2 {
		t.Fatalf("%d rows, want the limit and the record", n)
	}
	if err := h.store.DeleteConnection(ctx, h.f.workspaceID, h.target.Ref, h.f.ownerID); err != nil {
		t.Fatal(err)
	}
	if n := rowCount(t, h.pool, "mcp_oauth_keepalive", h.target.Ref); n != 1 || limits()[h.target.Ref] != 7200 {
		t.Fatalf("after a disconnect: %d rows, limits %v; want only the limit", n, limits())
	}
	if err := DeleteEntryData(ctx, h.pool, h.f.workspaceID, h.target.Ref); err != nil {
		t.Fatal(err)
	}
	if n := rowCount(t, h.pool, "mcp_oauth_keepalive", h.target.Ref); n != 0 {
		t.Fatalf("%d rows survived the entry", n)
	}
}

// Over the wire: what the token endpoint states when connecting and when
// refreshing reaches the schedule and the record, and its error code reaches
// the record. Without Track a connect records nothing.
func TestKeepAliveOverTheWire(t *testing.T) {
	ctx := context.Background()
	server, store, f, target := newFlowHarness(t)
	clock := newClock()
	store.now = clock.Now
	connect := func(track bool) {
		t.Helper()
		flow := Flow{Store: store, Track: track}
		authorizationURL, err := flow.Start(ctx, target, f.ownerID, "https://multica.example.com"+CallbackPath, "")
		if err != nil {
			t.Fatal(err)
		}
		code, state := server.authorize(t, authorizationURL)
		if _, err := flow.Complete(ctx, state, code, "", f.ownerID, nil); err != nil {
			t.Fatal(err)
		}
	}
	server.mu.Lock()
	server.lifetimes = map[string]any{"refresh_token_timeout": 7200, "refresh_expires_in": "not a number"}
	server.mu.Unlock()
	record := func() (lifetimes, code string) {
		t.Helper()
		if err := store.db.QueryRow(ctx, `
			SELECT lifetimes::text, failure_code FROM mcp_oauth_keepalive WHERE server_ref = $1 AND user_id = $2`,
			target.Ref, f.ownerID).Scan(&lifetimes, &code); err != nil {
			t.Fatal(err)
		}
		return lifetimes, code
	}

	connect(false)
	var rows int
	if err := store.db.QueryRow(ctx, `SELECT count(*) FROM mcp_oauth_keepalive WHERE server_ref = $1`, target.Ref).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("%d rows without Track, err = %v", rows, err)
	}
	connect(true)
	if lifetimes, _ := record(); lifetimes != `{"refresh_expires_in": null, "refresh_token_timeout": 7200}` {
		t.Fatalf("recorded lifetimes = %s", lifetimes)
	}

	source := NewTokenSource(store, Refresh, slog.New(slog.DiscardHandler))
	source.Track = true
	mustDue := func() KeepAliveDue {
		t.Helper()
		due, _, err := store.ListKeepAliveDue(ctx)
		if err != nil || len(due) != 1 {
			t.Fatalf("due = %+v, err = %v", due, err)
		}
		return due[0]
	}
	clock.Advance(time.Hour) // half of the stated two hours
	due := mustDue()
	if outcome, err := source.KeepAlive(ctx, due, always(target)); err != nil || outcome != KeepAliveRenewed {
		t.Fatalf("outcome = %v, err = %v", outcome, err)
	}

	server.setRefreshError(400, "invalid_grant")
	clock.Advance(time.Hour)
	due = mustDue()
	if outcome, err := source.KeepAlive(ctx, due, always(target)); err != nil || outcome != KeepAliveRejected {
		t.Fatalf("outcome = %v, err = %v", outcome, err)
	}
	if _, code := record(); code != "invalid_grant" {
		t.Fatalf("recorded code = %q", code)
	}
}
