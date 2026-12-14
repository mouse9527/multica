-- Added by the mouse9527/multica fork: move the pre-registered client
-- secrets of OAuth MCP entries (9027, M-295) out of upstream's table name
-- (M-898).
--
-- Upstream migration 796 creates its own mcp_oauth_client (OAuth clients
-- registered with Multica's public MCP authorization server) with a different
-- shape. 9027 originally created the fork's table under the same name, and
-- both use CREATE TABLE IF NOT EXISTS, so on a database that ran the original
-- 9027 before 796, 796 skipped its table and upstream's client registration
-- would fail.
--
-- 9027 now creates the fork's table as mcp_oauth_entry_client, so on a new
-- database this migration changes nothing. On a database that ran the
-- original 9027 (mcp_oauth_client has the fork's server_ref column), the
-- table is renamed with its constraints and primary key index, keeping every
-- stored secret, and upstream's table (the 796 definition) is created under
-- the freed name. The result is the schema a new database gets. No existing
-- table is altered beyond that rename; no data is rewritten.
--
-- No foreign keys (repo rule). As in 9023 and 9027, the DDL runs through
-- EXECUTE inside a DO block so sqlc does not see it; sqlc keeps reading
-- upstream's mcp_oauth_client from 796.

DO $mcp_oauth$
DECLARE
    c RECORD;
BEGIN
    IF to_regclass('mcp_oauth_entry_client') IS NULL AND EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'mcp_oauth_client'
          AND column_name = 'server_ref'
    ) THEN
        EXECUTE 'ALTER TABLE mcp_oauth_client RENAME TO mcp_oauth_entry_client';
        -- Constraint names (the primary key, CHECKs, and on PostgreSQL 18
        -- the NOT NULLs) were derived from the old table name. Renaming the
        -- primary key constraint renames its index as well.
        FOR c IN
            SELECT conname FROM pg_constraint
            WHERE conrelid = 'mcp_oauth_entry_client'::regclass
              AND conname LIKE 'mcp\_oauth\_client\_%'
        LOOP
            EXECUTE format('ALTER TABLE mcp_oauth_entry_client RENAME CONSTRAINT %I TO %I',
                c.conname, 'mcp_oauth_entry_client_' || substr(c.conname, length('mcp_oauth_client_') + 1));
        END LOOP;

        -- Upstream's table, exactly as 796 defines it.
        EXECUTE $ddl$
        CREATE TABLE IF NOT EXISTS mcp_oauth_client (
            client_id                  TEXT PRIMARY KEY,
            client_secret_hash         TEXT,
            client_name                TEXT NOT NULL,
            redirect_uris              JSONB NOT NULL DEFAULT '[]'::jsonb,
            token_endpoint_auth_method TEXT NOT NULL DEFAULT 'none',
            client_uri                 TEXT NOT NULL DEFAULT '',
            created_at                 TIMESTAMPTZ NOT NULL DEFAULT now(),
            last_used_at               TIMESTAMPTZ
        )
        $ddl$;
    END IF;
END
$mcp_oauth$;
