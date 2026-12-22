-- Added by the mouse9527/multica fork (M-1010): undoes the migrations of the
-- upstream v0.17.1 sync (90 of them, numbered 858-963), including after an
-- interrupted upgrade. The full procedure is in docs/fork-upstream-sync.md
-- ("2026-12-23 同步第 4 段").
--
-- Run it with psql, from any directory, after every instance of the new image
-- is stopped and drained:
--
--   psql "$DATABASE_URL" -X -f server/rollback/m1010_858_963.sql
--
-- It refuses, before changing anything, data the previous image would mishandle
-- (m1010_gate.sql) and data it would drop for good, because migrating up again
-- brings the columns and tables back empty:
--
--   * project workbench settings: Lead Agents, main chats, check-ins;
--   * secret scanning findings and workspaces set to automatic redaction. These
--     can be backed up, removed and put back; the procedure has the commands.
--
-- What it does drop is rebuilt or only restarts a count: the resume state of
-- agents a chat no longer uses, projects' description revisions and update
-- times, the notification sweep's position and the usage queue's wait times.
--
-- It rebuilds 24 indexes and validates 51 foreign keys, which takes time on a
-- large database. Each version leaves schema_migrations before its down file
-- runs: after a failure or a lost connection, running this again finishes the
-- rollback, and migrating up instead completes the upgrade. On a database
-- already back at 857 it changes nothing and reports success. The rollback is
-- complete only when it printed the final "rolled back 858-963" line.

\set ON_ERROR_STOP on

-- The migration runner's advisory lock (migrationAdvisoryLockKey): wait for a
-- running migration, and keep a new one out until this session ends.
SELECT pg_advisory_lock(7244554146635925501) \g /dev/null

DO $rollback_checks$
DECLARE
    newer TEXT;
BEGIN
    IF to_regclass('schema_migrations') IS NULL THEN
        RAISE EXCEPTION 'schema_migrations does not exist; this is not a migrated database';
    END IF;

    SELECT string_agg(version, ', ' ORDER BY version) INTO newer
      FROM schema_migrations
     WHERE substring(version FROM '^[0-9]+')::int BETWEEN 964 AND 8999;
    IF newer IS NOT NULL THEN
        RAISE EXCEPTION 'later upstream migrations are applied (%); undo them before 858-963', newer;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '857_comment_delivery_obligation_agent_idx') THEN
        RAISE EXCEPTION 'migration 857_comment_delivery_obligation_agent_idx is not applied; this is not a database the v0.17.1 sync upgraded';
    END IF;
END
$rollback_checks$;

\ir m1010_gate.sql

-- Dynamic, because these columns and tables are absent when the upgrade stopped
-- early or an earlier run already dropped them.
DO $rollback_irrecoverable$
DECLARE
    found TEXT;
BEGIN
    IF EXISTS (SELECT 1 FROM pg_attribute
                WHERE attrelid = 'project'::regclass AND attname = 'checkin_enabled' AND NOT attisdropped) THEN
        EXECUTE $q$SELECT string_agg(format('%s "%s": %s', workspace_id, title, id), '; ' ORDER BY workspace_id, title)
                     FROM project
                    WHERE lead_agent_id IS NOT NULL OR chat_session_id IS NOT NULL OR checkin_enabled
                       OR checkin_paused_reason IS NOT NULL OR checkin_interval_seconds <> 14400$q$ INTO found;
        IF found IS NOT NULL THEN
            RAISE EXCEPTION 'some projects have workbench settings (Lead Agent, main chat or check-ins), which this rollback would drop for good. Nothing was changed. %', found;
        END IF;
    END IF;

    IF EXISTS (SELECT 1 FROM pg_attribute
                WHERE attrelid = 'chat_session'::regclass AND attname = 'is_project_main' AND NOT attisdropped) THEN
        EXECUTE 'SELECT string_agg(id::text, '', '' ORDER BY id) FROM chat_session WHERE is_project_main' INTO found;
        IF found IS NOT NULL THEN
            RAISE EXCEPTION 'some chats are a project''s main chat, which this rollback would forget for good. Nothing was changed. %', found;
        END IF;
    END IF;

    IF to_regclass('secret_scan_setting') IS NOT NULL THEN
        EXECUTE $q$SELECT string_agg(workspace_id::text, ', ' ORDER BY workspace_id)
                     FROM secret_scan_setting WHERE mode = 'redact'$q$ INTO found;
        IF found IS NOT NULL THEN
            RAISE EXCEPTION 'some workspaces redact secrets automatically, and after this rollback a later upgrade would only notify. Back up secret_scan_setting and secret_finding and empty them first (see the procedure). Nothing was changed. %', found;
        END IF;
    END IF;

    IF to_regclass('secret_finding') IS NOT NULL THEN
        EXECUTE 'SELECT nullif(count(*), 0)::text FROM secret_finding' INTO found;
        IF found IS NOT NULL THEN
            RAISE EXCEPTION '% secret scanning finding(s) would be dropped for good. Back up secret_scan_setting and secret_finding and empty them first (see the procedure). Nothing was changed.', found;
        END IF;
    END IF;
