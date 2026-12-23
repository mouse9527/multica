// Added by the mouse9527/multica fork: background refresh of idle OAuth MCP connections (M-1063).

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/internal/mcpoauth"
	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/pkg/featureflag"
	"github.com/multica-ai/multica/server/pkg/remotemcp"
)

// withMCPOAuthKeepAlive is withMCPOAuth(true) with mcp_oauth_keepalive_v1 set
// to on.
func withMCPOAuthKeepAlive(t *testing.T, on bool) *mcpoauth.Store {
	t.Helper()
	store := withMCPOAuth(t, true)
	setMCPOAuthKeepAlive(on)
	return store
}

func setMCPOAuthKeepAlive(on bool) {
	provider := featureflag.NewStaticProvider()
	provider.Set(featureflags.MCPOAuthV1, featureflag.Rule{Default: true})
	provider.Set(featureflags.MCPOAuthKeepAliveV1, featureflag.Rule{Default: on})
	testHandler.FeatureFlags = featureflag.NewService(provider)
}

// keepAliveFixture is a connected entry of an agent that ran an hour ago,
// idle for five hours.
type keepAliveFixture struct {
	store    *mcpoauth.Store
	agentID  string
	ownerID  string
	serverID string
	ref      string
	url      string
}

func agentKeepAliveFixture(t *testing.T) keepAliveFixture {
	t.Helper()
	f := keepAliveFixture{store: withMCPOAuthKeepAlive(t, true), url: mcpOAuthTestURL}
	f.agentID, f.ownerID, _, _ = mcpOAuthAgentFixture(t)
	f.ref = mcpoauth.AgentRef(f.agentID, "gateway")
	f.connectIdle(t)
	f.ranAgo(t, time.Hour)
	return f
}

func workspaceKeepAliveFixture(t *testing.T) keepAliveFixture {
	t.Helper()
	f := keepAliveFixture{store: withMCPOAuthKeepAlive(t, true), url: "https://shared.example.com/mcp"}
	f.agentID, f.ownerID, _, f.serverID = mcpOAuthAgentFixture(t)
	f.ref = mcpoauth.WorkspaceRef(f.serverID)
	f.connectIdle(t)
	f.ranAgo(t, time.Hour)
	return f
}

func (f keepAliveFixture) connectIdle(t *testing.T) {
	t.Helper()
	connectForTest(t, f.store, f.ref, f.url, f.ownerID, "idle-token")
	// Backdated below, the connection would seem to have failed since.
	dbfx.Exec(t, `DELETE FROM mcp_oauth_keepalive WHERE server_ref = $1`, f.ref)
	dbfx.Exec(t, `UPDATE mcp_oauth_connection SET connected_at = now() - interval '5 hours', updated_at = now() - interval '5 hours' WHERE server_ref = $1`, f.ref)
}

func (f keepAliveFixture) ranAgo(t *testing.T, ago time.Duration) {
	t.Helper()
	at := time.Now().Add(-ago)
	dbfx.Task(t, f.agentID, testutil.Cols{
		"status": "completed", "runtime_id": handlerTestRuntimeID(t), "dispatched_at": at, "started_at": at, "completed_at": at,
	})
}

// source refreshes with a token endpoint that answers fail, or new tokens when
// that is nil, and counts how often this fixture's refresh token was sent;
// other tests' connections do not count.
func (f keepAliveFixture) source(fail error, calls *atomic.Int32) *mcpoauth.TokenSource {
	source := mcpoauth.NewTokenSource(f.store, func(_ context.Context, req mcpoauth.RefreshRequest) (remotemcp.OAuthTokenResponse, error) {
		if req.RefreshToken.Reveal() != "refresh-idle-token" {
			return remotemcp.OAuthTokenResponse{}, errors.New("another test's connection")
		}
		calls.Add(1)
		if fail != nil {
			return remotemcp.OAuthTokenResponse{}, fail
		}
		return remotemcp.OAuthTokenResponse{AccessToken: "renewed-token", TokenType: "Bearer", RefreshToken: "renewed-refresh", ExpiresIn: 3600}, nil
	}, slog.New(slog.DiscardHandler))
	source.Track = true
	return source
}

