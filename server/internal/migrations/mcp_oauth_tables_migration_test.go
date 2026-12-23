// Added by the mouse9527/multica fork: server-hosted OAuth 2.1 MCP (M-230).
// Modified for the mouse9527/multica fork: connections keyed by entry ref (M-269).
// Modified for the mouse9527/multica fork: the pre-registered client table, 9027 (M-295).
// Modified for the mouse9527/multica fork: 9039 moves it off upstream's table name (M-898).

package migrations

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// The tables the fork's MCP OAuth migrations leave once all of them ran:
// 9026 drops mcp_oauth_server (and 9025 its index).
var mcpOAuthTables = []string{"mcp_oauth_connection", "mcp_oauth_state"}

var mcpOAuthRetired = []string{"mcp_oauth_server", "idx_mcp_oauth_server_agent_name"}

var mcpOAuthUp = []string{
	"9023_mcp_oauth_tables.up.sql",
	"9024_mcp_oauth_server_agent_name_idx.up.sql",
	"9025_drop_mcp_oauth_server_agent_name_idx.up.sql",
	"9026_mcp_oauth_server_ref.up.sql",
}

var mcpOAuthDown = []string{
	"9026_mcp_oauth_server_ref.down.sql",
	"9025_drop_mcp_oauth_server_agent_name_idx.down.sql",
	"9024_mcp_oauth_server_agent_name_idx.down.sql",
	"9023_mcp_oauth_tables.down.sql",
}

// TestMCPOAuthTablesMigrationRoundTrip: the ref-keyed tables and no
// mcp_oauth_server on up, re-runnable up, nothing left on down, and up again
// after a rollback. Rolling 9026 back alone restores the 9023/9024 shape.
func TestMCPOAuthTablesMigrationRoundTrip(t *testing.T) {
	const schema = "mcp_oauth_tables_round_trip_test"
	ctx := context.Background()
	pool := newGithubIssueSandbox(t, schema)

	column := func(table, name string) bool {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM information_schema.columns
			WHERE table_schema = $1 AND table_name = $2 AND column_name = $3`, schema, table, name).Scan(&n); err != nil {
			t.Fatalf("look up column: %v", err)
		}
		return n == 1
	}

	for round := 1; round <= 2; round++ {
		applyGithubIssueMigrations(t, ctx, pool, mcpOAuthUp)
		if got := sandboxRelationCount(t, ctx, pool, schema, mcpOAuthTables); got != len(mcpOAuthTables) {
			t.Fatalf("round %d up: %d of %d tables exist", round, got, len(mcpOAuthTables))
		}
		if got := sandboxRelationCount(t, ctx, pool, schema, mcpOAuthRetired); got != 0 {
			t.Fatalf("round %d up: %d retired relations remain", round, got)
		}
		for _, table := range mcpOAuthTables {
			if !column(table, "server_ref") || !column(table, "server_url") || column(table, "server_id") {
				t.Fatalf("round %d up: %s is not keyed by server_ref", round, table)
			}
		}
		applyGithubIssueMigrations(t, ctx, pool, mcpOAuthUp)

		// 9026 and 9025 down give back exactly what 9024 left.
		applyGithubIssueMigrations(t, ctx, pool, mcpOAuthDown[:2])
		if got := sandboxRelationCount(t, ctx, pool, schema, append(append([]string{}, mcpOAuthTables...), mcpOAuthRetired...)); got != 4 {
			t.Fatalf("round %d after rolling back 9026 and 9025: %d of 4 relations", round, got)
		}
		if !column("mcp_oauth_connection", "server_id") || column("mcp_oauth_connection", "server_ref") {
			t.Fatalf("round %d: rolling back 9026 did not restore the server_id key", round)
		}
		var valid int
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM pg_index i
			JOIN pg_class c ON c.oid = i.indexrelid
			JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = $1 AND c.relname = 'idx_mcp_oauth_server_agent_name' AND i.indisvalid AND i.indisunique
		`, schema).Scan(&valid); err != nil {
			t.Fatalf("count valid indexes: %v", err)
		}
		if valid != 1 {
			t.Fatalf("round %d: the 9024 index was not rebuilt valid", round)
		}

		applyGithubIssueMigrations(t, ctx, pool, mcpOAuthDown[2:])
		all := append(append([]string{}, mcpOAuthTables...), mcpOAuthRetired...)
		if got := sandboxRelationCount(t, ctx, pool, schema, all); got != 0 {
			t.Fatalf("round %d down: %d relations left behind", round, got)
		}
	}
}

