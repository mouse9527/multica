-- Added by the mouse9527/multica fork (M-898): put the fork's client secret
-- table back under mcp_oauth_client, the name a server from before this
-- migration reads.
--
-- Upstream's mcp_oauth_client holds the OAuth clients registered with the
-- public MCP authorization server. It is dropped only while empty; with
-- registered clients the rollback is refused, so they are not lost silently.
-- Note that upstream's 796 down drops mcp_oauth_client unconditionally: after
-- this down runs, that table is the fork's again, so do not roll back past
-- 796 on a database whose client secrets must be kept.

DO $mcp_oauth$
DECLARE
    registered BOOLEAN;
BEGIN
    IF to_regclass('mcp_oauth_entry_client') IS NULL THEN
        RETURN;
    END IF;
    IF to_regclass('mcp_oauth_client') IS NOT NULL THEN
        EXECUTE 'SELECT EXISTS (SELECT 1 FROM mcp_oauth_client)' INTO registered;
        IF registered THEN
            RAISE EXCEPTION 'mcp_oauth_client holds OAuth clients registered with the public MCP server; delete them (or keep this migration) before rolling back 9039';
        END IF;
        EXECUTE 'DROP TABLE mcp_oauth_client';
    END IF;
    EXECUTE 'ALTER TABLE mcp_oauth_entry_client RENAME TO mcp_oauth_client';
    EXECUTE 'ALTER INDEX IF EXISTS mcp_oauth_entry_client_pkey RENAME TO mcp_oauth_client_pkey';
END
$mcp_oauth$;
