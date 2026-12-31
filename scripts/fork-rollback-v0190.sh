#!/usr/bin/env bash
# Fork-only (not present upstream): checks rolling back the migrations of the
# upstream v0.19.0 sync (10, numbered 1063-1072) with
# server/rollback/v0190_1063_1072.sql, through a real psql. Sourced by
# scripts/fork-migrations-roundtrip.sh after the scripts of the earlier syncs,
# whose helpers and v0180_upgraded database (at 1062) it uses. See
# docs/fork-ci.md.
#
#   1. the migration runner's own down, then up;
#   2. the script from every version an upgrade can stop at, executed but not
#      recorded in schema_migrations;
#   3. the script cut off after every statement that changes something: running
#      it again finishes, and migrating up instead completes the upgrade;
#   4. suspended accounts stop the script with nothing changed, unless
#      accept_data_loss is given; sealed share link codes always do. The limits
#      1069 put on existing links stay;
#   5. a database already at 1062: success, nothing changed;
#   6. a later upstream migration, or a database not at 1062: refused;
#   7. 1063-1072, then the previous sync's script down to 1054.
# Each rollback must leave the schema and schema_migrations of a database that
# never had 1063-1072, and migrating up again must give the upgraded schema.

# shellcheck disable=SC2154 # set by fork-migrations-roundtrip.sh

V0190_FIRST=1063
V0190_LAST=1072
V0190_COUNT=10

# The links of check 4 after 1069: code, active, use limit, days left.
V0190_LINKS='before:false:-:- long:true:103:30 open:true:103:7 short:true:5:1'
V0190_LINKS_SQL="SELECT string_agg(concat_ws(':', code, is_active::text, COALESCE(max_uses::text, '-'),
  COALESCE(round(extract(epoch FROM expires_at - now()) / 86400)::text, '-')), ' ' ORDER BY code) FROM workspace_share_link;"

v0190_rollback() {
  m1010_psql_file "$1" "$head_repo/server/rollback/v0190_1063_1072.sql"
}

v0190_rollback_accepting_loss() {
  psql "${DB_URL_PREFIX}$1${DB_URL_QUERY}" -X -q -v accept_data_loss=1 \
    -f "$head_repo/server/rollback/v0190_1063_1072.sql"
}

# v0190_succeeds <function> <db>: a run counts only when it exits 0 and prints
# its final line.
v0190_succeeds() {
  m1011_quiet "$1" "$2" || return 1
  if ! grep -q '^rolled back 1063-1072' "$work_dir/m1011.log"; then
    echo "exit 0 without the final line"
    return 1
  fi
}

# v0190_check_down <label> <db>: the database looks as if 1063-1072 never ran.
v0190_check_down() {
  dump_schema "$2" v0190-down
  m1011_recorded "$2" v0190-down
  compare "$1-schema" v0180-upgraded v0190-down
  compare "$1-recorded" v0190-before-recorded v0190-down-recorded
}

# v0190_check_up <label> <db>: migrating up again completes the upgrade.
v0190_check_up() {
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0190-full" "$2" up || {
    m1011_fail "$1-up"
    return
  }
  dump_schema "$2" v0190-reup
  compare "$1-up" v0190-upgraded v0190-reup
}

v0190_check_cuts() {
  local db=v0190_case line label lines=()
  mapfile -t lines < <(grep -nE '^(DELETE FROM schema_migrations |\\ir )' \
    "$head_repo/server/rollback/v0190_1063_1072.sql" | cut -d: -f1)
  # 10 versions and 10 down files.
  if [ "${#lines[@]}" -ne 20 ]; then
    m1011_fail "v0190-cut: ${#lines[@]} statements, want 20"
    return
  fi
  mkdir -p "$work_dir/v0190-cut/rollback"
  ln -s "$(CDPATH="" cd -- "$head_migrations" && pwd)" "$work_dir/v0190-cut/migrations"
  for line in "${lines[@]}"; do
    label="v0190-cut-line-$line"
    # A down file in BEGIN is cut off before its COMMIT.
    head -n "$line" "$head_repo/server/rollback/v0190_1063_1072.sql" >"$work_dir/v0190-cut/rollback/cut.sql"
    echo '\quit' >>"$work_dir/v0190-cut/rollback/cut.sql"
    m1011_clone v0190_upgraded "$db"
    if ! m1011_quiet m1010_psql_file "$db" "$work_dir/v0190-cut/rollback/cut.sql"; then
      m1011_fail "$label"
      continue
    fi
    m1011_clone "$db" v0190_forward
    if v0190_succeeds v0190_rollback "$db"; then
      v0190_check_down "$label-rerun" "$db"
    else
      m1011_fail "$label-rerun"
    fi
    v0190_check_up "$label-forward" v0190_forward
  done
}

