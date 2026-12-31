#!/usr/bin/env bash
# Fork-only (not present upstream): checks upstream migration 1079, picked
# ahead of the sync that brings 1073-1078, and rolling it back with
# server/rollback/1079_verification_code_send.sql through a real psql. Sourced
# by scripts/fork-migrations-roundtrip.sh after fork-rollback-v0190.sh, whose
# helpers and v0190_upgraded database (at 1072) it uses. See docs/fork-ci.md.
#
#   1. the migration runner's own down, then up;
#   2. the script, also when 1079 ran but was not recorded, and when it is
#      already undone;
#   3. 1063-1072 can be rolled back only after 1079;
#   4. a migration numbered in the gap that arrives later is applied, and 1079
#      is not applied again; that migration does not stop the script;
#   5. a later upstream migration does: refused, with the table, its counts and
#      schema_migrations unchanged.

# shellcheck disable=SC2154 # set by fork-migrations-roundtrip.sh

V1079=1079_verification_code_send

v1079_rollback() {
  m1010_psql_file "$1" "$head_repo/server/rollback/$V1079.sql"
}

v1079_succeeds() {
  m1011_quiet v1079_rollback "$1" || return 1
  if ! grep -q '^rolled back 1079' "$work_dir/m1011.log"; then
    echo "exit 0 without the final line"
    return 1
  fi
}

# v1079_check_down <label> <db>: the database looks as if 1079 never ran.
v1079_check_down() {
  dump_schema "$2" v1079-down
  m1011_recorded "$2" v1079-down
  compare "$1-schema" v0190-upgraded v1079-down
  compare "$1-recorded" v1079-before-recorded v1079-down-recorded
}

# v1079_check_up <label> <db>: migrating up again completes the upgrade.
v1079_check_up() {
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v1079-full" "$2" up || {
    m1011_fail "$1-up"
    return
  }
  dump_schema "$2" v1079-reup
  compare "$1-up" v1079-upgraded v1079-reup
}

check_rollback_1079() {
  local db=v1079_case

  mkdir -p "$work_dir/v1079-down/migrations"
  cp -R "$work_dir/v0190-full" "$work_dir/v1079-full"
  cp "$head_migrations/$V1079.up.sql" "$work_dir/v1079-full/migrations/"
  cp "$head_migrations/$V1079.down.sql" "$work_dir/v1079-down/migrations/"

  echo "::group::1079: databases before and after"
  m1011_recorded v0190_upgraded v1079-before
  m1011_clone v0190_upgraded v1079_upgraded
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v1079-full" v1079_upgraded up
  dump_schema v1079_upgraded v1079-upgraded
  echo "::endgroup::"
  if ! grep -q 'CREATE TABLE public.verification_code_send ' "$out_dir/v1079-upgraded.sql"; then
    m1011_fail "v1079: the migration did not create its table"
    return
  fi

  # 1. The runner's own down and up.
  m1011_clone v1079_upgraded "$db"
  if m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v1079-down" "$db" down; then
    v1079_check_down v1079-runner "$db"
    v1079_check_up v1079-runner "$db"
  else
    m1011_fail "v1079-runner-down"
  fi

  # 2. The script: applied, applied but not recorded, already undone.
  m1011_clone v1079_upgraded "$db"
  if v1079_succeeds "$db"; then
    v1079_check_down v1079-script "$db"
    v1079_check_up v1079-script "$db"
  else
    m1011_fail "v1079-script"
  fi
  echo "DELETE FROM schema_migrations WHERE version = '$V1079';" | m1011_psql "$db"
  if v1079_succeeds "$db" && v1079_succeeds "$db"; then
    v1079_check_down v1079-not-recorded-then-again "$db"
  else
    m1011_fail "v1079-not-recorded-then-again"
  fi

  # 3. On to 1062 with the previous script, which refuses until 1079 is gone.
  m1011_clone v1079_upgraded "$db"
  m1010_fails v1079-v0190-needs-1079-undone v0190_rollback "$db" "later upstream migrations are applied ($V1079)"
  if v1079_succeeds "$db" && v0190_succeeds v0190_rollback "$db"; then
    v0190_check_down v1079-then-back-to-1062 "$db"
    v1079_check_up v1079-then-back-to-1062 "$db"
  else
    m1011_fail "v1079-then-back-to-1062"
  fi

  # 4. The next upstream sync fills the gap below 1079.
  cp -R "$work_dir/v1079-full" "$work_dir/v1079-gap"
  echo 'CREATE TABLE gap_probe (id INTEGER);' >"$work_dir/v1079-gap/migrations/1073_gap_probe.up.sql"
  m1011_clone v1079_upgraded "$db"
  echo "INSERT INTO verification_code_send VALUES ('gap@example.test', 'login', now(), 3, now());" | m1011_psql "$db"
  if m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v1079-gap" "$db" up; then
    if grep -qE "^ +up +1073_gap_probe" "$work_dir/m1011.log" &&
      grep -qE "^ +skip +$V1079 \(already applied\)" "$work_dir/m1011.log"; then
      echo "PASS  v1079-gap-filled-later"
    else
      m1011_fail "v1079-gap-filled-later: want 1073 applied and 1079 skipped"
    fi
    m1010_query v1079-gap-keeps-counts "$db" 3 'SELECT sent_count FROM verification_code_send;'
    if v1079_succeeds "$db"; then
      m1010_query v1079-gap-does-not-stop-rollback "$db" '1073_gap_probe' \
        "SELECT string_agg(version, ' ') FROM schema_migrations WHERE version ~ '^107[3-9]_' AND to_regclass('verification_code_send') IS NULL;"
    else
      m1011_fail "v1079-gap-does-not-stop-rollback"
    fi
  else
    m1011_fail "v1079-gap-filled-later"
  fi

  # 5. A later migration changed the table.
  cp -R "$work_dir/v1079-full" "$work_dir/v1079-later"
  echo 'ALTER TABLE verification_code_send ADD COLUMN later_probe INTEGER;' \
    >"$work_dir/v1079-later/migrations/1080_later_probe.up.sql"
  m1011_clone v1079_upgraded "$db"
  echo "INSERT INTO verification_code_send VALUES ('later@example.test', 'login', now(), 4, now());" | m1011_psql "$db"
  if m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v1079-later" "$db" up; then
    dump_schema "$db" v1079-later-before
    m1011_recorded "$db" v1079-later-before
    m1010_fails v1079-later-migration-refused v1079_rollback "$db" \
      'later upstream migrations are applied (1080_later_probe); undo them before 1079'
    dump_schema "$db" v1079-later-after
    m1011_recorded "$db" v1079-later-after
    compare v1079-refused-schema-unchanged v1079-later-before v1079-later-after
    compare v1079-refused-recorded-unchanged v1079-later-before-recorded v1079-later-after-recorded
    m1010_query v1079-refused-keeps-counts "$db" 4 'SELECT sent_count FROM verification_code_send;'
  else
    m1011_fail "v1079-later-migration-refused"
  fi
}
