#!/usr/bin/env bash
# Fork-only (not present upstream): checks rolling back the migrations of the
# upstream v0.18.0 sync (8, numbered 1055-1062) with
# server/rollback/v0180_1055_1062.sql, through a real psql. Sourced by
# scripts/fork-migrations-roundtrip.sh after the scripts of the earlier syncs,
# whose helpers and v0174_upgraded database (at 1054) it uses. See
# docs/fork-ci.md.
#
#   1. the migration runner's own down, then up;
#   2. the script from every version an upgrade can stop at, executed but not
#      recorded in schema_migrations;
#   3. the script cut off after every statement that changes something: running
#      it again finishes, and migrating up instead completes the upgrade;
#   4. data only the new version has a place for stops the script with nothing
#      changed, unless accept_data_loss is given;
#   5. a database already at 1054: success, nothing changed;
#   6. a later upstream migration, or a database not at 1054: refused;
#   7. 1055-1062, then the previous sync's script down to 1045.
# Each rollback must leave the schema and schema_migrations of a database that
# never had 1055-1062, and migrating up again must give the upgraded schema.

# shellcheck disable=SC2154 # set by fork-migrations-roundtrip.sh

V0180_FIRST=1055
V0180_LAST=1062
V0180_COUNT=8

v0180_rollback() {
  m1010_psql_file "$1" "$head_repo/server/rollback/v0180_1055_1062.sql"
}

v0180_rollback_accepting_loss() {
  psql "${DB_URL_PREFIX}$1${DB_URL_QUERY}" -X -q -v accept_data_loss=1 \
    -f "$head_repo/server/rollback/v0180_1055_1062.sql"
}

# v0180_succeeds <function> <db>: a run counts only when it exits 0 and prints
# its final line.
v0180_succeeds() {
  m1011_quiet "$1" "$2" || return 1
  if ! grep -q '^rolled back 1055-1062' "$work_dir/m1011.log"; then
    echo "exit 0 without the final line"
    return 1
  fi
}

# v0180_check_down <label> <db>: the database looks as if 1055-1062 never ran.
v0180_check_down() {
  dump_schema "$2" v0180-down
  m1011_recorded "$2" v0180-down
  compare "$1-schema" v0174-upgraded v0180-down
  compare "$1-recorded" v0180-before-recorded v0180-down-recorded
}

# v0180_check_up <label> <db>: migrating up again completes the upgrade.
v0180_check_up() {
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0180-full" "$2" up || {
    m1011_fail "$1-up"
    return
  }
  dump_schema "$2" v0180-reup
  compare "$1-up" v0180-upgraded v0180-reup
}

v0180_check_cuts() {
  local db=v0180_case line label lines=()
  mapfile -t lines < <(grep -nE '^(DELETE FROM schema_migrations |\\ir )' \
    "$head_repo/server/rollback/v0180_1055_1062.sql" | cut -d: -f1)
  # 8 versions and 7 down files; 1056 has nothing to undo.
  if [ "${#lines[@]}" -ne 15 ]; then
    m1011_fail "v0180-cut: ${#lines[@]} statements, want 15"
    return
  fi
  mkdir -p "$work_dir/v0180-cut/rollback"
  ln -s "$(CDPATH="" cd -- "$head_migrations" && pwd)" "$work_dir/v0180-cut/migrations"
  for line in "${lines[@]}"; do
    label="v0180-cut-line-$line"
    # A down file in BEGIN is cut off before its COMMIT.
    head -n "$line" "$head_repo/server/rollback/v0180_1055_1062.sql" >"$work_dir/v0180-cut/rollback/cut.sql"
    echo '\quit' >>"$work_dir/v0180-cut/rollback/cut.sql"
    m1011_clone v0180_upgraded "$db"
    if ! m1011_quiet m1010_psql_file "$db" "$work_dir/v0180-cut/rollback/cut.sql"; then
      m1011_fail "$label"
      continue
    fi
    m1011_clone "$db" v0180_forward
    if v0180_succeeds v0180_rollback "$db"; then
      v0180_check_down "$label-rerun" "$db"
    else
      m1011_fail "$label-rerun"
    fi
    v0180_check_up "$label-forward" v0180_forward
  done
}

