-- Added by the mouse9527/multica fork: the owner's choices made close together on the to-do bar reach the agent in one message (M-794).
--
-- One new table next to router_owner_todo (9031), which stays as it is.
--
-- router_owner_todo_round: the round a choice on a card joined. A choice the
-- owner makes while another of the chat's choices can still be undone joins
-- that choice's round: it can be undone, and is handed over, until ten
-- seconds after the round started, with the round's other choices in one
-- message. One row per card, for its latest choice on the card: decided_at
-- is that choice's router_owner_todo.decided_at, round_at the start of its
-- round. A row whose decided_at is not the card's (the choice was undone, or
-- the card chosen again by a server without rounds) names nothing; a choice
-- without a row, such as one made before this migration, is a round of its
-- own that started at its decided_at, as every choice was before.
--
-- todo_id is router_owner_todo.id. No foreign keys (repo rule). As in 9031,
-- the DDL runs through EXECUTE inside a DO block so sqlc does not see the
-- table.

DO $router$
BEGIN
    EXECUTE $ddl$
    CREATE TABLE IF NOT EXISTS router_owner_todo_round (
        todo_id      UUID PRIMARY KEY,
        workspace_id UUID NOT NULL,
        decided_at   TIMESTAMPTZ NOT NULL,
        round_at     TIMESTAMPTZ NOT NULL,
        created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
    )
    $ddl$;
END
$router$;
