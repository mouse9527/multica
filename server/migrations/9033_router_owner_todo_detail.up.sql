-- Added by the mouse9527/multica fork: approval cards, card numbers and recorded choices in the owner's to-do book (M-714).
--
-- Two new tables next to router_owner_todo (9031), which stays as it is.
--
-- router_owner_todo_detail: one row per card written since this migration,
-- and one per card that existed before it (backfilled below).
--
-- - number names the card in its chat: its place among the chat's cards in
--   the order they were written. It is assigned once, when the card is
--   written, and never changes or goes to another card; a chat iteration
--   moves the card and keeps its number. NULL for a card an older server
--   wrote after this migration ran (it shows without a number).
-- - kind marks an approval card: 'merge' or 'deploy', with head_sha the
--   commit it approves; otherwise 'decision'.
-- - owner_words, owner_message_id and recorded_by_task are set when the agent
--   recorded a choice the owner typed in the chat instead of choosing on the
--   card: the owner's message, and the agent run that recorded it. A decided
--   card without them was chosen by the owner on the card.
--
-- router_owner_todo_view: what the owner's to-do bar showed while they wrote
-- a chat message, reported by their client before it sends the message:
-- the text it is about to send and the open cards with the revision and
-- option keys on screen, each marked confirmed when it was on the bar,
-- unchanged, from when they began writing until the send. It is keyed by
-- the send's submission_id, which the send stores in its
-- chat_submission_receipt in the same transaction as the message, so a
-- report belongs to exactly one sent message and is in place before that
-- message's turn can start. A typed choice is only recorded on a confirmed
-- ordinary card at the revision reported; merge and deploy approvals are
-- confirmed by the owner themselves. Rows older than a week are purged as
-- new ones are written.
--
-- todo_id is router_owner_todo.id. No foreign keys (repo rule). As in 9031,
-- the DDL runs through EXECUTE inside a DO block so sqlc does not see the
-- tables.

DO $router$
BEGIN
    EXECUTE $ddl$
    CREATE TABLE IF NOT EXISTS router_owner_todo_detail (
        todo_id          UUID PRIMARY KEY,
        workspace_id     UUID NOT NULL,
        number           INT,
        kind             TEXT NOT NULL DEFAULT 'decision' CHECK (kind IN ('decision', 'merge', 'deploy')),
        head_sha         TEXT,
        owner_words      TEXT,
        owner_message_id UUID,
        recorded_by_task UUID,
        created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
        updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
    )
    $ddl$;

    -- Number the cards that exist already, per chat in write order.
    EXECUTE $ddl$
    INSERT INTO router_owner_todo_detail (todo_id, workspace_id, number)
    SELECT id, workspace_id, row_number() OVER (PARTITION BY workspace_id, chat_session_id ORDER BY created_at, id)
    FROM router_owner_todo
    ON CONFLICT (todo_id) DO NOTHING
    $ddl$;

    EXECUTE $ddl$
    CREATE TABLE IF NOT EXISTS router_owner_todo_view (
        submission_id    UUID PRIMARY KEY,
        workspace_id     UUID NOT NULL,
        chat_session_id  UUID NOT NULL,
        content          TEXT NOT NULL,
        cards            JSONB NOT NULL,
        created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
    )
    $ddl$;
END
$router$;
