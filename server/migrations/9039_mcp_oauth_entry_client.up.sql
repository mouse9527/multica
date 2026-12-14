-- Added by the mouse9527/multica fork: move the pre-registered client
-- secrets of OAuth MCP entries (9027, M-295) out of upstream's table name
-- (M-898).
--
-- Upstream migration 796 creates its own mcp_oauth_client (OAuth clients
-- registered with Multica's public MCP authorization server) with a different
-- shape, and both migrations use CREATE TABLE IF NOT EXISTS. Whichever ran
-- first owns the name:
--
--   * a database that already had 9027 keeps the fork's table under that name,
--     so 796 skips it and upstream's client registration fails;
--   * a new database runs 796 first, so 9027 skips and the fork's client
--     secret store fails.
--
-- This migration gives the fork's table its own name, mcp_oauth_entry_client,
-- in both cases. When mcp_oauth_client has the fork's shape (server_ref), it
-- is renamed with its primary key index, keeping every stored secret, and
-- upstream's table (the 796 definition) is created under the freed name.
-- Otherwise the fork's table is created empty. No existing table is altered
-- beyond that rename; no data is rewritten.
--
-- No foreign keys (repo rule). As in 9023 and 9027, the DDL runs through
-- EXECUTE inside a DO block so sqlc does not see it; sqlc keeps reading
-- upstream's mcp_oauth_client from 796.

DO $mcp_oauth$
BEGIN
    IF to_regclass('mcp_oauth_entry_client') IS NULL AND EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'mcp_oauth_client'
          AND column_name = 'server_ref'
    ) THEN
        EXECUTE 'ALTER TABLE mcp_oauth_client RENAME TO mcp_oauth_entry_client';
        EXECUTE 'ALTER INDEX IF EXISTS mcp_oauth_client_pkey RENAME TO mcp_oauth_entry_client_pkey';
    END IF;

    EXECUTE $ddl$
    CREATE TABLE IF NOT EXISTS mcp_oauth_entry_client (
        server_ref               TEXT PRIMARY KEY
            CHECK (server_ref ~ '^(ws:[0-9a-f-]{36}|agent:[0-9a-f-]{36}:[A-Za-z0-9_-]{1,64})$'),
        workspace_id             UUID NOT NULL,
        client_id                TEXT NOT NULL CHECK (char_length(client_id) BETWEEN 1 AND 2048),
        issuer                   TEXT NOT NULL CHECK (char_length(issuer) BETWEEN 9 AND 2048 AND issuer LIKE 'https://%'),
        client_secret_ciphertext BYTEA NOT NULL CHECK (octet_length(client_secret_ciphertext) > 0),
        updated_by               UUID NOT NULL,
        updated_at               TIMESTAMPTZ NOT NULL DEFAULT now()
    )
    $ddl$;

    -- Upstream's table, exactly as 796 defines it, for databases where 796
    -- found the fork's table and skipped.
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
END
$mcp_oauth$;
