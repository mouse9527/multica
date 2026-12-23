#!/usr/bin/env bash
# Fork-only (not present upstream), M-1010: checks rolling back the migrations
# of the upstream v0.17.1 sync (90, numbered 858-963) with
# server/rollback/m1010_858_963.sql and the m1010_foreign_keys.sql and
# m1010_gate.sql it includes, through a real psql. Sourced by scripts/fork-migrations-roundtrip.sh after
# the scripts of the earlier syncs, whose helpers and m1009_upgraded database
# (at 857) it uses. See docs/fork-ci.md.
#
#   1. the migration runner's own down, then up. Upstream's down files leave
#      the dropped foreign keys out, so only the result of up is compared;
#   2. the script from every point an upgrade can stop at: each version
#      executed but not recorded in schema_migrations, and every tenth one
#      recorded as well;
#   3. both files cut off after a sample of the statements that change
#      something: running the script again finishes, and migrating up instead
#      completes the upgrade with the projects, autopilots and chats it had;
#   4. the foreign keys alone, for a rollback that changes only the image: rows
#      without a parent get what the key would have done, a key that would have
#      kept the parent stops the script, and migrating up drops the keys again;
#   5. a project that used the workbench stops both scripts, with schema and
#      data unchanged, for each thing it leaves behind on its own: hidden
#      prompts, a paused autopilot that targets the main chat, a main chat
#      without prompts, and Lead Agent settings without a main chat;
#   6. secret scanning findings and automatic redaction: they stop the full
#      rollback, and the documented backup puts them back after migrating up;
#   7. a database already at 857: success, nothing changed;
#   8. a later upstream migration, or a database not at 857: refused;
#   9. 858-963, then the previous syncs' scripts down to 818.
# Each rollback must leave the schema and schema_migrations of a database that
# never had 858-963, and migrating up again must give the upgraded schema.

# shellcheck disable=SC2154 # set by fork-migrations-roundtrip.sh

M1010_FIRST=858
M1010_LAST=963
M1010_COUNT=90

m1010_psql_file() {
  psql "${DB_URL_PREFIX}$1${DB_URL_QUERY}" -X -q -f "$2"
}

m1010_rollback() {
  m1010_psql_file "$1" "$head_repo/server/rollback/m1010_858_963.sql"
}

m1010_restore_keys() {
  m1010_psql_file "$1" "$head_repo/server/rollback/m1010_foreign_keys.sql"
}

# A run counts only when it exits 0 and prints its final line.
m1010_rollback_succeeds() {
  m1011_quiet m1010_rollback "$1" || return 1
  if ! grep -q '^rolled back 858-963' "$work_dir/m1011.log"; then
    echo "exit 0 without the final line"
    return 1
  fi
}

m1010_restore_keys_succeeds() {
  m1011_quiet m1010_restore_keys "$1" || return 1
  if ! grep -q '^restored the 51 foreign keys' "$work_dir/m1011.log"; then
    echo "exit 0 without the final line"
    return 1
  fi
}

# m1010_fails <label> <function> <db> <expected message>
m1010_fails() {
  if "$2" "$3" >"$work_dir/m1011.log" 2>&1 || ! grep -qF "$4" "$work_dir/m1011.log"; then
    tail -n 40 "$work_dir/m1011.log"
    m1011_fail "$1: want a failure saying: $4"
  else
    echo "PASS  $1"
  fi
}

# m1010_query <label> <db> <expected> <sql>
m1010_query() {
  local got
  got=$(echo "$4" | m1011_psql "$2" -A -t)
  if [ "$got" = "$3" ]; then
    echo "PASS  $1"
  else
    m1011_fail "$1: got '$got', want '$3'"
  fi
}

# m1010_check_down <label> <db>: the database looks as if 858-963 never ran.
m1010_check_down() {
  dump_schema "$2" m1010-down
  m1011_recorded "$2" m1010-down
  compare "$1-schema" m1009-upgraded m1010-down
  compare "$1-recorded" m1010-before-recorded m1010-down-recorded
}

# m1010_check_up <label> <db>: migrating up again completes the upgrade.
m1010_check_up() {
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/m1010-full" "$2" up || {
    m1011_fail "$1-up"
    return
  }
  dump_schema "$2" m1010-reup
  compare "$1-up" m1010-upgraded m1010-reup
}

