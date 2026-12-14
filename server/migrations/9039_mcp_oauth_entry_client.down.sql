-- Added by the mouse9527/multica fork (M-898): undo 9039 where it did
-- something.
--
-- On a database that ran the original 9027 before upstream's 796, the up
-- file renamed the fork's table and created upstream's mcp_oauth_client.
-- This puts the fork's table back under mcp_oauth_client, the name a server
-- from before this migration reads. On a new database (9027 ran after 796)
-- the up file changed nothing, so neither does this.
--
-- Which case applies is read from schema_migrations: the schema alone cannot
-- tell, because 9039 makes both cases identical.
--
-- Upstream's mcp_oauth_client holds the OAuth clients registered with the
-- public MCP authorization server. It is dropped only while empty; with
-- registered clients the rollback is refused, so they are not lost silently.
-- The table is locked for the check, so a registration racing the rollback
-- either lands before it (and the rollback is refused) or waits and fails
-- once the table is gone. Stop the new server first all the same: the
-- previous image does not serve public MCP at all.
-- Upstream's down files are forward-only, so upstream's other tables stay.

DO $mcp_oauth$
DECLARE
    fork_first BOOLEAN;
    registered BOOLEAN;
    c RECORD;
BEGIN
    IF to_regclass('mcp_oauth_entry_client') IS NULL OR to_regclass('schema_migrations') IS NULL THEN
        RETURN;
    END IF;
    SELECT fork.applied_at < upstream.applied_at INTO fork_first
    FROM schema_migrations fork, schema_migrations upstream
    WHERE fork.version = '9027_mcp_oauth_client'
      AND upstream.version = '796_mcp_oauth_tables';
    IF fork_first IS NOT TRUE THEN
        RETURN;
    END IF;

    IF to_regclass('mcp_oauth_client') IS NOT NULL THEN
        -- Held until this statement's transaction ends, so no client can be
        -- registered between the emptiness check and the drop.
        EXECUTE 'LOCK TABLE mcp_oauth_client IN ACCESS EXCLUSIVE MODE';
        EXECUTE 'SELECT EXISTS (SELECT 1 FROM mcp_oauth_client)' INTO registered;
        IF registered THEN
            RAISE EXCEPTION 'mcp_oauth_client holds OAuth clients registered with the public MCP server; delete them (or keep this migration) before rolling back 9039';
        END IF;
        EXECUTE 'DROP TABLE mcp_oauth_client';
    END IF;
    EXECUTE 'ALTER TABLE mcp_oauth_entry_client RENAME TO mcp_oauth_client';
    FOR c IN
        SELECT conname FROM pg_constraint
        WHERE conrelid = 'mcp_oauth_client'::regclass
          AND conname LIKE 'mcp\_oauth\_entry\_client\_%'
    LOOP
        EXECUTE format('ALTER TABLE mcp_oauth_client RENAME CONSTRAINT %I TO %I',
            c.conname, 'mcp_oauth_client_' || substr(c.conname, length('mcp_oauth_entry_client_') + 1));
    END LOOP;
END
$mcp_oauth$;
