-- Added by the mouse9527/multica fork: pre-registered OAuth clients for MCP entries (M-295).
--
-- The sealed client secrets go with the table. Entries that name a
-- pre-registered client keep their client_id in their config; a server rolled
-- back past this migration no longer accepts those fields, so remove them (or
-- the entries) before running an older image.
--
-- Modified in M-898: the table is mcp_oauth_entry_client (see the up file).
-- On a database that ran the original version, 9039's down moves it back to
-- mcp_oauth_client, so that name is dropped too, but only with the fork's
-- shape: upstream's table of the same name (796) is not this migration's.

DROP TABLE IF EXISTS mcp_oauth_entry_client;

DO $mcp_oauth$
BEGIN
    IF EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'mcp_oauth_client'
          AND column_name = 'server_ref'
    ) THEN
        EXECUTE 'DROP TABLE mcp_oauth_client';
    END IF;
END
$mcp_oauth$;
