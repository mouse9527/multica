-- Added by the mouse9527/multica fork (M-1011): undoes the migrations of the
-- upstream v0.16.0 sync (819-831), including after an interrupted upgrade.
-- The full procedure is in docs/fork-upstream-sync.md ("2026-12-22 同步第 1 段").
--
-- Run it with psql, from any directory, after every instance of the new image
-- has stopped:
--
--   psql "$DATABASE_URL" -X -f server/rollback/m1011_819_831.sql
--
-- Why not the migration runner's own `down`: it would roll back every
-- migration, and it skips the down file of a version that is not recorded.
-- 825's down attaches an index that 826's down builds, so when an upgrade
-- stopped after 825 and before 826 was recorded, 825's down fails; when it
-- stopped after 825 ran and before 825 was recorded, both are skipped and the
-- constraint on agent names stays gone without an error.
--
-- What this does instead:
--   * It works out how far the upgrade got from schema_migrations and also
--     undoes the next version, which may have run without being recorded.
--     825 always takes 826 with it. Every down file involved is safe to run
--     when its up never ran.
--   * It refuses, before changing anything, while two agents of a workspace
--     share a name (possible since 824/825 let an archived agent's name be
--     reused), because the old constraint cannot hold them both. Rename one
--     and run it again.
--   * CREATE / DROP INDEX CONCURRENTLY cannot run in a transaction, so this is
--     not one transaction. Each version leaves schema_migrations before its
--     down file runs: after a failure at any point, running this again
--     finishes the rollback. To go forward instead, first drop a leftover
--     agent_workspace_name_unique index (see the procedure), then migrate up.
--
--   * Running it on a database already back at 818 changes nothing, repeats the
--     final verification and reports success. So when the connection was lost
--     and it is unclear whether the last step committed, run it again.
--
-- psql stops at the first error and exits non-zero. The rollback is complete
-- only when it printed the final "rolled back 819-831" line.

\set ON_ERROR_STOP on

-- The migration runner's advisory lock (migrationAdvisoryLockKey): wait for a
-- running migration, and keep a new one out until this session ends.
SELECT pg_advisory_lock(7244554146635925501) \g /dev/null

DO $rollback_checks$
DECLARE
    newer TEXT;
    conflicts TEXT;
BEGIN
    IF to_regclass('schema_migrations') IS NULL THEN
        RAISE EXCEPTION 'schema_migrations does not exist; this is not a migrated database';
    END IF;

    SELECT string_agg(version, ', ' ORDER BY version) INTO newer
      FROM schema_migrations
     WHERE substring(version FROM '^[0-9]+')::int BETWEEN 832 AND 8999;
    IF newer IS NOT NULL THEN
        RAISE EXCEPTION 'later upstream migrations are applied (%); undo them before 819-831', newer;
    END IF;

    -- Not a refusal when none of 819-831 is recorded: an earlier run may have
    -- finished without its success line reaching the operator. A database that
    -- never got to 818 is another matter.
    IF NOT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '818_lark_app_connection_auth_version') THEN
        RAISE EXCEPTION 'migration 818_lark_app_connection_auth_version is not applied; this is not a database the v0.16.0 sync upgraded';
    END IF;

    SELECT string_agg(format('%s "%s": %s', workspace_id, name, ids), '; ') INTO conflicts
      FROM (
          SELECT workspace_id, name,
                 string_agg(id::text || CASE WHEN archived_at IS NULL THEN ' (active)' ELSE ' (archived)' END, ', ' ORDER BY archived_at NULLS FIRST, id) AS ids
            FROM agent
           GROUP BY workspace_id, name
          HAVING count(*) > 1
      ) shared;
    IF conflicts IS NOT NULL THEN
        RAISE EXCEPTION 'agents share a name in one workspace, which the constraint this restores forbids; rename one of each and run this again. Nothing was changed. %', conflicts;
    END IF;
END
$rollback_checks$;

-- bound: the last step to undo, one past the last recorded version. Step 7 is
-- 825 and 8 is 826; they are undone together. With none recorded this undoes
-- 819 again, which does nothing when its table is already gone.
SELECT CASE WHEN last_recorded = 6 THEN 8 ELSE least(last_recorded + 1, 13) END AS bound
  FROM (
      SELECT coalesce(max(v.step), 0) AS last_recorded
        FROM (VALUES
            (1, '819_cli_login_code'),
            (2, '820_issue_wakeup_pr_conflicts_index'),
            (3, '821_task_usage_hourly_rollup_hour_range'),
            (4, '822_github_pr_open_draft_idx'),
            (5, '823_github_pr_check_run_incomplete_idx'),
            (6, '824_agent_active_name_unique_idx'),
            (7, '825_agent_drop_name_unique_constraint'),
            (8, '826_agent_name_unique_rollback_idx'),
            (9, '827_cli_login_code_consumed_at'),
            (10, '828_cli_login_code_challenge_idx'),
            (11, '829_cli_login_code_user_idx'),
            (12, '830_cli_login_code_unredeemed_expires_idx'),
            (13, '831_cli_login_code_consumed_idx')
        ) AS v (step, version)
        JOIN schema_migrations m ON m.version = v.version
  ) AS progress \gset

