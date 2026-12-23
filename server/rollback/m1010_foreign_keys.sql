-- Added by the mouse9527/multica fork (M-1010): puts back the 51 foreign keys
-- the upstream v0.17.1 sync drops (migrations 906 and 908-950). Upstream's own
-- down files leave them dropped, because its application deletes the child rows
-- itself. The previous image does not: it relies on the keys, and without them
-- deleting a workspace leaves its members, agents, tokens and more behind.
--
-- m1010_858_963.sql includes this file. Run it on its own when only the image
-- goes back and the database stays upgraded, with every instance of the new
-- image stopped (see docs/fork-upstream-sync.md, "2026-12-23 同步第 4 段"):
--
--   psql "$DATABASE_URL" -X -f server/rollback/m1010_foreign_keys.sql
--
-- It refuses, before changing anything, data the previous image would mishandle
-- (m1010_gate.sql). The previous image may start only after the final
-- "restored the 51 foreign keys" line.
--
-- Each key is one transaction. A row whose parent no longer exists gets what
-- the key would have done when the parent was deleted: CASCADE deletes it, SET
-- NULL clears the column. For RESTRICT and NO ACTION keys, which would have
-- kept the parent, it stops instead and names the key. Then the key is
-- validated, so the schema is exactly the previous one.
--
-- Each version leaves schema_migrations before its keys come back: after a
-- failure or a lost connection, run this again; to go forward instead, migrate
-- up, which drops the keys again. Keys that are already there are left alone.

\set ON_ERROR_STOP on

-- The migration runner's advisory lock (migrationAdvisoryLockKey). Taking it
-- twice in one session, as when m1010_858_963.sql includes this file, is fine.
SELECT pg_advisory_lock(7244554146635925501) \g /dev/null

\ir m1010_gate.sql

CREATE OR REPLACE FUNCTION pg_temp.m1010_restore_key(child TEXT, col TEXT, parent TEXT, action TEXT)
RETURNS VOID LANGUAGE plpgsql AS $m1010$
DECLARE
    key_name TEXT := child || '_' || col || '_fkey';
    orphans  TEXT := format('c.%1$I IS NOT NULL AND NOT EXISTS (SELECT 1 FROM %2$I p WHERE p.id = c.%1$I)', col, parent);
    n        BIGINT;
BEGIN
    SET LOCAL lock_timeout = '10s';
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conrelid = format('%I', child)::regclass AND conname = key_name
    ) THEN
        -- NOT VALID first: from here on no new orphan can appear, and the
        -- existing ones are dealt with before the key is validated.
        EXECUTE format('ALTER TABLE %I ADD CONSTRAINT %I FOREIGN KEY (%I) REFERENCES %I(id) ON DELETE %s NOT VALID',
                       child, key_name, col, parent, action);
    END IF;
    IF action = 'CASCADE' THEN
        EXECUTE format('DELETE FROM %I c WHERE ', child) || orphans;
    ELSIF action = 'SET NULL' THEN
        EXECUTE format('UPDATE %I c SET %I = NULL WHERE ', child, col) || orphans;
    ELSE
        EXECUTE format('SELECT count(*) FROM %I c WHERE ', child) || orphans INTO n;
        IF n > 0 THEN
            RAISE EXCEPTION '% row(s) of %.% point at a missing %; correct them by hand, then run this again', n, child, col, parent;
        END IF;
    END IF;
    GET DIAGNOSTICS n = ROW_COUNT;
    IF action IN ('CASCADE', 'SET NULL') AND n > 0 THEN
        RAISE WARNING '%: % row(s) pointed at a missing % (ON DELETE %)', key_name, n, parent, action;
    END IF;
    EXECUTE format('ALTER TABLE %I VALIDATE CONSTRAINT %I', child, key_name);
END
$m1010$;