// pass is what a server that was just started does: passes until nothing
// more is waiting. It returns how often this fixture's refresh token was sent.
func (f keepAliveFixture) pass(t *testing.T, fail error) int {
	t.Helper()
	return f.passOf(t, &mcpOAuthKeepAliveLoop{h: testHandler}, fail)
}

func (f keepAliveFixture) passOf(t *testing.T, loop *mcpOAuthKeepAliveLoop, fail error) int {
	t.Helper()
	var calls atomic.Int32
	source := f.source(fail, &calls)
	for range 10 {
		if loop.pass(t.Context(), f.store, source) != mcpOAuthKeepAlivePause {
			break
		}
	}
	return int(calls.Load())
}

// later makes the fixture's last failure d older.
func (f keepAliveFixture) later(t *testing.T, d time.Duration) {
	t.Helper()
	dbfx.Exec(t, `UPDATE mcp_oauth_connection SET updated_at = updated_at - make_interval(secs => $2) WHERE server_ref = $1`, f.ref, d.Seconds())
	dbfx.Exec(t, `
		UPDATE mcp_oauth_keepalive SET failed_at = failed_at - make_interval(secs => $2), failing_since = failing_since - make_interval(secs => $2)
		WHERE server_ref = $1`, f.ref, d.Seconds())
}

func (f keepAliveFixture) status(t *testing.T) mcpoauth.ConnectionStatus {
	t.Helper()
	status, err := f.store.GetConnectionStatus(context.Background(), testWorkspaceID, f.ref, f.ownerID)
	if err != nil {
		t.Fatal(err)
	}
	return status
}

// An idle connection in use is refreshed, for an agent's own entry and for a
// workspace entry alike, once.
func TestKeepAlivePassRefreshesIdleConnections(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	for name, fixture := range map[string]func(*testing.T) keepAliveFixture{"agent entry": agentKeepAliveFixture, "workspace entry": workspaceKeepAliveFixture} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t)
			if n := f.pass(t, nil); n != 1 {
				t.Fatalf("%d refreshes, want 1", n)
			}
			if status := f.status(t); status.Status != mcpoauth.StatusConnected || status.RefreshedAt == nil {
				t.Fatalf("status = %+v", status)
			}
			if n := f.pass(t, nil); n != 0 {
				t.Fatalf("%d more refreshes right after", n)
			}
		})
	}
}

// A connection that is not worth keeping is neither refreshed nor marked.
func TestKeepAlivePassStops(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	agent, workspace := agentKeepAliveFixture, workspaceKeepAliveFixture
	for name, test := range map[string]struct {
		fixture func(*testing.T) keepAliveFixture
		change  func(*testing.T, keepAliveFixture)
	}{
		"unused for a week": {agent, func(t *testing.T, f keepAliveFixture) {
			dbfx.Exec(t, `UPDATE agent_task_queue SET dispatched_at = now() - interval '7 days 1 minute' WHERE agent_id = $1`, f.agentID)
		}},
		"never used": {workspace, func(t *testing.T, f keepAliveFixture) {
			dbfx.Exec(t, `DELETE FROM agent_task_queue WHERE agent_id = $1`, f.agentID)
		}},
		"the user left the workspace": {workspace, func(t *testing.T, f keepAliveFixture) {
			dbfx.Exec(t, `DELETE FROM member WHERE workspace_id = $1 AND user_id = $2`, testWorkspaceID, f.ownerID)
		}},
		"the user is a guest now": {workspace, func(t *testing.T, f keepAliveFixture) {
			dbfx.Exec(t, `UPDATE member SET role = 'guest' WHERE workspace_id = $1 AND user_id = $2`, testWorkspaceID, f.ownerID)
		}},
		"the agent is archived": {agent, func(t *testing.T, f keepAliveFixture) {
			dbfx.Exec(t, `UPDATE agent SET archived_at = now() WHERE id = $1`, f.agentID)
		}},
		"the agent has another owner": {agent, func(t *testing.T, f keepAliveFixture) {
			dbfx.Exec(t, `UPDATE agent SET owner_id = $2 WHERE id = $1`, f.agentID, testUserID)
		}},
		"the entry is switched off for the agent": {workspace, func(t *testing.T, f keepAliveFixture) {
			dbfx.Exec(t, `UPDATE agent_mcp_server SET enabled = FALSE WHERE server_id = $1`, f.serverID)
		}},
		"the entry is switched off": {agent, func(t *testing.T, f keepAliveFixture) {
			setAgentMcpConfig(t, f.agentID, `{"mcpServers":{"gateway":{"type":"http","url":"`+f.url+`","disabled":true,"auth":{"type":"oauth"}}}}`)
		}},
		"the entry is gone": {agent, func(t *testing.T, f keepAliveFixture) {
			setAgentMcpConfig(t, f.agentID, `{"mcpServers":{}}`)
		}},
		"the agent's own entry took the name": {workspace, func(t *testing.T, f keepAliveFixture) {
			setAgentMcpConfig(t, f.agentID, `{"mcpServers":{"shared-gw":{"command":"npx"}}}`)
		}},
		"the entry has another URL": {agent, func(t *testing.T, f keepAliveFixture) {
			setAgentMcpConfig(t, f.agentID, `{"mcpServers":{"gateway":`+oauthEntry("https://moved.example.com/mcp")+`}}`)
		}},
		"the entry has another client": {agent, func(t *testing.T, f keepAliveFixture) {
			setAgentMcpConfig(t, f.agentID, `{"mcpServers":{"gateway":`+preregisteredOAuthEntry(f.url, "another", "https://auth.example.com")+`}}`)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := test.fixture(t)
			test.change(t, f)
			if n := f.pass(t, nil); n != 0 {
				t.Fatalf("%d refreshes, want none", n)
			}
			if status := f.status(t); status.Status != mcpoauth.StatusConnected || status.LastError != "" {
				t.Fatalf("the connection was marked: %+v", status)
			}
		})
	}
}

