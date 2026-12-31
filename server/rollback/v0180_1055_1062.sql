-- Added by the mouse9527/multica fork: undoes the migrations of the upstream
-- v0.18.0 sync (8 of them, numbered 1055-1062), including after an interrupted
-- upgrade. The full procedure is in docs/fork-upstream-sync.md
-- ("2026-12-31 同步：v0.18.0").
--
-- Going back to the v0.17.4 image alone does not need this script: that image
-- runs on the upgraded database as it is. Run this only to take the database
-- back too, for instance before the scripts of the earlier syncs:
--
--   psql "$DATABASE_URL" -X -f server/rollback/v0180_1055_1062.sql
--
-- with every instance of the new image stopped and drained.
--
-- It refuses, before changing anything, a database that holds browser
-- notification subscriptions, and says how many: they are gone for good, and
-- each person has to turn notifications on again in each browser. To drop them
-- all the same, add -v accept_data_loss=1.
--
-- Three more things go without being counted, because only parents that wait
-- for delivery read them, which the older version does not do: when an issue's
-- status last changed, the status a sub-issue had before a change, and the
-- pending 'changed' and 'ran' events of sub-issues.
--
-- Each version leaves schema_migrations before it is undone, or together with
-- it: after a failure or a lost connection, running this again finishes the
-- rollback, and migrating up instead completes the upgrade. On a database
-- already back at 1054 it changes nothing and reports success. The rollback is
-- complete only when it printed the final "rolled back 1055-1062" line.

\set ON_ERROR_STOP on

-- The migration runner's advisory lock (migrationAdvisoryLockKey): wait for a
-- running migration, and keep a new one out until this session ends.
SELECT pg_advisory_lock(7244554146635925501) \g /dev/null

\if :{?accept_data_loss}
\else
  \set accept_data_loss 0
\endif
SELECT set_config('v0180.accept_data_loss', :'accept_data_loss', false) \g /dev/null

DO $rollback_checks$
DECLARE
    found TEXT;
    n     BIGINT;
BEGIN
    IF to_regclass('schema_migrations') IS NULL THEN
        RAISE EXCEPTION 'schema_migrations does not exist; this is not a migrated database';
    END IF;

    SELECT string_agg(version, ', ' ORDER BY version) INTO found
      FROM schema_migrations
     WHERE substring(version FROM '^[0-9]+')::int BETWEEN 1063 AND 8999;
    IF found IS NOT NULL THEN
        RAISE EXCEPTION 'later upstream migrations are applied (%); undo them before 1055-1062', found;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '1054_project_member_chat_workspace_idx') THEN
        RAISE EXCEPTION 'migration 1054_project_member_chat_workspace_idx is not applied; this is not a database the v0.18.0 sync upgraded';
    END IF;

    -- The table is absent when the upgrade stopped early or an earlier run
    -- already dropped it.
    IF to_regclass('browser_push') IS NOT NULL THEN
        EXECUTE 'SELECT count(*) FROM browser_push' INTO n;
        IF n > 0 THEN
            IF current_setting('v0180.accept_data_loss') <> '1' THEN
                RAISE EXCEPTION 'this rollback would drop for good: % browser notification subscription(s). Nothing was changed. Add -v accept_data_loss=1 to drop them', n;
            END IF;
            RAISE WARNING 'dropping for good: % browser notification subscription(s)', n;
        END IF;
    END IF;
END
$rollback_checks$;

DELETE FROM schema_migrations WHERE version = '1062_browser_push_expires_idx';
\ir ../migrations/1062_browser_push_expires_idx.down.sql

DELETE FROM schema_migrations WHERE version = '1061_browser_push_user_idx';
\ir ../migrations/1061_browser_push_user_idx.down.sql

-- 1060's up file has no IF NOT EXISTS, so the table and its record go together:
-- migrating up after an interruption must never find one without the other.
BEGIN;
DELETE FROM schema_migrations WHERE version = '1060_browser_push';
\ir ../migrations/1060_browser_push.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '1059_comment_source_task_id_idx';
\ir ../migrations/1059_comment_source_task_id_idx.down.sql

DELETE FROM schema_migrations WHERE version = '1058_issue_blocker_skip_unstaged';
BEGIN;
\ir ../migrations/1058_issue_blocker_skip_unstaged.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '1057_issue_status_changed_at';
BEGIN;
\ir ../migrations/1057_issue_status_changed_at.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '1056_sub_issue_delivery_events_validate';
-- 1056's down file only says that there is nothing to undo.

DELETE FROM schema_migrations WHERE version = '1055_sub_issue_delivery_events';
BEGIN;
\ir ../migrations/1055_sub_issue_delivery_events.down.sql
-- The down file puts the narrower check back as NOT VALID; before 1055 it was
-- validated. The rows that would break it are deleted just before.
ALTER TABLE issue_child_event VALIDATE CONSTRAINT issue_child_event_kind_check;
COMMIT;

DO $rollback_verify$
DECLARE
    wrong TEXT;
BEGIN
    SELECT string_agg(t, ', ') INTO wrong
      FROM unnest(ARRAY[
          'browser_push', 'idx_browser_push_user', 'idx_browser_push_expires', 'idx_comment_source_task_id'
      ]) AS t
     WHERE to_regclass(t) IS NOT NULL;
    IF wrong IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: %', wrong;
    END IF;

    SELECT string_agg(attrelid::regclass || '.' || attname, ', ') INTO wrong
      FROM pg_attribute
     WHERE NOT attisdropped
       AND (attrelid, attname) IN (
           ('issue'::regclass, 'status_changed_at'),
           ('issue_child_event'::regclass, 'previous_status')
       );
    IF wrong IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: %', wrong;
    END IF;

    SELECT string_agg(tgname, ', ') INTO wrong
      FROM pg_trigger
     WHERE NOT tgisinternal AND tgname IN ('record_child_run_end', 'issue_status_changed_at');
    IF wrong IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: %', wrong;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
         WHERE conrelid = 'issue_child_event'::regclass AND conname = 'issue_child_event_kind_check' AND convalidated
    ) THEN
        RAISE EXCEPTION 'issue_child_event_kind_check is not back';
    END IF;

    IF EXISTS (
        SELECT 1 FROM schema_migrations
         WHERE substring(version FROM '^[0-9]+')::int BETWEEN 1055 AND 1062
    ) THEN
        RAISE EXCEPTION 'schema_migrations still records some of 1055-1062';
    END IF;
END
$rollback_verify$;

\echo 'rolled back 1055-1062: the schema is that of the v0.17.4 sync again; the previous image may start'
