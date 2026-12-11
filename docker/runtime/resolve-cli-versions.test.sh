#!/usr/bin/env bash
# Fork-only test (not present upstream) for resolve-cli-versions.sh. Fake
# `npm` and `docker` on PATH serve the npm `latest` versions and the
# published image (or a registry error).
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
SCRIPT="$HERE/resolve-cli-versions.sh"
TEST_DIR=$(mktemp -d "${TMPDIR:-/tmp}/resolve-cli-versions.XXXXXX")
trap 'rm -rf "$TEST_DIR"' EXIT

cat >"$TEST_DIR/npm" <<'FAKE'
#!/usr/bin/env bash
[ "$1 $3" = "view version" ] || { echo "unexpected npm call: $*" >&2; exit 2; }
case "$2" in
  @anthropic-ai/claude-code@latest) echo "${FAKE_CLAUDE-2.1.400}" ;;
  @openai/codex@latest) echo 0.180.0 ;;
  @earendil-works/pi-coding-agent@latest) echo 1.10.0 ;;
  @deepseek-ai/dsh@latest) [ -z "${FAKE_NPM_FAIL:-}" ] || { echo "npm error 503" >&2; exit 1; }; echo 0.2.3-rc.1 ;;
  *) echo "unexpected package: $2" >&2; exit 2 ;;
esac
FAKE
cat >"$TEST_DIR/docker" <<'FAKE'
#!/usr/bin/env bash
[ "$1 $2 $3" = "buildx imagetools inspect" ] || { echo "unexpected docker call: $*" >&2; exit 2; }
case "${FAKE_IMAGE:-}" in
  missing) echo "ERROR: $4: not found" >&2; exit 1 ;;
  denied) echo "ERROR: unexpected status from HEAD request: 403 Forbidden" >&2; exit 1 ;;
  *) printf '%s' "$FAKE_IMAGE" ;;
esac
FAKE
chmod +x "$TEST_DIR/npm" "$TEST_DIR/docker"
export PATH="$TEST_DIR:$PATH"
failures=0

fresh=$'claude=2.1.400\ncodex=0.180.0\npi=1.10.0\ndsh=0.2.3-rc.1\nsource=npm'
old_labels='{"multica-runtime.claude":"2.1.341","multica-runtime.codex":"0.177.1","multica-runtime.pi":"1.9.1","multica-runtime.dsh":"0.2.2-rc.5","multica-runtime.multica":"0.14.1-mouse.15"}'
old_out=$'claude=2.1.341\ncodex=0.177.1\npi=1.9.1\ndsh=0.2.2-rc.5'

check() {
  local name="$1" want="$2" got
  shift 2
  if ! got=$(bash "$SCRIPT" "$@" 2>/dev/null); then
    echo "FAIL: $name: script failed" >&2; failures=$((failures + 1)); return
  fi
  if [ "$got" != "$want" ]; then
    printf 'FAIL: %s:\n--- got\n%s\n--- want\n%s\n' "$name" "$got" "$want" >&2
    failures=$((failures + 1))
  fi
}

check_fails() {
  local name="$1" out status=0
  shift
  out=$(bash "$SCRIPT" "$@" 2>/dev/null) || status=$?
  if [ "$status" -eq 0 ] || [ -n "$out" ]; then
    echo "FAIL: $name: exit $status, output '$out'; want a failure with no versions" >&2
    failures=$((failures + 1))
  fi
}

ref=ghcr.io/acme/multica-runtime:v0.14.1-mouse.15

# No reference (pull requests): npm latest.
check "no reference" "$fresh"
# Not published yet: npm latest.
FAKE_IMAGE=missing check "unpublished tag" "$fresh" "$ref"
# Already published, single-platform manifest: its labels, not npm.
FAKE_IMAGE="{\"architecture\":\"amd64\",\"config\":{\"Labels\":$old_labels}}" \
  check "published manifest" "$old_out"$'\nsource='"$ref" "$ref"
# Already published as an index.
FAKE_IMAGE="{\"linux/amd64\":{\"config\":{\"Labels\":$old_labels}}}" \
  check "published index" "$old_out"$'\nsource='"$ref" "$ref"

# A registry error must not fall through to new versions.
FAKE_IMAGE=denied check_fails "registry error" "$ref"
# A published image without the labels cannot be reproduced.
FAKE_IMAGE='{"config":{"Labels":{"multica-runtime.claude":"2.1.341"}}}' check_fails "missing labels" "$ref"
# npm failures and odd version strings fail the build.
FAKE_NPM_FAIL=1 check_fails "npm error"
FAKE_CLAUDE='2.1.400; rm -rf /' check_fails "not a version"
FAKE_CLAUDE='' check_fails "empty version"

if [ "$failures" -ne 0 ]; then
  echo "$failures resolve-cli-versions check(s) failed" >&2
  exit 1
fi
echo "resolve-cli-versions: all checks passed"
