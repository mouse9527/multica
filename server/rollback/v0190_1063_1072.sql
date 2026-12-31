-- Added by the mouse9527/multica fork: undoes the migrations of the upstream
-- v0.19.0 sync (10 of them, numbered 1063-1072), including after an
-- interrupted upgrade. The full procedure is in docs/fork-upstream-sync.md
-- ("2026-12-31 同步：v0.19.0").
--
-- Run it to take the database back too, for instance before the scripts of the
-- earlier syncs:
--
--   psql "$DATABASE_URL" -X -f server/rollback/v0190_1063_1072.sql
--
-- with every instance of the new image stopped and drained.
--
-- It refuses, before changing anything:
--
--   * a database with sealed share link codes. SQL cannot open them: run
--     `agent_secrets decrypt` of the new image first. No option skips this;
--   * a database with suspended accounts, and says how many: the older version
--     knows no suspension, so they could sign in again. To go back all the
--     same, add -v accept_data_loss=1.
--
-- What 1069 did to existing share links stays: links it turned off stay off,
-- and the expiry and use limits it set stay set. Two more things go without
-- being counted: which storage limit notices were sent in this period, and why
-- a pending storage cleanup preview lists a file.
--
-- Each version leaves schema_migrations before it is undone: after a failure
-- or a lost connection, running this again finishes the rollback, and
-- migrating up instead completes the upgrade. On a database already back at
-- 1062 it changes nothing and reports success. The rollback is complete only
-- when it printed the final "rolled back 1063-1072" line.

\set ON_ERROR_STOP on

-- The migration runner's advisory lock (migrationAdvisoryLockKey): wait for a
-- running migration, and keep a new one out until this session ends.
SELECT pg_advisory_lock(7244554146635925501) \g /dev/null

\if :{?accept_data_loss}
\else
  \set accept_data_loss 0
\endif
SELECT set_config('v0190.accept_data_loss', :'accept_data_loss', false) \g /dev/null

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
     WHERE substring(version FROM '^[0-9]+')::int BETWEEN 1073 AND 8999;
    IF found IS NOT NULL THEN
        RAISE EXCEPTION 'later upstream migrations are applied (%); undo them before 1063-1072', found;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '1062_browser_push_expires_idx') THEN
        RAISE EXCEPTION 'migration 1062_browser_push_expires_idx is not applied; this is not a database the v0.19.0 sync upgraded';
    END IF;

    -- The columns are absent when the upgrade stopped early or an earlier run
    -- already dropped them.
    IF EXISTS (
        SELECT 1 FROM pg_attribute
         WHERE attrelid = 'workspace_share_link'::regclass AND attname = 'code_sealed' AND NOT attisdropped
    ) THEN
        EXECUTE 'SELECT count(*) FROM workspace_share_link WHERE code_sealed IS NOT NULL' INTO n;
        IF n > 0 THEN
            RAISE EXCEPTION '% share link code(s) are sealed. Nothing was changed. Run `agent_secrets decrypt` of the new image first', n;
        END IF;
    END IF;

    IF EXISTS (
        SELECT 1 FROM pg_attribute
         WHERE attrelid = '"user"'::regclass AND attname = 'suspended_at' AND NOT attisdropped
    ) THEN
        EXECUTE 'SELECT count(*) FROM "user" WHERE suspended_at IS NOT NULL' INTO n;
        IF n > 0 THEN
            IF current_setting('v0190.accept_data_loss') <> '1' THEN
                RAISE EXCEPTION 'this rollback would lift the suspension of % account(s). Nothing was changed. Add -v accept_data_loss=1 to let them sign in again', n;
            END IF;
            RAISE WARNING 'lifting the suspension of % account(s)', n;
        END IF;
    END IF;
END
$rollback_checks$;

DELETE FROM schema_migrations WHERE version = '1072_app_action_request_workspace_idx';
\ir ../migrations/1072_app_action_request_workspace_idx.down.sql

