-- Added by the mouse9527/multica fork: undoes the migrations of the upstream
-- v0.17.4 sync (9 of them, numbered 1046-1054), including after an interrupted
-- upgrade. The full procedure is in docs/fork-upstream-sync.md
-- ("2026-12-30 同步：v0.17.4").
--
-- Going back to the v0.17.3 image alone does not need this script: that image
-- runs on the upgraded database as it is. Run this only to take the database
-- back too, for instance before the scripts of the earlier syncs:
--
--   psql "$DATABASE_URL" -X -f server/rollback/v0174_1046_1054.sql
--
-- with every instance of the new image stopped and drained.
--
-- It refuses, before changing anything, a database that holds members' own
-- project chats or sidebar project lists, and lists how many: the chats keep
-- their messages, but nothing leads to them any more, and a later upgrade does
-- not bring the link back. To drop them all the same, add
-- -v accept_data_loss=1.
--
-- Two more things go without being counted, because losing them only shows
-- something again: who has seen the tour of the new layout, and which
-- notifications were settled by putting an agent to work.
--
-- Each version leaves schema_migrations before it is undone: after a failure or
-- a lost connection, running this again finishes the rollback, and migrating up
-- instead completes the upgrade. On a database already back at 1045 it changes
-- nothing and reports success. The rollback is complete only when it printed
-- the final "rolled back 1046-1054" line.

\set ON_ERROR_STOP on

-- The migration runner's advisory lock (migrationAdvisoryLockKey): wait for a
-- running migration, and keep a new one out until this session ends.
SELECT pg_advisory_lock(7244554146635925501) \g /dev/null

\if :{?accept_data_loss}
\else
  \set accept_data_loss 0
\endif
SELECT set_config('v0174.accept_data_loss', :'accept_data_loss', false) \g /dev/null

DO $rollback_checks$
DECLARE
    found TEXT;
    n     BIGINT;
    lost  TEXT := '';
BEGIN
    IF to_regclass('schema_migrations') IS NULL THEN
        RAISE EXCEPTION 'schema_migrations does not exist; this is not a migrated database';
    END IF;

    SELECT string_agg(version, ', ' ORDER BY version) INTO found
      FROM schema_migrations
     WHERE substring(version FROM '^[0-9]+')::int BETWEEN 1055 AND 8999;
    IF found IS NOT NULL THEN
        RAISE EXCEPTION 'later upstream migrations are applied (%); undo them before 1046-1054', found;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '1045_wakeup_change_actor') THEN
        RAISE EXCEPTION 'migration 1045_wakeup_change_actor is not applied; this is not a database the v0.17.4 sync upgraded';
    END IF;

    -- The table is absent when the upgrade stopped early or an earlier run
    -- already dropped it.
    IF to_regclass('project_member_chat') IS NOT NULL THEN
        EXECUTE 'SELECT count(*) FROM project_member_chat' INTO n;
        IF n > 0 THEN
            lost := lost || format('; %s project chat(s) of members', n);
        END IF;
    END IF;
    SELECT count(*) INTO n FROM issue_view_preference WHERE scope_type = 'v1_projects';
    IF n > 0 THEN
        lost := lost || format('; %s sidebar project list(s)', n);
    END IF;
    IF lost <> '' THEN
        IF current_setting('v0174.accept_data_loss') <> '1' THEN
            RAISE EXCEPTION 'this rollback would drop for good: %. Nothing was changed. Add -v accept_data_loss=1 to drop them', substr(lost, 3);
        END IF;
        RAISE WARNING 'dropping for good: %', substr(lost, 3);
    END IF;
END
$rollback_checks$;

DELETE FROM schema_migrations WHERE version = '1054_project_member_chat_workspace_idx';
\ir ../migrations/1054_project_member_chat_workspace_idx.down.sql

DELETE FROM schema_migrations WHERE version = '1053_inbox_item_settlement_times';
BEGIN;
\ir ../migrations/1053_inbox_item_settlement_times.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '1052_drop_agent_task_queue_claim_candidates_index';
-- An index a lost connection left half built would satisfy the down file's
-- IF NOT EXISTS, so an invalid one goes first.
SELECT EXISTS (
    SELECT 1 FROM pg_index
     WHERE indexrelid = to_regclass('idx_agent_task_queue_claim_candidates') AND NOT indisvalid
) AS half_built \gset
\if :half_built
  DROP INDEX CONCURRENTLY idx_agent_task_queue_claim_candidates;
\endif
\ir ../migrations/1052_drop_agent_task_queue_claim_candidates_index.down.sql

DELETE FROM schema_migrations WHERE version = '1051_agent_task_queue_claim_rank_idx';
\ir ../migrations/1051_agent_task_queue_claim_rank_idx.down.sql

DELETE FROM schema_migrations WHERE version = '1050_user_layout_tour';
BEGIN;
\ir ../migrations/1050_user_layout_tour.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '1049_sidebar_projects';
BEGIN;
\ir ../migrations/1049_sidebar_projects.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '1048_project_member_chat_checkin_due_idx';
\ir ../migrations/1048_project_member_chat_checkin_due_idx.down.sql

DELETE FROM schema_migrations WHERE version = '1047_project_member_chat';
BEGIN;
\ir ../migrations/1047_project_member_chat.down.sql
COMMIT;

DELETE FROM schema_migrations WHERE version = '1046_agent_task_queue_issue_unfinished_idx';
\ir ../migrations/1046_agent_task_queue_issue_unfinished_idx.down.sql

DO $rollback_verify$
DECLARE
    wrong TEXT;
BEGIN
    SELECT string_agg(t, ', ') INTO wrong
      FROM unnest(ARRAY[
          'project_member_chat', 'idx_agent_task_queue_issue_unfinished', 'idx_agent_task_queue_claim_rank'
      ]) AS t
     WHERE to_regclass(t) IS NOT NULL;
    IF wrong IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: %', wrong;
    END IF;

    SELECT string_agg(attrelid::regclass || '.' || attname, ', ') INTO wrong
      FROM pg_attribute
     WHERE NOT attisdropped
       AND (attrelid, attname) IN (
           ('"user"'::regclass, 'layout_tour_seen_at'),
           ('inbox_item'::regclass, 'settled_at'),
           ('inbox_item'::regclass, 'result_at')
       );
    IF wrong IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: %', wrong;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_index
         WHERE indexrelid = to_regclass('idx_agent_task_queue_claim_candidates') AND indisvalid
    ) THEN
        RAISE EXCEPTION 'idx_agent_task_queue_claim_candidates is not back';
    END IF;

    IF EXISTS (
        SELECT 1 FROM schema_migrations
         WHERE substring(version FROM '^[0-9]+')::int BETWEEN 1046 AND 1054
    ) THEN
        RAISE EXCEPTION 'schema_migrations still records some of 1046-1054';
    END IF;
END
$rollback_verify$;

\echo 'rolled back 1046-1054: the schema is that of the v0.17.3 sync again; the previous image may start'
