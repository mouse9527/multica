-- Added by the mouse9527/multica fork (M-1010): the gate both ways back from
-- the upstream v0.17.1 sync share. m1010_foreign_keys.sql and
-- m1010_858_963.sql include it before they change anything; it only reads.
--
-- It refuses data the previous image would mishandle:
--
--   * messages of kind project_kickoff and project_checkin hold prompts the
--     server wrote for a project's Lead Agent. The new version never sends
--     their text to a client; the previous one does not know the kinds and
--     would show the prompts to the chat's owner as ordinary messages;
--   * chat_turn autopilots post into a project's main chat. The previous image
--     fails their runs, and 960's down file would turn them into run_only ones
--     and drop the chat they target, which migrating up again cannot restore.
--
-- Both come only from the project workbench (multica_v1, off by default). A
-- database that used it is not rolled back: start the new version again and fix
-- forward. Nothing here removes the data, because that is the owners' to decide.
--
-- It cannot tell whether an instance of the new version is still running and
-- adds such data after the check. Stop and drain them all first.

\set ON_ERROR_STOP on

DO $m1010_gate$
DECLARE
    found TEXT;
BEGIN
    SELECT string_agg(format('%s (%s)', chat_session_id, n), ', ' ORDER BY chat_session_id) INTO found
      FROM (SELECT chat_session_id, count(*) AS n
              FROM chat_message
             WHERE message_kind IN ('project_kickoff', 'project_checkin')
             GROUP BY chat_session_id
             ORDER BY chat_session_id
             LIMIT 20) hidden;
    IF found IS NOT NULL THEN
        RAISE EXCEPTION 'some chats hold hidden project prompts, and the previous image would show them to the chat''s owner. Nothing was changed; do not start the previous image. Chats (up to 20): %', found;
    END IF;

    SELECT string_agg(format('%s "%s" (%s): %s', workspace_id, title, status, id), '; ' ORDER BY workspace_id, title) INTO found
      FROM autopilot WHERE execution_mode = 'chat_turn';
    IF found IS NOT NULL THEN
        RAISE EXCEPTION 'some autopilots, paused ones included, post into a project''s main chat, which the previous image cannot run and a rollback cannot keep. Nothing was changed; do not start the previous image. %', found;
    END IF;
END
$m1010_gate$;