check_rollback_v0180() {
  local db=v0180_case version number label versions=()

  mkdir -p "$work_dir/v0180-down/migrations"
  cp -R "$work_dir/v0174-full" "$work_dir/v0180-full"
  while IFS= read -r version; do
    number=$((10#${version%%_*}))
    if [ "$number" -ge "$V0180_FIRST" ] && [ "$number" -le "$V0180_LAST" ]; then
      versions+=("$version")
      cp "$head_migrations/$version.up.sql" "$work_dir/v0180-full/migrations/"
      cp "$head_migrations/$version.down.sql" "$work_dir/v0180-down/migrations/"
    fi
  done <"$work_dir/head-versions"
  if [ "${#versions[@]}" -ne "$V0180_COUNT" ]; then
    m1011_fail "v0180: found ${#versions[@]} migrations in 1055-1062, want $V0180_COUNT"
    return
  fi

  echo "::group::v0.18.0: databases before and after 1055-1062"
  m1011_recorded v0174_upgraded v0180-before
  m1011_clone v0174_upgraded v0180_upgraded
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0180-full" v0180_upgraded up
  dump_schema v0180_upgraded v0180-upgraded
  echo "::endgroup::"
  if ! grep -q browser_push "$out_dir/v0180-upgraded.sql" ||
    ! grep -q status_changed_at "$out_dir/v0180-upgraded.sql"; then
    m1011_fail "v0180: 1055-1062 did not change the schema as expected"
    return
  fi

  # 1. The runner's own down and up.
  m1011_clone v0180_upgraded "$db"
  if m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0180-down" "$db" down; then
    # Upstream's 1055 down leaves the narrower check NOT VALID; the script
    # validates it, the runner alone does not.
    echo 'ALTER TABLE issue_child_event VALIDATE CONSTRAINT issue_child_event_kind_check;' | m1011_psql "$db"
    v0180_check_down v0180-runner "$db"
    v0180_check_up v0180-runner "$db"
  else
    m1011_fail "v0180-runner-down"
  fi

  # 2. Every version an upgrade can stop at.
  cp -R "$work_dir/v0174-full" "$work_dir/v0180-partial"
  for version in "${versions[@]}"; do
    cp "$head_migrations/$version.up.sql" "$work_dir/v0180-partial/migrations/"
    label="v0180-stopped-at-${version%%_*}"
    m1011_clone v0174_upgraded "$db"
    m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0180-partial" "$db" up
    echo "DELETE FROM schema_migrations WHERE version = '$version';" | m1011_psql "$db"
    if v0180_succeeds v0180_rollback "$db"; then
      v0180_check_down "$label" "$db"
      v0180_check_up "$label" "$db"
    else
      m1011_fail "$label"
    fi
  done

  # 3. The script cut off.
  v0180_check_cuts

  # 4. Data the rollback would drop.
  m1011_clone v0180_upgraded "$db"
  m1011_psql "$db" <<'SQL'
INSERT INTO browser_push (endpoint, user_id, login_id, p256dh, auth_secret, application_key, expires_at)
VALUES ('https://push.example.test/1', gen_random_uuid(), 'login', 'key', 'secret', 'app', now() + interval '1 day');
INSERT INTO issue_child_event (workspace_id, parent_id, child_id, kind)
SELECT gen_random_uuid(), gen_random_uuid(), gen_random_uuid(), kind FROM unnest(ARRAY['closed', 'changed', 'ran']) AS kind;
SQL
  m1010_fails v0180-data-stops-rollback v0180_rollback "$db" \
    'would drop for good: 1 browser notification subscription(s)'
  dump_schema "$db" v0180-refused
  compare v0180-refused-schema-unchanged v0180-upgraded v0180-refused
  m1010_query v0180-refused-data-unchanged "$db" 1 'SELECT count(*) FROM browser_push;'
  if v0180_succeeds v0180_rollback_accepting_loss "$db"; then
    m1010_query v0180-older-events-kept "$db" closed 'SELECT kind FROM issue_child_event;'
    v0180_check_down v0180-accepted-loss "$db"
  else
    m1011_fail "v0180-accepted-loss"
  fi

  # 5. Already at 1054.
  m1011_clone v0174_upgraded "$db"
  if v0180_succeeds v0180_rollback "$db"; then
    v0180_check_down v0180-already-at-1054 "$db"
  else
    m1011_fail "v0180-already-at-1054"
  fi

  # 6. Refusals.
  m1011_clone v0180_upgraded "$db"
  echo "INSERT INTO schema_migrations (version) VALUES ('1063_later_upstream');" | m1011_psql "$db"
  m1010_fails v0180-later-migration-refused v0180_rollback "$db" 'later upstream migrations are applied (1063_later_upstream)'
  m1011_clone v0173_upgraded "$db"
  m1010_fails v0180-before-1054-refused v0180_rollback "$db" 'this is not a database the v0.18.0 sync upgraded'

  # 7. On to 1045 with the previous script, which refuses until 1055-1062 are gone.
  m1011_clone v0180_upgraded "$db"
  m1010_fails v0180-v0174-needs-1055-1062-undone v0174_rollback "$db" 'later upstream migrations are applied'
  if v0180_succeeds v0180_rollback "$db" && v0174_succeeds v0174_rollback "$db"; then
    v0174_check_down v0180-then-back-to-1045 "$db"
    v0180_check_up v0180-then-back-to-1045 "$db"
  else
    m1011_fail "v0180-then-back-to-1045"
  fi
}