# m1010_data <db> <name>: the rows a rollback and a new upgrade must keep. Left
# out are the project columns the rollback documents as starting over.
m1010_data() {
  m1011_psql "$1" -A -t >"$out_dir/$2.sql" <<'SQL'
SELECT kind || ' ' || row_data::text FROM (
    SELECT 'autopilot' AS kind, to_jsonb(a) AS row_data FROM autopilot a
    UNION ALL
    SELECT 'project', to_jsonb(p) - 'description_revision' - 'overview_updated_at' - 'resources_updated_at' FROM project p
    UNION ALL SELECT 'chat_session', to_jsonb(c) FROM chat_session c
    UNION ALL SELECT 'chat_message', to_jsonb(m) FROM chat_message m
    UNION ALL SELECT 'secret_scan_setting', to_jsonb(s) FROM secret_scan_setting s
    UNION ALL SELECT 'secret_finding', to_jsonb(f) FROM secret_finding f
) kept ORDER BY 1;
SQL
}

# m1010_refused <label> <function> <db> <expected message>: the script refuses,
# and neither the schema, the recorded versions nor the data change.
m1010_refused() {
  m1011_recorded "$3" m1010-refused-before
  m1010_data "$3" m1010-refused-data-before
  m1010_fails "$1" "$2" "$3" "$4"
  dump_schema "$3" m1010-refused
  m1011_recorded "$3" m1010-refused-after
  m1010_data "$3" m1010-refused-data-after
  compare "$1-schema-unchanged" m1010-upgraded m1010-refused
  compare "$1-recorded-unchanged" m1010-refused-before-recorded m1010-refused-after-recorded
  compare "$1-data-unchanged" m1010-refused-data-before m1010-refused-data-after
}

# m1010_check_cuts <file> <pattern> <step> <expected statements>: cuts the file
# off after every <step>th statement matching the pattern, the last included.
m1010_check_cuts() {
  local file=$1 pattern=$2 step=$3 want=$4 db=m1010_case line label index=0 lines=()
  mapfile -t lines < <(grep -nE "$pattern" "$head_repo/server/rollback/$file.sql" | cut -d: -f1)
  if [ "${#lines[@]}" -ne "$want" ]; then
    m1011_fail "m1010-cut-$file: ${#lines[@]} statements, want $want"
    return
  fi
  for line in "${lines[@]}"; do
    index=$((index + 1))
    if [ $((index % step)) -ne 0 ] && [ "$index" -ne "$want" ]; then
      continue
    fi
    label="m1010-cut-$file-line-$line"
    {
      head -n "$line" "$head_repo/server/rollback/$file.sql"
      echo '\quit'
    } >"$work_dir/m1010-cut/rollback/cut.sql"
    m1011_clone m1010_seeded "$db"
    if ! m1011_quiet m1010_psql_file "$db" "$work_dir/m1010-cut/rollback/cut.sql"; then
      m1011_fail "$label"
      continue
    fi
    m1011_clone "$db" m1010_forward
    if m1010_rollback_succeeds "$db"; then
      m1010_check_down "$label-rerun" "$db"
    else
      m1011_fail "$label-rerun"
    fi
    m1010_check_up "$label-forward" m1010_forward
    m1010_data m1010_forward m1010-forward-data
    compare "$label-forward-data" m1010-seeded-data m1010-forward-data
  done
}

