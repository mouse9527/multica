#!/usr/bin/env bash
# Fork-only (not present upstream), M-1008: checks rolling back migration 832 of
# the upstream v0.16.1 sync with server/rollback/m1008_832.sql, through a real
# psql. Sourced by scripts/fork-migrations-roundtrip.sh after
# scripts/fork-rollback-m1011.sh, whose helpers and m1011_upgraded database (at
# 831) it uses. See docs/fork-ci.md.
#
#   1. the migration runner's own down, then up;
#   2. the script with 832 recorded, executed but not recorded, and recorded
#      with its index gone (the script cut off is one of these two);
#   3. a database already at 831: success, nothing changed;
#   4. a later upstream migration, or a database not at 831: refused;
#   5. 832, then 819-831 with the previous sync's script: back at 818.
# Each rollback must leave the schema and schema_migrations of a database that
# never had 832, and migrating up again must give the upgraded schema.

# shellcheck disable=SC2154 # set by fork-migrations-roundtrip.sh

M1008_VERSION=832_activity_log_status_changed_idx

m1008_rollback() {
  psql "${DB_URL_PREFIX}$1${DB_URL_QUERY}" -X -q -f "$head_repo/server/rollback/m1008_832.sql"
}

# A rollback counts only when it exits 0 and prints the final line.
m1008_rollback_succeeds() {
  m1011_quiet m1008_rollback "$1" || return 1
  if ! grep -q '^rolled back 832' "$work_dir/m1011.log"; then
    echo "exit 0 without the final line"
    return 1
  fi
}

# m1008_rollback_fails <label> <db> <expected message>
m1008_rollback_fails() {
  if m1008_rollback "$2" >"$work_dir/m1011.log" 2>&1 || ! grep -qF "$3" "$work_dir/m1011.log"; then
    cat "$work_dir/m1011.log"
    m1011_fail "$1: want a failure saying: $3"
  else
    echo "PASS  $1"
  fi
}

# m1008_check_down <label> <db>: the database looks as if 832 never ran.
m1008_check_down() {
  dump_schema "$2" m1008-down
  m1011_recorded "$2" m1008-down
  compare "$1-schema" m1011-upgraded m1008-down
  compare "$1-recorded" m1008-before-recorded m1008-down-recorded
}

# m1008_check_up <label> <db>: migrating up again completes the upgrade.
m1008_check_up() {
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/m1008-full" "$2" up || {
    m1011_fail "$1-up"
    return
  }
  dump_schema "$2" m1008-reup
  compare "$1-up" m1008-upgraded m1008-reup
}

check_rollback_m1008() {
  local db=m1008_case state label

  mkdir -p "$work_dir/m1008-down/migrations"
  cp -R "$work_dir/m1011-full" "$work_dir/m1008-full"
  cp "$head_migrations/$M1008_VERSION.up.sql" "$work_dir/m1008-full/migrations/"
  cp "$head_migrations/$M1008_VERSION.down.sql" "$work_dir/m1008-down/migrations/"

  echo "::group::M-1008: databases before and after 832"
  m1011_recorded m1011_upgraded m1008-before
  m1011_clone m1011_upgraded m1008_upgraded
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/m1008-full" m1008_upgraded up
  dump_schema m1008_upgraded m1008-upgraded
  echo "::endgroup::"
  if ! grep -q idx_activity_log_status_changed "$out_dir/m1008-upgraded.sql"; then
    m1011_fail "m1008: 832 did not build its index"
    return
  fi

  # 1. The runner's own down and up.
  m1011_clone m1008_upgraded "$db"
  if m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/m1008-down" "$db" down; then
    m1008_check_down m1008-runner "$db"
    m1008_check_up m1008-runner "$db"
  else
    m1011_fail "m1008-runner-down"
  fi

  # 2. The script from every state an upgrade or a cut-off rollback leaves.
  for state in recorded unrecorded index-missing; do
    label="m1008-$state"
    m1011_clone m1008_upgraded "$db"
    case "$state" in
      unrecorded) echo "DELETE FROM schema_migrations WHERE version = '$M1008_VERSION';" | m1011_psql "$db" ;;
      index-missing) echo "DROP INDEX idx_activity_log_status_changed;" | m1011_psql "$db" ;;
    esac
    if m1008_rollback_succeeds "$db"; then
      m1008_check_down "$label" "$db"
      m1008_check_up "$label" "$db"
    else
      m1011_fail "$label"
    fi
  done

  # 3. Already at 831.
  m1011_clone m1011_upgraded "$db"
  if m1008_rollback_succeeds "$db"; then
    m1008_check_down m1008-already-at-831 "$db"
  else
    m1011_fail "m1008-already-at-831"
  fi

  # 4. Refusals.
  m1011_clone m1008_upgraded "$db"
  echo "INSERT INTO schema_migrations (version) VALUES ('833_later_upstream');" | m1011_psql "$db"
  m1008_rollback_fails m1008-later-migration-refused "$db" 'later upstream migrations are applied (833_later_upstream)'
  m1011_clone m1011_before "$db"
  m1008_rollback_fails m1008-before-831-refused "$db" 'this is not a database the v0.16.1 sync upgraded'

  # 5. All the way back to 818. The previous script refuses until 832 is gone.
  m1011_clone m1008_upgraded "$db"
  m1011_rollback_fails m1008-m1011-needs-832-undone "$db" 'later upstream migrations are applied'
  if m1008_rollback_succeeds "$db" && m1011_rollback_succeeds "$db"; then
    m1011_check_down m1008-then-m1011 "$db"
    m1008_check_up m1008-then-m1011 "$db"
  else
    m1011_fail "m1008-then-m1011"
  fi
}
