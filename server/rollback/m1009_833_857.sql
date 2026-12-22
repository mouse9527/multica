-- Added by the mouse9527/multica fork (M-1009): undoes the migrations of the
-- upstream v0.17.0 sync (19 of them, numbered 833-857), including after an
-- interrupted upgrade. The full procedure is in docs/fork-upstream-sync.md
-- ("2026-12-22 同步第 3 段").
--
-- The previous image runs on an upgraded database, so a rollback normally
-- changes the image only. This is needed to take the database back too, for
-- example before the scripts of earlier syncs, which refuse a database with
-- later upstream migrations.
--
-- Run it with psql, from any directory, after the gate both ways back share
-- (see the procedure): stop and drain every instance of the new image, then
-- check on the primary that no skill is limited to specific members, and call
-- the switch off if one is:
--
--   psql "$DATABASE_URL" -X -f server/rollback/m1009_833_857.sql
--
-- What is lost: which statuses park agents, structured questions and their
-- answers (the comments keep their text), and comment input that was accepted
-- but not delivered to a run yet.
--
-- It refuses, before changing anything, while a skill is limited to specific
-- members: without the column every member could read it. That is a backstop, not
-- the gate: this script cannot tell whether a new instance is still running and
-- limits another skill after the check. The previous image does not know the
-- column either, so the gate applies when only the image goes back, too.
--
-- Every down file is DROP ... IF EXISTS, so this undoes all of them whatever
-- point the upgrade stopped at. Each version leaves schema_migrations before
-- its down file runs: after a failure or a lost connection, running this again
-- finishes the rollback, and migrating up instead completes the upgrade. On a
-- database already back at 832 it changes nothing and reports success. The
-- rollback is complete only when it printed the final "rolled back 833-857"
-- line.

\set ON_ERROR_STOP on

-- The migration runner's advisory lock (migrationAdvisoryLockKey): wait for a
-- running migration, and keep a new one out until this session ends.
SELECT pg_advisory_lock(7244554146635925501) \g /dev/null

DO $rollback_checks$
DECLARE
    newer TEXT;
    restricted TEXT;
BEGIN
    IF to_regclass('schema_migrations') IS NULL THEN
        RAISE EXCEPTION 'schema_migrations does not exist; this is not a migrated database';
    END IF;

    SELECT string_agg(version, ', ' ORDER BY version) INTO newer
      FROM schema_migrations
     WHERE substring(version FROM '^[0-9]+')::int BETWEEN 858 AND 8999;
    IF newer IS NOT NULL THEN
        RAISE EXCEPTION 'later upstream migrations are applied (%); undo them before 833-857', newer;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '832_activity_log_status_changed_idx') THEN
        RAISE EXCEPTION 'migration 832_activity_log_status_changed_idx is not applied; this is not a database the v0.17.0 sync upgraded';
    END IF;

    -- Dynamic, because the column is absent when the upgrade stopped before
    -- 841 or an earlier run already dropped it.
    IF EXISTS (
        SELECT 1 FROM pg_attribute
         WHERE attrelid = 'skill'::regclass AND attname = 'visibility' AND NOT attisdropped
    ) THEN
        EXECUTE $q$SELECT string_agg(format('%s "%s": %s', workspace_id, name, id), '; ' ORDER BY workspace_id, name)
                     FROM skill WHERE visibility = 'members'$q$ INTO restricted;
        IF restricted IS NOT NULL THEN
            RAISE EXCEPTION 'some skills are limited to specific members, and every member could read them after this rollback; delete them or open them to the workspace, then run this again. Nothing was changed. %', restricted;
        END IF;
    END IF;
END
$rollback_checks$;

DELETE FROM schema_migrations WHERE version = '857_comment_delivery_obligation_agent_idx';
\ir ../migrations/857_comment_delivery_obligation_agent_idx.down.sql

DELETE FROM schema_migrations WHERE version = '856_comment_delivery_obligation_workspace_issue_idx';
\ir ../migrations/856_comment_delivery_obligation_workspace_issue_idx.down.sql

DELETE FROM schema_migrations WHERE version = '853_issue_status_parks_agent_nullable';
\ir ../migrations/853_issue_status_parks_agent_nullable.down.sql

DELETE FROM schema_migrations WHERE version = '852_autopilot_schedule_changed_at';
\ir ../migrations/852_autopilot_schedule_changed_at.down.sql

DELETE FROM schema_migrations WHERE version = '851_runtime_rate_limit_workspace_idx';
\ir ../migrations/851_runtime_rate_limit_workspace_idx.down.sql