DELETE FROM schema_migrations WHERE version = '932_drop_squad_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('squad', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '909_drop_agent_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('agent', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '910_drop_agent_runtime_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('agent_runtime', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '908_drop_activity_log_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('activity_log', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '911_drop_attachment_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('attachment', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '912_drop_autopilot_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('autopilot', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '913_drop_chat_session_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('chat_session', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '914_drop_comment_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('comment', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '915_drop_comment_reaction_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('comment_reaction', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '916_drop_daemon_token_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('daemon_token', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '917_drop_feedback_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('feedback', 'workspace_id', 'workspace', 'SET NULL') \g /dev/null

DELETE FROM schema_migrations WHERE version = '918_drop_github_installation_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('github_installation', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '919_drop_github_pull_request_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('github_pull_request', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '920_drop_inbox_item_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('inbox_item', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '921_drop_issue_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('issue', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '922_drop_issue_label_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('issue_label', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '923_drop_issue_reaction_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('issue_reaction', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '924_drop_lark_binding_token_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('lark_binding_token', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '925_drop_lark_installation_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('lark_installation', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '926_drop_member_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('member', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '927_drop_notification_preference_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('notification_preference', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '928_drop_pinned_item_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('pinned_item', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '929_drop_project_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('project', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '930_drop_project_resource_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('project_resource', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '931_drop_skill_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('skill', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '933_drop_task_token_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('task_token', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '934_drop_webhook_delivery_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('webhook_delivery', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '935_drop_workspace_invitation_workspace_foreign_key';
SELECT pg_temp.m1010_restore_key('workspace_invitation', 'workspace_id', 'workspace', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '906_drop_autopilot_trigger_foreign_keys';
SELECT pg_temp.m1010_restore_key('autopilot_run', 'trigger_id', 'autopilot_trigger', 'SET NULL') \g /dev/null
SELECT pg_temp.m1010_restore_key('webhook_delivery', 'trigger_id', 'autopilot_trigger', 'CASCADE') \g /dev/null
SELECT pg_temp.m1010_restore_key('webhook_delivery', 'replayed_from_delivery_id', 'webhook_delivery', 'SET NULL') \g /dev/null

DELETE FROM schema_migrations WHERE version = '936_drop_chat_session_user_foreign_key';
SELECT pg_temp.m1010_restore_key('chat_session', 'creator_id', 'user', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '937_drop_feedback_user_foreign_key';
SELECT pg_temp.m1010_restore_key('feedback', 'user_id', 'user', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '938_drop_github_installation_user_foreign_key';
SELECT pg_temp.m1010_restore_key('github_installation', 'connected_by_id', 'user', 'SET NULL') \g /dev/null

DELETE FROM schema_migrations WHERE version = '939_drop_lark_installation_user_foreign_key';
SELECT pg_temp.m1010_restore_key('lark_installation', 'installer_user_id', 'user', 'RESTRICT') \g /dev/null

DELETE FROM schema_migrations WHERE version = '940_drop_member_user_foreign_key';
SELECT pg_temp.m1010_restore_key('member', 'user_id', 'user', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '941_drop_notification_preference_user_foreign_key';
SELECT pg_temp.m1010_restore_key('notification_preference', 'user_id', 'user', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '942_drop_personal_access_token_user_foreign_key';
SELECT pg_temp.m1010_restore_key('personal_access_token', 'user_id', 'user', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '943_drop_pinned_item_user_foreign_key';
SELECT pg_temp.m1010_restore_key('pinned_item', 'user_id', 'user', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '944_drop_skill_user_foreign_key';
SELECT pg_temp.m1010_restore_key('skill', 'created_by', 'user', 'NO ACTION') \g /dev/null

DELETE FROM schema_migrations WHERE version = '945_drop_task_token_user_foreign_key';
SELECT pg_temp.m1010_restore_key('task_token', 'user_id', 'user', 'CASCADE') \g /dev/null

DELETE FROM schema_migrations WHERE version = '946_drop_workspace_invitation_user_foreign_keys';
SELECT pg_temp.m1010_restore_key('workspace_invitation', 'invitee_user_id', 'user', 'NO ACTION') \g /dev/null
SELECT pg_temp.m1010_restore_key('workspace_invitation', 'inviter_id', 'user', 'NO ACTION') \g /dev/null

DELETE FROM schema_migrations WHERE version = '947_drop_agent_user_foreign_keys';
SELECT pg_temp.m1010_restore_key('agent', 'archived_by', 'user', 'NO ACTION') \g /dev/null
SELECT pg_temp.m1010_restore_key('agent', 'owner_id', 'user', 'NO ACTION') \g /dev/null

DELETE FROM schema_migrations WHERE version = '948_drop_agent_runtime_user_foreign_key';
SELECT pg_temp.m1010_restore_key('agent_runtime', 'owner_id', 'user', 'NO ACTION') \g /dev/null

DELETE FROM schema_migrations WHERE version = '949_drop_agent_task_queue_autopilot_run_foreign_key';
SELECT pg_temp.m1010_restore_key('agent_task_queue', 'autopilot_run_id', 'autopilot_run', 'SET NULL') \g /dev/null

DELETE FROM schema_migrations WHERE version = '950_drop_squad_autopilot_run_and_pull_request_foreign_keys';
SELECT pg_temp.m1010_restore_key('webhook_delivery', 'autopilot_run_id', 'autopilot_run', 'SET NULL') \g /dev/null
SELECT pg_temp.m1010_restore_key('autopilot_run', 'squad_id', 'squad', 'SET NULL') \g /dev/null
SELECT pg_temp.m1010_restore_key('github_pull_request_check_suite', 'pr_id', 'github_pull_request', 'CASCADE') \g /dev/null
SELECT pg_temp.m1010_restore_key('issue_pull_request', 'pull_request_id', 'github_pull_request', 'CASCADE') \g /dev/null

DO $m1010_verify$
DECLARE
    n BIGINT;
BEGIN
    SELECT count(*) INTO n
      FROM (VALUES
          ('squad', 'squad_workspace_id_fkey'),
          ('agent', 'agent_workspace_id_fkey'),
          ('agent_runtime', 'agent_runtime_workspace_id_fkey'),
          ('activity_log', 'activity_log_workspace_id_fkey'),
          ('attachment', 'attachment_workspace_id_fkey'),
          ('autopilot', 'autopilot_workspace_id_fkey'),
          ('chat_session', 'chat_session_workspace_id_fkey'),
          ('comment', 'comment_workspace_id_fkey'),
          ('comment_reaction', 'comment_reaction_workspace_id_fkey'),
          ('daemon_token', 'daemon_token_workspace_id_fkey'),
          ('feedback', 'feedback_workspace_id_fkey'),
          ('github_installation', 'github_installation_workspace_id_fkey'),
          ('github_pull_request', 'github_pull_request_workspace_id_fkey'),
          ('inbox_item', 'inbox_item_workspace_id_fkey'),
          ('issue', 'issue_workspace_id_fkey'),
          ('issue_label', 'issue_label_workspace_id_fkey'),
          ('issue_reaction', 'issue_reaction_workspace_id_fkey'),
          ('lark_binding_token', 'lark_binding_token_workspace_id_fkey'),
          ('lark_installation', 'lark_installation_workspace_id_fkey'),
          ('member', 'member_workspace_id_fkey'),
          ('notification_preference', 'notification_preference_workspace_id_fkey'),
          ('pinned_item', 'pinned_item_workspace_id_fkey'),
          ('project', 'project_workspace_id_fkey'),
          ('project_resource', 'project_resource_workspace_id_fkey'),
          ('skill', 'skill_workspace_id_fkey'),
          ('task_token', 'task_token_workspace_id_fkey'),
          ('webhook_delivery', 'webhook_delivery_workspace_id_fkey'),
          ('workspace_invitation', 'workspace_invitation_workspace_id_fkey'),
          ('autopilot_run', 'autopilot_run_trigger_id_fkey'),
          ('webhook_delivery', 'webhook_delivery_trigger_id_fkey'),
          ('webhook_delivery', 'webhook_delivery_replayed_from_delivery_id_fkey'),
          ('chat_session', 'chat_session_creator_id_fkey'),
          ('feedback', 'feedback_user_id_fkey'),
          ('github_installation', 'github_installation_connected_by_id_fkey'),
          ('lark_installation', 'lark_installation_installer_user_id_fkey'),
          ('member', 'member_user_id_fkey'),
          ('notification_preference', 'notification_preference_user_id_fkey'),
          ('personal_access_token', 'personal_access_token_user_id_fkey'),
          ('pinned_item', 'pinned_item_user_id_fkey'),
          ('skill', 'skill_created_by_fkey'),
          ('task_token', 'task_token_user_id_fkey'),
          ('workspace_invitation', 'workspace_invitation_invitee_user_id_fkey'),
          ('workspace_invitation', 'workspace_invitation_inviter_id_fkey'),
          ('agent', 'agent_archived_by_fkey'),
          ('agent', 'agent_owner_id_fkey'),
          ('agent_runtime', 'agent_runtime_owner_id_fkey'),
          ('agent_task_queue', 'agent_task_queue_autopilot_run_id_fkey'),
          ('webhook_delivery', 'webhook_delivery_autopilot_run_id_fkey'),
          ('autopilot_run', 'autopilot_run_squad_id_fkey'),
          ('github_pull_request_check_suite', 'github_pull_request_check_suite_pr_id_fkey'),
          ('issue_pull_request', 'issue_pull_request_pull_request_id_fkey')
      ) AS want (child, key_name)
      JOIN pg_constraint k ON k.conrelid = want.child::regclass AND k.conname = want.key_name
     WHERE k.contype = 'f' AND k.convalidated;
    IF n <> 51 THEN
        RAISE EXCEPTION 'only % of the 51 foreign keys are back', n;
    END IF;
END
$m1010_verify$;

\echo 'restored the 51 foreign keys migrations 906 and 908-950 dropped'