SELECT :bound >= 13 AS undo_831,
       :bound >= 12 AS undo_830,
       :bound >= 11 AS undo_829,
       :bound >= 10 AS undo_828,
       :bound >= 9 AS undo_827,
       :bound >= 8 AS undo_826,
       :bound >= 7 AS undo_825,
       :bound >= 6 AS undo_824,
       :bound >= 5 AS undo_823,
       :bound >= 4 AS undo_822,
       :bound >= 3 AS undo_821,
       :bound >= 2 AS undo_820,
       :bound >= 1 AS undo_819 \gset

\if :undo_831
DELETE FROM schema_migrations WHERE version = '831_cli_login_code_consumed_idx';
\ir ../migrations/831_cli_login_code_consumed_idx.down.sql
\endif

\if :undo_830
DELETE FROM schema_migrations WHERE version = '830_cli_login_code_unredeemed_expires_idx';
\ir ../migrations/830_cli_login_code_unredeemed_expires_idx.down.sql
\endif

\if :undo_829
DELETE FROM schema_migrations WHERE version = '829_cli_login_code_user_idx';
\ir ../migrations/829_cli_login_code_user_idx.down.sql
\endif

\if :undo_828
DELETE FROM schema_migrations WHERE version = '828_cli_login_code_challenge_idx';
\ir ../migrations/828_cli_login_code_challenge_idx.down.sql
\endif

\if :undo_827
DELETE FROM schema_migrations WHERE version = '827_cli_login_code_consumed_at';
\ir ../migrations/827_cli_login_code_consumed_at.down.sql
\endif

\if :undo_826
DELETE FROM schema_migrations WHERE version = '826_agent_name_unique_rollback_idx';
-- An interrupted build leaves an INVALID index that IF NOT EXISTS would keep.
SELECT format('DROP INDEX CONCURRENTLY %s', i.indexrelid::regclass)
  FROM pg_index i
 WHERE i.indexrelid = to_regclass('agent_workspace_name_unique')
   AND NOT i.indisvalid \gexec
\ir ../migrations/826_agent_name_unique_rollback_idx.down.sql
\endif

\if :undo_825
-- One transaction: 825's down bounds its lock wait with SET LOCAL.
BEGIN;
DELETE FROM schema_migrations WHERE version = '825_agent_drop_name_unique_constraint';
\ir ../migrations/825_agent_drop_name_unique_constraint.down.sql
COMMIT;
\endif

\if :undo_824
DELETE FROM schema_migrations WHERE version = '824_agent_active_name_unique_idx';
\ir ../migrations/824_agent_active_name_unique_idx.down.sql
\endif

\if :undo_823
DELETE FROM schema_migrations WHERE version = '823_github_pr_check_run_incomplete_idx';
\ir ../migrations/823_github_pr_check_run_incomplete_idx.down.sql
\endif

\if :undo_822
DELETE FROM schema_migrations WHERE version = '822_github_pr_open_draft_idx';
\ir ../migrations/822_github_pr_open_draft_idx.down.sql
\endif

\if :undo_821
DELETE FROM schema_migrations WHERE version = '821_task_usage_hourly_rollup_hour_range';
\ir ../migrations/821_task_usage_hourly_rollup_hour_range.down.sql
\endif

\if :undo_820
DELETE FROM schema_migrations WHERE version = '820_issue_wakeup_pr_conflicts_index';
\ir ../migrations/820_issue_wakeup_pr_conflicts_index.down.sql
\endif

\if :undo_819
DELETE FROM schema_migrations WHERE version = '819_cli_login_code';
\ir ../migrations/819_cli_login_code.down.sql
\endif

DO $rollback_verify$
DECLARE
    leftover TEXT;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
         WHERE conrelid = 'agent'::regclass
           AND conname = 'agent_workspace_name_unique'
           AND contype = 'u'
           AND convalidated
    ) THEN
        RAISE EXCEPTION 'the constraint agent_workspace_name_unique was not restored';
    END IF;

    -- 821 reads each dirty hour through a dirty_hours CTE, 755 does not have it.
    IF NOT EXISTS (
        SELECT 1 FROM pg_proc
         WHERE oid = to_regprocedure('rollup_task_usage_hourly_window(timestamptz, timestamptz)')
           AND prosrc NOT LIKE '%dirty_hours%'
    ) THEN
        RAISE EXCEPTION 'rollup_task_usage_hourly_window is not the version from before 821';
    END IF;

    SELECT string_agg(name, ', ') INTO leftover
      FROM unnest(ARRAY[
          'cli_login_code',
          'idx_issue_wakeup_pr_conflicts_issue',
          'idx_github_pull_request_open_draft',
          'idx_github_pull_request_check_run_incomplete',
          'agent_workspace_active_name_unique'
      ]) AS name
     WHERE to_regclass(name) IS NOT NULL;
    IF leftover IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: %', leftover;
    END IF;

    IF EXISTS (
        SELECT 1 FROM schema_migrations
         WHERE substring(version FROM '^[0-9]+')::int BETWEEN 819 AND 831
    ) THEN
        RAISE EXCEPTION 'schema_migrations still records some of 819-831';
    END IF;
END
$rollback_verify$;

\echo 'rolled back 819-831: agent names are unique per workspace again, archived agents included; the previous image may start'
