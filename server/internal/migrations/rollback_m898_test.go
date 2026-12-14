// Added by the mouse9527/multica fork (M-898): the rollback script for the
// 2026-12-14 upstream sync (server/rollback/m898_9039.sql).

package migrations

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

const rollbackM898Script = "m898_9039.sql"

func readRollbackScript(t *testing.T) string {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join(filepath.Dir(realMigrationsDir(t)), "rollback", rollbackM898Script))
	if err != nil {
		t.Fatalf("read rollback script: %v", err)
	}
	return string(contents)
}

// rollbackScriptSQL turns the psql script into the SQL psql would send: the
// \set and \echo lines are client-side, \ir includes a migration file, and
// BEGIN / COMMIT are left to the test's transaction. downFile replaces the
// included down file's contents, so a test can stand in for a missing one.
func rollbackScriptSQL(t *testing.T, downFile *string) string {
	t.Helper()
	var out []string
	for _, line := range strings.Split(readRollbackScript(t), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, `\set `), strings.HasPrefix(trimmed, `\echo `):
		case trimmed == "BEGIN;", trimmed == "COMMIT;":
		case strings.HasPrefix(trimmed, `\ir `):
			name := filepath.Base(strings.TrimSpace(strings.TrimPrefix(trimmed, `\ir `)))
			if name != mcpOAuthEntryClientDown {
				t.Fatalf("rollback script includes %q, want %s", name, mcpOAuthEntryClientDown)
			}
			if downFile != nil {
				out = append(out, *downFile)
			} else {
				out = append(out, readMigrationFile(t, name))
			}
		case strings.HasPrefix(trimmed, `\`):
			t.Fatalf("rollback script uses %q, which this test does not model", trimmed)
		default:
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// runRollbackScript applies the script in one transaction, as psql with
// ON_ERROR_STOP does: on an error nothing is committed.
func runRollbackScript(t *testing.T, ctx context.Context, pool *pgxpool.Pool, sql string) error {
	t.Helper()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := tx.Exec(ctx, sql); err != nil {
		_ = tx.Rollback(ctx)
		return err
	}
	return tx.Commit(ctx)
}

// newRollbackM898Sandbox builds a database the sync migrated from a fork
// database: the original 9027 ran before 796, 9039 renamed the fork's table.
// doc, doc_folder and personal_access_token are reduced to the columns the
// script reads. One fork secret, one public MCP client with a grant, an
// access token and an authorization code are seeded.
func newRollbackM898Sandbox(t *testing.T, schema string) (context.Context, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	pool := newGithubIssueSandbox(t, schema)
	applyGithubIssueMigrations(t, ctx, pool, mcpOAuthUp)
	original := strings.Replace(readMigrationFile(t, mcpOAuthClientUp), "CREATE TABLE IF NOT EXISTS mcp_oauth_entry_client", "CREATE TABLE IF NOT EXISTS mcp_oauth_client", 1)
	if _, err := pool.Exec(ctx, original); err != nil {
		t.Fatalf("original 9027: %v", err)
	}
	if _, err := pool.Exec(ctx, fmt.Sprintf(insertForkClientSecretSQL, "mcp_oauth_client"), mcpOAuthEntryClientRef); err != nil {
		t.Fatalf("seed fork secret: %v", err)
	}
	applyMigrationFile(t, ctx, pool, upstreamMCPOAuthTablesUp)
	recordSandboxMigrations(t, ctx, pool, "9027_mcp_oauth_client", "796_mcp_oauth_tables", "9039_mcp_oauth_entry_client")
	applyMigrationFile(t, ctx, pool, mcpOAuthEntryClientUp)

	for _, stmt := range []string{
		`CREATE TABLE doc (id UUID PRIMARY KEY DEFAULT gen_random_uuid(), visibility TEXT NOT NULL DEFAULT 'workspace')`,
		`CREATE TABLE doc_folder (id UUID PRIMARY KEY DEFAULT gen_random_uuid(), visibility TEXT NOT NULL DEFAULT 'workspace')`,
		`CREATE TABLE personal_access_token (id UUID PRIMARY KEY DEFAULT gen_random_uuid(), scopes TEXT[], workspace_id UUID, revoked BOOLEAN NOT NULL DEFAULT false)`,
		`INSERT INTO doc DEFAULT VALUES`,
		`INSERT INTO doc_folder DEFAULT VALUES`,
		`INSERT INTO personal_access_token DEFAULT VALUES`,
		`INSERT INTO personal_access_token (scopes, revoked) VALUES ('{mcp:read}', true)`,
		insertUpstreamOAuthClient,
		`INSERT INTO mcp_oauth_grant (id, user_id, workspace_id, client_id, client_name, scopes)
		 VALUES ('00000000-0000-0000-0000-0000000000d1', gen_random_uuid(), gen_random_uuid(), 'dcr-client', 'Registered client', '{mcp:read}')`,
		`INSERT INTO mcp_oauth_token (grant_id, user_id, workspace_id, token_hash, token_type, expires_at)
		 VALUES ('00000000-0000-0000-0000-0000000000d1', gen_random_uuid(), gen_random_uuid(), 'access-hash', 'access', now() + interval '1 hour')`,
		`INSERT INTO mcp_oauth_auth_code (code_hash, client_id, user_id, workspace_id, scopes, redirect_uri, code_challenge, expires_at)
		 VALUES ('code-hash', 'dcr-client', gen_random_uuid(), gen_random_uuid(), '{mcp:read}', 'https://client.example.com/cb', 'challenge', now() + interval '5 minutes')`,
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("seed: %v\n%s", err, stmt)
		}
	}
	return ctx, pool
}

func sandboxMigrationRecorded(t *testing.T, ctx context.Context, pool *pgxpool.Pool, version string) bool {
	t.Helper()
	var ok bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, version).Scan(&ok); err != nil {
		t.Fatalf("look up %s: %v", version, err)
	}
	return ok
}

// requireNotRolledBack checks a refused run left the migrated database as it
// was: 9039 recorded, both tables in place, the public MCP access token live.
func requireNotRolledBack(t *testing.T, ctx context.Context, pool *pgxpool.Pool, schema string) {
	t.Helper()
	if !sandboxMigrationRecorded(t, ctx, pool, "9039_mcp_oauth_entry_client") {
		t.Fatal("a refused rollback removed 9039 from schema_migrations")
	}
	if !sandboxHasColumn(t, ctx, pool, schema, "mcp_oauth_entry_client", forkClientShapeColumn) ||
		!sandboxHasColumn(t, ctx, pool, schema, "mcp_oauth_client", upstreamClientShapeColumn) {
		t.Fatal("a refused rollback changed the client tables")
	}
	if got := sandboxRowCount(t, ctx, pool, "mcp_oauth_client"); got != 1 {
		t.Fatalf("a refused rollback left %d registered clients, want 1", got)
	}
	var live int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mcp_oauth_token WHERE revoked_at IS NULL`).Scan(&live); err != nil {
		t.Fatal(err)
	}
	if live != 1 {
		t.Fatalf("a refused rollback revoked tokens: %d live, want 1", live)
	}
}

