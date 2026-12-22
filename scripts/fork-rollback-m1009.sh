#!/usr/bin/env bash
# Fork-only (not present upstream), M-1009: checks rolling back the migrations
# of the upstream v0.17.0 sync (19, numbered 833-857) with
# server/rollback/m1009_833_857.sql, through a real psql. Sourced by
# scripts/fork-migrations-roundtrip.sh after scripts/fork-rollback-m1011.sh and
# scripts/fork-rollback-m1008.sh, whose helpers and m1008_upgraded database (at
# 832) it uses. See docs/fork-ci.md.
#
#   1. the migration runner's own down, then up, after a complete upgrade;
#   2. the script from every point an upgrade can stop at: after each version,
#      recorded in schema_migrations and executed but not recorded;
#   3. the script cut off after every statement that changes something: running
#      it again finishes, and migrating up instead completes the upgrade;
#   4. a skill limited to specific members: refused with nothing changed, then
#      accepted once the skill is open to the workspace;
#   5. a database already at 832: success, nothing changed;
#   6. a later upstream migration, or a database not at 832: refused;
#   7. 833-857, then 832 and 819-831 with the previous syncs' scripts: at 818.
# Each rollback must leave the schema and schema_migrations of a database that
# never had 833-857, and migrating up again must give the upgraded schema.

# shellcheck disable=SC2154 # set by fork-migrations-roundtrip.sh

M1009_FIRST=833
M1009_LAST=857
M1009_COUNT=19

m1009_rollback() {
  psql "${DB_URL_PREFIX}$1${DB_URL_QUERY}" -X -q -f "$head_repo/server/rollback/m1009_833_857.sql"
}

# A rollback counts only when it exits 0 and prints the final line.
m1009_rollback_succeeds() {
  m1011_quiet m1009_rollback "$1" || return 1
  if ! grep -q '^rolled back 833-857' "$work_dir/m1011.log"; then
    echo "exit 0 without the final line"
    return 1
  fi
}

# m1009_rollback_fails <label> <db> <expected message>
m1009_rollback_fails() {
  if m1009_rollback "$2" >"$work_dir/m1011.log" 2>&1 || ! grep -qF "$3" "$work_dir/m1011.log"; then
    cat "$work_dir/m1011.log"
    m1011_fail "$1: want a failure saying: $3"
  else
    echo "PASS  $1"
  fi
}

# m1009_check_down <label> <db>: the database looks as if 833-857 never ran.
m1009_check_down() {
  dump_schema "$2" m1009-down
  m1011_recorded "$2" m1009-down
  compare "$1-schema" m1008-upgraded m1009-down
  compare "$1-recorded" m1009-before-recorded m1009-down-recorded
}

# m1009_check_up <label> <db>: migrating up again completes the upgrade.
m1009_check_up() {
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/m1009-full" "$2" up || {
    m1011_fail "$1-up"
    return
  }
  dump_schema "$2" m1009-reup
  compare "$1-up" m1009-upgraded m1009-reup
}