// A lost answer is tried again after half a minute, by whichever server looks
// then; a refused refresh token is not tried again.
func TestKeepAlivePassRetries(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := agentKeepAliveFixture(t)
	if n := f.pass(t, errors.New("connection reset")); n != 1 {
		t.Fatalf("%d attempts, want 1", n)
	}
	if n := f.pass(t, nil); n != 0 {
		t.Fatalf("%d attempts right after a failure", n)
	}
	f.later(t, mcpoauth.DefaultRetryAfterFailure)
	if n := f.pass(t, nil); n != 1 {
		t.Fatalf("%d attempts half a minute later, want 1", n)
	}
	if status := f.status(t); status.RefreshedAt == nil || status.LastError != "" {
		t.Fatalf("status = %+v", status)
	}

	f.connectIdle(t)
	if n := f.pass(t, errors.Join(mcpoauth.ErrGrantRejected, &remotemcp.OAuthError{Status: 400, Code: "invalid_grant"})); n != 1 {
		t.Fatalf("%d attempts, want 1", n)
	}
	if status := f.status(t); status.Status != mcpoauth.StatusNeedsReconnect {
		t.Fatalf("status = %+v", status)
	}
	var code string
	dbfx.QueryRow(t, `SELECT failure_code FROM mcp_oauth_keepalive WHERE server_ref = $1 AND user_id = $2`, f.ref, f.ownerID).Scan(&code)
	if code != "invalid_grant" {
		t.Fatalf("recorded code = %q", code)
	}
	f.later(t, time.Hour)
	if n := f.pass(t, nil); n != 0 {
		t.Fatalf("%d attempts after invalid_grant", n)
	}
}

