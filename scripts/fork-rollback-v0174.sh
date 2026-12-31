#!/usr/bin/env bash
# Fork-only (not present upstream): checks rolling back the migrations of the
# upstream v0.17.4 sync (9, numbered 1046-1054) with
# server/rollback/v0174_1046_1054.sql, through a real psql. Sourced by
# scripts/fork-migrations-roundtrip.sh after the scripts of the earlier syncs,
# whose helpers and v0173_upgraded database (at 1045) it uses. See
# docs/fork-ci.md.
#
#   1. the migration runner's own down, then up;
#   2. the script from every version an upgrade can stop at, executed but not
#      recorded in schema_migrations;
#   3. the script cut off after every statement that changes something: running
#      it again finishes, and migrating up instead completes the upgrade;
#   4. data only the new version has a place for stops the script with nothing
#      changed, unless accept_data_loss is given;
#   5. a database already at 1045: success, nothing changed;
#   6. a later upstream migration, or a database not at 1045: refused;
#   7. 1046-1054, then the previous sync's script down to 992.
# Each rollback must leave the schema and schema_migrations of a database that
# never had 1046-1054, and migrating up again must give the upgraded schema.

# shellcheck disable=SC2154 # set by fork-migrations-roundtrip.sh

V0174_FIRST=1046
V0174_LAST=1054
V0174_COUNT=9

v0174_rollback() {
  m1010_psql_file "$1" "$head_repo/server/rollback/v0174_1046_1054.sql"
}

v0174_rollback_accepting_loss() {
  psql "${DB_URL_PREFIX}$1${DB_URL_QUERY}" -X -q -v accept_data_loss=1 \
    -f "$head_repo/server/rollback/v0174_1046_1054.sql"
}

# v0174_succeeds <function> <db>: a run counts only when it exits 0 and prints
# its final line.
v0174_succeeds() {
  m1011_quiet "$1" "$2" || return 1
  if ! grep -q '^rolled back 1046-1054' "$work_dir/m1011.log"; then
    echo "exit 0 without the final line"
    return 1
  fi
}

# v0174_check_down <label> <db>: the database looks as if 1046-1054 never ran.
v0174_check_down() {
  dump_schema "$2" v0174-down
  m1011_recorded "$2" v0174-down
  compare "$1-schema" v0173-upgraded v0174-down
  compare "$1-recorded" v0174-before-recorded v0174-down-recorded
}

# v0174_check_up <label> <db>: migrating up again completes the upgrade.
v0174_check_up() {
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0174-full" "$2" up || {
    m1011_fail "$1-up"
    return
  }
  dump_schema "$2" v0174-reup
  compare "$1-up" v0174-upgraded v0174-reup
}

v0174_check_cuts() {
  local db=v0174_case line label lines=()
  mapfile -t lines < <(grep -nE '^(DELETE FROM schema_migrations |\\ir )' \
    "$head_repo/server/rollback/v0174_1046_1054.sql" | cut -d: -f1)
  # 9 versions and 9 down files.
  if [ "${#lines[@]}" -ne 18 ]; then
    m1011_fail "v0174-cut: ${#lines[@]} statements, want 18"
    return
  fi
  mkdir -p "$work_dir/v0174-cut/rollback"
  ln -s "$(CDPATH="" cd -- "$head_migrations" && pwd)" "$work_dir/v0174-cut/migrations"
  for line in "${lines[@]}"; do
    label="v0174-cut-line-$line"
    # A down file in BEGIN is cut off before its COMMIT.
    head -n "$line" "$head_repo/server/rollback/v0174_1046_1054.sql" >"$work_dir/v0174-cut/rollback/cut.sql"
    echo '\quit' >>"$work_dir/v0174-cut/rollback/cut.sql"
    m1011_clone v0174_upgraded "$db"
    if ! m1011_quiet m1010_psql_file "$db" "$work_dir/v0174-cut/rollback/cut.sql"; then
      m1011_fail "$label"
      continue
    fi
    m1011_clone "$db" v0174_forward
    if v0174_succeeds v0174_rollback "$db"; then
      v0174_check_down "$label-rerun" "$db"
    else
      m1011_fail "$label-rerun"
    fi
    v0174_check_up "$label-forward" v0174_forward
  done
}

