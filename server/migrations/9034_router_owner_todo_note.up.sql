-- Added by the mouse9527/multica fork: the owner's own words with a choice in the to-do book (M-795).
--
-- One new table next to router_owner_todo (9031) and its detail (9033),
-- which stay as they are.
--
-- router_owner_todo_note: what the owner wrote on the to-do bar with their
-- choice on a card. One row per card, only while the card holds a choice the
-- owner made on the card with words: a note added to the option they chose,
-- or, for "other" (chosen_key '_owner_own_answer'), the answer they wrote
-- instead of an option. A choice without words has no row. Undoing the choice deletes the
-- row with it, and choosing again replaces it, so it is always the words of
-- the card's current choice. A chat iteration moves the card, and the row,
-- keyed by the card, goes with it.
--
-- todo_id is router_owner_todo.id. No foreign keys (repo rule). As in 9031,
-- the DDL runs through EXECUTE inside a DO block so sqlc does not see the
-- table.

DO $router$
BEGIN
    EXECUTE $ddl$
    CREATE TABLE IF NOT EXISTS router_owner_todo_note (
        todo_id          UUID PRIMARY KEY,
        workspace_id     UUID NOT NULL,
        note             TEXT NOT NULL,
        created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
    )
    $ddl$;
END
$router$;
