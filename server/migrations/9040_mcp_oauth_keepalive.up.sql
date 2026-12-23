-- Added by the mouse9527/multica fork: background refresh of idle OAuth MCP connections (M-1063).
--
-- One new table; no existing table is altered. It holds two kinds of rows,
-- told apart by user_id:
--   user_id NULL      the setting of one MCP entry: how long its
--                     authorization server lets a refresh token go unused.
--                     It is not part of the entry's JSON, because a server
--                     without this feature refuses an "auth" key it does not
--                     know and would stop mounting the entry.
--   user_id not NULL  what is known about one user's connection to the entry
--                     (mcp_oauth_connection, 9026): the lifetimes the last
--                     token response stated, and the last failed refresh
--                     with when to try again (retry_soon).
--
-- No token is stored here, and no text from the authorization server: field
-- names, numbers, and an error code from a fixed list.
--
-- server_ref is the entry's ref, as in mcp_oauth_connection. No foreign keys
-- (repo rule): rows are deleted in application code with their entry
-- (mcpoauth.DeleteEntryData, DeleteAgentEntryDataExcept), connection
-- (DeleteUserConnection), account (DeleteAccountData) and workspace
-- (DeleteWorkspaceData). As in 9023, the DDL runs through EXECUTE inside a DO
-- block so sqlc does not see the table.

DO $mcp_oauth$
BEGIN
    EXECUTE $ddl$
    CREATE TABLE IF NOT EXISTS mcp_oauth_keepalive (
        server_ref             TEXT NOT NULL
            CHECK (server_ref ~ '^(ws:[0-9a-f-]{36}|agent:[0-9a-f-]{36}:[A-Za-z0-9_-]{1,64})$'),
        workspace_id           UUID NOT NULL,
        user_id                UUID,
        idle_limit_seconds     BIGINT CHECK (idle_limit_seconds > 0),
        lifetimes              JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(lifetimes) = 'object'),
        lifetimes_at           TIMESTAMPTZ,
        failure_code           TEXT NOT NULL DEFAULT '' CHECK (char_length(failure_code) <= 64),
        failure_status         INTEGER,
        failed_at              TIMESTAMPTZ,
        failing_since          TIMESTAMPTZ,
        retry_soon             BOOLEAN NOT NULL DEFAULT FALSE,
        failure_idle_seconds   BIGINT,
        failure_age_seconds    BIGINT,
        updated_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
        UNIQUE NULLS NOT DISTINCT (server_ref, user_id),
        CHECK ((user_id IS NULL) = (idle_limit_seconds IS NOT NULL))
    )
    $ddl$;
END
$mcp_oauth$;