END
$rollback_irrecoverable$;

-- An index build this script was cut off in leaves an INVALID index, which the
-- down files' IF NOT EXISTS would keep.
SELECT format('DROP INDEX CONCURRENTLY %s', i.indexrelid::regclass)
  FROM pg_index i
 WHERE NOT i.indisvalid
   AND i.indexrelid IN (
       SELECT to_regclass(name) FROM unnest(ARRAY[
           'idx_task_usage_task_id',
           'idx_attachment_issue',
           'idx_issue_title_trgm',
           'idx_project_title_trgm',
           'idx_project_description_trgm',
           'idx_agent_task_queue_issue_id',
           'idx_issue_project',
           'idx_issue_workspace',
           'idx_agent_runtime_workspace',
           'idx_github_pull_request_workspace',
           'idx_skill_file_skill',
           'idx_agent_skill_agent',
           'agent_invocation_target_agent_id_idx',
           'idx_agent_workspace',
           'idx_skill_workspace',
           'idx_member_workspace',
           'idx_squad_member_squad',
           'idx_task_usage_hourly_workspace_agent_time',
           'idx_issue_first_executed_at',
           'idx_autopilot_run_status',
           'idx_sys_cron_exec_failed_recent',
           'agent_task_queue_originator_user_id_idx',
           'idx_agent_task_queue_escalation_for',
           'agent_task_wakeup_terminal_idx'
       ]) AS name)
\gexec

DELETE FROM schema_migrations WHERE version = '963_activity_log_unlinked_workspace_index';
\ir ../migrations/963_activity_log_unlinked_workspace_index.down.sql

DELETE FROM schema_migrations WHERE version = '962_github_pr_local_open_workspace_index';
\ir ../migrations/962_github_pr_local_open_workspace_index.down.sql

DELETE FROM schema_migrations WHERE version = '961_autopilot_chat_turn_validate';
\ir ../migrations/961_autopilot_chat_turn_validate.down.sql

DELETE FROM schema_migrations WHERE version = '960_autopilot_chat_turn';
BEGIN;
\ir ../migrations/960_autopilot_chat_turn.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '959_chat_session_agent_state';
\ir ../migrations/959_chat_session_agent_state.down.sql

DELETE FROM schema_migrations WHERE version = '958_chat_session_project_main';
BEGIN;
\ir ../migrations/958_chat_session_project_main.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '957_task_usage_hourly_dirty_wait_order';
BEGIN;
\ir ../migrations/957_task_usage_hourly_dirty_wait_order.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '956_task_usage_hourly_rollup_keep_unprocessed_queue';
\ir ../migrations/956_task_usage_hourly_rollup_keep_unprocessed_queue.down.sql

DELETE FROM schema_migrations WHERE version = '955_project_checkin_due_index';
\ir ../migrations/955_project_checkin_due_index.down.sql

DELETE FROM schema_migrations WHERE version = '954_project_chat_session_index';
\ir ../migrations/954_project_chat_session_index.down.sql

DELETE FROM schema_migrations WHERE version = '953_project_workbench';
BEGIN;
\ir ../migrations/953_project_workbench.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '952_issue_notify_sweep_state';
\ir ../migrations/952_issue_notify_sweep_state.down.sql

DELETE FROM schema_migrations WHERE version = '951_issue_wakeup_pr_checks_index';
\ir ../migrations/951_issue_wakeup_pr_checks_index.down.sql

-- 960's down leaves its CHECK unvalidated; 042 created it validated.
ALTER TABLE autopilot VALIDATE CONSTRAINT autopilot_execution_mode_check;

-- 950-908 and 906: upstream's down files do not bring the foreign keys back.
\ir m1010_foreign_keys.sql

DELETE FROM schema_migrations WHERE version = '907_task_usage_hourly_rollup_batched';
\ir ../migrations/907_task_usage_hourly_rollup_batched.down.sql

DELETE FROM schema_migrations WHERE version = '905_workspace_invitation_workspace_idx';
\ir ../migrations/905_workspace_invitation_workspace_idx.down.sql