check_rollback_v0190() {
  local db=v0190_case version number label versions=()

  mkdir -p "$work_dir/v0190-down/migrations"
  cp -R "$work_dir/v0180-full" "$work_dir/v0190-full"
  while IFS= read -r version; do
    number=$((10#${version%%_*}))
    if [ "$number" -ge "$V0190_FIRST" ] && [ "$number" -le "$V0190_LAST" ]; then
      versions+=("$version")
      cp "$head_migrations/$version.up.sql" "$work_dir/v0190-full/migrations/"
      cp "$head_migrations/$version.down.sql" "$work_dir/v0190-down/migrations/"
    fi
  done <"$work_dir/head-versions"
  if [ "${#versions[@]}" -ne "$V0190_COUNT" ]; then
    m1011_fail "v0190: found ${#versions[@]} migrations in 1063-1072, want $V0190_COUNT"
    return
  fi

  echo "::group::v0.19.0: databases before and after 1063-1072"
  m1011_recorded v0180_upgraded v0190-before
  m1011_clone v0180_upgraded v0190_upgraded
  m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0190-full" v0190_upgraded up
  dump_schema v0190_upgraded v0190-upgraded
  echo "::endgroup::"
  if ! grep -q code_sealed "$out_dir/v0190-upgraded.sql" ||
    ! grep -q suspended_at "$out_dir/v0190-upgraded.sql"; then
    m1011_fail "v0190: 1063-1072 did not change the schema as expected"
    return
  fi

  # 1. The runner's own down and up.
  m1011_clone v0190_upgraded "$db"
  if m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0190-down" "$db" down; then
    v0190_check_down v0190-runner "$db"
    v0190_check_up v0190-runner "$db"
  else
    m1011_fail "v0190-runner-down"
  fi

  # 2. Every version an upgrade can stop at.
  cp -R "$work_dir/v0180-full" "$work_dir/v0190-partial"
  for version in "${versions[@]}"; do
    cp "$head_migrations/$version.up.sql" "$work_dir/v0190-partial/migrations/"
    label="v0190-stopped-at-${version%%_*}"
    m1011_clone v0180_upgraded "$db"
    m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0190-partial" "$db" up
    echo "DELETE FROM schema_migrations WHERE version = '$version';" | m1011_psql "$db"
    if v0190_succeeds v0190_rollback "$db"; then
      v0190_check_down "$label" "$db"
      v0190_check_up "$label" "$db"
    else
      m1011_fail "$label"
    fi
  done

  # 3. The script cut off.
  v0190_check_cuts

  # 4. Suspended accounts and sealed codes stop the script; what 1069 did to
  # the links that existed stays after it.
  m1011_clone v0180_upgraded "$db"
  m1011_psql "$db" <<'SQL'
INSERT INTO workspace_share_link (workspace_id, code, created_by, expires_at, max_uses, use_count, created_at)
SELECT gen_random_uuid(), code, gen_random_uuid(), expires_at, max_uses, 3, created_at
FROM (VALUES
    ('before', NULL::timestamptz, NULL::int, timestamptz '2026-11-28 23:59:59+00'),
    ('open', NULL, NULL, '2026-11-29 00:00:00+00'),
    ('short', now() + interval '1 day', 5, '2026-11-29 00:00:00+00'),
    ('long', now() + interval '90 days', NULL, '2026-11-29 00:00:00+00')
) AS link (code, expires_at, max_uses, created_at);
SQL
  if m1011_quiet migrate "$work_dir/migrate-head" "$work_dir/v0190-full" "$db" up; then
    m1010_query v0190-existing-links-bounded "$db" "$V0190_LINKS" "$V0190_LINKS_SQL"
  else
    m1011_fail "v0190-existing-links-up"
  fi
  m1011_psql "$db" <<'SQL'
INSERT INTO "user" (name, email, suspended_at, suspended_by, suspended_reason)
VALUES ('Suspended', 'suspended@example.test', now(), 'operator', 'test');
SQL
  m1010_fails v0190-suspension-stops-rollback v0190_rollback "$db" \
    'would lift the suspension of 1 account(s)'
  dump_schema "$db" v0190-refused
  compare v0190-refused-schema-unchanged v0190-upgraded v0190-refused
  m1010_query v0190-refused-data-unchanged "$db" 1 'SELECT count(*) FROM "user" WHERE suspended_at IS NOT NULL;'

  echo "UPDATE workspace_share_link SET code = NULL, code_sealed = decode('01', 'hex') WHERE code = 'open';" | m1011_psql "$db"
  m1010_fails v0190-sealed-code-stops-rollback v0190_rollback_accepting_loss "$db" \
    '1 share link code(s) are sealed'
  # What agent_secrets decrypt leaves.
  echo "UPDATE workspace_share_link SET code = 'open', code_sealed = NULL WHERE code IS NULL;" | m1011_psql "$db"
  if v0190_succeeds v0190_rollback_accepting_loss "$db"; then
    m1010_query v0190-links-keep-their-limits "$db" "$V0190_LINKS" "$V0190_LINKS_SQL"
    v0190_check_down v0190-accepted-loss "$db"
  else
    m1011_fail "v0190-accepted-loss"
  fi

  # 5. Already at 1062.
  m1011_clone v0180_upgraded "$db"
  if v0190_succeeds v0190_rollback "$db"; then
    v0190_check_down v0190-already-at-1062 "$db"
  else
    m1011_fail "v0190-already-at-1062"
  fi

  # 6. Refusals.
  m1011_clone v0190_upgraded "$db"
  echo "INSERT INTO schema_migrations (version) VALUES ('1073_later_upstream');" | m1011_psql "$db"
  m1010_fails v0190-later-migration-refused v0190_rollback "$db" 'later upstream migrations are applied (1073_later_upstream)'
  m1011_clone v0174_upgraded "$db"
  m1010_fails v0190-before-1062-refused v0190_rollback "$db" 'this is not a database the v0.19.0 sync upgraded'

  # 7. On to 1054 with the previous script, which refuses until 1063-1072 are gone.
  m1011_clone v0190_upgraded "$db"
  m1010_fails v0190-v0180-needs-1063-1072-undone v0180_rollback "$db" 'later upstream migrations are applied'
  if v0190_succeeds v0190_rollback "$db" && v0180_succeeds v0180_rollback "$db"; then
    v0180_check_down v0190-then-back-to-1054 "$db"
    v0190_check_up v0190-then-back-to-1054 "$db"
  else
    m1011_fail "v0190-then-back-to-1054"
  fi
}
