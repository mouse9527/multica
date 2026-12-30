-- Added by the mouse9527/multica fork: undoes the migrations of the upstream
-- v0.17.2 sync (29 of them, numbered 964-992), including after an interrupted
-- upgrade. The full procedure is in docs/fork-upstream-sync.md
-- ("2026-12-30 同步：v0.17.2").
--
-- Going back to the v0.17.1 image alone does not need this script: that image
-- already deletes child rows itself, so it runs on the upgraded database as it
-- is. Run this only to take the database back too, for instance before the
-- scripts of the earlier syncs:
--
--   psql "$DATABASE_URL" -X -f server/rollback/v0172_964_992.sql
--
-- with every instance of the new image stopped and drained.
--
-- It refuses, before changing anything, a database that holds data these
-- migrations added a place for, and lists how much of it: projects' quiet
-- hours, buttons on comments, chat summaries, saved v1 sidebar preferences and
-- Qoder sessions still to be archived. A later upgrade does not bring those
-- back. To drop them all the same, add -v accept_data_loss=1.
--
-- Upstream's down files leave the 16 foreign keys of 966-981 dropped; this puts
-- them back. A row whose parent no longer exists gets what the key would have
-- done when the parent was deleted: CASCADE deletes it, SET NULL clears the
-- column, and the number of rows is printed.
--
-- Each version leaves schema_migrations before it is undone: after a failure or
-- a lost connection, running this again finishes the rollback, and migrating up
-- instead completes the upgrade. On a database already back at 963 it changes
-- nothing and reports success. The rollback is complete only when it printed
-- the final "rolled back 964-992" line.

\set ON_ERROR_STOP on

-- The migration runner's advisory lock (migrationAdvisoryLockKey): wait for a
-- running migration, and keep a new one out until this session ends.
SELECT pg_advisory_lock(7244554146635925501) \g /dev/null

\if :{?accept_data_loss}
\else
  \set accept_data_loss 0
\endif
SELECT set_config('v0172.accept_data_loss', :'accept_data_loss', false) \g /dev/null

DO $rollback_checks$
DECLARE
    found TEXT;
    n     BIGINT;
    lost  TEXT := '';
    item  RECORD;
BEGIN
    IF to_regclass('schema_migrations') IS NULL THEN
        RAISE EXCEPTION 'schema_migrations does not exist; this is not a migrated database';
    END IF;

    SELECT string_agg(version, ', ' ORDER BY version) INTO found
      FROM schema_migrations
     WHERE substring(version FROM '^[0-9]+')::int BETWEEN 993 AND 8999;
    IF found IS NOT NULL THEN
        RAISE EXCEPTION 'later upstream migrations are applied (%); undo them before 964-992', found;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '963_activity_log_unlinked_workspace_index') THEN
        RAISE EXCEPTION 'migration 963_activity_log_unlinked_workspace_index is not applied; this is not a database the v0.17.2 sync upgraded';
    END IF;

    -- Dynamic, because a table or column is absent when the upgrade stopped
    -- early or an earlier run already dropped it.
    FOR item IN
        SELECT * FROM (VALUES
            ('project', 'checkin_quiet_hours', 'checkin_quiet_hours IS NOT NULL', 'project(s) with quiet hours'),
            ('comment', 'reply_actions', 'reply_actions IS NOT NULL', 'comment(s) with buttons'),
            ('chat_session', 'rolling_summary', 'rolling_summary IS NOT NULL OR session_rollover_at IS NOT NULL', 'chat(s) with a summary or a session rollover'),
            ('issue_view_preference', 'scope_type', 'scope_type = ''v1_sidebar''', 'v1 sidebar preference(s)'),
            ('qoder_session_cleanup', 'status', 'status IN (''pending'', ''in_progress'')', 'Qoder session(s) still to be archived')
        ) AS v (tbl, col, cond, label)
    LOOP
        CONTINUE WHEN NOT EXISTS (
            SELECT 1 FROM pg_attribute
             WHERE attrelid = to_regclass(item.tbl) AND attname = item.col AND NOT attisdropped);
        EXECUTE format('SELECT count(*) FROM %I WHERE ', item.tbl) || item.cond INTO n;
        IF n > 0 THEN
            lost := lost || format('; %s %s', n, item.label);
        END IF;
    END LOOP;
    IF lost <> '' THEN
        IF current_setting('v0172.accept_data_loss') <> '1' THEN
            RAISE EXCEPTION 'this rollback would drop for good: %. Nothing was changed. Add -v accept_data_loss=1 to drop them', substr(lost, 3);
        END IF;
        RAISE WARNING 'dropping for good: %', substr(lost, 3);
    END IF;