// TestMCPOAuthRefMigrationRefusesExistingGrants: 9026 replaces the old tables
// rather than converting them, so it stops while they hold a server or a
// connection instead of dropping a grant unnoticed.
func TestMCPOAuthRefMigrationRefusesExistingGrants(t *testing.T) {
	const schema = "mcp_oauth_ref_refuses_rows_test"
	ctx := context.Background()
	pool := newGithubIssueSandbox(t, schema)
	applyGithubIssueMigrations(t, ctx, pool, mcpOAuthUp[:3])
	if _, err := pool.Exec(ctx, `
		INSERT INTO mcp_oauth_server (workspace_id, agent_id, name, url, created_by)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'gateway', 'https://mcp.example.com/mcp', gen_random_uuid())`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, readMigrationFile(t, mcpOAuthUp[3])); err == nil || !strings.Contains(err.Error(), "delete them") {
		t.Fatalf("9026 with an mcp_oauth_server row: err = %v, want a refusal", err)
	}
	if got := sandboxRelationCount(t, ctx, pool, schema, []string{"mcp_oauth_server"}); got != 1 {
		t.Fatal("the refused migration dropped mcp_oauth_server")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM mcp_oauth_server`); err != nil {
		t.Fatal(err)
	}
	applyMigrationFile(t, ctx, pool, mcpOAuthUp[3])
}

// TestMCPOAuthClientMigrationRoundTrip: 9027 only adds mcp_oauth_entry_client,
// is re-runnable, and its down drops exactly that table. Upstream's
// mcp_oauth_client (796) is not touched by either.
func TestMCPOAuthClientMigrationRoundTrip(t *testing.T) {
	const schema = "mcp_oauth_client_round_trip_test"
	ctx := context.Background()
	pool := newGithubIssueSandbox(t, schema)
	applyMigrationFile(t, ctx, pool, upstreamMCPOAuthTablesUp)
	applyGithubIssueMigrations(t, ctx, pool, mcpOAuthUp)
	if _, err := pool.Exec(ctx, insertUpstreamOAuthClient); err != nil {
		t.Fatalf("register upstream client: %v", err)
	}
	client := []string{"mcp_oauth_entry_client"}
	for round := 1; round <= 2; round++ {
		applyMigrationFile(t, ctx, pool, mcpOAuthClientUp)
		applyMigrationFile(t, ctx, pool, mcpOAuthClientUp)
		if got := sandboxRelationCount(t, ctx, pool, schema, client); got != 1 {
			t.Fatalf("round %d up: mcp_oauth_entry_client missing", round)
		}
		if got := sandboxRelationCount(t, ctx, pool, schema, mcpOAuthTables); got != len(mcpOAuthTables) {
			t.Fatalf("round %d up: %d of %d earlier tables", round, got, len(mcpOAuthTables))
		}

		insert := `INSERT INTO mcp_oauth_entry_client (server_ref, workspace_id, client_id, issuer, client_secret_ciphertext, updated_by)
			VALUES ($1, gen_random_uuid(), 'client', 'https://auth.example.com', $2, gen_random_uuid())`
		if _, err := pool.Exec(ctx, insert, mcpOAuthEntryClientRef, []byte{}); err == nil {
			t.Fatal("an empty ciphertext was accepted")
		}
		if _, err := pool.Exec(ctx, insert, "gateway", []byte{1}); err == nil {
			t.Fatal("a malformed ref was accepted")
		}
		if _, err := pool.Exec(ctx, `INSERT INTO mcp_oauth_entry_client (server_ref, workspace_id, client_id, issuer, client_secret_ciphertext, updated_by)
			VALUES ($1, gen_random_uuid(), 'client', 'http://auth.example.com', '\x01', gen_random_uuid())`, mcpOAuthEntryClientRef); err == nil {
			t.Fatal("a non-HTTPS issuer was accepted")
		}
		if _, err := pool.Exec(ctx, insert, mcpOAuthEntryClientRef, []byte{1}); err != nil {
			t.Fatalf("valid row: %v", err)
		}
		if _, err := pool.Exec(ctx, insert, mcpOAuthEntryClientRef, []byte{2}); err == nil {
			t.Fatal("a second secret for the same entry was accepted")
		}

		applyMigrationFile(t, ctx, pool, mcpOAuthClientDown)
		if got := sandboxRelationCount(t, ctx, pool, schema, client); got != 0 {
			t.Fatalf("round %d down: mcp_oauth_entry_client left behind", round)
		}
		if got := sandboxRelationCount(t, ctx, pool, schema, mcpOAuthTables); got != len(mcpOAuthTables) {
			t.Fatalf("round %d down: 9027 down dropped an earlier table", round)
		}
		if got := sandboxRowCount(t, ctx, pool, "mcp_oauth_client"); got != 1 {
			t.Fatalf("round %d down: upstream's mcp_oauth_client has %d rows, want 1", round, got)
		}
	}
}

const (
	upstreamMCPOAuthTablesUp  = "796_mcp_oauth_tables.up.sql"
	mcpOAuthClientUp          = "9027_mcp_oauth_client.up.sql"
	mcpOAuthClientDown        = "9027_mcp_oauth_client.down.sql"
	mcpOAuthEntryClientUp     = "9039_mcp_oauth_entry_client.up.sql"
	mcpOAuthEntryClientDown   = "9039_mcp_oauth_entry_client.down.sql"
	mcpOAuthEntryClientRef    = "ws:00000000-0000-0000-0000-0000000000a1"
	insertForkClientSecretSQL = `INSERT INTO %s (server_ref, workspace_id, client_id, issuer, client_secret_ciphertext, updated_by) VALUES ($1, gen_random_uuid(), 'client', 'https://auth.example.com', '\x01', gen_random_uuid())`
	insertUpstreamOAuthClient = `INSERT INTO mcp_oauth_client (client_id, client_name) VALUES ('dcr-client', 'Registered client')`
	upstreamClientShapeColumn = "client_secret_hash"
	forkClientShapeColumn     = "server_ref"
)

func sandboxHasColumn(t *testing.T, ctx context.Context, pool *pgxpool.Pool, schema, table, column string) bool {
	t.Helper()
	var n int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM information_schema.columns
		WHERE table_schema = $1 AND table_name = $2 AND column_name = $3`, schema, table, column).Scan(&n); err != nil {
		t.Fatalf("look up column: %v", err)
	}
	return n == 1
}