check_rollback_m1009() {
  local db=m1009_case version number state label script line cut cuts=() versions=()

  mkdir -p "$work_dir/m1009-down/migrations"
  cp -R "$work_dir/m1008-full" "$work_dir/m1009-full"
  while IFS= read -r version; do
    number=$((10#${version%%_*}))
    if [ "$number" -ge "$M1009_FIRST" ] && [ "$number" -le "$M1009_LAST" ]; then
      versions+=("$version")
      cp "$head_migrations/$version.up.sql" "$work_dir/m1009-full/migrations/"
      cp "$head_migrations/$version.down.sql" "$work_dir/m1009-down/migrations/"
    fi
  done <"$work_dir/head-versions"
  if [ "${#versions[@]}" -ne "$M1009_COUNT" ]; then
    m1011_fail "m1009: found ${#versions[@]} migrations in 833-857, want $M1009_COUNT"
    return
  fi

  echo "::group::M-1009: databases before and after 833-857"
  m1011_recorded m1008_upgraded m1009-before
  m1011_clone m1008_upgraded m1009_upgraded
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/m1009-full" m1009_upgraded up
  dump_schema m1009_upgraded m1009-upgraded
  echo "::endgroup::"
  if ! grep -q comment_delivery_obligation "$out_dir/m1009-upgraded.sql"; then
    m1011_fail "m1009: 848 did not create its table"
    return
  fi

  # 1. The runner's own down and up.
  m1011_clone m1009_upgraded "$db"
  if m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/m1009-down" "$db" down; then
    m1009_check_down m1009-runner "$db"
    m1009_check_up m1009-runner "$db"
  else
    m1011_fail "m1009-runner-down"
  fi

  # 2. The rollback script from every point an upgrade can stop at.
  cp -R "$work_dir/m1008-full" "$work_dir/m1009-partial"
  for version in "${versions[@]}"; do
    cp "$head_migrations/$version.up.sql" "$work_dir/m1009-partial/migrations/"
    for state in recorded unrecorded; do
      label="m1009-stopped-at-${version%%_*}-$state"
      m1011_clone m1008_upgraded "$db"
      m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/m1009-partial" "$db" up
      if [ "$state" = unrecorded ]; then
        echo "DELETE FROM schema_migrations WHERE version = '$version';" | m1011_psql "$db"
      fi
      if m1009_rollback_succeeds "$db"; then
        m1009_check_down "$label" "$db"
        m1009_check_up "$label" "$db"
      else
        m1011_fail "$label"
      fi
    done
  done

  # 3. The rollback cut off after each statement that changes something (see
  # scripts/fork-rollback-m1011.sh for how a cut copy works).
  script="$head_repo/server/rollback/m1009_833_857.sql"
  mkdir -p "$work_dir/m1009-cut/rollback"
  ln -s "$(CDPATH="" cd -- "$head_migrations" && pwd)" "$work_dir/m1009-cut/migrations"
  mapfile -t cuts < <(grep -nE '^(DELETE FROM schema_migrations |\\ir )' "$script" | cut -d: -f1)
  cut=0
  for line in "${cuts[@]}"; do
    cut=$((cut + 1))
    label="m1009-cut-$(printf '%02d' "$cut")-line-$line"
    {
      head -n "$line" "$script"
      echo '\quit'
    } >"$work_dir/m1009-cut/rollback/cut.sql"
    m1011_clone m1009_upgraded "$db"
    if ! m1011_quiet psql "${DB_URL_PREFIX}$db${DB_URL_QUERY}" -X -q -f "$work_dir/m1009-cut/rollback/cut.sql"; then
      m1011_fail "$label"
      continue
    fi
    m1011_clone "$db" m1009_forward
    if m1009_rollback_succeeds "$db"; then
      m1009_check_down "$label-rerun" "$db"
    else
      m1011_fail "$label-rerun"
    fi
    m1009_check_up "$label-forward" m1009_forward
  done
  if [ "$cut" -ne $((M1009_COUNT * 2)) ]; then
    m1011_fail "m1009-cut: $cut cut points, want $((M1009_COUNT * 2))"
  fi

  # 4. A skill only some members may read.
  m1011_clone m1009_upgraded "$db"
  m1011_psql "$db" <<'SQL'
INSERT INTO workspace (id, name, slug)
VALUES ('00000000-0000-0000-0000-000000000a09', 'Rollback', 'rollback-m1009');
INSERT INTO skill (id, workspace_id, name, description, content, visibility)
VALUES ('00000000-0000-0000-0000-000000000d09', '00000000-0000-0000-0000-000000000a09', 'Restricted', '', '', 'members');
SQL
  m1011_recorded "$db" m1009-restricted-before
  m1009_rollback_fails m1009-restricted-skill-refused "$db" '"Restricted": 00000000-0000-0000-0000-000000000d09'
  dump_schema "$db" m1009-restricted
  m1011_recorded "$db" m1009-restricted-after
  compare m1009-restricted-skill-schema-unchanged m1009-upgraded m1009-restricted
  compare m1009-restricted-skill-recorded-unchanged m1009-restricted-before-recorded m1009-restricted-after-recorded
  echo "UPDATE skill SET visibility = 'workspace' WHERE id = '00000000-0000-0000-0000-000000000d09';" | m1011_psql "$db"
  if m1009_rollback_succeeds "$db"; then
    m1009_check_down m1009-restricted-skill-opened "$db"
  else
    m1011_fail "m1009-restricted-skill-opened"
  fi

  # 5. Already at 832.
  m1011_clone m1008_upgraded "$db"
  if m1009_rollback_succeeds "$db"; then
    m1009_check_down m1009-already-at-832 "$db"
  else
    m1011_fail "m1009-already-at-832"
  fi

  # 6. Refusals.
  m1011_clone m1009_upgraded "$db"
  echo "INSERT INTO schema_migrations (version) VALUES ('858_later_upstream');" | m1011_psql "$db"
  m1009_rollback_fails m1009-later-migration-refused "$db" 'later upstream migrations are applied (858_later_upstream)'
  m1011_clone m1011_upgraded "$db"
  m1009_rollback_fails m1009-before-832-refused "$db" 'this is not a database the v0.17.0 sync upgraded'

  # 7. All the way back to 818. The previous script refuses until 833-857 are
  # gone.
  m1011_clone m1009_upgraded "$db"
  m1008_rollback_fails m1009-m1008-needs-833-857-undone "$db" 'later upstream migrations are applied'
  if m1009_rollback_succeeds "$db" && m1008_rollback_succeeds "$db" && m1011_rollback_succeeds "$db"; then
    m1011_check_down m1009-then-m1008-then-m1011 "$db"
    m1009_check_up m1009-then-m1008-then-m1011 "$db"
  else
    m1011_fail "m1009-then-m1008-then-m1011"
  fi
}
