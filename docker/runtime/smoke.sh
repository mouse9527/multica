#!/usr/bin/env bash
# Fork-only file (not present upstream). Smoke test for the Multica runtime
# image, run by .github/workflows/build-runtime-image.yml before anything is
# pushed:
#
#   docker/runtime/smoke.sh <image> <expected multica version> <expected commit>
#
# Runs the image the way a cluster would: read-only root, /tmp as a fresh
# tmpfs, home on a volume, no capabilities, non-root.
set -euo pipefail
IMG=${1:?usage: smoke.sh <image> <version> <commit>}
VERSION=${2:?usage: smoke.sh <image> <version> <commit>}
COMMIT=${3:?usage: smoke.sh <image> <version> <commit>}
HERE=$(cd "$(dirname "$0")" && pwd)
NAME=multica-runtime-smoke-$$
HOMEVOL=multica-runtime-smoke-home-$$
WORK=$(mktemp -d)
cleanup() {
  status=$?
  if [ $status -ne 0 ]; then echo "--- container log"; docker logs "$NAME" 2>&1 | tail -40 || true; fi
  docker rm -f "$NAME" >/dev/null 2>&1 || true
  docker volume rm "$HOMEVOL" >/dev/null 2>&1 || true
  rm -rf "$WORK"
  exit $status
}
trap cleanup EXIT
fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "ok - $*"; }
# One-off command in a hardened container with the home volume.
run() {
  docker run --rm --read-only --tmpfs /tmp --cap-drop ALL --security-opt no-new-privileges \
    -v "$HOMEVOL:/home/agent" --entrypoint "$1" "$IMG" "${@:2}"
}
label() { docker image inspect "$IMG" --format "{{index .Config.Labels \"multica-runtime.$1\"}}"; }

docker volume create "$HOMEVOL" >/dev/null

# 1. Runs as the unprivileged runtime user and cannot change the CLIs.
[ "$(run id -u)" = 10001 ] && [ "$(run id -g)" = 10001 ] || fail "not running as 10001:10001"
run sh -c 'test -w "$HOME" && ! test -w /opt/multica-runtime/cli && ! test -w /usr/local/bin/multica && ! test -w /usr/local/bin' \
  || fail "home must be writable and the CLIs read-only"
ok "runs as 10001:10001; home writable, CLIs read-only"

# 2. multica is the version and commit this build was asked for.
info=$(run multica version --output json)
echo "$info"
[ "$(echo "$info" | jq -r .version)" = "$VERSION" ] || fail "multica version is not $VERSION"
[ "$(echo "$info" | jq -r .commit)" = "${COMMIT:0:7}" ] || fail "multica commit is not ${COMMIT:0:7}"
[ "$(label multica)" = "$VERSION" ] || fail "multica label is not $VERSION"
ok "multica version $VERSION, commit ${COMMIT:0:7}"

# 3. Every CLI runs and reports the version in its label and in VERSIONS.
versions=$(run cat /opt/multica-runtime/VERSIONS)
echo "$versions"
for c in claude codex pi dsh pnpm; do
  want=$(label "$c")
  [ -n "$want" ] || fail "label multica-runtime.$c missing"
  run "$c" --version 2>&1 | tee /dev/stderr | grep -qF "$want" || fail "$c --version does not report $want"
  echo "$versions" | grep -E "^$c: " | grep -qF "$want" || fail "VERSIONS does not record $c $want"
done
echo "$versions" | grep -qxF "multica: $VERSION" || fail "VERSIONS does not record multica $VERSION"
run gh --version | head -1 | grep -q '^gh version ' || fail "gh --version"
run git --version >/dev/null || fail "git"
run rg --version >/dev/null || fail "ripgrep"
run node --version >/dev/null || fail "node"
run sh -c 'python3 -m venv /tmp/venv && /tmp/venv/bin/python -c "import sys; print(sys.version)"' >/dev/null || fail "python3 venv"
[ "$(run pnpm config get update-notifier)" = false ] || fail "pnpm update notifier is on"
ok "claude, codex, pi, dsh, pnpm match their labels and VERSIONS; gh, git, rg, node, python3 venv run"