func sandboxRowCount(t *testing.T, ctx context.Context, pool *pgxpool.Pool, table string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// sandboxConstraintNames lists the constraints of a sandbox table.
func sandboxConstraintNames(t *testing.T, ctx context.Context, pool *pgxpool.Pool, schema, table string) []string {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT c.conname FROM pg_constraint c
		JOIN pg_class r ON r.oid = c.conrelid
		JOIN pg_namespace n ON n.oid = r.relnamespace
		WHERE n.nspname = $1 AND r.relname = $2
		ORDER BY c.conname`, schema, table)
	if err != nil {
		t.Fatalf("list constraints of %s: %v", table, err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan constraint: %v", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("list constraints of %s: %v", table, err)
	}
	return names
}

// requireConstraintPrefix fails unless every constraint of table starts with
// prefix + "_" (names PostgreSQL derives from the table name).
func requireConstraintPrefix(t *testing.T, ctx context.Context, pool *pgxpool.Pool, schema, table, prefix string) {
	t.Helper()
	names := sandboxConstraintNames(t, ctx, pool, schema, table)
	if len(names) == 0 {
		t.Fatalf("%s has no constraints", table)
	}
	for _, name := range names {
		if !strings.HasPrefix(name, prefix+"_") {
			t.Fatalf("%s has constraint %q, want every name to start with %s_", table, name, prefix)
		}
	}
}

// recordSandboxMigrations writes a schema_migrations table into the sandbox
// with the given versions applied in that order, a day apart, as the runner
// records them.
func recordSandboxMigrations(t *testing.T, ctx context.Context, pool *pgxpool.Pool, versions ...string) {
	t.Helper()
	if _, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	for i, version := range versions {
		if _, err := pool.Exec(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES ($1, now() - make_interval(days => $2))`,
			version, len(versions)-i); err != nil {
			t.Fatalf("record %s: %v", version, err)
		}
	}
}

