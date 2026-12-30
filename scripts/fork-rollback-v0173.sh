#!/usr/bin/env bash
# Fork-only (not present upstream): checks rolling back the migrations of the
# upstream v0.17.3 sync (53, numbered 993-1045) with
# server/rollback/v0173_993_1045.sql, through a real psql. Sourced by
# scripts/fork-migrations-roundtrip.sh after the scripts of the earlier syncs,
# whose helpers and v0172_upgraded database (at 992) it uses. See
# docs/fork-ci.md.
#
#   1. the migration runner's own down, then up. Upstream's down files leave
#      the dropped foreign keys out, so only the result of up is compared;
#   2. the script from every version an upgrade can stop at, executed but not
#      recorded in schema_migrations;
#   3. the script cut off after every fifth statement that changes something:
#      running it again finishes, and migrating up instead completes the
#      upgrade;
#   4. rows without a parent get what the key would have done, and the keys
#      that come back cascade again;
#   5. data only the new version has a place for stops the script with nothing
#      changed, unless accept_data_loss is given;
#   6. a database already at 992: success, nothing changed;
#   7. a later upstream migration, or a database not at 992: refused;
#   8. 993-1045, then the previous sync's script down to 963.
# Each rollback must leave the schema and schema_migrations of a database that
# never had 993-1045, and migrating up again must give the upgraded schema.

# shellcheck disable=SC2154 # set by fork-migrations-roundtrip.sh

V0173_FIRST=993
V0173_LAST=1045
V0173_COUNT=53

v0173_rollback() {
  m1010_psql_file "$1" "$head_repo/server/rollback/v0173_993_1045.sql"
}

v0173_rollback_accepting_loss() {
  psql "${DB_URL_PREFIX}$1${DB_URL_QUERY}" -X -q -v accept_data_loss=1 \
    -f "$head_repo/server/rollback/v0173_993_1045.sql"
}

# v0173_succeeds <function> <db>: a run counts only when it exits 0 and prints
# its final line.
v0173_succeeds() {
  m1011_quiet "$1" "$2" || return 1
  if ! grep -q '^rolled back 993-1045' "$work_dir/m1011.log"; then
    echo "exit 0 without the final line"
    return 1
  fi
}

# v0173_check_down <label> <db>: the database looks as if 993-1045 never ran.
v0173_check_down() {
  dump_schema "$2" v0173-down
  m1011_recorded "$2" v0173-down
  compare "$1-schema" v0172-upgraded v0173-down
  compare "$1-recorded" v0173-before-recorded v0173-down-recorded
}

# v0173_check_up <label> <db>: migrating up again completes the upgrade.
v0173_check_up() {
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0173-full" "$2" up || {
    m1011_fail "$1-up"
    return
  }
  dump_schema "$2" v0173-reup
  compare "$1-up" v0173-upgraded v0173-reup
}

v0173_check_cuts() {
  local db=v0173_case line label index=0 lines=()
  mapfile -t lines < <(grep -nE '^(DELETE FROM schema_migrations |\\ir |SELECT pg_temp\.)' \
    "$head_repo/server/rollback/v0173_993_1045.sql" | cut -d: -f1)
  # 53 versions, 17 down files and 39 keys.
  if [ "${#lines[@]}" -ne 109 ]; then
    m1011_fail "v0173-cut: ${#lines[@]} statements, want 109"
    return
  fi
  mkdir -p "$work_dir/v0173-cut/rollback"
  ln -s "$(CDPATH="" cd -- "$head_migrations" && pwd)" "$work_dir/v0173-cut/migrations"
  for line in "${lines[@]}"; do
    index=$((index + 1))
    if [ $((index % 5)) -ne 1 ]; then
      continue
    fi
    label="v0173-cut-line-$line"
    # A key's statement spans three lines, ending in \g; a down file in BEGIN
    # is cut off before its COMMIT.
    awk -v cut="$line" '
      NR <= cut { print; if (NR == cut && /^SELECT pg_temp\./) more = 1; next }
      more { print; if (/\\g \/dev\/null$/) exit; next }
      { exit }
    ' "$head_repo/server/rollback/v0173_993_1045.sql" >"$work_dir/v0173-cut/rollback/cut.sql"
    echo '\quit' >>"$work_dir/v0173-cut/rollback/cut.sql"
    m1011_clone v0173_upgraded "$db"
    if ! m1011_quiet m1010_psql_file "$db" "$work_dir/v0173-cut/rollback/cut.sql"; then
      m1011_fail "$label"
      continue
    fi
    m1011_clone "$db" v0173_forward
    if v0173_succeeds v0173_rollback "$db"; then
      v0173_check_down "$label-rerun" "$db"
    else
      m1011_fail "$label-rerun"
    fi
    v0173_check_up "$label-forward" v0173_forward
  done
}