END
$rollback_checks$;

-- definition is the key as the original migration wrote it; orphan is true for
-- a row c without its parent; clear_col is the column a SET NULL key clears,
-- empty for a CASCADE key.
CREATE OR REPLACE FUNCTION pg_temp.v0172_restore_key(child TEXT, key_name TEXT, definition TEXT, orphan TEXT, clear_col TEXT)
RETURNS VOID LANGUAGE plpgsql AS $v0172$
DECLARE
    n BIGINT;
BEGIN
    SET LOCAL lock_timeout = '10s';
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conrelid = format('%I', child)::regclass AND conname = key_name
    ) THEN
        -- NOT VALID first: from here on no new orphan can appear, and the
        -- existing ones are dealt with before the key is validated.
        EXECUTE format('ALTER TABLE %I ADD CONSTRAINT %I %s NOT VALID', child, key_name, definition);
    END IF;
    IF clear_col = '' THEN
        EXECUTE format('DELETE FROM %I c WHERE ', child) || orphan;
    ELSE
        EXECUTE format('UPDATE %I c SET %I = NULL WHERE ', child, clear_col) || orphan;
    END IF;
    GET DIAGNOSTICS n = ROW_COUNT;
    IF n > 0 THEN
        RAISE WARNING '%: % row(s) without their parent %', key_name, n,
            CASE WHEN clear_col = '' THEN 'deleted' ELSE 'cleared' END;
    END IF;
    EXECUTE format('ALTER TABLE %I VALIDATE CONSTRAINT %I', child, key_name);
END
$v0172$;

DELETE FROM schema_migrations WHERE version = '992_storage_cleanup_preview_created_at_idx';
\ir ../migrations/992_storage_cleanup_preview_created_at_idx.down.sql

DELETE FROM schema_migrations WHERE version = '991_chat_session_rolling_summary';
BEGIN;
\ir ../migrations/991_chat_session_rolling_summary.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '990_agent_task_queue_active_session_idx';
\ir ../migrations/990_agent_task_queue_active_session_idx.down.sql

DELETE FROM schema_migrations WHERE version = '989_qoder_session_cleanup_workspace_idx';
\ir ../migrations/989_qoder_session_cleanup_workspace_idx.down.sql

DELETE FROM schema_migrations WHERE version = '988_comment_reply_actions';
\ir ../migrations/988_comment_reply_actions.down.sql

DELETE FROM schema_migrations WHERE version = '987_issue_view_preference_v1_sidebar';
BEGIN;
\ir ../migrations/987_issue_view_preference_v1_sidebar.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '986_qoder_session_cleanup_due_idx';
\ir ../migrations/986_qoder_session_cleanup_due_idx.down.sql

DELETE FROM schema_migrations WHERE version = '985_qoder_session_cleanup_dedupe_idx';
\ir ../migrations/985_qoder_session_cleanup_dedupe_idx.down.sql

DELETE FROM schema_migrations WHERE version = '984_qoder_session_cleanup';
\ir ../migrations/984_qoder_session_cleanup.down.sql

DELETE FROM schema_migrations WHERE version = '983_activity_log_project_feed_idx';
\ir ../migrations/983_activity_log_project_feed_idx.down.sql

DELETE FROM schema_migrations WHERE version = '982_agent_task_queue_agent_completed_activity_idx';
\ir ../migrations/982_agent_task_queue_agent_completed_activity_idx.down.sql

