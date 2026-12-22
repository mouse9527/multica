#!/usr/bin/env bash
# Fork-only (not present upstream), M-1011: checks rolling back migrations
# 819-831 of the upstream v0.16.0 sync. Sourced by
# scripts/fork-migrations-roundtrip.sh, whose helpers and variables it uses, so
# it runs in the `migrations-roundtrip` check. See docs/fork-ci.md.
#
# The generic round trip covers fork migrations only, because some upstream
# down files raise on purpose. These thirteen do not, and 825 changes an
# existing table, so their rollback is checked here:
#   1. the migration runner's own down, then up, after a complete upgrade;
#   2. server/rollback/m1011_819_831.sql (the file an operator runs, through a
#      real psql) from every point an upgrade can stop at: after each of the
#      thirteen versions, with that version recorded in schema_migrations and
#      with it executed but not recorded;
#   3. an agent name reused after archiving: the script refuses and changes
#      nothing, then succeeds once one agent is renamed, also over the INVALID
#      index a failed 826 down leaves, and the old constraint is enforced.
# Each rollback must leave the schema and schema_migrations of a database that
# never had 819-831, and migrating up again must give the upgraded schema.
#
# Migrations are bounded to the ones this sync shipped with, so later syncs
# and fork migrations that build on 819-831 do not break it.

# shellcheck disable=SC2154 # set by fork-migrations-roundtrip.sh

M1011_FIRST=819
M1011_LAST=831
M1011_FORK_LAST=9039

m1011_psql() {
  ${pg_client[@]+"${pg_client[@]}"} psql -X -q -v ON_ERROR_STOP=1 -U "$PGUSER" -d "$1"
}

# The script includes the down files with \ir, so this psql must see the
# checkout: the local client over TCP, not the one in the server's container.
m1011_rollback() {
  psql "${DB_URL_PREFIX}$1${DB_URL_QUERY}" -X -q -f "$head_repo/server/rollback/m1011_819_831.sql"
}

m1011_fail() {
  echo "FAIL  $1"
  failures=$((failures + 1))
}

# Runs a command quietly; shows its output only when it fails.
m1011_quiet() {
  if ! "$@" >"$work_dir/m1011.log" 2>&1; then
    tail -n 40 "$work_dir/m1011.log"
    echo "failed: $*"
    return 1
  fi
}

m1011_clone() {
  psql_admin -c "DROP DATABASE IF EXISTS $2 WITH (FORCE)" -c "CREATE DATABASE $2 TEMPLATE $1"
}

m1011_recorded() {
  echo "SELECT version FROM schema_migrations ORDER BY version;" | m1011_psql "$1" >"$out_dir/$2-recorded.sql"
}

# m1011_check_down <label> <db>: the database looks as if 819-831 never ran.
m1011_check_down() {
  dump_schema "$2" m1011-down
  m1011_recorded "$2" m1011-down
  compare "$1-schema" m1011-before m1011-down
  compare "$1-recorded" m1011-before-recorded m1011-down-recorded
}

# m1011_check_up <label> <db>: migrating up again completes the upgrade.
m1011_check_up() {
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/m1011-full" "$2" up || {
    m1011_fail "$1-up"
    return
  }
  dump_schema "$2" m1011-reup
  compare "$1-up" m1011-upgraded m1011-reup
}

