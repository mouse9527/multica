#!/usr/bin/env bash
# Fork-only test (not present upstream) for resolve-cli-versions.sh and
# published-digest.sh. Fake `npm` and `docker` on PATH serve the npm `latest`
# versions and the registry's answer.
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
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
# The image config, read by digest: FAKE_CONFIG is "index" for an index,
# anything else a single manifest; FAKE_REVISION is the revision label.
if [ "$#" = 6 ] && [ "$5 $6" = "--format {{json .Image}}" ]; then
  [ "$4" = "ghcr.io/acme/multica-runtime@$FAKE_REGISTRY" ] || { echo "config read by '$4', not by digest" >&2; exit 2; }
  config="{\"architecture\":\"amd64\",\"config\":{\"Labels\":{\"org.opencontainers.image.revision\":\"$FAKE_REVISION\"}}}"
  if [ "${FAKE_CONFIG:-}" = index ]; then printf '{"linux/amd64":%s}' "$config"; else printf '%s' "$config"; fi
  exit 0
fi
[ "$#" = 4 ] || { echo "unexpected docker call: $*" >&2; exit 2; }
case "${FAKE_REGISTRY:-}" in
  missing) echo "ERROR: $4: not found" >&2; exit 1 ;;
  unknown) echo 'ERROR: {"errors":[{"code":"MANIFEST_UNKNOWN","message":"manifest unknown"}]}' >&2; exit 1 ;;
  denied) echo "ERROR: unexpected status from HEAD request: 403 Forbidden" >&2; exit 1 ;;
  nodigest) printf 'Name:      %s\nMediaType: application/vnd.oci.image.manifest.v1+json\n' "$4" ;;
  *) printf 'Name:      %s\nMediaType: application/vnd.oci.image.manifest.v1+json\nDigest:    %s\n' "$4" "$FAKE_REGISTRY" ;;
esac
FAKE
chmod +x "$TEST_DIR/npm" "$TEST_DIR/docker"
export PATH="$TEST_DIR:$PATH"
failures=0

# check NAME WANT SCRIPT [ARGS...]: the script succeeds and prints exactly WANT.
check() {
  local name="$1" want="$2" script="$3" got
  shift 3
  if ! got=$(bash "$HERE/$script" "$@" 2>/dev/null); then
    echo "FAIL: $name: script failed" >&2; failures=$((failures + 1)); return
  fi
  if [ "$got" != "$want" ]; then
    printf 'FAIL: %s:\n--- got\n%s\n--- want\n%s\n' "$name" "$got" "$want" >&2
    failures=$((failures + 1))
  fi
}

# check_fails NAME SCRIPT [ARGS...]: the script fails and prints nothing.
check_fails() {
  local name="$1" script="$2" out status=0
  shift 2
  out=$(bash "$HERE/$script" "$@" 2>/dev/null) || status=$?
  if [ "$status" -eq 0 ] || [ -n "$out" ]; then
    echo "FAIL: $name: exit $status, output '$out'; want a failure with no output" >&2
    failures=$((failures + 1))
  fi
}

# resolve-cli-versions.sh: npm latest, validated.
check "npm latest" $'claude=2.1.400\ncodex=0.180.0\npi=1.10.0\ndsh=0.2.3-rc.1' resolve-cli-versions.sh
FAKE_NPM_FAIL=1 check_fails "npm error" resolve-cli-versions.sh
FAKE_CLAUDE='2.1.400; rm -rf /' check_fails "not a version" resolve-cli-versions.sh
FAKE_CLAUDE='' check_fails "empty version" resolve-cli-versions.sh

# published-digest.sh: the digest when published from this commit, nothing
# when not published, a failure otherwise.
ref=ghcr.io/acme/multica-runtime:v0.14.1-mouse.15
digest=sha256:2c698a0190c6254dc3070536f660decee98f56c4c67ca3a650727634ff04872f
sha=d055e51c9ccb422ba4da553382eecd758b08b81d
other=4c0ea79dab7d4e0c99fe88d2037588f8cc0bdea0
export FAKE_REVISION=$sha
FAKE_REGISTRY=$digest check "published from this commit" "$digest" published-digest.sh "$ref" "$sha"
FAKE_REGISTRY=$digest FAKE_CONFIG=index check "published index from this commit" "$digest" published-digest.sh "$ref" "$sha"
FAKE_REGISTRY=missing check "not found" "" published-digest.sh "$ref" "$sha"
FAKE_REGISTRY=unknown check "manifest unknown" "" published-digest.sh "$ref" "$sha"
# A release tag recreated on another commit: never reused, never replaced.
FAKE_REGISTRY=$digest FAKE_REVISION=$other check_fails "published from another commit" published-digest.sh "$ref" "$sha"
FAKE_REGISTRY=$digest FAKE_REVISION='' check_fails "published without a revision" published-digest.sh "$ref" "$sha"
FAKE_REGISTRY=denied check_fails "registry error" published-digest.sh "$ref" "$sha"
FAKE_REGISTRY=nodigest check_fails "no digest" published-digest.sh "$ref" "$sha"
FAKE_REGISTRY=sha256:abc check_fails "malformed digest" published-digest.sh "$ref" "$sha"
check_fails "no commit" published-digest.sh "$ref"
check_fails "no reference" published-digest.sh

if [ "$failures" -ne 0 ]; then
  echo "$failures check(s) failed" >&2
  exit 1
fi
echo "resolve-cli-versions / published-digest: all checks passed"
