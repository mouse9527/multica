// Added by the mouse9527/multica fork (M-644): fork data in account deletion.
// Modified for the mouse9527/multica fork: OIDC bindings (M-891).
// Modified for the mouse9527/multica fork: OAuth MCP refresh records (M-1063).

package handler

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// The cleanup removes the deleted account's password, MCP OAuth tokens and
// OIDC bindings in every workspace, and leaves another user's alone.
func TestAccountDeletionRemovesForkSecrets(t *testing.T) {
	ctx := context.Background()
	userID, _ := newDeletionTestUser(t, "")
	otherID, _ := newDeletionTestUser(t, "")
	ws := uuid.NewString()
	ref := "ws:" + uuid.NewString()

	for _, id := range []string{userID, otherID} {
		dbfx.Exec(t, `
			INSERT INTO user_credential (user_id, password_hash, algo, params)
			VALUES ($1, 'not-a-real-hash', 'argon2id', '{}'::jsonb)`, id)
		dbfx.Cleanup(t, `DELETE FROM user_credential WHERE user_id = $1`, id)
		dbfx.Exec(t, `
			INSERT INTO mcp_oauth_connection (server_ref, user_id, workspace_id, server_url, status, resource,
				token_endpoint, client_id, access_token_ciphertext)
			VALUES ($1, $2, $3, 'https://mcp.example.test/mcp', 'connected', 'https://mcp.example.test/mcp',
				'https://auth.example.test/token', 'client', '\x01')`, ref, id, ws)
		dbfx.Cleanup(t, `DELETE FROM mcp_oauth_connection WHERE user_id = $1`, id)
		dbfx.Exec(t, `
			INSERT INTO mcp_oauth_state (state_hash, workspace_id, server_ref, server_url, user_id, resource,
				token_endpoint, client_id, redirect_uri, verifier_ciphertext, expires_at)
			VALUES (sha256(uuid_send(gen_random_uuid())), $2, $3, 'https://mcp.example.test/mcp', $1,
				'https://mcp.example.test/mcp', 'https://auth.example.test/token', 'client',
				'https://multica.example.test/cb', '\x01', now() + interval '10 minutes')`, id, ws, ref)
		dbfx.Cleanup(t, `DELETE FROM mcp_oauth_state WHERE user_id = $1`, id)
		dbfx.Exec(t, `INSERT INTO mcp_oauth_keepalive (server_ref, workspace_id, user_id) VALUES ($1, $2, $3)`, ref, ws, id)
		dbfx.Cleanup(t, `DELETE FROM mcp_oauth_keepalive WHERE user_id = $1`, id)
		dbfx.Exec(t, `
			INSERT INTO user_oidc_identity (issuer, subject, user_id)
			VALUES ('https://idp.example.test/', $1, $2)`, "subject-"+id, id)
		dbfx.Cleanup(t, `DELETE FROM user_oidc_identity WHERE user_id = $1`, id)
	}

	deletion := commitTestDeletion(t, userID, accountDeletionReport{})
	testHandler.RunAccountDeletionCleanup(ctx, deletion.ID)

	for _, table := range []string{"user_credential", "mcp_oauth_connection", "mcp_oauth_state", "mcp_oauth_keepalive", "user_oidc_identity"} {
		if n := dbfx.Count(t, `SELECT count(*) FROM `+table+` WHERE user_id = $1`, userID); n != 0 {
			t.Errorf("%s rows left for the deleted account = %d", table, n)
		}
		if n := dbfx.Count(t, `SELECT count(*) FROM `+table+` WHERE user_id = $1`, otherID); n != 1 {
			t.Errorf("%s rows of another account = %d, want 1", table, n)
		}
	}
}