DELETE FROM schema_migrations WHERE version = '1071_storage_cleanup_preview_unused';
\ir ../migrations/1071_storage_cleanup_preview_unused.down.sql

DELETE FROM schema_migrations WHERE version = '1070_share_link_code_hash_uidx';
\ir ../migrations/1070_share_link_code_hash_uidx.down.sql

DELETE FROM schema_migrations WHERE version = '1069_share_link_code_hash';
-- 1069's down file reads code_sealed, so it cannot run twice.
SELECT EXISTS (
    SELECT 1 FROM pg_attribute
     WHERE attrelid = 'workspace_share_link'::regclass AND attname = 'code_sealed' AND NOT attisdropped
) AS has_code_sealed \gset
\if :has_code_sealed
BEGIN;
\ir ../migrations/1069_share_link_code_hash.down.sql
COMMIT;
\endif

DELETE FROM schema_migrations WHERE version = '1068_account_suspension';
\ir ../migrations/1068_account_suspension.down.sql

DELETE FROM schema_migrations WHERE version = '1067_entitlement_limit_overage_notified_limits';
\ir ../migrations/1067_entitlement_limit_overage_notified_limits.down.sql

DELETE FROM schema_migrations WHERE version = '1066_agent_task_queue_agent_issue_idx';
\ir ../migrations/1066_agent_task_queue_agent_issue_idx.down.sql

DELETE FROM schema_migrations WHERE version = '1065_issue_agent_creator_idx';
\ir ../migrations/1065_issue_agent_creator_idx.down.sql

DELETE FROM schema_migrations WHERE version = '1064_comment_agent_author_idx';
\ir ../migrations/1064_comment_agent_author_idx.down.sql

DELETE FROM schema_migrations WHERE version = '1063_webhook_delivery_failed_dedupe_idx';
\ir ../migrations/1063_webhook_delivery_failed_dedupe_idx.down.sql

DO $rollback_verify$
DECLARE
    wrong TEXT;
BEGIN
    SELECT string_agg(t, ', ') INTO wrong
      FROM unnest(ARRAY[
          'idx_webhook_delivery_failed_dedupe', 'idx_comment_workspace_agent_author',
          'idx_issue_workspace_agent_creator', 'idx_agent_task_queue_agent_issue',
          'workspace_share_link_code_hash_uidx', 'idx_app_action_request_workspace'
      ]) AS t
     WHERE to_regclass(t) IS NOT NULL;
    IF wrong IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: %', wrong;
    END IF;

    SELECT string_agg(attrelid::regclass || '.' || attname, ', ') INTO wrong
      FROM pg_attribute
     WHERE NOT attisdropped
       AND (attrelid, attname) IN (
           ('entitlement_limit_overage'::regclass, 'rejection_notified_limits'),
           ('"user"'::regclass, 'suspended_at'),
           ('"user"'::regclass, 'suspended_by'),
           ('"user"'::regclass, 'suspended_reason'),
           ('workspace_share_link'::regclass, 'code_hash'),
           ('workspace_share_link'::regclass, 'code_sealed'),
           ('storage_cleanup_preview_attachment'::regclass, 'unused')
       );
    IF wrong IS NOT NULL THEN
        RAISE EXCEPTION 'still present after the rollback: %', wrong;
    END IF;

    IF NOT (
        SELECT attnotnull FROM pg_attribute
         WHERE attrelid = 'workspace_share_link'::regclass AND attname = 'code'
    ) THEN
        RAISE EXCEPTION 'workspace_share_link.code is still nullable';
    END IF;

    IF EXISTS (
        SELECT 1 FROM schema_migrations
         WHERE substring(version FROM '^[0-9]+')::int BETWEEN 1063 AND 1072
    ) THEN
        RAISE EXCEPTION 'schema_migrations still records some of 1063-1072';
    END IF;
END
$rollback_verify$;

\echo 'rolled back 1063-1072: the schema is that of the v0.18.0 sync again; the previous image may start'
