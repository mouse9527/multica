-- Added by the mouse9527/multica fork: undoes upstream migration 1079, picked
-- ahead of the sync that brings 1073-1078. The full procedure is in
-- docs/fork-upstream-sync.md ("2026-12-31 单独挑入：验证码每日上限").
--
-- Going back to the previous image does not need it: that image ignores the
-- table. Run it before v0190_1063_1072.sql, which refuses while 1079 is
-- applied:
--
--   psql "$DATABASE_URL" -X -f server/rollback/1079_verification_code_send.sql
--
-- with every instance of the new image stopped and drained: without the table
-- it cannot send verification codes, and refuses to delete accounts.
--
-- It refuses, before changing anything, a database with upstream migrations
-- after 1079: one of them may have changed the table, and would stay recorded
-- without it. 1073-1078 do not stop it; they do not depend on 1079.
--
-- Only the counts of codes sent in the last 24 hours are lost. It is one
-- transaction, so after a failure nothing has changed; running it again, or on
-- a database without 1079, is safe. It is complete only when it printed the
-- final "rolled back 1079" line.

\set ON_ERROR_STOP on

-- The migration runner's advisory lock (migrationAdvisoryLockKey): wait for a
-- running migration, and keep a new one out until this session ends.
SELECT pg_advisory_lock(7244554146635925501) \g /dev/null

BEGIN;

DO $rollback_checks$
DECLARE
    found TEXT;
BEGIN
    SELECT string_agg(version, ', ' ORDER BY version) INTO found
      FROM schema_migrations
     WHERE substring(version FROM '^[0-9]+')::int BETWEEN 1080 AND 8999;
    IF found IS NOT NULL THEN
        RAISE EXCEPTION 'later upstream migrations are applied (%); undo them before 1079', found;
    END IF;
END
$rollback_checks$;

DELETE FROM schema_migrations WHERE version = '1079_verification_code_send';
\ir ../migrations/1079_verification_code_send.down.sql
COMMIT;

\echo 'rolled back 1079: codes are no longer counted per day'