DELETE FROM schema_migrations WHERE version = '850_comment_delivery_obligation_due_idx';
\ir ../migrations/850_comment_delivery_obligation_due_idx.down.sql

DELETE FROM schema_migrations WHERE version = '849_comment_delivery_obligation_unique_idx';
\ir ../migrations/849_comment_delivery_obligation_unique_idx.down.sql

DELETE FROM schema_migrations WHERE version = '848_comment_delivery_obligation';
\ir ../migrations/848_comment_delivery_obligation.down.sql

DELETE FROM schema_migrations WHERE version = '847_autopilot_run_triggered_at_idx';
\ir ../migrations/847_autopilot_run_triggered_at_idx.down.sql

DELETE FROM schema_migrations WHERE version = '842_issue_status_parks_agent';
\ir ../migrations/842_issue_status_parks_agent.down.sql

DELETE FROM schema_migrations WHERE version = '841_skill_visibility';
\ir ../migrations/841_skill_visibility.down.sql

DELETE FROM schema_migrations WHERE version = '840_comment_delegated_failure_unsettled_task_idx';
\ir ../migrations/840_comment_delegated_failure_unsettled_task_idx.down.sql

DELETE FROM schema_migrations WHERE version = '839_comment_agent_question';
\ir ../migrations/839_comment_agent_question.down.sql

DELETE FROM schema_migrations WHERE version = '838_task_usage_task_covering_idx';
\ir ../migrations/838_task_usage_task_covering_idx.down.sql

DELETE FROM schema_migrations WHERE version = '837_issue_child_event_parent_idx';
\ir ../migrations/837_issue_child_event_parent_idx.down.sql

DELETE FROM schema_migrations WHERE version = '836_issue_child_event_child_idx';
\ir ../migrations/836_issue_child_event_child_idx.down.sql

DELETE FROM schema_migrations WHERE version = '835_issue_unread_issue_idx';
\ir ../migrations/835_issue_unread_issue_idx.down.sql

DELETE FROM schema_migrations WHERE version = '834_task_supplement_issue_idx';
\ir ../migrations/834_task_supplement_issue_idx.down.sql

DELETE FROM schema_migrations WHERE version = '833_task_supplement_capability_issue_idx';
\ir ../migrations/833_task_supplement_capability_issue_idx.down.sql

DO $rollback_verify$
DECLARE
    leftover TEXT;
BEGIN
    SELECT string_agg(name, ', ') INTO leftover
      FROM unnest(ARRAY[
          'comment_delivery_obligation',
          'idx_task_supplement_capability_issue',
          'idx_task_supplement_issue',
          'idx_issue_unread_issue',
          'idx_issue_child_event_child',
          'idx_issue_child_event_parent',
          'idx_task_usage_task_covering',
          'idx_comment_delegated_failure_unsettled_task',
          'idx_autopilot_run_triggered_at',
          'uq_comment_delivery_obligation_target',
          'idx_comment_delivery_obligation_due',
          'idx_runtime_rate_limit_workspace_id',
          'idx_comment_delivery_obligation_workspace_issue',
          'idx_comment_delivery_obligation_agent'
      ]) AS name
     WHERE to_regclass(name) IS NOT NULL;
    IF leftover IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: %', leftover;
    END IF;

    SELECT string_agg(format('%s.%s', attrelid::regclass, attname), ', ') INTO leftover
      FROM pg_attribute
     WHERE NOT attisdropped
       AND (attrelid, attname) IN (
           ('comment'::regclass, 'question'),
           ('comment'::regclass, 'question_answer'),
           ('comment'::regclass, 'question_answered_at'),
           ('comment'::regclass, 'question_answer_comment_id'),
           ('skill'::regclass, 'visibility'),
           ('skill'::regclass, 'visible_to'),
           ('issue_status'::regclass, 'parks_agent'),
           ('issue_status'::regclass, 'parks_agent_disabled_at'),
           ('autopilot_trigger'::regclass, 'schedule_changed_at')
       );
    IF leftover IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: %', leftover;
    END IF;

    IF to_regprocedure('stamp_issue_status_parks_agent_disabled_at()') IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: stamp_issue_status_parks_agent_disabled_at()';
    END IF;

    IF EXISTS (
        SELECT 1 FROM schema_migrations
         WHERE substring(version FROM '^[0-9]+')::int BETWEEN 833 AND 857
    ) THEN
        RAISE EXCEPTION 'schema_migrations still records some of 833-857';
    END IF;
END
$rollback_verify$;

\echo 'rolled back 833-857: the schema is that of the v0.16.1 sync again; the previous image may start'