// A user who loses access while the refresh waits for the connection's row
// lock gets no refresh.
func TestKeepAliveChecksAccessOnceItHoldsTheConnection(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	for name, lose := range map[string]string{
		"removed from the workspace": `DELETE FROM member WHERE workspace_id = $1 AND user_id = $2`,
		"made a guest":               `UPDATE member SET role = 'guest' WHERE workspace_id = $1 AND user_id = $2`,
	} {
		t.Run(name, func(t *testing.T) {
			f := workspaceKeepAliveFixture(t)
			tx, err := testPool.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			var pid int
			if err := tx.QueryRow(t.Context(), `SELECT pg_backend_pid() FROM mcp_oauth_connection WHERE server_ref = $1 FOR UPDATE`, f.ref).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			var calls atomic.Int32
			source := f.source(nil, &calls)
			done := make(chan struct{})
			go func() {
				defer close(done)
				loop := mcpOAuthKeepAliveLoop{h: testHandler}
				loop.pass(context.Background(), f.store, source)
			}()
			for blocked := false; !blocked; {
				if err := testPool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid)))`, pid).Scan(&blocked); err != nil {
					t.Fatal(err)
				}
				select {
				case <-done:
					t.Fatal("the pass did not wait for the connection")
				case <-time.After(10 * time.Millisecond):
				}
			}
			dbfx.Exec(t, lose, testWorkspaceID, f.ownerID)
			if err := tx.Rollback(t.Context()); err != nil {
				t.Fatal(err)
			}
			<-done
			if n := calls.Load(); n != 0 {
				t.Fatalf("%d refreshes for a user without access", n)
			}
		})
	}
}

// A connection found not worth refreshing is looked up again on the next pass
// while its idle limit has not passed, however close that is. Only past the
// limit is it passed over for a while.
func TestKeepAlivePassesOverOnlyPastTheLimit(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	for name, test := range map[string]struct {
		idle       string
		passedOver bool
	}{
		"just before the limit": {"7 hours 58 minutes", false},
		"past the limit":        {"8 hours 1 minute", true},
	} {
		t.Run(name, func(t *testing.T) {
			f := workspaceKeepAliveFixture(t)
			dbfx.Exec(t, `UPDATE mcp_oauth_connection SET connected_at = now() - $2::text::interval WHERE server_ref = $1`, f.ref, test.idle)
			loop := &mcpOAuthKeepAliveLoop{h: testHandler}
			enabled := func(on bool) {
				dbfx.Exec(t, `UPDATE agent_mcp_server SET enabled = $2 WHERE server_id = $1`, f.serverID, on)
			}
			enabled(false)
			if n := f.passOf(t, loop, nil); n != 0 {
				t.Fatalf("%d refreshes of a switched-off entry", n)
			}
			enabled(true)
			if n := f.passOf(t, loop, nil); (n == 0) != test.passedOver {
				t.Fatalf("%d refreshes once switched on again, passed over = %v", n, test.passedOver)
			}
			if !test.passedOver {
				return
			}
			for key := range loop.passedOver {
				loop.passedOver[key] = time.Now().Add(-time.Second)
			}
			if n := f.passOf(t, loop, nil); n != 1 {
				t.Fatalf("%d refreshes once the pause is over, want 1", n)
			}
		})
	}
}

// An entry switched off past the limit set for it is passed over. Switched on
// again, a task's refresh loses its answer: the quick retry is made all the
// same, though the token and so the passed-over connection are the same, and
// still only while the entry may be used.
func TestKeepAliveQuickRetryIsNotPassedOver(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := workspaceKeepAliveFixture(t)
	if err := mcpoauth.SetIdleLimit(t.Context(), testPool, testWorkspaceID, f.ref, 1800); err != nil {
		t.Fatal(err)
	}
	dbfx.Exec(t, `
		UPDATE mcp_oauth_connection SET connected_at = now() - interval '31 minutes', expires_at = now() - interval '1 minute'
		WHERE server_ref = $1`, f.ref)
	loop := &mcpOAuthKeepAliveLoop{h: testHandler}
	enabled := func(on bool) {
		dbfx.Exec(t, `UPDATE agent_mcp_server SET enabled = $2 WHERE server_id = $1`, f.serverID, on)
	}
	enabled(false)
	if n := f.passOf(t, loop, nil); n != 0 {
		t.Fatalf("%d refreshes of a switched-off entry", n)
	}
	passedOver := false
	for key := range loop.passedOver {
		passedOver = passedOver || key.ref == f.ref
	}
	if !passedOver {
		t.Fatal("the connection is not passed over; this test no longer reproduces the case")
	}

	enabled(true)
	var calls atomic.Int32
	target := mcpoauth.Target{WorkspaceID: testWorkspaceID, Ref: f.ref, URL: f.url}
	if _, err := f.source(errors.New("the answer got lost"), &calls).Credential(t.Context(), target, f.ownerID); !errors.Is(err, mcpoauth.ErrUnavailable) {
		t.Fatalf("refresh on use: err = %v, want ErrUnavailable", err)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d refreshes on use, want 1", n)
	}
	if n := f.passOf(t, loop, nil); n != 0 {
		t.Fatalf("%d refreshes right after the failure", n)
	}
	f.later(t, mcpoauth.DefaultRetryAfterFailure)

	enabled(false)
	if n := f.passOf(t, loop, nil); n != 0 {
		t.Fatalf("%d quick retries for a switched-off entry", n)
	}
	enabled(true)
	if n := f.passOf(t, loop, nil); n != 1 {
		t.Fatalf("%d quick retries, want 1", n)
	}
	if status := f.status(t); status.RefreshedAt == nil || status.LastError != "" {
		t.Fatalf("status = %+v", status)
	}
}

// One pass runs a bounded number of refreshes and asks to be called again for
// the rest.
func TestKeepAlivePassIsBounded(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := agentKeepAliveFixture(t)
	const extra = mcpOAuthKeepAliveParallel
	entries := []string{`"gateway":` + oauthEntry(f.url)}
	for i := range extra {
		name := fmt.Sprintf("more-%d", i)
		entries = append(entries, `"`+name+`":`+oauthEntry(f.url))
		more := f
		more.ref = mcpoauth.AgentRef(f.agentID, name)
		more.connectIdle(t)
	}
	setAgentMcpConfig(t, f.agentID, `{"mcpServers":{`+strings.Join(entries, ",")+`}}`)
	var calls atomic.Int32
	source := f.source(nil, &calls)
	loop := &mcpOAuthKeepAliveLoop{h: testHandler}
	if pause := loop.pass(t.Context(), f.store, source); pause != mcpOAuthKeepAlivePause {
		t.Fatalf("pause = %v with more waiting", pause)
	}
	if n := calls.Load(); n > mcpOAuthKeepAliveParallel {
		t.Fatalf("%d refreshes in one pass", n)
	}
	for range 10 {
		loop.pass(t.Context(), f.store, source)
	}
	if n := calls.Load(); n != extra+1 {
		t.Fatalf("%d refreshes in all, want %d", n, extra+1)
	}
}

// The loop wakes when the next connection is due and looks at least every
// mcpOAuthKeepAliveEvery, which is often enough for the shortest limit it
// promises to keep and for every server to know of a quick retry in time.
func TestKeepAlivePause(t *testing.T) {
	now := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		next time.Time
		want time.Duration
	}{
		"nothing scheduled": {time.Time{}, mcpOAuthKeepAliveEvery},
		"far away":          {now.Add(time.Hour), mcpOAuthKeepAliveEvery},
		"soon":              {now.Add(7 * time.Second), 7 * time.Second},
		"now":               {now, mcpOAuthKeepAlivePause},
		"past":              {now.Add(-time.Minute), mcpOAuthKeepAlivePause},
	} {
		if got := mcpOAuthKeepAlivePauseUntil(test.next, now); got != test.want {
			t.Errorf("%s: pause = %v, want %v", name, got, test.want)
		}
	}
	if mcpOAuthKeepAliveEvery >= mcpoauth.DefaultRetryAfterFailure || mcpOAuthKeepAliveEvery >= mcpoauth.ShortestKeptIdleLimit/2 {
		t.Errorf("looking every %v is too rare", mcpOAuthKeepAliveEvery)
	}
}

// With the flag off the loop looks at nothing, and stopping it is immediate.
func TestKeepAliveIsOffWithoutTheFlag(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := agentKeepAliveFixture(t)
	setMCPOAuthKeepAlive(false)
	before := f.status(t)
	ctx, cancel := context.WithCancel(context.Background())
	wait := testHandler.StartMCPOAuthKeepAlive(ctx)
	cancel()
	wait()
	if after := f.status(t); after.RefreshedAt != nil || after.LastError != before.LastError || after.Status != before.Status {
		t.Fatalf("status = %+v, was %+v", after, before)
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM mcp_oauth_keepalive WHERE server_ref = $1`, f.ref); n != 0 {
		t.Fatalf("%d records", n)
	}
}

