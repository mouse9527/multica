// Added by the mouse9527/multica fork: OIDC sign-in bound to the provider's
// user id (M-891).

package migrations

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var oidcIdentityUp = []string{
	"9037_oidc_identity_table.up.sql",
	"9038_oidc_identity_user_idx.up.sql",
}

var oidcIdentityDown = []string{
	"9038_oidc_identity_user_idx.down.sql",
	"9037_oidc_identity_table.down.sql",
}

var oidcIdentityRelations = []string{"user_oidc_identity", "idx_user_oidc_identity_user"}

// TestOIDCIdentityMigrationRoundTrip: the table and its unique index on up,
// re-runnable up, the keys the sign-in relies on, nothing left on down, and
// up again after a rollback. Rolling 9038 back alone keeps the table.
func TestOIDCIdentityMigrationRoundTrip(t *testing.T) {
	const schema = "oidc_identity_round_trip_test"
	ctx := context.Background()
	pool := newGithubIssueSandbox(t, schema)

	const insert = `INSERT INTO user_oidc_identity (issuer, subject, user_id) VALUES ($1, $2, $3)`
	const (
		issuer      = "https://idp.example.test/application/o/multica/"
		otherIssuer = "https://other-idp.example.test/"
		userA       = "00000000-0000-0000-0000-0000000000a1"
		userB       = "00000000-0000-0000-0000-0000000000b1"
	)

	for round := 1; round <= 2; round++ {
		applyGithubIssueMigrations(t, ctx, pool, oidcIdentityUp)
		applyGithubIssueMigrations(t, ctx, pool, oidcIdentityUp)
		if got := sandboxRelationCount(t, ctx, pool, schema, oidcIdentityRelations); got != len(oidcIdentityRelations) {
			t.Fatalf("round %d up: %d of %d relations exist", round, got, len(oidcIdentityRelations))
		}
		var valid int
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM pg_index i
			JOIN pg_class c ON c.oid = i.indexrelid
			JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = $1 AND c.relname = 'idx_user_oidc_identity_user' AND i.indisvalid AND i.indisunique
		`, schema).Scan(&valid); err != nil {
			t.Fatalf("count valid indexes: %v", err)
		}
		if valid != 1 {
			t.Fatalf("round %d up: the 9038 index is not a valid unique index", round)
		}

		if _, err := pool.Exec(ctx, insert, issuer, "sub-a", userA); err != nil {
			t.Fatalf("round %d: first binding: %v", round, err)
		}
		if _, err := pool.Exec(ctx, insert, issuer, "sub-a", userB); err == nil {
			t.Fatalf("round %d: one subject was bound to two users", round)
		}
		if _, err := pool.Exec(ctx, insert, issuer, "sub-a2", userA); err == nil {
			t.Fatalf("round %d: one user got two subjects of one issuer", round)
		}
		if _, err := pool.Exec(ctx, insert, otherIssuer, "sub-a", userA); err != nil {
			t.Fatalf("round %d: the same user at another issuer: %v", round, err)
		}
		for _, empty := range [][2]string{{"", "sub-b"}, {issuer, ""}} {
			if _, err := pool.Exec(ctx, insert, empty[0], empty[1], userB); err == nil {
				t.Fatalf("round %d: empty issuer or subject %q was accepted", round, empty)
			}
		}

		// 9038 down drops only the index.
		applyMigrationFile(t, ctx, pool, oidcIdentityDown[0])
		if got := sandboxRelationCount(t, ctx, pool, schema, oidcIdentityRelations[:1]); got != 1 {
			t.Fatalf("round %d: rolling back 9038 dropped the table", round)
		}
		if got := sandboxRelationCount(t, ctx, pool, schema, oidcIdentityRelations[1:]); got != 0 {
			t.Fatalf("round %d: rolling back 9038 left the index", round)
		}

		applyMigrationFile(t, ctx, pool, oidcIdentityDown[1])
		if got := sandboxRelationCount(t, ctx, pool, schema, oidcIdentityRelations); got != 0 {
			t.Fatalf("round %d down: %d relations left behind", round, got)
		}
	}
}

// TestOIDCIdentityTableStaysInvisibleToSqlc: for the reason given on
// TestRouterTablesStayInvisibleToSqlc, table DDL runs inside DO blocks.
func TestOIDCIdentityTableStaysInvisibleToSqlc(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(realMigrationsDir(t), "*_oidc_identity_*.up.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no OIDC identity migrations found: %v", err)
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
	if created != 1 {
		t.Fatalf("DO blocks create %d OIDC identity tables, want 1", created)
	}
}
