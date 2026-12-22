-- Added by the mouse9527/multica fork (M-1008): undoes the migration of the
-- upstream v0.16.1 sync (832), including after an interrupted upgrade.
-- The full procedure is in docs/fork-upstream-sync.md ("2026-12-22 同步第 2 段").
--
-- 832 only adds an index, so the previous image runs on an upgraded database
-- as it is. This is needed only to go back further: the scripts of earlier
-- syncs (m1011_819_831.sql) refuse a database with later upstream migrations.
--
-- Run it with psql, from any directory, after every instance of the new image
-- has stopped:
--
--   psql "$DATABASE_URL" -X -f server/rollback/m1008_832.sql
--
-- The record goes first and the down file is DROP INDEX IF EXISTS, so running
-- this again after a failure or a lost connection finishes it, and running it
-- on a database that is already back at 831 changes nothing and reports
-- success. The rollback is complete only when it printed the final
-- "rolled back 832" line.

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
     WHERE substring(version FROM '^[0-9]+')::int BETWEEN 833 AND 8999;
    IF newer IS NOT NULL THEN
        RAISE EXCEPTION 'later upstream migrations are applied (%); undo them before 832', newer;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '831_cli_login_code_consumed_idx') THEN
        RAISE EXCEPTION 'migration 831_cli_login_code_consumed_idx is not applied; this is not a database the v0.16.1 sync upgraded';
    END IF;
END
$rollback_checks$;

DELETE FROM schema_migrations WHERE version = '832_activity_log_status_changed_idx';
\ir ../migrations/832_activity_log_status_changed_idx.down.sql

DO $rollback_verify$
BEGIN
    IF to_regclass('idx_activity_log_status_changed') IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: idx_activity_log_status_changed';
    END IF;
    IF EXISTS (SELECT 1 FROM schema_migrations WHERE version = '832_activity_log_status_changed_idx') THEN
        RAISE EXCEPTION 'schema_migrations still records 832';
    END IF;
END
$rollback_verify$;

\echo 'rolled back 832: the activity log index of the v0.16.1 sync is gone'
