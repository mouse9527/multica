-- Added by the mouse9527/multica fork: undoes the migrations of the upstream
-- v0.17.3 sync (53 of them, numbered 993-1045), including after an interrupted
-- upgrade. The full procedure is in docs/fork-upstream-sync.md
-- ("2026-12-30 同步：v0.17.3").
--
-- Going back to the v0.17.2 image alone does not need this script: that image
-- already deletes child rows itself, so it runs on the upgraded database as it
-- is. Run this only to take the database back too, for instance before the
-- scripts of the earlier syncs:
--
--   psql "$DATABASE_URL" -X -f server/rollback/v0173_993_1045.sql
--
-- with every instance of the new image stopped and drained.
--
-- It refuses, before changing anything, a database that holds data these
-- migrations added a place for, and lists how much of it: accounts with
-- two-step verification and their passkeys, project channels, autopilots' quiet
-- hours, projects' check-in instructions, quoted chat messages and agent
-- reports still to be delivered. A later upgrade does not bring those back. To
-- drop them all the same, add -v accept_data_loss=1.
--
-- Upstream's down files leave the 39 foreign keys of 993-1026 dropped; this
-- puts them back. A row whose parent no longer exists gets what the key would
-- have done when the parent was deleted: CASCADE deletes it, SET NULL clears
-- the column, and the number of rows is printed. Two keys, an agent's runtime
-- and a squad's leader, would have kept the parent: a row without it stops this
-- script before it changes anything, to be corrected by hand.
--
-- Each version leaves schema_migrations before it is undone: after a failure or
-- a lost connection, running this again finishes the rollback, and migrating up
-- instead completes the upgrade. On a database already back at 992 it changes
-- nothing and reports success. The rollback is complete only when it printed
-- the final "rolled back 993-1045" line.

\set ON_ERROR_STOP on

-- The migration runner's advisory lock (migrationAdvisoryLockKey): wait for a
-- running migration, and keep a new one out until this session ends.
SELECT pg_advisory_lock(7244554146635925501) \g /dev/null

\if :{?accept_data_loss}
\else
  \set accept_data_loss 0