// TestMCPOAuthEntryClientMigrationFromForkTable: a database that ran the
// original 9027 before upstream's 796 has the fork's table under
// mcp_oauth_client, so 796 skipped it. 9039 renames it (with its stored
// secrets, primary key and constraint names) to mcp_oauth_entry_client and
// creates upstream's table under the freed name; it is re-runnable. The down
// puts the fork's table back while upstream's is empty and refuses once a
// client is registered.
func TestMCPOAuthEntryClientMigrationFromForkTable(t *testing.T) {
	const schema = "mcp_oauth_entry_client_from_fork_test"
	ctx := context.Background()
	pool := newGithubIssueSandbox(t, schema)
	applyGithubIssueMigrations(t, ctx, pool, mcpOAuthUp)
	// The original 9027 created the same table under upstream's name.
	original := strings.Replace(readMigrationFile(t, mcpOAuthClientUp), "CREATE TABLE IF NOT EXISTS mcp_oauth_entry_client", "CREATE TABLE IF NOT EXISTS mcp_oauth_client", 1)
	if _, err := pool.Exec(ctx, original); err != nil {
		t.Fatalf("original 9027: %v", err)
	}
	if _, err := pool.Exec(ctx, fmt.Sprintf(insertForkClientSecretSQL, "mcp_oauth_client"), mcpOAuthEntryClientRef); err != nil {
		t.Fatalf("seed fork secret: %v", err)
	}
	applyMigrationFile(t, ctx, pool, upstreamMCPOAuthTablesUp)
	if !sandboxHasColumn(t, ctx, pool, schema, "mcp_oauth_client", forkClientShapeColumn) {
		t.Fatal("796 replaced the fork's table; this test no longer reproduces the skipped create")
	}
	recordSandboxMigrations(t, ctx, pool, "9027_mcp_oauth_client", "796_mcp_oauth_tables")

	for round := 1; round <= 2; round++ {
		applyMigrationFile(t, ctx, pool, mcpOAuthEntryClientUp)
		applyMigrationFile(t, ctx, pool, mcpOAuthEntryClientUp)
		if !sandboxHasColumn(t, ctx, pool, schema, "mcp_oauth_entry_client", forkClientShapeColumn) {
			t.Fatalf("round %d up: mcp_oauth_entry_client missing", round)
		}
		if got := sandboxRowCount(t, ctx, pool, "mcp_oauth_entry_client"); got != 1 {
			t.Fatalf("round %d up: %d stored secrets, want the seeded one", round, got)
		}
		if !sandboxHasColumn(t, ctx, pool, schema, "mcp_oauth_client", upstreamClientShapeColumn) ||
			sandboxHasColumn(t, ctx, pool, schema, "mcp_oauth_client", forkClientShapeColumn) {
			t.Fatalf("round %d up: mcp_oauth_client is not upstream's table", round)
		}
		if got := sandboxRelationCount(t, ctx, pool, schema, []string{"mcp_oauth_entry_client_pkey", "mcp_oauth_client_pkey"}); got != 2 {
			t.Fatalf("round %d up: %d of 2 primary keys", round, got)
		}
		// The schema must match a new database's, where 9027 names them.
		requireConstraintPrefix(t, ctx, pool, schema, "mcp_oauth_entry_client", "mcp_oauth_entry_client")
		if _, err := pool.Exec(ctx, fmt.Sprintf(insertForkClientSecretSQL, "mcp_oauth_entry_client"), mcpOAuthEntryClientRef); err == nil {
			t.Fatalf("round %d up: the renamed table lost its primary key", round)
		}

		applyMigrationFile(t, ctx, pool, mcpOAuthEntryClientDown)
		if got := sandboxRelationCount(t, ctx, pool, schema, []string{"mcp_oauth_entry_client"}); got != 0 {
			t.Fatalf("round %d down: mcp_oauth_entry_client left behind", round)
		}
		if !sandboxHasColumn(t, ctx, pool, schema, "mcp_oauth_client", forkClientShapeColumn) {
			t.Fatalf("round %d down: mcp_oauth_client is not the fork's table", round)
		}
		if got := sandboxRowCount(t, ctx, pool, "mcp_oauth_client"); got != 1 {
			t.Fatalf("round %d down: %d stored secrets, want the seeded one", round, got)
		}
		requireConstraintPrefix(t, ctx, pool, schema, "mcp_oauth_client", "mcp_oauth_client")
	}

	applyMigrationFile(t, ctx, pool, mcpOAuthEntryClientUp)
	if _, err := pool.Exec(ctx, insertUpstreamOAuthClient); err != nil {
		t.Fatalf("register upstream client: %v", err)
	}
	if _, err := pool.Exec(ctx, readMigrationFile(t, mcpOAuthEntryClientDown)); err == nil {
		t.Fatal("the down dropped registered public MCP clients")
	}
	if sandboxRowCount(t, ctx, pool, "mcp_oauth_client") != 1 || sandboxRowCount(t, ctx, pool, "mcp_oauth_entry_client") != 1 {
		t.Fatal("the refused down changed a table")
	}

	// Rolling back past 9027 after 9039's down drops the fork's table, which
	// is then back under mcp_oauth_client.
	if _, err := pool.Exec(ctx, `DELETE FROM mcp_oauth_client`); err != nil {
		t.Fatal(err)
	}
	applyMigrationFile(t, ctx, pool, mcpOAuthEntryClientDown)
	applyMigrationFile(t, ctx, pool, mcpOAuthClientDown)
	if got := sandboxRelationCount(t, ctx, pool, schema, []string{"mcp_oauth_client", "mcp_oauth_entry_client"}); got != 0 {
		t.Fatalf("9027 down after 9039 down left %d of the fork's tables", got)
	}
}