// TestRollbackM898ScriptRestoresTheForkTable: on a migrated fork database
// with nothing the previous image would expose, the script puts the fork's
// table back under mcp_oauth_client with its secrets, removes 9039 from
// schema_migrations, and revokes every public MCP authorization so an access
// token issued before the rollback stays unusable after rolling forward.
func TestRollbackM898ScriptRestoresTheForkTable(t *testing.T) {
	const schema = "rollback_m898_restores_test"
	ctx, pool := newRollbackM898Sandbox(t, schema)

	if err := runRollbackScript(t, ctx, pool, rollbackScriptSQL(t, nil)); err != nil {
		t.Fatalf("rollback script: %v", err)
	}
	if got := sandboxRelationCount(t, ctx, pool, schema, []string{"mcp_oauth_entry_client"}); got != 0 {
		t.Fatal("mcp_oauth_entry_client left behind")
	}
	if !sandboxHasColumn(t, ctx, pool, schema, "mcp_oauth_client", forkClientShapeColumn) {
		t.Fatal("mcp_oauth_client is not the fork's table")
	}
	if got := sandboxRowCount(t, ctx, pool, "mcp_oauth_client"); got != 1 {
		t.Fatalf("%d stored secrets, want the seeded one", got)
	}
	if sandboxMigrationRecorded(t, ctx, pool, "9039_mcp_oauth_entry_client") {
		t.Fatal("schema_migrations still records 9039")
	}

	// The access token lookup of the new image (GetActiveMCPOAuthAccessTokenByHash).
	var active int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM mcp_oauth_token t
		JOIN mcp_oauth_grant g ON g.id = t.grant_id
		WHERE t.token_hash = 'access-hash' AND t.token_type = 'access'
		  AND t.revoked_at IS NULL AND t.expires_at > now() AND g.revoked_at IS NULL`).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 0 {
		t.Fatal("a public MCP access token from before the rollback still resolves")
	}
	var pendingCodes int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mcp_oauth_auth_code WHERE consumed_at IS NULL`).Scan(&pendingCodes); err != nil {
		t.Fatal(err)
	}
	if pendingCodes != 0 {
		t.Fatalf("%d authorization codes still redeemable", pendingCodes)
	}

	// Rolling forward again renames the table back and keeps the secret.
	recordSandboxMigrationsAgain(t, ctx, pool, "9039_mcp_oauth_entry_client")
	applyMigrationFile(t, ctx, pool, mcpOAuthEntryClientUp)
	if got := sandboxRowCount(t, ctx, pool, "mcp_oauth_entry_client"); got != 1 {
		t.Fatalf("after rolling forward: %d stored secrets, want 1", got)
	}
}