DELETE FROM schema_migrations WHERE version = '904_feedback_workspace_idx';
\ir ../migrations/904_feedback_workspace_idx.down.sql

DELETE FROM schema_migrations WHERE version = '903_drop_agent_task_wakeup_terminal_index';
\ir ../migrations/903_drop_agent_task_wakeup_terminal_index.down.sql

DELETE FROM schema_migrations WHERE version = '902_drop_agent_task_queue_escalation_for_index';
\ir ../migrations/902_drop_agent_task_queue_escalation_for_index.down.sql

DELETE FROM schema_migrations WHERE version = '901_drop_agent_task_queue_originator_user_id_index';
\ir ../migrations/901_drop_agent_task_queue_originator_user_id_index.down.sql

DELETE FROM schema_migrations WHERE version = '900_drop_sys_cron_exec_failed_recent_index';
\ir ../migrations/900_drop_sys_cron_exec_failed_recent_index.down.sql

DELETE FROM schema_migrations WHERE version = '899_drop_autopilot_run_status_index';
\ir ../migrations/899_drop_autopilot_run_status_index.down.sql

DELETE FROM schema_migrations WHERE version = '898_drop_issue_first_executed_at_index';
\ir ../migrations/898_drop_issue_first_executed_at_index.down.sql

DELETE FROM schema_migrations WHERE version = '897_drop_task_usage_hourly_workspace_agent_time_index';
\ir ../migrations/897_drop_task_usage_hourly_workspace_agent_time_index.down.sql

DELETE FROM schema_migrations WHERE version = '896_drop_redundant_squad_member_squad_index';
\ir ../migrations/896_drop_redundant_squad_member_squad_index.down.sql

DELETE FROM schema_migrations WHERE version = '895_drop_redundant_member_workspace_index';
\ir ../migrations/895_drop_redundant_member_workspace_index.down.sql

DELETE FROM schema_migrations WHERE version = '894_drop_redundant_skill_workspace_index';
\ir ../migrations/894_drop_redundant_skill_workspace_index.down.sql

DELETE FROM schema_migrations WHERE version = '893_drop_redundant_agent_workspace_index';
\ir ../migrations/893_drop_redundant_agent_workspace_index.down.sql

DELETE FROM schema_migrations WHERE version = '892_drop_redundant_invocation_target_agent_index';
\ir ../migrations/892_drop_redundant_invocation_target_agent_index.down.sql

DELETE FROM schema_migrations WHERE version = '891_drop_redundant_agent_skill_agent_index';
\ir ../migrations/891_drop_redundant_agent_skill_agent_index.down.sql

DELETE FROM schema_migrations WHERE version = '890_drop_redundant_skill_file_skill_index';
\ir ../migrations/890_drop_redundant_skill_file_skill_index.down.sql

DELETE FROM schema_migrations WHERE version = '889_drop_redundant_github_pr_workspace_index';
\ir ../migrations/889_drop_redundant_github_pr_workspace_index.down.sql

DELETE FROM schema_migrations WHERE version = '888_drop_redundant_agent_runtime_workspace_index';
\ir ../migrations/888_drop_redundant_agent_runtime_workspace_index.down.sql

DELETE FROM schema_migrations WHERE version = '887_drop_redundant_issue_workspace_index';
\ir ../migrations/887_drop_redundant_issue_workspace_index.down.sql

DELETE FROM schema_migrations WHERE version = '886_drop_redundant_issue_project_index';
\ir ../migrations/886_drop_redundant_issue_project_index.down.sql

DELETE FROM schema_migrations WHERE version = '885_drop_redundant_agent_task_queue_issue_id_index';
\ir ../migrations/885_drop_redundant_agent_task_queue_issue_id_index.down.sql

DELETE FROM schema_migrations WHERE version = '873_inbox_archived_by_issue_idx';
\ir ../migrations/873_inbox_archived_by_issue_idx.down.sql

DELETE FROM schema_migrations WHERE version = '872_drop_project_description_trgm_index';
\ir ../migrations/872_drop_project_description_trgm_index.down.sql

DELETE FROM schema_migrations WHERE version = '871_drop_project_title_trgm_index';
\ir ../migrations/871_drop_project_title_trgm_index.down.sql

DELETE FROM schema_migrations WHERE version = '870_drop_issue_title_trgm_index';
\ir ../migrations/870_drop_issue_title_trgm_index.down.sql

DELETE FROM schema_migrations WHERE version = '869_drop_attachment_issue_index';
\ir ../migrations/869_drop_attachment_issue_index.down.sql

DELETE FROM schema_migrations WHERE version = '868_attachment_issue_workspace_idx';
\ir ../migrations/868_attachment_issue_workspace_idx.down.sql

