#!/usr/bin/env bash
# Fork-only (not present upstream), M-1010: checks rolling back the migrations
# of the upstream v0.17.1 sync (90, numbered 858-963) with
# server/rollback/m1010_858_963.sql and the m1010_foreign_keys.sql it includes,
# through a real psql. Sourced by scripts/fork-migrations-roundtrip.sh after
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
#      completes the upgrade;
#   4. the foreign keys alone, for a rollback that changes only the image: rows
#      without a parent get what the key would have done, a key that would have
#      kept the parent stops the script, and migrating up drops the keys again;
#   5. an active autopilot that posts into a project's main chat: refused with
#      nothing changed, then accepted once it is paused;
#   6. a database already at 857: success, nothing changed;
#   7. a later upstream migration, or a database not at 857: refused;
#   8. 858-963, then the previous syncs' scripts down to 818.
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
    m1011_clone m1010_upgraded "$db"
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
  mkdir -p "$work_dir/m1010-cut/rollback"
  ln -s "$(CDPATH="" cd -- "$head_migrations" && pwd)" "$work_dir/m1010-cut/migrations"
  cp "$head_repo/server/rollback/m1010_foreign_keys.sql" "$work_dir/m1010-cut/rollback/"
  m1010_check_cuts m1010_858_963 '^(DELETE FROM schema_migrations |\\ir )' 4 93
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

  # 5. An active autopilot the previous image would run on its own.
  m1011_clone m1010_upgraded "$db"
  m1011_psql "$db" <<'SQL'
INSERT INTO "user" (id, name, email)
VALUES ('00000000-0000-0000-0000-000000000b10', 'Rollback', 'rollback-m1010@example.test');
INSERT INTO workspace (id, name, slug)
VALUES ('00000000-0000-0000-0000-000000000a10', 'Rollback', 'rollback-m1010');
INSERT INTO agent_runtime (id, workspace_id, name, runtime_mode, provider, owner_id)
VALUES ('00000000-0000-0000-0000-000000000c10', '00000000-0000-0000-0000-000000000a10', 'Rollback', 'local', 'claude', '00000000-0000-0000-0000-000000000b10');
INSERT INTO agent (id, workspace_id, name, runtime_mode, runtime_id, owner_id)
VALUES ('00000000-0000-0000-0000-000000000e10', '00000000-0000-0000-0000-000000000a10', 'Lead', 'local', '00000000-0000-0000-0000-000000000c10', '00000000-0000-0000-0000-000000000b10');
INSERT INTO autopilot (id, workspace_id, title, assignee_id, execution_mode, created_by_type, created_by_id)
VALUES ('00000000-0000-0000-0000-000000000f10', '00000000-0000-0000-0000-000000000a10', 'Daily check', '00000000-0000-0000-0000-000000000e10', 'chat_turn', 'member', '00000000-0000-0000-0000-000000000b10');
SQL
  m1011_recorded "$db" m1010-chat-turn-before
  m1010_fails m1010-active-chat-turn-refused m1010_rollback "$db" '"Daily check": 00000000-0000-0000-0000-000000000f10'
  dump_schema "$db" m1010-chat-turn
  m1011_recorded "$db" m1010-chat-turn-after
  compare m1010-active-chat-turn-schema-unchanged m1010-upgraded m1010-chat-turn
  compare m1010-active-chat-turn-recorded-unchanged m1010-chat-turn-before-recorded m1010-chat-turn-after-recorded
  echo "UPDATE autopilot SET status = 'paused' WHERE id = '00000000-0000-0000-0000-000000000f10';" | m1011_psql "$db"
  if m1010_rollback_succeeds "$db"; then
    m1010_check_down m1010-paused-chat-turn "$db"
    m1010_query m1010-paused-chat-turn-converted "$db" 'run_only paused' "SELECT execution_mode || ' ' || status FROM autopilot;"
  else
    m1011_fail "m1010-paused-chat-turn"
  fi

  # 6. Already at 857.
  m1011_clone m1009_upgraded "$db"
  if m1010_rollback_succeeds "$db"; then
    m1010_check_down m1010-already-at-857 "$db"
  else
    m1011_fail "m1010-already-at-857"
  fi

  # 7. Refusals.
  m1011_clone m1010_upgraded "$db"
  echo "INSERT INTO schema_migrations (version) VALUES ('964_later_upstream');" | m1011_psql "$db"
  m1010_fails m1010-later-migration-refused m1010_rollback "$db" 'later upstream migrations are applied (964_later_upstream)'
  m1011_clone m1008_upgraded "$db"
  m1010_fails m1010-before-857-refused m1010_rollback "$db" 'this is not a database the v0.17.1 sync upgraded'

  # 8. All the way back to 818. The previous script refuses until 858-963 are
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
