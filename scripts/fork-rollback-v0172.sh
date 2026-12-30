#!/usr/bin/env bash
# Fork-only (not present upstream): checks rolling back the migrations of the
# upstream v0.17.2 sync (29, numbered 964-992) with
# server/rollback/v0172_964_992.sql, through a real psql. Sourced by
# scripts/fork-migrations-roundtrip.sh after the scripts of the earlier syncs,
# whose helpers and m1010_upgraded database (at 963) it uses. See
# docs/fork-ci.md.
#
#   1. the migration runner's own down, then up. Upstream's down files leave
#      the dropped foreign keys out, so only the result of up is compared;
#   2. the script from every version an upgrade can stop at, executed but not
#      recorded in schema_migrations;
#   3. the script cut off after every fourth statement that changes something:
#      running it again finishes, and migrating up instead completes the
#      upgrade;
#   4. rows without a parent get what the key would have done, and the keys
#      that come back cascade again;
#   5. data only the new version has a place for stops the script with nothing
#      changed, unless accept_data_loss is given;
#   6. a database already at 963: success, nothing changed;
#   7. a later upstream migration, or a database not at 963: refused;
#   8. 964-992, then the previous sync's script down to 857.
# Each rollback must leave the schema and schema_migrations of a database that
# never had 964-992, and migrating up again must give the upgraded schema.

# shellcheck disable=SC2154 # set by fork-migrations-roundtrip.sh

V0172_FIRST=964
V0172_LAST=992
V0172_COUNT=29

v0172_rollback() {
  m1010_psql_file "$1" "$head_repo/server/rollback/v0172_964_992.sql"
}

v0172_rollback_accepting_loss() {
  psql "${DB_URL_PREFIX}$1${DB_URL_QUERY}" -X -q -v accept_data_loss=1 \
    -f "$head_repo/server/rollback/v0172_964_992.sql"
}

# v0172_succeeds <function> <db>: a run counts only when it exits 0 and prints
# its final line.
v0172_succeeds() {
  m1011_quiet "$1" "$2" || return 1
  if ! grep -q '^rolled back 964-992' "$work_dir/m1011.log"; then
    echo "exit 0 without the final line"
    return 1
  fi
}

# v0172_check_down <label> <db>: the database looks as if 964-992 never ran.
v0172_check_down() {
  dump_schema "$2" v0172-down
  m1011_recorded "$2" v0172-down
  compare "$1-schema" m1010-upgraded v0172-down
  compare "$1-recorded" v0172-before-recorded v0172-down-recorded
}

# v0172_check_up <label> <db>: migrating up again completes the upgrade.
v0172_check_up() {
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0172-full" "$2" up || {
    m1011_fail "$1-up"
    return
  }
  dump_schema "$2" v0172-reup
  compare "$1-up" v0172-upgraded v0172-reup
}

v0172_check_cuts() {
  local db=v0172_case line label index=0 lines=()
  mapfile -t lines < <(grep -nE '^(DELETE FROM schema_migrations |\\ir |SELECT pg_temp\.)' \
    "$head_repo/server/rollback/v0172_964_992.sql" | cut -d: -f1)
  if [ "${#lines[@]}" -ne $((V0172_COUNT * 2)) ]; then
    m1011_fail "v0172-cut: ${#lines[@]} statements, want $((V0172_COUNT * 2))"
    return
  fi
  mkdir -p "$work_dir/v0172-cut/rollback"
  ln -s "$(CDPATH="" cd -- "$head_migrations" && pwd)" "$work_dir/v0172-cut/migrations"
  for line in "${lines[@]}"; do
    index=$((index + 1))
    # Every fourth from the first (a version not recorded, not undone) and from
    # the second (a version undone).
    if [ $((index % 8)) -ne 1 ] && [ $((index % 8)) -ne 6 ]; then
      continue
    fi
    label="v0172-cut-line-$line"
    # A key's statement spans three lines, ending in \g; a down file in BEGIN
    # is cut off before its COMMIT.
    awk -v cut="$line" '
      NR <= cut { print; if (NR == cut && /^SELECT pg_temp\./) more = 1; next }
      more { print; if (/\\g \/dev\/null$/) exit; next }
      { exit }
    ' "$head_repo/server/rollback/v0172_964_992.sql" >"$work_dir/v0172-cut/rollback/cut.sql"
    echo '\quit' >>"$work_dir/v0172-cut/rollback/cut.sql"
    m1011_clone v0172_upgraded "$db"
    if ! m1011_quiet m1010_psql_file "$db" "$work_dir/v0172-cut/rollback/cut.sql"; then
      m1011_fail "$label"
      continue
    fi
    m1011_clone "$db" v0172_forward
    if v0172_succeeds v0172_rollback "$db"; then
      v0172_check_down "$label-rerun" "$db"
    else
      m1011_fail "$label-rerun"
    fi
    v0172_check_up "$label-forward" v0172_forward
  done
}

