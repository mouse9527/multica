// Added by the mouse9527/multica fork: background refresh of idle OAuth MCP connections (M-1063).

package migrations

import (
	"context"
	"testing"
)

const (
	mcpOAuthKeepAliveUp   = "9040_mcp_oauth_keepalive.up.sql"
	mcpOAuthKeepAliveDown = "9040_mcp_oauth_keepalive.down.sql"
)

// TestMCPOAuthKeepAliveMigrationRoundTrip: 9040 only adds
// mcp_oauth_keepalive, is re-runnable, holds one setting per entry and one
// record per connection, and its down drops exactly that table: connections
// stay.
func TestMCPOAuthKeepAliveMigrationRoundTrip(t *testing.T) {
	const schema = "mcp_oauth_keepalive_round_trip_test"
	ctx := context.Background()
	pool := newGithubIssueSandbox(t, schema)
	applyGithubIssueMigrations(t, ctx, pool, mcpOAuthUp)
	const user = "00000000-0000-0000-0000-0000000000b1"
	if _, err := pool.Exec(ctx, `
		INSERT INTO mcp_oauth_connection (server_ref, user_id, workspace_id, server_url, status, resource, token_endpoint, client_id, access_token_ciphertext)
		VALUES ($1, $2, gen_random_uuid(), 'https://mcp.example.com/mcp', 'connected', 'https://mcp.example.com/mcp',
			'https://auth.example.com/token', 'client', '\x01')`, mcpOAuthEntryClientRef, user); err != nil {
		t.Fatal(err)
	}

	const (
		insertLimit  = `INSERT INTO mcp_oauth_keepalive (server_ref, workspace_id, idle_limit_seconds) VALUES ($1, gen_random_uuid(), $2)`
		insertRecord = `INSERT INTO mcp_oauth_keepalive (server_ref, workspace_id, user_id, lifetimes) VALUES ($1, gen_random_uuid(), $2, $3::jsonb)`
	)
	table := []string{"mcp_oauth_keepalive"}
	for round := 1; round <= 2; round++ {
		applyMigrationFile(t, ctx, pool, mcpOAuthKeepAliveUp)
		applyMigrationFile(t, ctx, pool, mcpOAuthKeepAliveUp)
		if got := sandboxRelationCount(t, ctx, pool, schema, table); got != 1 {
			t.Fatalf("round %d up: mcp_oauth_keepalive missing", round)
		}
		for name, refused := range map[string]struct {
			sql  string
			args []any
		}{
			"a limit of zero":      {insertLimit, []any{mcpOAuthEntryClientRef, 0}},
			"a setting without it": {insertLimit, []any{mcpOAuthEntryClientRef, nil}},
			"a malformed ref":      {insertLimit, []any{"gateway", 3600}},
			"lifetimes in a list":  {insertRecord, []any{mcpOAuthEntryClientRef, user, "[]"}},
			"a limit on a connection": {`INSERT INTO mcp_oauth_keepalive (server_ref, workspace_id, user_id, idle_limit_seconds)
				VALUES ($1, gen_random_uuid(), $2, 3600)`, []any{mcpOAuthEntryClientRef, user}},
		} {
			if _, err := pool.Exec(ctx, refused.sql, refused.args...); err == nil {
				t.Fatalf("round %d: %s was accepted", round, name)
			}
		}
		if _, err := pool.Exec(ctx, insertLimit, mcpOAuthEntryClientRef, 3600); err != nil {
			t.Fatalf("setting: %v", err)
		}
		if _, err := pool.Exec(ctx, insertRecord, mcpOAuthEntryClientRef, user, `{"refresh_token_timeout": 28800}`); err != nil {
			t.Fatalf("record: %v", err)
		}
		if _, err := pool.Exec(ctx, insertLimit, mcpOAuthEntryClientRef, 7200); err == nil {
			t.Fatal("a second limit for the same entry was accepted")
		}
		if _, err := pool.Exec(ctx, insertRecord, mcpOAuthEntryClientRef, user, `{}`); err == nil {
			t.Fatal("a second record for the same connection was accepted")
		}

		applyMigrationFile(t, ctx, pool, mcpOAuthKeepAliveDown)
		if got := sandboxRelationCount(t, ctx, pool, schema, table); got != 0 {
			t.Fatalf("round %d down: mcp_oauth_keepalive left behind", round)
		}
		if got := sandboxRowCount(t, ctx, pool, "mcp_oauth_connection"); got != 1 {
			t.Fatalf("round %d down: %d connections, want 1", round, got)
		}
	}
}