check_rollback_m1011() {
  local version number index label db versions=()

  if ! command -v psql >/dev/null; then
    m1011_fail "m1011: no local psql to run server/rollback/m1011_819_831.sql with"
    return
  fi

  mkdir -p "$work_dir/m1011-before/migrations" "$work_dir/m1011-full/migrations" "$work_dir/m1011-down/migrations"
  while IFS= read -r version; do
    number=$((10#${version%%_*}))
    if [ "$number" -ge "$M1011_FIRST" ] && [ "$number" -le "$M1011_LAST" ]; then
      versions+=("$version")
      cp "$head_migrations/$version.up.sql" "$work_dir/m1011-full/migrations/"
      cp "$head_migrations/$version.down.sql" "$work_dir/m1011-down/migrations/"
    elif [ "$number" -lt "$M1011_FIRST" ] ||
      { [ "$number" -ge "$FORK_MIGRATION_FLOOR" ] && [ "$number" -le "$M1011_FORK_LAST" ]; }; then
      cp "$head_migrations/$version.up.sql" "$work_dir/m1011-before/migrations/"
      cp "$head_migrations/$version.up.sql" "$work_dir/m1011-full/migrations/"
    fi
  done <"$work_dir/head-versions"
  if [ "${#versions[@]}" -ne 13 ]; then
    m1011_fail "m1011: found ${#versions[@]} migrations in 819-831, want 13"
    return
  fi

  echo "::group::M-1011: databases before and after 819-831"
  create_db m1011_before
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/m1011-before" m1011_before up
  dump_schema m1011_before m1011-before
  m1011_recorded m1011_before m1011-before
  m1011_clone m1011_before m1011_upgraded
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/m1011-full" m1011_upgraded up
  dump_schema m1011_upgraded m1011-upgraded
  echo "::endgroup::"

  # 1. The runner's own down and up.
  db=m1011_case
  m1011_clone m1011_upgraded "$db"
  if m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/m1011-down" "$db" down; then
    m1011_check_down m1011-runner "$db"
    m1011_check_up m1011-runner "$db"
  else
    m1011_fail "m1011-runner-down"
  fi

  # 2. The rollback script from every point an upgrade can stop at.
  cp -R "$work_dir/m1011-before" "$work_dir/m1011-partial"
  index=0
  for version in "${versions[@]}"; do
    index=$((index + 1))
    cp "$head_migrations/$version.up.sql" "$work_dir/m1011-partial/migrations/"
    for state in recorded unrecorded; do
      label="m1011-stopped-at-${version%%_*}-$state"
      m1011_clone m1011_before "$db"
      m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/m1011-partial" "$db" up
      if [ "$state" = unrecorded ]; then
        echo "DELETE FROM schema_migrations WHERE version = '$version';" | m1011_psql "$db"
      fi
      if m1011_quiet m1011_rollback "$db"; then
        m1011_check_down "$label" "$db"
        m1011_check_up "$label" "$db"
      else
        m1011_fail "$label"
      fi
    done
  done

  # 3. An archived agent's name reused by another agent. The second insert
  # itself shows the upgraded database allows it.
  m1011_clone m1011_upgraded "$db"
  m1011_psql "$db" <<'SQL'
INSERT INTO workspace (id, name, slug)
VALUES ('00000000-0000-0000-0000-000000000a01', 'Rollback', 'rollback-m1011');
INSERT INTO agent_runtime (id, workspace_id, name, runtime_mode, provider)
VALUES ('00000000-0000-0000-0000-000000000b01', '00000000-0000-0000-0000-000000000a01', 'Runtime', 'local', 'claude');
INSERT INTO agent (id, workspace_id, name, runtime_mode, runtime_id, archived_at)
VALUES ('00000000-0000-0000-0000-000000000c01', '00000000-0000-0000-0000-000000000a01', 'Reused', 'local', '00000000-0000-0000-0000-000000000b01', now());
INSERT INTO agent (id, workspace_id, name, runtime_mode, runtime_id)
VALUES ('00000000-0000-0000-0000-000000000c02', '00000000-0000-0000-0000-000000000a01', 'Reused', 'local', '00000000-0000-0000-0000-000000000b01');
SQL
  m1011_recorded "$db" m1011-conflict-before
  if m1011_rollback "$db" >"$work_dir/m1011.log" 2>&1; then
    m1011_fail "m1011-name-conflict: the script did not refuse"
  elif ! grep -q 'agents share a name' "$work_dir/m1011.log" ||
    ! grep -q '00000000-0000-0000-0000-000000000c01 (archived)' "$work_dir/m1011.log"; then
    cat "$work_dir/m1011.log"
    m1011_fail "m1011-name-conflict: the refusal does not name the agents"
  else
    echo "PASS  m1011-name-conflict-refused"
  fi
  dump_schema "$db" m1011-conflict
  m1011_recorded "$db" m1011-conflict-after
  compare m1011-name-conflict-schema-unchanged m1011-upgraded m1011-conflict
  compare m1011-name-conflict-recorded-unchanged m1011-conflict-before-recorded m1011-conflict-after-recorded

  # A 826 down that hits the conflict fails and leaves an INVALID index.
  if m1011_psql "$db" <"$head_migrations/826_agent_name_unique_rollback_idx.down.sql" 2>/dev/null; then
    m1011_fail "m1011-name-conflict: the old unique index was built over a duplicate"
  fi
  echo "UPDATE agent SET name = 'Reused (archived)' WHERE id = '00000000-0000-0000-0000-000000000c01';" | m1011_psql "$db"
  if m1011_quiet m1011_rollback "$db"; then
    m1011_check_down m1011-name-conflict-renamed "$db"
    if echo "UPDATE agent SET name = 'Reused' WHERE id = '00000000-0000-0000-0000-000000000c01';" |
      m1011_psql "$db" >"$work_dir/m1011.log" 2>&1; then
      m1011_fail "m1011-constraint: an archived agent took an active agent's name after the rollback"
    elif ! grep -q 'agent_workspace_name_unique' "$work_dir/m1011.log"; then
      cat "$work_dir/m1011.log"
      m1011_fail "m1011-constraint: the write was refused for another reason"
    else
      echo "PASS  m1011-constraint-enforced"
    fi
    m1011_check_up m1011-name-conflict-renamed "$db"
  else
    m1011_fail "m1011-name-conflict-renamed"
  fi

  # A database without 819-831 has nothing to roll back.
  if m1011_rollback m1011_before >"$work_dir/m1011.log" 2>&1 ||
    ! grep -q 'nothing to roll back' "$work_dir/m1011.log"; then
    cat "$work_dir/m1011.log"
    m1011_fail "m1011-not-upgraded: the script did not refuse"
  else
    echo "PASS  m1011-not-upgraded-refused"
  fi
}