check_rollback_v0172() {
  local db=v0172_case version number label versions=()

  mkdir -p "$work_dir/v0172-down/migrations"
  cp -R "$work_dir/m1010-full" "$work_dir/v0172-full"
  while IFS= read -r version; do
    number=$((10#${version%%_*}))
    if [ "$number" -ge "$V0172_FIRST" ] && [ "$number" -le "$V0172_LAST" ]; then
      versions+=("$version")
      cp "$head_migrations/$version.up.sql" "$work_dir/v0172-full/migrations/"
      cp "$head_migrations/$version.down.sql" "$work_dir/v0172-down/migrations/"
    fi
  done <"$work_dir/head-versions"
  if [ "${#versions[@]}" -ne "$V0172_COUNT" ]; then
    m1011_fail "v0172: found ${#versions[@]} migrations in 964-992, want $V0172_COUNT"
    return
  fi

  echo "::group::v0.17.2: databases before and after 964-992"
  m1011_recorded m1010_upgraded v0172-before
  m1011_clone m1010_upgraded v0172_upgraded
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0172-full" v0172_upgraded up
  dump_schema v0172_upgraded v0172-upgraded
  echo "::endgroup::"
  if ! grep -q qoder_session_cleanup "$out_dir/v0172-upgraded.sql" ||
    grep -q chat_message_chat_session_id_fkey "$out_dir/v0172-upgraded.sql"; then
    m1011_fail "v0172: 964-992 did not change the schema as expected"
    return
  fi

  # 1. The runner's own down and up.
  m1011_clone v0172_upgraded "$db"
  if m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0172-down" "$db" down; then
    v0172_check_up v0172-runner "$db"
  else
    m1011_fail "v0172-runner-down"
  fi

  # 2. Every version an upgrade can stop at.
  cp -R "$work_dir/m1010-full" "$work_dir/v0172-partial"
  for version in "${versions[@]}"; do
    cp "$head_migrations/$version.up.sql" "$work_dir/v0172-partial/migrations/"
    label="v0172-stopped-at-${version%%_*}"
    m1011_clone m1010_upgraded "$db"
    m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0172-partial" "$db" up
    echo "DELETE FROM schema_migrations WHERE version = '$version';" | m1011_psql "$db"
    if v0172_succeeds v0172_rollback "$db"; then
      v0172_check_down "$label" "$db"
      v0172_check_up "$label" "$db"
    else
      m1011_fail "$label"
    fi
  done

  # 3. The script cut off.
  v0172_check_cuts

  # 4. Rows whose parents are gone.
  m1011_clone m1010_seeded v0172_seeded
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0172-full" v0172_seeded up
  m1011_clone v0172_seeded "$db"
  m1011_psql "$db" <<'SQL'
INSERT INTO chat_message (chat_session_id, role, content)
VALUES ('00000000-0000-0000-0000-00000000dead', 'user', 'orphan');
UPDATE autopilot SET project_id = '00000000-0000-0000-0000-00000000dead';
SQL
  if v0172_succeeds v0172_rollback "$db"; then
    echo "PASS  v0172-orphans"
    m1010_query v0172-cascade-orphan-deleted "$db" 1 'SELECT count(*) FROM chat_message;'
    m1010_query v0172-set-null-orphan-kept "$db" 1 'SELECT count(*) FROM autopilot WHERE project_id IS NULL;'
    v0172_check_down v0172-orphans "$db"
    echo "DELETE FROM chat_session;" | m1011_psql "$db"
    m1010_query v0172-cascade-again "$db" 0 'SELECT count(*) FROM chat_message;'
    v0172_check_up v0172-orphans "$db"
  else
    m1011_fail "v0172-orphans"
  fi

  # 5. Data the rollback would drop.
  m1011_clone v0172_seeded "$db"
  m1011_psql "$db" <<'SQL'
UPDATE project SET checkin_quiet_hours = '{}';
UPDATE chat_session SET rolling_summary = 'summary';
INSERT INTO qoder_session_cleanup (workspace_id, session_id)
VALUES ('00000000-0000-0000-0000-000000000a10', 'session');
SQL
  m1010_fails v0172-data-stops-rollback v0172_rollback "$db" \
    'would drop for good: 1 project(s) with quiet hours; 1 chat(s) with a summary or a session rollover; 1 Qoder session(s) still to be archived'
  dump_schema "$db" v0172-refused
  compare v0172-refused-schema-unchanged v0172-upgraded v0172-refused
  m1010_query v0172-refused-data-unchanged "$db" 1 "SELECT count(*) FROM chat_session WHERE rolling_summary = 'summary';"
  if v0172_succeeds v0172_rollback_accepting_loss "$db"; then
    v0172_check_down v0172-accepted-loss "$db"
  else
    m1011_fail "v0172-accepted-loss"
  fi

  # 6. Already at 963.
  m1011_clone m1010_upgraded "$db"
  if v0172_succeeds v0172_rollback "$db"; then
    v0172_check_down v0172-already-at-963 "$db"
  else
    m1011_fail "v0172-already-at-963"
  fi

  # 7. Refusals.
  m1011_clone v0172_upgraded "$db"
  echo "INSERT INTO schema_migrations (version) VALUES ('993_later_upstream');" | m1011_psql "$db"
  m1010_fails v0172-later-migration-refused v0172_rollback "$db" 'later upstream migrations are applied (993_later_upstream)'
  m1011_clone m1009_upgraded "$db"
  m1010_fails v0172-before-963-refused v0172_rollback "$db" 'this is not a database the v0.17.2 sync upgraded'

  # 8. On to 857 with the previous script, which refuses until 964-992 are gone.
  m1011_clone v0172_upgraded "$db"
  m1010_fails v0172-m1010-needs-964-992-undone m1010_rollback "$db" 'later upstream migrations are applied'
  if v0172_succeeds v0172_rollback "$db" && m1010_rollback_succeeds "$db"; then
    m1010_check_down v0172-then-back-to-857 "$db"
    v0172_check_up v0172-then-back-to-857 "$db"
  else
    m1011_fail "v0172-then-back-to-857"
  fi
}