DELETE FROM schema_migrations WHERE version = '862_drop_redundant_task_usage_task_id_index';
\ir ../migrations/862_drop_redundant_task_usage_task_id_index.down.sql

DELETE FROM schema_migrations WHERE version = '861_secret_finding_issue_idx';
\ir ../migrations/861_secret_finding_issue_idx.down.sql

DELETE FROM schema_migrations WHERE version = '860_secret_finding_workspace_status_idx';
\ir ../migrations/860_secret_finding_workspace_status_idx.down.sql

DELETE FROM schema_migrations WHERE version = '859_secret_finding_comment_fingerprint_idx';
\ir ../migrations/859_secret_finding_comment_fingerprint_idx.down.sql

DELETE FROM schema_migrations WHERE version = '858_secret_scan';
\ir ../migrations/858_secret_scan.down.sql

DO $rollback_verify$
DECLARE
    wrong TEXT;
BEGIN
    SELECT string_agg(name, ', ') INTO wrong
      FROM unnest(ARRAY[
          'secret_finding',
          'secret_scan_setting',
          'uq_secret_finding_comment_fingerprint',
          'idx_secret_finding_workspace_status',
          'idx_secret_finding_issue',
          'idx_attachment_issue_workspace',
          'idx_inbox_archived_by_issue',
          'idx_feedback_workspace',
          'idx_workspace_invitation_workspace',
          'idx_issue_wakeup_pr_checks_issue',
          'issue_notify_sweep_state',
          'idx_project_chat_session',
          'idx_project_checkin_due',
          'chat_session_agent_state',
          'idx_github_pull_request_local_open_workspace',
          'idx_activity_log_unlinked_workspace'
      ]) AS name
     WHERE to_regclass(name) IS NOT NULL;
    IF wrong IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: %', wrong;
    END IF;

    SELECT string_agg(name, ', ') INTO wrong
      FROM unnest(ARRAY[
          'idx_task_usage_task_id',
          'idx_attachment_issue',
          'idx_issue_title_trgm',
          'idx_project_title_trgm',
          'idx_project_description_trgm',
          'idx_agent_task_queue_issue_id',
          'idx_issue_project',
          'idx_issue_workspace',
          'idx_agent_runtime_workspace',
          'idx_github_pull_request_workspace',
          'idx_skill_file_skill',
          'idx_agent_skill_agent',
          'agent_invocation_target_agent_id_idx',
          'idx_agent_workspace',
          'idx_skill_workspace',
          'idx_member_workspace',
          'idx_squad_member_squad',
          'idx_task_usage_hourly_workspace_agent_time',
          'idx_issue_first_executed_at',
          'idx_autopilot_run_status',
          'idx_sys_cron_exec_failed_recent',
          'agent_task_queue_originator_user_id_idx',
          'idx_agent_task_queue_escalation_for',
          'agent_task_wakeup_terminal_idx'
      ]) AS name
     WHERE NOT EXISTS (SELECT 1 FROM pg_index WHERE indexrelid = to_regclass(name) AND indisvalid);
    IF wrong IS NOT NULL THEN
        RAISE EXCEPTION 'missing or invalid after the rollback: %', wrong;
    END IF;

    SELECT string_agg(format('%s.%s', attrelid::regclass, attname), ', ') INTO wrong
      FROM pg_attribute
     WHERE NOT attisdropped
       AND (attrelid, attname) IN (
           ('project'::regclass, 'lead_agent_id'),
           ('project'::regclass, 'chat_session_id'),
           ('project'::regclass, 'description_revision'),
           ('project'::regclass, 'checkin_enabled'),
           ('chat_session'::regclass, 'is_project_main'),
           ('autopilot'::regclass, 'target_chat_session_id'),
           ('task_usage_hourly_dirty'::regclass, 'first_enqueued_at')
       );
    IF wrong IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: %', wrong;
    END IF;

    IF to_regprocedure('rollup_task_usage_hourly_drain()') IS NOT NULL
       OR to_regprocedure('rollup_task_usage_hourly_batch(timestamptz, timestamptz, integer)') IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: the batched usage rollup of 907';
    END IF;

    IF EXISTS (
        SELECT 1 FROM schema_migrations
         WHERE substring(version FROM '^[0-9]+')::int BETWEEN 858 AND 963
    ) THEN
        RAISE EXCEPTION 'schema_migrations still records some of 858-963';
    END IF;
END
$rollback_verify$;

\echo 'rolled back 858-963: the schema is that of the v0.17.0 sync again; the previous image may start'