check_rollback_v0173() {
  local db=v0173_case version number label versions=()

  mkdir -p "$work_dir/v0173-down/migrations"
  cp -R "$work_dir/v0172-full" "$work_dir/v0173-full"
  while IFS= read -r version; do
    number=$((10#${version%%_*}))
    if [ "$number" -ge "$V0173_FIRST" ] && [ "$number" -le "$V0173_LAST" ]; then
      versions+=("$version")
      cp "$head_migrations/$version.up.sql" "$work_dir/v0173-full/migrations/"
      cp "$head_migrations/$version.down.sql" "$work_dir/v0173-down/migrations/"
    fi
  done <"$work_dir/head-versions"
  if [ "${#versions[@]}" -ne "$V0173_COUNT" ]; then
    m1011_fail "v0173: found ${#versions[@]} migrations in 993-1045, want $V0173_COUNT"
    return
  fi

  echo "::group::v0.17.3: databases before and after 993-1045"
  m1011_recorded v0172_upgraded v0173-before
  m1011_clone v0172_upgraded v0173_upgraded
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0173-full" v0173_upgraded up
  dump_schema v0173_upgraded v0173-upgraded
  echo "::endgroup::"
  if ! grep -q user_two_factor "$out_dir/v0173-upgraded.sql" ||
    grep -q 'FOREIGN KEY' "$out_dir/v0173-upgraded.sql"; then
    m1011_fail "v0173: 993-1045 did not change the schema as expected"
    return
  fi

  # 1. The runner's own down and up.
  m1011_clone v0173_upgraded "$db"
  if m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0173-down" "$db" down; then
    v0173_check_up v0173-runner "$db"
  else
    m1011_fail "v0173-runner-down"
  fi

  # 2. Every version an upgrade can stop at.
  cp -R "$work_dir/v0172-full" "$work_dir/v0173-partial"
  for version in "${versions[@]}"; do
    cp "$head_migrations/$version.up.sql" "$work_dir/v0173-partial/migrations/"
    label="v0173-stopped-at-${version%%_*}"
    m1011_clone v0172_upgraded "$db"
    m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0173-partial" "$db" up
    echo "DELETE FROM schema_migrations WHERE version = '$version';" | m1011_psql "$db"
    if v0173_succeeds v0173_rollback "$db"; then
      v0173_check_down "$label" "$db"
      v0173_check_up "$label" "$db"
    else
      m1011_fail "$label"
    fi
  done

  # 3. The script cut off.
  v0173_check_cuts

  # 4. Rows whose parents are gone.
  m1011_clone v0172_seeded v0173_seeded
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0173-full" v0173_seeded up
  m1011_clone v0173_seeded "$db"
  m1011_psql "$db" <<'SQL'
INSERT INTO chat_session (workspace_id, agent_id, creator_id, title)
VALUES ('00000000-0000-0000-0000-000000000a10', '00000000-0000-0000-0000-00000000dead', '00000000-0000-0000-0000-000000000b10', 'orphan');
UPDATE chat_session SET runtime_id = '00000000-0000-0000-0000-00000000dead' WHERE title = 'Chat';
UPDATE agent SET runtime_id = '00000000-0000-0000-0000-00000000dead';
SQL
  m1010_fails v0173-restricting-orphan-stops v0173_rollback "$db" '1 agent(s) name a missing runtime'
  dump_schema "$db" v0173-restricted
  compare v0173-restricted-schema-unchanged v0173-upgraded v0173-restricted
  echo "UPDATE agent SET runtime_id = '00000000-0000-0000-0000-000000000c10';" | m1011_psql "$db"
  if v0173_succeeds v0173_rollback "$db"; then
    echo "PASS  v0173-orphans"
    m1010_query v0173-cascade-orphan-deleted "$db" 1 'SELECT count(*) FROM chat_session;'
    m1010_query v0173-set-null-orphan-kept "$db" 1 'SELECT count(*) FROM chat_session WHERE runtime_id IS NULL;'
    v0173_check_down v0173-orphans "$db"
    echo "DELETE FROM agent;" | m1011_psql "$db"
    m1010_query v0173-cascade-again "$db" 0 'SELECT count(*) FROM chat_session;'
    v0173_check_up v0173-orphans "$db"
  else
    m1011_fail "v0173-orphans"
  fi

  # 5. Data the rollback would drop.
  m1011_clone v0173_seeded "$db"
  m1011_psql "$db" <<'SQL'
INSERT INTO user_two_factor (user_id) VALUES ('00000000-0000-0000-0000-000000000b10');
UPDATE autopilot SET quiet_hours = '{}';
UPDATE chat_message SET quoted_message_id = id;
SQL
  m1010_fails v0173-data-stops-rollback v0173_rollback "$db" \
    'would drop for good: 1 account(s) with two-step verification; 1 autopilot(s) with quiet hours; 1 chat message(s) with a quote'
  dump_schema "$db" v0173-refused
  compare v0173-refused-schema-unchanged v0173-upgraded v0173-refused
  m1010_query v0173-refused-data-unchanged "$db" 1 'SELECT count(*) FROM user_two_factor;'
  if v0173_succeeds v0173_rollback_accepting_loss "$db"; then
    v0173_check_down v0173-accepted-loss "$db"
  else
    m1011_fail "v0173-accepted-loss"
  fi

  # 6. Already at 992.
  m1011_clone v0172_upgraded "$db"
  if v0173_succeeds v0173_rollback "$db"; then
    v0173_check_down v0173-already-at-992 "$db"
  else
    m1011_fail "v0173-already-at-992"
  fi

  # 7. Refusals.
  m1011_clone v0173_upgraded "$db"
  echo "INSERT INTO schema_migrations (version) VALUES ('1046_later_upstream');" | m1011_psql "$db"
  m1010_fails v0173-later-migration-refused v0173_rollback "$db" 'later upstream migrations are applied (1046_later_upstream)'
  m1011_clone m1010_upgraded "$db"
  m1010_fails v0173-before-992-refused v0173_rollback "$db" 'this is not a database the v0.17.3 sync upgraded'

  # 8. On to 963 with the previous script, which refuses until 993-1045 are gone.
  m1011_clone v0173_upgraded "$db"
  m1010_fails v0173-v0172-needs-993-1045-undone v0172_rollback "$db" 'later upstream migrations are applied'
  if v0173_succeeds v0173_rollback "$db" && v0172_succeeds v0172_rollback "$db"; then
    v0172_check_down v0173-then-back-to-963 "$db"
    v0173_check_up v0173-then-back-to-963 "$db"
  else
    m1011_fail "v0173-then-back-to-963"
  fi
}