// TestMCPOAuthEntryClientMigrationOnNewDatabase: on a new database 796 runs
// before 9027, which creates mcp_oauth_entry_client itself, so 9039 and its
// down change nothing and upstream's registered clients stay.
func TestMCPOAuthEntryClientMigrationOnNewDatabase(t *testing.T) {
	const schema = "mcp_oauth_entry_client_new_db_test"
	ctx := context.Background()
	pool := newGithubIssueSandbox(t, schema)
	applyMigrationFile(t, ctx, pool, upstreamMCPOAuthTablesUp)
	applyGithubIssueMigrations(t, ctx, pool, mcpOAuthUp)
	applyMigrationFile(t, ctx, pool, mcpOAuthClientUp)
	recordSandboxMigrations(t, ctx, pool, "796_mcp_oauth_tables", "9027_mcp_oauth_client")
	if _, err := pool.Exec(ctx, insertUpstreamOAuthClient); err != nil {
		t.Fatalf("register upstream client: %v", err)
	}
	if _, err := pool.Exec(ctx, fmt.Sprintf(insertForkClientSecretSQL, "mcp_oauth_entry_client"), mcpOAuthEntryClientRef); err != nil {
		t.Fatalf("store a fork secret: %v", err)
	}
	before := sandboxConstraintNames(t, ctx, pool, schema, "mcp_oauth_entry_client")

	for round := 1; round <= 2; round++ {
		applyMigrationFile(t, ctx, pool, mcpOAuthEntryClientUp)
		applyMigrationFile(t, ctx, pool, mcpOAuthEntryClientUp)
		applyMigrationFile(t, ctx, pool, mcpOAuthEntryClientDown)
		if !sandboxHasColumn(t, ctx, pool, schema, "mcp_oauth_entry_client", forkClientShapeColumn) {
			t.Fatalf("round %d: mcp_oauth_entry_client missing", round)
		}
		if !sandboxHasColumn(t, ctx, pool, schema, "mcp_oauth_client", upstreamClientShapeColumn) {
			t.Fatalf("round %d: mcp_oauth_client is not upstream's table", round)
		}
		if sandboxRowCount(t, ctx, pool, "mcp_oauth_client") != 1 || sandboxRowCount(t, ctx, pool, "mcp_oauth_entry_client") != 1 {
			t.Fatalf("round %d: 9039 changed a table's rows", round)
		}
		if after := sandboxConstraintNames(t, ctx, pool, schema, "mcp_oauth_entry_client"); strings.Join(after, ",") != strings.Join(before, ",") {
			t.Fatalf("round %d: constraints %v, want %v", round, after, before)
		}
	}
	requireConstraintPrefix(t, ctx, pool, schema, "mcp_oauth_entry_client", "mcp_oauth_entry_client")
}

