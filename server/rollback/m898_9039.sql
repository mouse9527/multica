-- Added by the mouse9527/multica fork (M-898): the database half of rolling
-- a server back from the 2026-12-14 upstream sync to an image from before it.
-- The full procedure is in docs/fork-upstream-sync.md ("2026-12-14 同步").
--
-- Run it with psql only after every instance of the new image has stopped,
-- from any directory:
--
--   psql "$DATABASE_URL" -X -f server/rollback/m898_9039.sql
--
-- Everything runs in one transaction and psql stops at the first error
-- (ON_ERROR_STOP), so a refused check, a missing down file or a failed
-- verification leaves the database as it was. psql exits non-zero then; start
-- the previous image only after it printed the final "rolled back" line.
--
-- It refuses while the previous image would expose data or widen access:
-- private docs or folders (the previous image lists every doc of a
-- workspace) and unrevoked scoped or workspace-bound PATs (the previous image
-- treats them as full-access PATs; revoke them through the API while the new
-- image runs, so the PAT cache drops them too).
--
-- Public MCP is served only by the new image, so all of its authorizations
-- are revoked: every grant and token gets revoked_at (access token lookups
-- require both unrevoked) and every pending authorization code is consumed.
-- They stay revoked when the new image comes back; clients authorize again.
-- The registered clients are deleted so 9039's down can drop upstream's
-- mcp_oauth_client.

\set ON_ERROR_STOP on

BEGIN;

DO $rollback_checks$
BEGIN
    IF to_regclass('schema_migrations') IS NULL OR NOT EXISTS (
        SELECT 1 FROM schema_migrations WHERE version = '9039_mcp_oauth_entry_client'
    ) THEN
        RAISE EXCEPTION 'migration 9039_mcp_oauth_entry_client is not applied; this is not a database the 2026-12-14 sync migrated';
    END IF;
    IF EXISTS (SELECT 1 FROM doc WHERE visibility <> 'workspace')
       OR EXISTS (SELECT 1 FROM doc_folder WHERE visibility <> 'workspace') THEN
        RAISE EXCEPTION 'private docs or doc folders exist; the previous image would show them to the whole workspace. Do not roll back: start the new image again and fix forward';
    END IF;
    IF EXISTS (
        SELECT 1 FROM personal_access_token
        WHERE (scopes IS NOT NULL OR workspace_id IS NOT NULL) AND NOT revoked
    ) THEN
        RAISE EXCEPTION 'unrevoked scoped or workspace-bound personal access tokens exist; the previous image would treat them as full-access. Start the new image, revoke them through the API, stop it and run this again';
    END IF;

    UPDATE mcp_oauth_token SET revoked_at = now() WHERE revoked_at IS NULL;
    UPDATE mcp_oauth_grant SET revoked_at = now() WHERE revoked_at IS NULL;
    UPDATE mcp_oauth_auth_code SET consumed_at = now() WHERE consumed_at IS NULL;
    DELETE FROM mcp_oauth_client;
END
$rollback_checks$;

\ir ../migrations/9039_mcp_oauth_entry_client.down.sql

DELETE FROM schema_migrations WHERE version = '9039_mcp_oauth_entry_client';

-- The previous image reads the fork's client secrets from mcp_oauth_client.
-- Commit only if that is what the database now has.
DO $rollback_verify$
BEGIN
    IF to_regclass('mcp_oauth_entry_client') IS NOT NULL THEN
        RAISE EXCEPTION 'mcp_oauth_entry_client still exists: 9039''s down did not run';
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'mcp_oauth_client'
          AND column_name = 'server_ref'
    ) OR EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'mcp_oauth_client'
          AND column_name = 'client_secret_hash'
    ) THEN
        RAISE EXCEPTION 'mcp_oauth_client is not the fork''s client secret table; the previous image cannot use this database';
    END IF;
    IF EXISTS (SELECT 1 FROM schema_migrations WHERE version = '9039_mcp_oauth_entry_client') THEN
        RAISE EXCEPTION 'schema_migrations still records 9039';
    END IF;
END
$rollback_verify$;

COMMIT;

\echo 'rolled back 9039: mcp_oauth_client is the fork''s table again and public MCP authorizations are revoked; the previous image may start'