// The idle limit is set, shown and cleared by those who may edit the entry,
// and leaves the entry and its connections alone: a server without this
// feature reads the entry exactly as it was.
func TestMCPOAuthIdleLimitOfAWorkspaceEntry(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	store := withMCPOAuthKeepAlive(t, true)
	_, ownerID, memberID, _ := mcpOAuthAgentFixture(t)
	serverID, ref := workspaceOAuthEntryForTest(t, "idle-gw", "https://idle.example.com/mcp")
	connectForTest(t, store, ref, "https://idle.example.com/mcp", ownerID, "token-that-stays")
	config := func() (text string) {
		t.Helper()
		dbfx.QueryRow(t, `SELECT config::text FROM workspace_mcp_server WHERE id = $1`, serverID).Scan(&text)
		return text
	}
	before := config()
	base := "/api/workspaces/" + testWorkspaceID + "/mcp-oauth"
	path := base + "/" + serverID + "/idle-limit"
	listed := func(userID string) int64 {
		t.Helper()
		var list workspaceMCPOAuthListResponse
		mcpOAuthCall(t, userID, "GET", base, nil).Want(http.StatusOK).JSON(&list)
		for _, server := range list.Servers {
			if server.ServerID == serverID {
				return server.IdleLimitSeconds
			}
		}
		t.Fatal("the entry is not listed")
		return 0
	}
	body := map[string]any{"idle_limit_seconds": 5400}

	mcpOAuthCall(t, memberID, "PUT", path, body).Want(http.StatusForbidden)
	mcpOAuthCall(t, ownerID, "PUT", path, body).Want(http.StatusForbidden)
	for name, credential := range mcpOAuthCredentials {
		req := newRequestAs(testUserID, "PUT", path, body)
		credential(req)
		if resp := testutil.Call(t, mcpOAuthRouter(), req); resp.Code != http.StatusForbidden {
			t.Errorf("PUT with a %s: status %d", name, resp.Code)
		}
	}
	for name, invalid := range map[string]any{
		"empty":         map[string]any{},
		"zero":          map[string]any{"idle_limit_seconds": 0},
		"negative":      map[string]any{"idle_limit_seconds": -3600},
		"too short":     map[string]any{"idle_limit_seconds": 1799},
		"too long":      map[string]any{"idle_limit_seconds": 365*24*3600 + 1},
		"not a number":  map[string]any{"idle_limit_seconds": "8h"},
		"not an object": []int{28800},
	} {
		if resp := mcpOAuthCall(t, testUserID, "PUT", path, invalid); resp.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d: %s", name, resp.Code, resp.Body.String())
		}
	}
	if got := listed(testUserID); got != 0 {
		t.Fatalf("a refused write stored %d", got)
	}

	mcpOAuthCall(t, testUserID, "PUT", path, body).Want(http.StatusNoContent)
	if got := listed(memberID); got != 5400 {
		t.Fatalf("listed limit = %d", got)
	}
	mcpOAuthCall(t, testUserID, "PUT", path, map[string]any{"idle_limit_seconds": 28800}).Want(http.StatusNoContent)
	if got := listed(testUserID); got != 28800 {
		t.Fatalf("listed limit = %d", got)
	}
	if after := config(); after != before {
		t.Fatalf("the entry changed:\n%s\nwas\n%s", after, before)
	}
	if status, err := store.GetConnectionStatus(context.Background(), testWorkspaceID, ref, ownerID); err != nil || status.Status != mcpoauth.StatusConnected {
		t.Fatalf("status = %+v, err = %v", status, err)
	}

	// Off, the setting is neither shown nor writable, and stays stored.
	setMCPOAuthKeepAlive(false)
	if got := listed(testUserID); got != 0 {
		t.Fatalf("listed limit with the flag off = %d", got)
	}
	mcpOAuthCall(t, testUserID, "PUT", path, body).Want(http.StatusNotFound)
	mcpOAuthCall(t, testUserID, "DELETE", path, nil).Want(http.StatusNotFound)
	setMCPOAuthKeepAlive(true)
	if got := listed(testUserID); got != 28800 {
		t.Fatalf("listed limit = %d after switching off and on", got)
	}

	mcpOAuthCall(t, ownerID, "DELETE", path, nil).Want(http.StatusForbidden)
	mcpOAuthCall(t, testUserID, "DELETE", path, nil).Want(http.StatusNoContent)
	mcpOAuthCall(t, testUserID, "DELETE", path, nil).Want(http.StatusNoContent)
	if got := listed(testUserID); got != 0 {
		t.Fatalf("listed limit = %d after clearing", got)
	}

	// An entry that stops using OAuth has no idle limit.
	mcpOAuthCall(t, testUserID, "PUT", path, body).Want(http.StatusNoContent)
	req := withURLParams(newRequest(http.MethodPut, "/api/workspaces/"+testWorkspaceID+"/mcp-servers/"+serverID,
		map[string]any{"config": json.RawMessage(`{"type":"http","url":"https://idle.example.com/mcp"}`)}), "id", testWorkspaceID, "serverId", serverID)
	w := httptest.NewRecorder()
	testHandler.UpdateWorkspaceMcpServer(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM mcp_oauth_keepalive WHERE server_ref = $1 AND user_id IS NULL`, ref); n != 0 {
		t.Fatal("the limit survived the entry's OAuth")
	}
}

func TestMCPOAuthIdleLimitOfAnAgentEntry(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	withMCPOAuthKeepAlive(t, true)
	agentID, ownerID, memberID, _ := mcpOAuthAgentFixture(t)
	base := "/api/agents/" + agentID + "/mcp-oauth"
	body := map[string]any{"idle_limit_seconds": 7200}

	mcpOAuthCall(t, memberID, "PUT", base+"/gateway/idle-limit", body).Want(http.StatusForbidden)
	mcpOAuthCall(t, ownerID, "PUT", base+"/missing/idle-limit", body).Want(http.StatusNotFound)
	// The workspace's entry is set in the workspace settings.
	if resp := mcpOAuthCall(t, ownerID, "PUT", base+"/shared-gw/idle-limit", body).Want(http.StatusConflict); !strings.Contains(resp.Body.String(), "mcp_oauth_workspace_entry") {
		t.Fatalf("limit of a workspace entry: %s", resp.Body.String())
	}
	mcpOAuthCall(t, ownerID, "PUT", base+"/gateway/idle-limit", body).Want(http.StatusNoContent)

	var list mcpOAuthListResponse
	mcpOAuthCall(t, ownerID, "GET", base, nil).Want(http.StatusOK).JSON(&list)
	for _, server := range list.Servers {
		if want := map[string]int64{"gateway": 7200}[server.Name]; server.IdleLimitSeconds != want {
			t.Errorf("%s: limit = %d, want %d", server.Name, server.IdleLimitSeconds, want)
		}
	}
	mcpOAuthCall(t, ownerID, "DELETE", base+"/gateway/idle-limit", nil).Want(http.StatusNoContent)
	if n := dbfx.Count(t, `SELECT count(*) FROM mcp_oauth_keepalive WHERE server_ref = $1`, mcpoauth.AgentRef(agentID, "gateway")); n != 0 {
		t.Fatalf("%d rows after clearing", n)
	}
}

// Why the limit is not an auth key: the entry format is strict, so a server
// that does not know the key would stop mounting the entry. One with a limit
// set is still mounted with the feature off.
func TestMCPOAuthEntryWithAnIdleLimitIsMountedWithoutTheFeature(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	if _, err := mcpoauth.ParseEntry(json.RawMessage(`{"url":"https://mcp.example.com/mcp","auth":{"type":"oauth","idle_limit_seconds":28800}}`)); err == nil {
		t.Fatal("an unknown auth key is accepted now; this test's reason is gone")
	}
	store := withMCPOAuthKeepAlive(t, true)
	runtimeID, agentID, _ := mcpOAuthClaimFixture(t, "mcp-oauth-idle-limit", `{"mcpServers":{"gateway":`+oauthEntry(mcpOAuthTestURL)+`}}`)
	ref := mcpoauth.AgentRef(agentID, "gateway")
	connectForTest(t, store, ref, mcpOAuthTestURL, testUserID, "claim-token-idle")
	mcpOAuthCall(t, testUserID, "PUT", "/api/agents/"+agentID+"/mcp-oauth/gateway/idle-limit", map[string]any{"idle_limit_seconds": 28800}).Want(http.StatusNoContent)

	setMCPOAuthKeepAlive(false)
	agent := claimTaskAgentForTest(t, runtimeID)
	if len(agent.MCPOAuthNotices) != 0 || !strings.Contains(string(agent.McpConfig), "Bearer claim-token-idle") {
		t.Fatalf("mcp_config = %s, notices = %v", agent.McpConfig, agent.MCPOAuthNotices)
	}
}