\endif
SELECT set_config('v0173.accept_data_loss', :'accept_data_loss', false) \g /dev/null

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
     WHERE substring(version FROM '^[0-9]+')::int BETWEEN 1046 AND 8999;
    IF found IS NOT NULL THEN
        RAISE EXCEPTION 'later upstream migrations are applied (%); undo them before 993-1045', found;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '992_storage_cleanup_preview_created_at_idx') THEN
        RAISE EXCEPTION 'migration 992_storage_cleanup_preview_created_at_idx is not applied; this is not a database the v0.17.3 sync upgraded';
    END IF;

    SELECT count(*) INTO n FROM agent c WHERE c.runtime_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM agent_runtime p WHERE p.id = c.runtime_id);
    IF n > 0 THEN
        RAISE EXCEPTION '% agent(s) name a missing runtime; correct agent.runtime_id by hand, then run this again. Nothing was changed', n;
    END IF;
    SELECT count(*) INTO n FROM squad c WHERE NOT EXISTS (SELECT 1 FROM agent p WHERE p.id = c.leader_id);
    IF n > 0 THEN
        RAISE EXCEPTION '% squad(s) name a missing leader; correct squad.leader_id by hand, then run this again. Nothing was changed', n;
    END IF;

    -- Dynamic, because a table or column is absent when the upgrade stopped
    -- early or an earlier run already dropped it.
    FOR item IN
        SELECT * FROM (VALUES
            ('user_two_factor', 'user_id', 'true', 'account(s) with two-step verification'),
            ('user_passkey', 'user_id', 'true', 'passkey(s)'),
            ('project_channel_post', 'id', 'true', 'project channel post(s)'),
            ('chat_session', 'is_project_channel', 'is_project_channel', 'project channel chat(s)'),
            ('project', 'channel_checkin_user_id', 'channel_checkin_user_id IS NOT NULL', 'project(s) with channel check-ins'),
            ('project', 'checkin_instructions', 'checkin_instructions IS NOT NULL OR checkin_daily_time IS NOT NULL', 'project(s) with check-in instructions'),
            ('autopilot', 'quiet_hours', 'quiet_hours IS NOT NULL', 'autopilot(s) with quiet hours'),
            ('chat_message', 'quoted_message_id', 'quoted_message_id IS NOT NULL', 'chat message(s) with a quote'),
            ('chat_draft_restore', 'quoted_message_id', 'quoted_message_id IS NOT NULL', 'restored draft(s) with a quote'),
            ('issue_pending_report', 'issue_id', 'true', 'agent report(s) still to be delivered')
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
        IF current_setting('v0173.accept_data_loss') <> '1' THEN
            RAISE EXCEPTION 'this rollback would drop for good: %. Nothing was changed. Add -v accept_data_loss=1 to drop them', substr(lost, 3);
        END IF;
        RAISE WARNING 'dropping for good: %', substr(lost, 3);
    END IF;
END
$rollback_checks$;

-- definition is the key as the original migration wrote it; orphan is true for
-- a row c without its parent; clear_col is the column a SET NULL key clears,
-- empty for the others. A RESTRICT key passes orphan 'false': the checks above
-- already refused such rows.
CREATE OR REPLACE FUNCTION pg_temp.v0173_restore_key(child TEXT, key_name TEXT, definition TEXT, orphan TEXT, clear_col TEXT)
RETURNS VOID LANGUAGE plpgsql AS $v0173$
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
$v0173$;

DELETE FROM schema_migrations WHERE version = '1045_wakeup_change_actor';
BEGIN;
\ir ../migrations/1045_wakeup_change_actor.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '1044_user_two_factor_period';
-- 1044 only added a column to a table 1036 created; that one drops the table.

DELETE FROM schema_migrations WHERE version = '1043_user_passkey_ceremony_user_idx';
\ir ../migrations/1043_user_passkey_ceremony_user_idx.down.sql

DELETE FROM schema_migrations WHERE version = '1042_user_passkey_user_idx';
\ir ../migrations/1042_user_passkey_user_idx.down.sql

DELETE FROM schema_migrations WHERE version = '1041_passkeys';
BEGIN;
\ir ../migrations/1041_passkeys.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '1040_verification_code_two_factor_purpose_validate';
-- 1040 only validated the constraint 1039 widened; its down file does nothing.

DELETE FROM schema_migrations WHERE version = '1039_verification_code_two_factor_purpose';
BEGIN;
\ir ../migrations/1039_verification_code_two_factor_purpose.down.sql
COMMIT;
-- The down file leaves the narrower CHECK unvalidated; it was validated before.
ALTER TABLE verification_code VALIDATE CONSTRAINT verification_code_purpose_check;

DELETE FROM schema_migrations WHERE version = '1038_auth_login_challenge_expires_idx';
\ir ../migrations/1038_auth_login_challenge_expires_idx.down.sql

DELETE FROM schema_migrations WHERE version = '1037_auth_login_challenge_user_idx';
\ir ../migrations/1037_auth_login_challenge_user_idx.down.sql

DELETE FROM schema_migrations WHERE version = '1036_two_factor_auth';
BEGIN;
\ir ../migrations/1036_two_factor_auth.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '1035_chat_draft_restore_quoted_message';
BEGIN;
\ir ../migrations/1035_chat_draft_restore_quoted_message.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '1034_chat_message_quoted_message';
BEGIN;
\ir ../migrations/1034_chat_message_quoted_message.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '1033_chat_session_project_channel';
BEGIN;
\ir ../migrations/1033_chat_session_project_channel.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '1032_project_channel_session';
\ir ../migrations/1032_project_channel_session.down.sql

DELETE FROM schema_migrations WHERE version = '1031_project_channel';
BEGIN;
\ir ../migrations/1031_project_channel.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '1030_project_checkin_instructions';
\ir ../migrations/1030_project_checkin_instructions.down.sql

DELETE FROM schema_migrations WHERE version = '1029_autopilot_quiet_hours';
\ir ../migrations/1029_autopilot_quiet_hours.down.sql

DELETE FROM schema_migrations WHERE version = '1028_issue_pending_report';
\ir ../migrations/1028_issue_pending_report.down.sql

DELETE FROM schema_migrations WHERE version = '1027_agent_task_queue_runtime_unfinished_idx';
\ir ../migrations/1027_agent_task_queue_runtime_unfinished_idx.down.sql

-- Parents before the rows that point at them, so that a row deleted here
-- takes its own children with it.
DELETE FROM schema_migrations WHERE version = '1025_drop_agent_runtime_foreign_key';
SELECT pg_temp.v0173_restore_key('agent', 'agent_runtime_id_fkey',
    'FOREIGN KEY (runtime_id) REFERENCES agent_runtime(id) ON DELETE RESTRICT',
    'false', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1023_drop_squad_leader_foreign_key';
SELECT pg_temp.v0173_restore_key('squad', 'squad_leader_id_fkey',
    'FOREIGN KEY (leader_id) REFERENCES agent(id) ON DELETE RESTRICT',
    'false', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '997_drop_squad_member_squad_foreign_key';
SELECT pg_temp.v0173_restore_key('squad_member', 'squad_member_squad_id_fkey',
    'FOREIGN KEY (squad_id) REFERENCES squad(id) ON DELETE CASCADE',
    'c.squad_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM squad p WHERE p.id = c.squad_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1013_drop_issue_parent_issue_foreign_key';
SELECT pg_temp.v0173_restore_key('issue', 'issue_parent_issue_id_fkey',
    'FOREIGN KEY (parent_issue_id) REFERENCES issue(id) ON DELETE SET NULL',
    'c.parent_issue_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM issue p WHERE p.id = c.parent_issue_id)', 'parent_issue_id') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1022_drop_lark_installation_agent_foreign_key';
SELECT pg_temp.v0173_restore_key('lark_installation', 'lark_installation_agent_id_fkey',
    'FOREIGN KEY (agent_id) REFERENCES agent(id) ON DELETE CASCADE',
    'c.agent_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM agent p WHERE p.id = c.agent_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '993_drop_lark_installation_foreign_keys';
SELECT pg_temp.v0173_restore_key('lark_binding_token', 'lark_binding_token_installation_id_fkey',
    'FOREIGN KEY (installation_id) REFERENCES lark_installation(id) ON DELETE CASCADE',
    'c.installation_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM lark_installation p WHERE p.id = c.installation_id)', '') \g /dev/null
SELECT pg_temp.v0173_restore_key('lark_chat_session_binding', 'lark_chat_session_binding_installation_id_fkey',
    'FOREIGN KEY (installation_id) REFERENCES lark_installation(id) ON DELETE CASCADE',
    'c.installation_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM lark_installation p WHERE p.id = c.installation_id)', '') \g /dev/null
SELECT pg_temp.v0173_restore_key('lark_inbound_audit', 'lark_inbound_audit_installation_id_fkey',
    'FOREIGN KEY (installation_id) REFERENCES lark_installation(id) ON DELETE SET NULL',
    'c.installation_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM lark_installation p WHERE p.id = c.installation_id)', 'installation_id') \g /dev/null
SELECT pg_temp.v0173_restore_key('lark_inbound_message_dedup', 'lark_inbound_message_dedup_installation_id_fkey',
    'FOREIGN KEY (installation_id) REFERENCES lark_installation(id) ON DELETE CASCADE',
    'c.installation_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM lark_installation p WHERE p.id = c.installation_id)', '') \g /dev/null
SELECT pg_temp.v0173_restore_key('lark_user_binding', 'lark_user_binding_installation_fk',
    'FOREIGN KEY (installation_id, workspace_id) REFERENCES lark_installation(id, workspace_id) ON DELETE CASCADE',
    'NOT EXISTS (SELECT 1 FROM lark_installation p WHERE p.id = c.installation_id AND p.workspace_id = c.workspace_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1020_drop_chat_session_agent_foreign_key';
SELECT pg_temp.v0173_restore_key('chat_session', 'chat_session_agent_id_fkey',
    'FOREIGN KEY (agent_id) REFERENCES agent(id) ON DELETE CASCADE',
    'c.agent_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM agent p WHERE p.id = c.agent_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1026_drop_chat_session_runtime_foreign_key';
SELECT pg_temp.v0173_restore_key('chat_session', 'chat_session_runtime_id_fkey',
    'FOREIGN KEY (runtime_id) REFERENCES agent_runtime(id) ON DELETE SET NULL',
    'c.runtime_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM agent_runtime p WHERE p.id = c.runtime_id)', 'runtime_id') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1000_drop_agent_task_queue_agent_foreign_key';
SELECT pg_temp.v0173_restore_key('agent_task_queue', 'agent_task_queue_agent_id_fkey',
    'FOREIGN KEY (agent_id) REFERENCES agent(id) ON DELETE CASCADE',
    'c.agent_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM agent p WHERE p.id = c.agent_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1001_drop_agent_task_queue_issue_foreign_key';
SELECT pg_temp.v0173_restore_key('agent_task_queue', 'agent_task_queue_issue_id_fkey',
    'FOREIGN KEY (issue_id) REFERENCES issue(id) ON DELETE CASCADE',
    'c.issue_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM issue p WHERE p.id = c.issue_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1002_drop_agent_task_queue_runtime_foreign_key';
SELECT pg_temp.v0173_restore_key('agent_task_queue', 'agent_task_queue_runtime_id_fkey',
    'FOREIGN KEY (runtime_id) REFERENCES agent_runtime(id) ON DELETE CASCADE',
    'c.runtime_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM agent_runtime p WHERE p.id = c.runtime_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '999_drop_agent_task_queue_parent_task_foreign_key';
SELECT pg_temp.v0173_restore_key('agent_task_queue', 'agent_task_queue_parent_task_id_fkey',
    'FOREIGN KEY (parent_task_id) REFERENCES agent_task_queue(id) ON DELETE SET NULL',
    'c.parent_task_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM agent_task_queue p WHERE p.id = c.parent_task_id)', 'parent_task_id') \g /dev/null

DELETE FROM schema_migrations WHERE version = '994_drop_autopilot_run_autopilot_foreign_key';
SELECT pg_temp.v0173_restore_key('autopilot_run', 'autopilot_run_autopilot_id_fkey',
    'FOREIGN KEY (autopilot_id) REFERENCES autopilot(id) ON DELETE CASCADE',
    'c.autopilot_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM autopilot p WHERE p.id = c.autopilot_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '995_drop_autopilot_trigger_autopilot_foreign_key';
SELECT pg_temp.v0173_restore_key('autopilot_trigger', 'autopilot_trigger_autopilot_id_fkey',
    'FOREIGN KEY (autopilot_id) REFERENCES autopilot(id) ON DELETE CASCADE',
    'c.autopilot_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM autopilot p WHERE p.id = c.autopilot_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '996_drop_webhook_delivery_autopilot_foreign_key';
SELECT pg_temp.v0173_restore_key('webhook_delivery', 'webhook_delivery_autopilot_id_fkey',
    'FOREIGN KEY (autopilot_id) REFERENCES autopilot(id) ON DELETE CASCADE',
    'c.autopilot_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM autopilot p WHERE p.id = c.autopilot_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1010_drop_autopilot_run_issue_foreign_key';
SELECT pg_temp.v0173_restore_key('autopilot_run', 'autopilot_run_issue_id_fkey',
    'FOREIGN KEY (issue_id) REFERENCES issue(id) ON DELETE SET NULL',
    'c.issue_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM issue p WHERE p.id = c.issue_id)', 'issue_id') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1003_drop_autopilot_run_task_foreign_key';
SELECT pg_temp.v0173_restore_key('autopilot_run', 'autopilot_run_task_id_fkey',
    'FOREIGN KEY (task_id) REFERENCES agent_task_queue(id) ON DELETE SET NULL',
    'c.task_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM agent_task_queue p WHERE p.id = c.task_id)', 'task_id') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1004_drop_lark_outbound_card_message_task_foreign_key';
SELECT pg_temp.v0173_restore_key('lark_outbound_card_message', 'lark_outbound_card_message_task_id_fkey',
    'FOREIGN KEY (task_id) REFERENCES agent_task_queue(id) ON DELETE SET NULL',
    'c.task_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM agent_task_queue p WHERE p.id = c.task_id)', 'task_id') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1005_drop_task_message_task_foreign_key';
SELECT pg_temp.v0173_restore_key('task_message', 'task_message_task_id_fkey',
    'FOREIGN KEY (task_id) REFERENCES agent_task_queue(id) ON DELETE CASCADE',
    'c.task_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM agent_task_queue p WHERE p.id = c.task_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1006_drop_task_token_task_foreign_key';
SELECT pg_temp.v0173_restore_key('task_token', 'task_token_task_id_fkey',
    'FOREIGN KEY (task_id) REFERENCES agent_task_queue(id) ON DELETE CASCADE',
    'c.task_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM agent_task_queue p WHERE p.id = c.task_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1024_drop_task_token_agent_foreign_key';
SELECT pg_temp.v0173_restore_key('task_token', 'task_token_agent_id_fkey',
    'FOREIGN KEY (agent_id) REFERENCES agent(id) ON DELETE CASCADE',
    'c.agent_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM agent p WHERE p.id = c.agent_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1007_drop_task_usage_task_foreign_key';
SELECT pg_temp.v0173_restore_key('task_usage', 'task_usage_task_id_fkey',
    'FOREIGN KEY (task_id) REFERENCES agent_task_queue(id) ON DELETE CASCADE',
    'c.task_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM agent_task_queue p WHERE p.id = c.task_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1008_drop_activity_log_issue_foreign_key';
SELECT pg_temp.v0173_restore_key('activity_log', 'activity_log_issue_id_fkey',
    'FOREIGN KEY (issue_id) REFERENCES issue(id) ON DELETE CASCADE',
    'c.issue_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM issue p WHERE p.id = c.issue_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1009_drop_attachment_issue_foreign_key';
SELECT pg_temp.v0173_restore_key('attachment', 'attachment_issue_id_fkey',
    'FOREIGN KEY (issue_id) REFERENCES issue(id) ON DELETE CASCADE',
    'c.issue_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM issue p WHERE p.id = c.issue_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1011_drop_comment_issue_foreign_key';
SELECT pg_temp.v0173_restore_key('comment', 'comment_issue_id_fkey',
    'FOREIGN KEY (issue_id) REFERENCES issue(id) ON DELETE CASCADE',
    'c.issue_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM issue p WHERE p.id = c.issue_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1012_drop_inbox_item_issue_foreign_key';
SELECT pg_temp.v0173_restore_key('inbox_item', 'inbox_item_issue_id_fkey',
    'FOREIGN KEY (issue_id) REFERENCES issue(id) ON DELETE CASCADE',
    'c.issue_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM issue p WHERE p.id = c.issue_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1014_drop_issue_dependency_issue_foreign_keys';
SELECT pg_temp.v0173_restore_key('issue_dependency', 'issue_dependency_issue_id_fkey',
    'FOREIGN KEY (issue_id) REFERENCES issue(id) ON DELETE CASCADE',
    'c.issue_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM issue p WHERE p.id = c.issue_id)', '') \g /dev/null
SELECT pg_temp.v0173_restore_key('issue_dependency', 'issue_dependency_depends_on_issue_id_fkey',
    'FOREIGN KEY (depends_on_issue_id) REFERENCES issue(id) ON DELETE CASCADE',
    'c.depends_on_issue_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM issue p WHERE p.id = c.depends_on_issue_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1015_drop_issue_pull_request_issue_foreign_key';
SELECT pg_temp.v0173_restore_key('issue_pull_request', 'issue_pull_request_issue_id_fkey',
    'FOREIGN KEY (issue_id) REFERENCES issue(id) ON DELETE CASCADE',
    'c.issue_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM issue p WHERE p.id = c.issue_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1016_drop_issue_reaction_issue_foreign_key';
SELECT pg_temp.v0173_restore_key('issue_reaction', 'issue_reaction_issue_id_fkey',
    'FOREIGN KEY (issue_id) REFERENCES issue(id) ON DELETE CASCADE',
    'c.issue_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM issue p WHERE p.id = c.issue_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1017_drop_issue_subscriber_issue_foreign_key';
SELECT pg_temp.v0173_restore_key('issue_subscriber', 'issue_subscriber_issue_id_fkey',
    'FOREIGN KEY (issue_id) REFERENCES issue(id) ON DELETE CASCADE',
    'c.issue_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM issue p WHERE p.id = c.issue_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1018_drop_issue_to_label_issue_foreign_key';
SELECT pg_temp.v0173_restore_key('issue_to_label', 'issue_to_label_issue_id_fkey',
    'FOREIGN KEY (issue_id) REFERENCES issue(id) ON DELETE CASCADE',
    'c.issue_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM issue p WHERE p.id = c.issue_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '998_drop_issue_to_label_label_foreign_key';
SELECT pg_temp.v0173_restore_key('issue_to_label', 'issue_to_label_label_id_fkey',
    'FOREIGN KEY (label_id) REFERENCES issue_label(id) ON DELETE CASCADE',
    'c.label_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM issue_label p WHERE p.id = c.label_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1019_drop_agent_skill_agent_foreign_key';
SELECT pg_temp.v0173_restore_key('agent_skill', 'agent_skill_agent_id_fkey',
    'FOREIGN KEY (agent_id) REFERENCES agent(id) ON DELETE CASCADE',
    'c.agent_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM agent p WHERE p.id = c.agent_id)', '') \g /dev/null

DELETE FROM schema_migrations WHERE version = '1021_drop_daemon_connection_agent_foreign_key';
SELECT pg_temp.v0173_restore_key('daemon_connection', 'daemon_connection_agent_id_fkey',
    'FOREIGN KEY (agent_id) REFERENCES agent(id) ON DELETE CASCADE',
    'c.agent_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM agent p WHERE p.id = c.agent_id)', '') \g /dev/null

DO $rollback_verify$
DECLARE
    n     BIGINT;
    wrong TEXT;
BEGIN
    SELECT count(*) INTO n
      FROM (VALUES
          ('agent', 'agent_runtime_id_fkey'),
          ('squad', 'squad_leader_id_fkey'),
          ('squad_member', 'squad_member_squad_id_fkey'),
          ('issue', 'issue_parent_issue_id_fkey'),
          ('lark_installation', 'lark_installation_agent_id_fkey'),
          ('lark_binding_token', 'lark_binding_token_installation_id_fkey'),
          ('lark_chat_session_binding', 'lark_chat_session_binding_installation_id_fkey'),
          ('lark_inbound_audit', 'lark_inbound_audit_installation_id_fkey'),
          ('lark_inbound_message_dedup', 'lark_inbound_message_dedup_installation_id_fkey'),
          ('lark_user_binding', 'lark_user_binding_installation_fk'),
          ('chat_session', 'chat_session_agent_id_fkey'),
          ('chat_session', 'chat_session_runtime_id_fkey'),
          ('agent_task_queue', 'agent_task_queue_agent_id_fkey'),
          ('agent_task_queue', 'agent_task_queue_issue_id_fkey'),
          ('agent_task_queue', 'agent_task_queue_runtime_id_fkey'),
          ('agent_task_queue', 'agent_task_queue_parent_task_id_fkey'),
          ('autopilot_run', 'autopilot_run_autopilot_id_fkey'),
          ('autopilot_trigger', 'autopilot_trigger_autopilot_id_fkey'),
          ('webhook_delivery', 'webhook_delivery_autopilot_id_fkey'),
          ('autopilot_run', 'autopilot_run_issue_id_fkey'),
          ('autopilot_run', 'autopilot_run_task_id_fkey'),
          ('lark_outbound_card_message', 'lark_outbound_card_message_task_id_fkey'),
          ('task_message', 'task_message_task_id_fkey'),
          ('task_token', 'task_token_task_id_fkey'),
          ('task_token', 'task_token_agent_id_fkey'),
          ('task_usage', 'task_usage_task_id_fkey'),
          ('activity_log', 'activity_log_issue_id_fkey'),
          ('attachment', 'attachment_issue_id_fkey'),
          ('comment', 'comment_issue_id_fkey'),
          ('inbox_item', 'inbox_item_issue_id_fkey'),
          ('issue_dependency', 'issue_dependency_issue_id_fkey'),
          ('issue_dependency', 'issue_dependency_depends_on_issue_id_fkey'),
          ('issue_pull_request', 'issue_pull_request_issue_id_fkey'),
          ('issue_reaction', 'issue_reaction_issue_id_fkey'),
          ('issue_subscriber', 'issue_subscriber_issue_id_fkey'),
          ('issue_to_label', 'issue_to_label_issue_id_fkey'),
          ('issue_to_label', 'issue_to_label_label_id_fkey'),
          ('agent_skill', 'agent_skill_agent_id_fkey'),
          ('daemon_connection', 'daemon_connection_agent_id_fkey')
      ) AS want (child, key_name)
      JOIN pg_constraint k ON k.conrelid = want.child::regclass AND k.conname = want.key_name
     WHERE k.contype = 'f' AND k.convalidated;
    IF n <> 39 THEN
        RAISE EXCEPTION 'only % of the 39 foreign keys are back', n;
    END IF;

    SELECT string_agg(format('%s.%s', attrelid::regclass, attname), ', ') INTO wrong
      FROM pg_attribute
     WHERE NOT attisdropped
       AND (attrelid, attname) IN (
           ('autopilot'::regclass, 'quiet_hours'),
           ('project'::regclass, 'checkin_instructions'),
           ('project'::regclass, 'checkin_daily_time'),
           ('project'::regclass, 'channel_checkin_user_id'),
           ('chat_session'::regclass, 'is_project_channel'),
           ('chat_message'::regclass, 'quoted_message_id'),
           ('chat_draft_restore'::regclass, 'quoted_message_id'),
           ('issue_child_event'::regclass, 'actor_type'),
           ('issue_child_event'::regclass, 'actor_id'),
           ('issue_wakeup'::regclass, 'instruction_updated_by')
       );
    IF wrong IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: %', wrong;
    END IF;

    SELECT string_agg(t, ', ') INTO wrong
      FROM unnest(ARRAY[
          'issue_pending_report', 'project_channel_post', 'project_channel_reader',
          'user_two_factor', 'user_totp', 'user_recovery_code', 'auth_login_challenge',
          'user_passkey', 'user_passkey_ceremony'
      ]) AS t
     WHERE to_regclass(t) IS NOT NULL;
    IF wrong IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: %', wrong;
    END IF;

    IF EXISTS (
        SELECT 1 FROM schema_migrations
         WHERE substring(version FROM '^[0-9]+')::int BETWEEN 993 AND 1045
    ) THEN
        RAISE EXCEPTION 'schema_migrations still records some of 993-1045';
    END IF;
END
$rollback_verify$;

\echo 'rolled back 993-1045: the schema is that of the v0.17.2 sync again; the previous image may start'