# 3b. The dsh profile install path works: `dsh plugin --profile multica add`
# is what the daemon runs for MULTICA_DSH_PROFILE_BUNDLE, and it needs pnpm.
# A local stand-in package replaces the real bundle, which deployments supply.
run sh -c 'set -e
  mkdir -p "$HOME/smoke-bundle"
  printf "{\"name\":\"multica-runtime-smoke-bundle\",\"version\":\"1.0.0\"}\n" > "$HOME/smoke-bundle/package.json"
  dsh plugin --profile multica add "$HOME/smoke-bundle"
  test -f "$HOME/.dsh/profiles/multica/node_modules/multica-runtime-smoke-bundle/package.json"
  dsh plugin --profile multica remove multica-runtime-smoke-bundle
  rm -rf "$HOME/smoke-bundle"' || fail "dsh plugin --profile multica add did not install a package"
ok "dsh plugin --profile multica add installs a package (pnpm on PATH)"

# 4. No credentials or agent configuration in the image.
docker run --rm --entrypoint sh "$IMG" -c 'test -z "$(ls -A /home/agent)"' || fail "/home/agent is not empty in the image"
found=$(docker run --rm --entrypoint sh "$IMG" -c \
  'find /home/agent /opt -path "*/node_modules" -prune -o \( -name auth.json -o -name ".credentials*" -o -name hosts.yml \
     -o -name config.toml -o -name models.json -o -name cordis.patch.yml -o -name "*.pem" -o -name "id_*" \
     -o -path "*/.multica/*" \) -print')
[ -z "$found" ] || fail "credential or config files in the image: $found"
if docker image inspect "$IMG" --format '{{range .Config.Env}}{{println .}}{{end}}' \
    | grep -E '^(ANTHROPIC_|OPENAI_|LITELLM|GEMINI_|DEEPSEEK_)|_(API_KEY|TOKEN|SECRET)='; then
  fail "the image presets provider or credential variables"
fi
mkdir -p "$WORK/control"
printf 'token: ghp_%s\n' "$(printf 'a%.0s' $(seq 36))" > "$WORK/control/hosts.yml"
if python3 "$HERE/scan_secrets.py" "$WORK/control" >/dev/null; then fail "scanner missed a planted token"; fi
docker run --rm -i --user 0 --entrypoint python3 "$IMG" - /home/agent /opt < "$HERE/scan_secrets.py" \
  || fail "credential-shaped data under /home/agent or /opt"
ok "empty home; no auth/config files, provider variables or token-shaped data (scanner caught the planted control)"

# 5. LICENSE and NOTICE ship with the image.
run sh -c 'test -s /opt/multica-runtime/LICENSE && test -s /opt/multica-runtime/NOTICE' || fail "LICENSE/NOTICE missing"
ok "LICENSE and NOTICE in /opt/multica-runtime"

# 6. The entrypoint waits for a login instead of exiting, then starts the daemon.
docker run -d --name "$NAME" --read-only --tmpfs /tmp --cap-drop ALL --security-opt no-new-privileges \
  -v "$HOMEVOL:/home/agent" -e MULTICA_RUNTIME_LOGIN_POLL_SECONDS=1 "$IMG" >/dev/null
waitlog() {
  for _ in $(seq 30); do docker logs "$NAME" 2>&1 | grep -qF "$1" && return 0; sleep 1; done
  return 1
}
waitlog "not logged in" || fail "entrypoint did not report the missing login"
[ "$(docker inspect -f '{{.State.Running}}' "$NAME")" = true ] || fail "container exited without a login"
# A stored token stands in for `multica login` (which needs a server); the
# daemon then starts and fails to reach the unroutable server, which is fine.
docker exec "$NAME" sh -c 'mkdir -p ~/.multica && printf "{\"server_url\":\"http://127.0.0.1:9\",\"token\":\"mul_%s\"}\n" "$(printf 0%.0s $(seq 40))" > ~/.multica/config.json'
waitlog "starting the multica daemon $VERSION" || fail "entrypoint did not start the daemon after login"
# The daemon's own first log line, which it writes only to ~/.multica/daemon.log:
# proves the daemon itself ran and that its log reaches the container output.
if ! waitlog "starting daemon"; then
  echo "--- ~/.multica/daemon.log on the volume"
  run sh -c 'ls -l "$HOME/.multica"; head -20 "$HOME/.multica/daemon.log"' || true
  fail "the daemon's log did not reach the container output"
fi
ok "entrypoint waits for a login, then starts the daemon; its log reaches the container output"

echo "smoke test passed"