// TestMCPOAuthTableConstraints pins the table-level guarantees the store
// relies on: a connected row has an access token, one connection per (entry,
// user), refs and URLs have their shape, and a state hash is exactly 32 bytes.
func TestMCPOAuthTableConstraints(t *testing.T) {
	const schema = "mcp_oauth_constraints_test"
	ctx := context.Background()
	pool := newGithubIssueSandbox(t, schema)
	applyGithubIssueMigrations(t, ctx, pool, mcpOAuthUp)

	const wsRef = "ws:00000000-0000-0000-0000-0000000000a1"
	insertConnection := `
		INSERT INTO mcp_oauth_connection (server_ref, user_id, workspace_id, server_url, status, resource, token_endpoint, client_id, access_token_ciphertext)
		VALUES ($1, '00000000-0000-0000-0000-0000000000b1', gen_random_uuid(), $2, $3,
			'https://mcp.example.com/mcp', 'https://auth.example.com/token', 'client', $4)`
	if _, err := pool.Exec(ctx, insertConnection, wsRef, "https://mcp.example.com/mcp", "connected", nil); err == nil {
		t.Fatal("a connected row without an access token was accepted")
	}
	if _, err := pool.Exec(ctx, insertConnection, wsRef, "https://mcp.example.com/mcp", "connected", []byte{1}); err != nil {
		t.Fatalf("connected row: %v", err)
	}
	if _, err := pool.Exec(ctx, insertConnection, wsRef, "https://mcp.example.com/mcp", "connected", []byte{2}); err == nil {
		t.Fatal("a second connection for the same entry and user was accepted")
	}
	if _, err := pool.Exec(ctx, insertConnection, "ws:00000000-0000-0000-0000-0000000000a2", "https://mcp.example.com/mcp", "revoked", []byte{1}); err == nil {
		t.Fatal("an unknown status was accepted")
	}
	if _, err := pool.Exec(ctx, insertConnection, "agent:00000000-0000-0000-0000-0000000000c1:gateway", "https://mcp.example.com/mcp", "connected", []byte{1}); err != nil {
		t.Fatalf("agent ref: %v", err)
	}
	for _, ref := range []string{"gateway", "ws:not-a-uuid", "agent:00000000-0000-0000-0000-0000000000c1", "agent:00000000-0000-0000-0000-0000000000c1:bad name"} {
		if _, err := pool.Exec(ctx, insertConnection, ref, "https://mcp.example.com/mcp", "connected", []byte{1}); err == nil {
			t.Errorf("ref %q was accepted", ref)
		}
	}
	if _, err := pool.Exec(ctx, insertConnection, "ws:00000000-0000-0000-0000-0000000000a3", "http://mcp.example.com/mcp", "connected", []byte{1}); err == nil {
		t.Fatal("a non-HTTPS server URL was accepted")
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO mcp_oauth_state (state_hash, workspace_id, server_ref, server_url, user_id, resource, token_endpoint, client_id,
			redirect_uri, verifier_ciphertext, expires_at)
		VALUES ($1, gen_random_uuid(), $2, 'https://mcp.example.com/mcp', gen_random_uuid(), 'https://mcp.example.com/mcp',
			'https://auth.example.com/token', 'client', 'https://multica.example.com/cb', '\x01', now() + interval '10 minutes')`,
		[]byte("short"), wsRef); err == nil {
		t.Fatal("a state hash that is not 32 bytes was accepted")
	}
}

// TestMCPOAuthTablesStayInvisibleToSqlc: for the reason given on
// TestRouterTablesStayInvisibleToSqlc, table DDL runs inside DO blocks.
func TestMCPOAuthTablesStayInvisibleToSqlc(t *testing.T) {
	matches, err := filepath.Glob(filepath.Join(realMigrationsDir(t), "*_mcp_oauth_*.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	// Upstream's own MCP OAuth migrations (796 and its indexes) are plain
	// DDL that sqlc is meant to read; only the fork's 9000 range is checked.
	var files []string
	for _, file := range matches {
		if num, ok := migrationPrefixNumber(filepath.Base(file)); ok && num >= 9000 {
			files = append(files, file)
		}
	}
	if len(files) == 0 {
		t.Fatal("no fork MCP OAuth migrations found")
	}
	doBlock := regexp.MustCompile(`(?s)DO \$[a-z_]+\$.*?END\s*\$[a-z_]+\$;`)
	created := 0
	for _, file := range files {
		src := readMigrationFile(t, filepath.Base(file))
		for _, block := range doBlock.FindAllString(src, -1) {
			created += strings.Count(block, "CREATE TABLE IF NOT EXISTS ")
		}
		outside := strings.ToUpper(stripSQLLineComments(doBlock.ReplaceAllString(src, "")))
		for _, ddl := range []string{"CREATE TABLE", "ALTER TABLE", "DROP TABLE"} {
			if strings.Contains(outside, ddl) {
				t.Errorf("%s has %s outside a DO block; sqlc would see it", filepath.Base(file), ddl)
			}
		}
	}
	// 9023 creates three tables; 9026 recreates two of them keyed by ref;
	// 9027 adds mcp_oauth_entry_client; 9039 creates upstream's
	// mcp_oauth_client where 796 was skipped; 9040 adds mcp_oauth_keepalive.
	if created != 8 {
		t.Fatalf("DO blocks create %d MCP OAuth tables, want 8", created)
	}
}