// recordSandboxMigrationsAgain records versions as applied now, as the
// runner does when it applies them again.
func recordSandboxMigrationsAgain(t *testing.T, ctx context.Context, pool *pgxpool.Pool, versions ...string) {
	t.Helper()
	for _, version := range versions {
		if _, err := pool.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, version); err != nil {
			t.Fatalf("record %s: %v", version, err)
		}
	}
}

// TestRollbackM898ScriptRefuses: the script changes nothing while the
// previous image would expose a private doc or folder or widen a scoped PAT,
// and when 9039's down did not run (the include missing or empty) it fails
// its own verification instead of committing a removed migration record.
func TestRollbackM898ScriptRefuses(t *testing.T) {
	empty := ""
	cases := []struct {
		name     string
		seed     string
		downFile *string
		want     string
	}{
		{"private doc", `INSERT INTO doc (visibility) VALUES ('private')`, nil, "private docs"},
		{"private folder", `INSERT INTO doc_folder (visibility) VALUES ('private')`, nil, "private docs"},
		{"scoped PAT", `INSERT INTO personal_access_token (scopes) VALUES ('{mcp:read}')`, nil, "personal access tokens"},
		{"workspace-bound PAT", `INSERT INTO personal_access_token (workspace_id) VALUES (gen_random_uuid())`, nil, "personal access tokens"},
		{"down file did not run", ``, &empty, "9039's down did not run"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			schema := fmt.Sprintf("rollback_m898_refuses_%d_test", i)
			ctx, pool := newRollbackM898Sandbox(t, schema)
			if tc.seed != "" {
				if _, err := pool.Exec(ctx, tc.seed); err != nil {
					t.Fatalf("seed: %v", err)
				}
			}
			err := runRollbackScript(t, ctx, pool, rollbackScriptSQL(t, tc.downFile))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("rollback script: err = %v, want a refusal mentioning %q", err, tc.want)
			}
			requireNotRolledBack(t, ctx, pool, schema)
		})
	}

	t.Run("not a migrated database", func(t *testing.T) {
		const schema = "rollback_m898_refuses_unmigrated_test"
		ctx, pool := newRollbackM898Sandbox(t, schema)
		if _, err := pool.Exec(ctx, `DELETE FROM schema_migrations WHERE version = '9039_mcp_oauth_entry_client'`); err != nil {
			t.Fatal(err)
		}
		err := runRollbackScript(t, ctx, pool, rollbackScriptSQL(t, nil))
		if err == nil || !strings.Contains(err.Error(), "is not applied") {
			t.Fatalf("rollback script: err = %v, want a refusal for an unmigrated database", err)
		}
	})
}
