-- Added by the mouse9527/multica fork: approval cards and recorded choices in the owner's to-do book (M-714).
--
-- One new table next to router_owner_todo (9031), which stays as it is. A
-- row exists only for an item that needs more than 9031 holds:
--
-- - kind marks an approval card: 'merge' or 'deploy' (an item without a row
--   is an ordinary 'decision'), with head_sha the commit it approves.
-- - owner_words is set when the agent recorded a choice the owner typed in
--   the chat instead of choosing on the card; it is the owner's words the
--   agent recorded, and recorded_by_task the agent run that recorded them.
--   A decided item without it was chosen by the owner on the card.
--
-- todo_id is router_owner_todo.id. No foreign keys (repo rule); a chat
-- iteration moves router_owner_todo rows and leaves these where they are,
-- keyed by item. As in 9031, the DDL runs through EXECUTE inside a DO block
-- so sqlc does not see the table.

DO $router$
BEGIN
    EXECUTE $ddl$
    CREATE TABLE IF NOT EXISTS router_owner_todo_detail (
        todo_id          UUID PRIMARY KEY,
        workspace_id     UUID NOT NULL,
        kind             TEXT NOT NULL DEFAULT 'decision' CHECK (kind IN ('decision', 'merge', 'deploy')),
        head_sha         TEXT,
        owner_words      TEXT,
        recorded_by_task UUID,
        created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
        updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
    )
    $ddl$;
END
$router$;