-- Parents before the rows that point at them, so that a row deleted here
-- takes its own children with it.
DELETE FROM schema_migrations WHERE version = '981_drop_lark_user_binding_member_foreign_key';
SELECT pg_temp.v0172_restore_key('lark_user_binding', 'lark_user_binding_member_fk',
    'FOREIGN KEY (workspace_id, multica_user_id) REFERENCES member(workspace_id, user_id) ON DELETE CASCADE',
    'NOT EXISTS (SELECT 1 FROM member p WHERE p.workspace_id = c.workspace_id AND p.user_id = c.multica_user_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '980_drop_skill_file_skill_foreign_key';
SELECT pg_temp.v0172_restore_key('skill_file', 'skill_file_skill_id_fkey',
    'FOREIGN KEY (skill_id) REFERENCES skill(id) ON DELETE CASCADE',
    'c.skill_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM skill p WHERE p.id = c.skill_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '979_drop_agent_skill_skill_foreign_key';
SELECT pg_temp.v0172_restore_key('agent_skill', 'agent_skill_skill_id_fkey',
    'FOREIGN KEY (skill_id) REFERENCES skill(id) ON DELETE CASCADE',
    'c.skill_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM skill p WHERE p.id = c.skill_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '978_drop_project_resource_project_foreign_key';
SELECT pg_temp.v0172_restore_key('project_resource', 'project_resource_project_id_fkey',
    'FOREIGN KEY (project_id) REFERENCES project(id) ON DELETE CASCADE',
    'c.project_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM project p WHERE p.id = c.project_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '977_drop_issue_project_foreign_key';
SELECT pg_temp.v0172_restore_key('issue', 'issue_project_id_fkey',
    'FOREIGN KEY (project_id) REFERENCES project(id) ON DELETE SET NULL',
    'c.project_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM project p WHERE p.id = c.project_id)', 'project_id') \g /dev/null

DELETE FROM schema_migrations WHERE version = '976_drop_autopilot_project_foreign_key';
SELECT pg_temp.v0172_restore_key('autopilot', 'autopilot_project_id_fkey',
    'FOREIGN KEY (project_id) REFERENCES project(id) ON DELETE SET NULL',
    'c.project_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM project p WHERE p.id = c.project_id)', 'project_id') \g /dev/null

DELETE FROM schema_migrations WHERE version = '974_drop_comment_parent_foreign_key';
SELECT pg_temp.v0172_restore_key('comment', 'comment_parent_id_fkey',
    'FOREIGN KEY (parent_id) REFERENCES comment(id) ON DELETE CASCADE',
    'c.parent_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM comment p WHERE p.id = c.parent_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '975_drop_comment_reaction_comment_foreign_key';
SELECT pg_temp.v0172_restore_key('comment_reaction', 'comment_reaction_comment_id_fkey',
    'FOREIGN KEY (comment_id) REFERENCES comment(id) ON DELETE CASCADE',
    'c.comment_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM comment p WHERE p.id = c.comment_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '973_drop_attachment_comment_foreign_key';
SELECT pg_temp.v0172_restore_key('attachment', 'attachment_comment_id_fkey',
    'FOREIGN KEY (comment_id) REFERENCES comment(id) ON DELETE CASCADE',
    'c.comment_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM comment p WHERE p.id = c.comment_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '972_drop_agent_task_queue_trigger_comment_foreign_key';
SELECT pg_temp.v0172_restore_key('agent_task_queue', 'agent_task_queue_trigger_comment_id_fkey',
    'FOREIGN KEY (trigger_comment_id) REFERENCES comment(id) ON DELETE SET NULL',
    'c.trigger_comment_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM comment p WHERE p.id = c.trigger_comment_id)', 'trigger_comment_id') \g /dev/null

DELETE FROM schema_migrations WHERE version = '968_drop_chat_message_chat_session_foreign_key';
SELECT pg_temp.v0172_restore_key('chat_message', 'chat_message_chat_session_id_fkey',
    'FOREIGN KEY (chat_session_id) REFERENCES chat_session(id) ON DELETE CASCADE',
    'c.chat_session_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM chat_session p WHERE p.id = c.chat_session_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '971_drop_attachment_chat_message_foreign_key';
SELECT pg_temp.v0172_restore_key('attachment', 'attachment_chat_message_id_fkey',
    'FOREIGN KEY (chat_message_id) REFERENCES chat_message(id) ON DELETE CASCADE',
    'c.chat_message_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM chat_message p WHERE p.id = c.chat_message_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '967_drop_attachment_chat_session_foreign_key';
SELECT pg_temp.v0172_restore_key('attachment', 'attachment_chat_session_id_fkey',
    'FOREIGN KEY (chat_session_id) REFERENCES chat_session(id) ON DELETE CASCADE',
    'c.chat_session_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM chat_session p WHERE p.id = c.chat_session_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '970_drop_lark_outbound_card_message_chat_session_foreign_key';
SELECT pg_temp.v0172_restore_key('lark_outbound_card_message', 'lark_outbound_card_message_chat_session_id_fkey',
    'FOREIGN KEY (chat_session_id) REFERENCES chat_session(id) ON DELETE CASCADE',
    'c.chat_session_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM chat_session p WHERE p.id = c.chat_session_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '969_drop_lark_chat_session_binding_chat_session_foreign_key';
SELECT pg_temp.v0172_restore_key('lark_chat_session_binding', 'lark_chat_session_binding_chat_session_id_fkey',
    'FOREIGN KEY (chat_session_id) REFERENCES chat_session(id) ON DELETE CASCADE',
    'c.chat_session_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM chat_session p WHERE p.id = c.chat_session_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '966_drop_agent_task_queue_chat_session_foreign_key';
SELECT pg_temp.v0172_restore_key('agent_task_queue', 'agent_task_queue_chat_session_id_fkey',
    'FOREIGN KEY (chat_session_id) REFERENCES chat_session(id) ON DELETE SET NULL',
    'c.chat_session_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM chat_session p WHERE p.id = c.chat_session_id)', 'chat_session_id') \g /dev/null

DELETE FROM schema_migrations WHERE version = '965_project_checkin_quiet_hours';
\ir ../migrations/965_project_checkin_quiet_hours.down.sql

DELETE FROM schema_migrations WHERE version = '964_storage_cleanup_preview';
BEGIN;
\ir ../migrations/964_storage_cleanup_preview.down.sql
COMMIT;

DO $rollback_verify$
DECLARE
    n     BIGINT;
    wrong TEXT;
BEGIN
    SELECT count(*) INTO n
      FROM (VALUES
          ('lark_user_binding', 'lark_user_binding_member_fk'),
          ('skill_file', 'skill_file_skill_id_fkey'),
          ('agent_skill', 'agent_skill_skill_id_fkey'),
          ('project_resource', 'project_resource_project_id_fkey'),
          ('issue', 'issue_project_id_fkey'),
          ('autopilot', 'autopilot_project_id_fkey'),
          ('comment', 'comment_parent_id_fkey'),
          ('comment_reaction', 'comment_reaction_comment_id_fkey'),
          ('attachment', 'attachment_comment_id_fkey'),
          ('agent_task_queue', 'agent_task_queue_trigger_comment_id_fkey'),
          ('chat_message', 'chat_message_chat_session_id_fkey'),
          ('attachment', 'attachment_chat_message_id_fkey'),
          ('attachment', 'attachment_chat_session_id_fkey'),
          ('lark_outbound_card_message', 'lark_outbound_card_message_chat_session_id_fkey'),
          ('lark_chat_session_binding', 'lark_chat_session_binding_chat_session_id_fkey'),
          ('agent_task_queue', 'agent_task_queue_chat_session_id_fkey')
      ) AS want (child, key_name)
      JOIN pg_constraint k ON k.conrelid = want.child::regclass AND k.conname = want.key_name
     WHERE k.contype = 'f' AND k.convalidated;
    IF n <> 16 THEN
        RAISE EXCEPTION 'only % of the 16 foreign keys are back', n;
    END IF;

    SELECT string_agg(format('%s.%s', attrelid::regclass, attname), ', ') INTO wrong
      FROM pg_attribute
     WHERE NOT attisdropped
       AND (attrelid, attname) IN (
           ('project'::regclass, 'checkin_quiet_hours'),
           ('comment'::regclass, 'reply_actions'),
           ('chat_session'::regclass, 'rolling_summary'),
           ('chat_session'::regclass, 'session_rollover_at')
       );
    IF wrong IS NOT NULL OR to_regclass('storage_cleanup_preview') IS NOT NULL
       OR to_regclass('storage_cleanup_preview_attachment') IS NOT NULL
       OR to_regclass('qoder_session_cleanup') IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: %', coalesce(wrong, 'a table of 964 or 984');
    END IF;

    IF EXISTS (
        SELECT 1 FROM schema_migrations
         WHERE substring(version FROM '^[0-9]+')::int BETWEEN 964 AND 992
    ) THEN
        RAISE EXCEPTION 'schema_migrations still records some of 964-992';
    END IF;
END
$rollback_verify$;

\echo 'rolled back 964-992: the schema is that of the v0.17.1 sync again; the previous image may start'