check_rollback_m1010() {
  local db=m1010_case version number states state label index=0 versions=()

  mkdir -p "$work_dir/m1010-down/migrations"
  cp -R "$work_dir/m1009-full" "$work_dir/m1010-full"
  while IFS= read -r version; do
    number=$((10#${version%%_*}))
    if [ "$number" -ge "$M1010_FIRST" ] && [ "$number" -le "$M1010_LAST" ]; then
      versions+=("$version")
      cp "$head_migrations/$version.up.sql" "$work_dir/m1010-full/migrations/"
      cp "$head_migrations/$version.down.sql" "$work_dir/m1010-down/migrations/"
    fi
  done <"$work_dir/head-versions"
  if [ "${#versions[@]}" -ne "$M1010_COUNT" ]; then
    m1011_fail "m1010: found ${#versions[@]} migrations in 858-963, want $M1010_COUNT"
    return
  fi

  echo "::group::M-1010: databases before and after 858-963"
  m1011_recorded m1009_upgraded m1010-before
  m1011_clone m1009_upgraded m1010_upgraded
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/m1010-full" m1010_upgraded up
  dump_schema m1010_upgraded m1010-upgraded
  echo "::endgroup::"
  if ! grep -q chat_session_agent_state "$out_dir/m1010-upgraded.sql" ||
    grep -q issue_workspace_id_fkey "$out_dir/m1010-upgraded.sql"; then
    m1011_fail "m1010: 858-963 did not change the schema as expected"
    return
  fi

  # 1. The runner's own down and up.
  m1011_clone m1010_upgraded "$db"
  if m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/m1010-down" "$db" down; then
    m1010_check_up m1010-runner "$db"
  else
    m1011_fail "m1010-runner-down"
  fi

  # 2. The rollback script from every point an upgrade can stop at.
  cp -R "$work_dir/m1009-full" "$work_dir/m1010-partial"
  for version in "${versions[@]}"; do
    cp "$head_migrations/$version.up.sql" "$work_dir/m1010-partial/migrations/"
    index=$((index + 1))
    states=unrecorded
    if [ $((index % 10)) -eq 0 ]; then
      states="recorded unrecorded"
    fi
    for state in $states; do
      label="m1010-stopped-at-${version%%_*}-$state"
      m1011_clone m1009_upgraded "$db"
      m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/m1010-partial" "$db" up
      if [ "$state" = unrecorded ]; then
        echo "DELETE FROM schema_migrations WHERE version = '$version';" | m1011_psql "$db"
      fi
      if m1010_rollback_succeeds "$db"; then
        m1010_check_down "$label" "$db"
        m1010_check_up "$label" "$db"
      else
        m1011_fail "$label"
      fi
    done
  done

  # 3. Both files cut off (see scripts/fork-rollback-m1011.sh for how a cut
  # copy works). The main file includes the other one.
  m1011_clone m1010_upgraded m1010_seeded
  m1011_psql m1010_seeded <<'SQL'
INSERT INTO "user" (id, name, email)
VALUES ('00000000-0000-0000-0000-000000000b10', 'Rollback', 'rollback-m1010@example.test');
INSERT INTO workspace (id, name, slug)
VALUES ('00000000-0000-0000-0000-000000000a10', 'Rollback', 'rollback-m1010');
INSERT INTO agent_runtime (id, workspace_id, name, runtime_mode, provider, owner_id)
VALUES ('00000000-0000-0000-0000-000000000c10', '00000000-0000-0000-0000-000000000a10', 'Rollback', 'local', 'claude', '00000000-0000-0000-0000-000000000b10');
INSERT INTO agent (id, workspace_id, name, runtime_mode, runtime_id, owner_id)
VALUES ('00000000-0000-0000-0000-000000000e10', '00000000-0000-0000-0000-000000000a10', 'Lead', 'local', '00000000-0000-0000-0000-000000000c10', '00000000-0000-0000-0000-000000000b10');
INSERT INTO project (id, workspace_id, title, description, description_revision)
VALUES ('00000000-0000-0000-0000-000000000910', '00000000-0000-0000-0000-000000000a10', 'Project', 'kept', 3);
INSERT INTO chat_session (id, workspace_id, agent_id, creator_id, title, session_id)
VALUES ('00000000-0000-0000-0000-000000000810', '00000000-0000-0000-0000-000000000a10', '00000000-0000-0000-0000-000000000e10', '00000000-0000-0000-0000-000000000b10', 'Chat', 'session');
INSERT INTO chat_message (chat_session_id, role, content)
VALUES ('00000000-0000-0000-0000-000000000810', 'user', 'hello');
INSERT INTO autopilot (id, workspace_id, project_id, title, assignee_id, execution_mode, created_by_type, created_by_id)
VALUES ('00000000-0000-0000-0000-000000000f10', '00000000-0000-0000-0000-000000000a10', '00000000-0000-0000-0000-000000000910', 'Daily check', '00000000-0000-0000-0000-000000000e10', 'run_only', 'member', '00000000-0000-0000-0000-000000000b10');
SQL
  m1010_data m1010_seeded m1010-seeded-data
  mkdir -p "$work_dir/m1010-cut/rollback"
  ln -s "$(CDPATH="" cd -- "$head_migrations" && pwd)" "$work_dir/m1010-cut/migrations"
  cp "$head_repo/server/rollback/m1010_foreign_keys.sql" "$head_repo/server/rollback/m1010_gate.sql" \
    "$work_dir/m1010-cut/rollback/"
  m1010_check_cuts m1010_858_963 '^(DELETE FROM schema_migrations |\\ir )' 4 94
  m1010_check_cuts m1010_foreign_keys '^(DELETE FROM schema_migrations |SELECT pg_temp\.)' 6 95

  # 4. The foreign keys alone, on rows whose parents are gone.
  m1011_clone m1010_upgraded "$db"
  m1011_psql "$db" <<'SQL'
INSERT INTO "user" (id, name, email)
VALUES ('00000000-0000-0000-0000-000000000b10', 'Rollback', 'rollback-m1010@example.test');
INSERT INTO workspace (id, name, slug)
VALUES ('00000000-0000-0000-0000-000000000a10', 'Rollback', 'rollback-m1010');
INSERT INTO member (workspace_id, user_id, role)
VALUES ('00000000-0000-0000-0000-000000000a10', '00000000-0000-0000-0000-000000000b10', 'owner'),
       ('00000000-0000-0000-0000-00000000dead', '00000000-0000-0000-0000-000000000b10', 'owner');
INSERT INTO feedback (user_id, workspace_id, message)
VALUES ('00000000-0000-0000-0000-000000000b10', '00000000-0000-0000-0000-00000000dead', 'kept');
INSERT INTO skill (id, workspace_id, name, description, content, created_by)
VALUES ('00000000-0000-0000-0000-000000000d10', '00000000-0000-0000-0000-000000000a10', 'Orphan', '', '', '00000000-0000-0000-0000-00000000beef');
SQL
  m1010_fails m1010-keys-restricting-orphan-stops m1010_restore_keys "$db" '1 row(s) of skill.created_by point at a missing user'
  echo "UPDATE skill SET created_by = NULL WHERE id = '00000000-0000-0000-0000-000000000d10';" | m1011_psql "$db"
  if m1010_restore_keys_succeeds "$db"; then
    echo "PASS  m1010-keys-alone"
    m1010_query m1010-keys-cascade-orphan-deleted "$db" 1 'SELECT count(*) FROM member;'
    m1010_query m1010-keys-set-null-orphan-kept "$db" 1 'SELECT count(*) FROM feedback WHERE workspace_id IS NULL;'
    echo "DELETE FROM workspace WHERE id = '00000000-0000-0000-0000-000000000a10';" | m1011_psql "$db"
    m1010_query m1010-keys-cascade-again "$db" 0 'SELECT (SELECT count(*) FROM member) + (SELECT count(*) FROM skill);'
    m1010_check_up m1010-keys-alone "$db"
  else
    m1011_fail "m1010-keys-alone"
  fi

  # 5. The project workbench, with a real main chat as the autopilot's target.
  m1011_clone m1010_seeded "$db"
  m1011_psql "$db" <<'SQL'
UPDATE chat_session SET is_project_main = TRUE, project_id = '00000000-0000-0000-0000-000000000910';
UPDATE project SET lead_agent_id = '00000000-0000-0000-0000-000000000e10',
                   chat_session_id = '00000000-0000-0000-0000-000000000810',
                   checkin_enabled = TRUE, checkin_interval_seconds = 3600;
UPDATE autopilot SET execution_mode = 'chat_turn', status = 'paused',
                     target_chat_session_id = '00000000-0000-0000-0000-000000000810';
INSERT INTO chat_message (id, chat_session_id, role, content, message_kind)
VALUES ('00000000-0000-0000-0000-000000000710', '00000000-0000-0000-0000-000000000810', 'user', 'hidden', 'project_kickoff'),
       ('00000000-0000-0000-0000-000000000711', '00000000-0000-0000-0000-000000000810', 'user', 'hidden', 'project_checkin');
SQL
  m1010_data "$db" m1010-workbench-data
  m1010_refused m1010-hidden-prompts-stop-keys m1010_restore_keys "$db" 'hidden project prompts'
  m1010_refused m1010-hidden-prompts-stop-rollback m1010_rollback "$db" '00000000-0000-0000-0000-000000000810 (2)'
  # Giving the rollback up means starting the new version, which migrates up.
  m1010_check_up m1010-workbench-given-up "$db"
  m1010_data "$db" m1010-workbench-given-up-data
  compare m1010-workbench-given-up-data m1010-workbench-data m1010-workbench-given-up-data
  echo "DELETE FROM chat_message WHERE message_kind = 'project_kickoff';" | m1011_psql "$db"
  m1010_refused m1010-checkin-prompt-stops-keys m1010_restore_keys "$db" 'hidden project prompts'
  echo "DELETE FROM chat_message WHERE message_kind = 'project_checkin';" | m1011_psql "$db"
  m1010_refused m1010-paused-chat-turn-stops-keys m1010_restore_keys "$db" '"Daily check" (paused)'
  m1010_refused m1010-paused-chat-turn-stops-rollback m1010_rollback "$db" '"Daily check" (paused)'
  echo "DELETE FROM autopilot;" | m1011_psql "$db"
  # No prompt and no autopilot is left: what a project whose Lead Agent was
  # offline looks like.
  m1010_refused m1010-main-chat-stops-keys m1010_restore_keys "$db" 'some projects have workbench settings'
  m1010_refused m1010-main-chat-stops-rollback m1010_rollback "$db" 'some projects have workbench settings'
  m1011_clone "$db" m1010_forward
  echo "UPDATE project SET lead_agent_id = NULL, chat_session_id = NULL, checkin_enabled = FALSE, checkin_interval_seconds = 14400;" | m1011_psql "$db"
  m1010_refused m1010-unbound-main-chat-stops-keys m1010_restore_keys "$db" "some chats are a project's main chat"
  m1010_refused m1010-unbound-main-chat-stops-rollback m1010_rollback "$db" "some chats are a project's main chat"
  m1011_psql m1010_forward <<'SQL'
UPDATE project SET chat_session_id = NULL, checkin_enabled = FALSE, checkin_interval_seconds = 14400;
UPDATE chat_session SET is_project_main = FALSE;
SQL
  m1010_refused m1010-lead-agent-stops-keys m1010_restore_keys m1010_forward 'some projects have workbench settings'
  m1010_refused m1010-lead-agent-stops-rollback m1010_rollback m1010_forward 'some projects have workbench settings'

  # 6. Secret scanning, with the backup the procedure describes.
  m1011_clone m1010_seeded "$db"
  m1011_psql "$db" <<'SQL'
INSERT INTO secret_scan_setting (workspace_id, mode) VALUES ('00000000-0000-0000-0000-000000000a10', 'redact');
SQL
  m1010_refused m1010-redact-setting-stops-rollback m1010_rollback "$db" 'some workspaces redact secrets automatically'
  m1011_psql "$db" <<'SQL'
UPDATE secret_scan_setting SET mode = 'notify';
INSERT INTO secret_finding (workspace_id, issue_id, comment_id, author_type, author_id, rule, masked, fingerprint)
VALUES ('00000000-0000-0000-0000-000000000a10', gen_random_uuid(), gen_random_uuid(), 'member', '00000000-0000-0000-0000-000000000b10', 'rule', 'abc***', 'fingerprint');
SQL
  m1010_refused m1010-finding-stops-rollback m1010_rollback "$db" '1 secret scanning finding(s)'
  echo "UPDATE secret_scan_setting SET mode = 'redact';" | m1011_psql "$db"
  m1010_data "$db" m1010-secret-data
  ${pg_client[@]+"${pg_client[@]}"} pg_dump --data-only -t secret_scan_setting -t secret_finding -U "$PGUSER" -d "$db" \
    >"$work_dir/m1010-secret-backup.sql"
  echo "DELETE FROM secret_finding; DELETE FROM secret_scan_setting;" | m1011_psql "$db"
  if m1010_rollback_succeeds "$db"; then
    m1010_check_down m1010-secret-backed-up "$db"
    m1010_check_up m1010-secret-backed-up "$db"
    m1011_psql "$db" >/dev/null <"$work_dir/m1010-secret-backup.sql"
    m1010_data "$db" m1010-secret-restored
    compare m1010-secret-backup-restored m1010-secret-data m1010-secret-restored
  else
    m1011_fail "m1010-secret-backed-up"
  fi

  # 7. Already at 857.
  m1011_clone m1009_upgraded "$db"
  if m1010_rollback_succeeds "$db"; then
    m1010_check_down m1010-already-at-857 "$db"
  else
    m1011_fail "m1010-already-at-857"
  fi

  # 8. Refusals.
  m1011_clone m1010_upgraded "$db"
  echo "INSERT INTO schema_migrations (version) VALUES ('964_later_upstream');" | m1011_psql "$db"
  m1010_fails m1010-later-migration-refused m1010_rollback "$db" 'later upstream migrations are applied (964_later_upstream)'
  m1011_clone m1008_upgraded "$db"
  m1010_fails m1010-before-857-refused m1010_rollback "$db" 'this is not a database the v0.17.1 sync upgraded'

  # 9. All the way back to 818. The previous script refuses until 858-963 are
  # gone.
  m1011_clone m1010_upgraded "$db"
  m1010_fails m1010-m1009-needs-858-963-undone m1009_rollback "$db" 'later upstream migrations are applied'
  if m1010_rollback_succeeds "$db" && m1009_rollback_succeeds "$db" && m1008_rollback_succeeds "$db" &&
    m1011_rollback_succeeds "$db"; then
    m1011_check_down m1010-then-back-to-818 "$db"
    m1010_check_up m1010-then-back-to-818 "$db"
  else
    m1011_fail "m1010-then-back-to-818"
  fi
}
