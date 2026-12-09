-- Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700).
--
-- Two new tables. router_owner_todo holds the decisions a Super Agent asks
-- of the owner, one book per chat. A row belongs to the chat it was written in (chat_session_id); when
-- the chat is iterated into a new chat, the iteration moves every row of the
-- old chat to the new one in the same transaction, so open and decided items
-- follow the conversation. agent_id and owner_user_id are the chat's agent
-- and creator when the row was written; reads and writes check them against
-- the chat.
--
-- status: open -> decided -> acked, or open -> withdrawn. revision counts the
-- agent's edits of an open item; the owner's choice names the revision they
-- saw and is refused once it changed. options is an array of
-- {key, label, consequence}.
--
-- router_owner_todo_pilot carries the pilot across chat iterations, like the
-- book itself. The pilot lists chats (MULTICA_OWNER_TODO_CHATS); once a
-- listed chat is iterated, its row names the chat that holds its pilot now,
-- and every later iteration moves the row on, whether or not the book is on
-- at the time. A listed chat with a row is no longer in the pilot itself, so
-- restoring it from the archive does not give the pilot a second book.
--
-- No foreign keys (repo rule). The secondary index is built concurrently in
-- 9032; the table starts empty. As in 9004, the DDL runs through EXECUTE
-- inside a DO block so sqlc does not see the table.

DO $router$
BEGIN
    EXECUTE $ddl$
    CREATE TABLE IF NOT EXISTS router_owner_todo (
        id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
        workspace_id     UUID NOT NULL,
        chat_session_id  UUID NOT NULL,
        agent_id         UUID NOT NULL,
        owner_user_id    UUID NOT NULL,
        title            TEXT NOT NULL,
        why              TEXT NOT NULL DEFAULT '',
        options          JSONB NOT NULL,
        recommendation   TEXT NOT NULL DEFAULT '',
        not_covered      TEXT NOT NULL DEFAULT '',
        scope            TEXT NOT NULL DEFAULT '',
        issue_id         UUID,
        revision         INTEGER NOT NULL DEFAULT 1,
        status           TEXT NOT NULL CHECK (status IN ('open', 'decided', 'acked', 'withdrawn')),
        chosen_key       TEXT,
        chosen_revision  INTEGER,
        decided_by       UUID,
        decided_at       TIMESTAMPTZ,
        acked_at         TIMESTAMPTZ,
        withdrawn_reason TEXT,
        withdrawn_at     TIMESTAMPTZ,
        created_by_task  UUID,
        created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
        updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
    )
    $ddl$;
    EXECUTE $ddl$
    CREATE TABLE IF NOT EXISTS router_owner_todo_pilot (
        pilot_chat_session_id UUID PRIMARY KEY,
        workspace_id          UUID NOT NULL,
        chat_session_id       UUID NOT NULL,
        created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
        updated_at            TIMESTAMPTZ NOT NULL DEFAULT now()
    )
    $ddl$;
END
$router$;