check_rollback_v0174() {
  local db=v0174_case version number label versions=()

  mkdir -p "$work_dir/v0174-down/migrations"
  cp -R "$work_dir/v0173-full" "$work_dir/v0174-full"
  while IFS= read -r version; do
    number=$((10#${version%%_*}))
    if [ "$number" -ge "$V0174_FIRST" ] && [ "$number" -le "$V0174_LAST" ]; then
      versions+=("$version")
      cp "$head_migrations/$version.up.sql" "$work_dir/v0174-full/migrations/"
      cp "$head_migrations/$version.down.sql" "$work_dir/v0174-down/migrations/"
    fi
  done <"$work_dir/head-versions"
  if [ "${#versions[@]}" -ne "$V0174_COUNT" ]; then
    m1011_fail "v0174: found ${#versions[@]} migrations in 1046-1054, want $V0174_COUNT"
    return
  fi

  echo "::group::v0.17.4: databases before and after 1046-1054"
  m1011_recorded v0173_upgraded v0174-before
  m1011_clone v0173_upgraded v0174_upgraded
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0174-full" v0174_upgraded up
  dump_schema v0174_upgraded v0174-upgraded
  echo "::endgroup::"
  if ! grep -q project_member_chat "$out_dir/v0174-upgraded.sql" ||
    grep -q idx_agent_task_queue_claim_candidates "$out_dir/v0174-upgraded.sql"; then
    m1011_fail "v0174: 1046-1054 did not change the schema as expected"
    return
  fi

  # 1. The runner's own down and up.
  m1011_clone v0174_upgraded "$db"
  if m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0174-down" "$db" down; then
    v0174_check_down v0174-runner "$db"
    v0174_check_up v0174-runner "$db"
  else
    m1011_fail "v0174-runner-down"
  fi

  # 2. Every version an upgrade can stop at.
  cp -R "$work_dir/v0173-full" "$work_dir/v0174-partial"
  for version in "${versions[@]}"; do
    cp "$head_migrations/$version.up.sql" "$work_dir/v0174-partial/migrations/"
    label="v0174-stopped-at-${version%%_*}"
    m1011_clone v0173_upgraded "$db"
    m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0174-partial" "$db" up
    echo "DELETE FROM schema_migrations WHERE version = '$version';" | m1011_psql "$db"
    if v0174_succeeds v0174_rollback "$db"; then
      v0174_check_down "$label" "$db"
      v0174_check_up "$label" "$db"
    else
      m1011_fail "$label"
    fi
  done

  # 3. The script cut off.
  v0174_check_cuts

  # 4. Data the rollback would drop.
  m1011_clone v0174_upgraded "$db"
  m1011_psql "$db" <<'SQL'
INSERT INTO project_member_chat (project_id, user_id, workspace_id, chat_session_id)
VALUES (gen_random_uuid(), gen_random_uuid(), gen_random_uuid(), gen_random_uuid());
INSERT INTO issue_view_preference (workspace_id, user_id, scope_type, scope_id)
SELECT w, gen_random_uuid(), scope, w
FROM (SELECT gen_random_uuid() AS w) ws, unnest(ARRAY['v1_projects', 'v1_sidebar']) AS scope;
SQL
  m1010_fails v0174-data-stops-rollback v0174_rollback "$db" \
    'would drop for good: 1 project chat(s) of members; 1 sidebar project list(s)'
  dump_schema "$db" v0174-refused
  compare v0174-refused-schema-unchanged v0174-upgraded v0174-refused
  m1010_query v0174-refused-data-unchanged "$db" 1 'SELECT count(*) FROM project_member_chat;'
  if v0174_succeeds v0174_rollback_accepting_loss "$db"; then
    m1010_query v0174-other-preferences-kept "$db" v1_sidebar 'SELECT scope_type FROM issue_view_preference;'
    v0174_check_down v0174-accepted-loss "$db"
  else
    m1011_fail "v0174-accepted-loss"
  fi

  # 5. Already at 1045.
  m1011_clone v0173_upgraded "$db"
  if v0174_succeeds v0174_rollback "$db"; then
    v0174_check_down v0174-already-at-1045 "$db"
  else
    m1011_fail "v0174-already-at-1045"
  fi

  # 6. Refusals.
  m1011_clone v0174_upgraded "$db"
  echo "INSERT INTO schema_migrations (version) VALUES ('1055_later_upstream');" | m1011_psql "$db"
  m1010_fails v0174-later-migration-refused v0174_rollback "$db" 'later upstream migrations are applied (1055_later_upstream)'
  m1011_clone v0172_upgraded "$db"
  m1010_fails v0174-before-1045-refused v0174_rollback "$db" 'this is not a database the v0.17.4 sync upgraded'

  # 7. On to 992 with the previous script, which refuses until 1046-1054 are gone.
  m1011_clone v0174_upgraded "$db"
  m1010_fails v0174-v0173-needs-1046-1054-undone v0173_rollback "$db" 'later upstream migrations are applied'
  if v0174_succeeds v0174_rollback "$db" && v0173_succeeds v0173_rollback "$db"; then
    v0173_check_down v0174-then-back-to-992 "$db"
    v0174_check_up v0174-then-back-to-992 "$db"
  else
    m1011_fail "v0174-then-back-to-992"
  fi
}
