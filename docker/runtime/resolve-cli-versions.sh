#!/usr/bin/env bash
# Fork-only file (not present upstream). Used by
# .github/workflows/build-runtime-image.yml.
#
#   docker/runtime/resolve-cli-versions.sh [<published image reference>]
#
# Decides which claude / codex / pi / dsh versions a runtime image build
# installs, and prints them as KEY=VALUE lines for $GITHUB_OUTPUT:
#
#   claude=2.1.341
#   codex=0.177.1
#   pi=1.9.1
#   dsh=0.2.2-rc.5
#   source=npm            (or: source=<published image reference>)
#
# Normally each CLI is the version its npm `latest` dist-tag points at right
# now, so every build ships the newest CLIs. When <published image reference>
# is given and already exists (a re-run of a main commit or release tag that
# was already pushed), the versions recorded in its multica-runtime.* labels
# are used instead, so re-running a build never changes what an existing image
# tag contains. A registry error other than "not found" fails the script
# rather than silently picking new versions.
set -euo pipefail

CLIS=(claude codex pi dsh)
package_of() {
  case "$1" in
    claude) echo "@anthropic-ai/claude-code" ;;
    codex) echo "@openai/codex" ;;
    pi) echo "@earendil-works/pi-coding-agent" ;;
    dsh) echo "@deepseek-ai/dsh" ;;
    *) return 1 ;;
  esac
}

# The versions go into Docker build args, labels and `npm install pkg@ver`:
# accept only plain semver (with an optional pre-release / build suffix).
valid_version() {
  [[ "$1" =~ ^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z][0-9A-Za-z.+-]*)?$ ]]
}

ref=${1:-}
declare -A got=()
source=npm

if [ -n "$ref" ]; then
  err=$(mktemp)
  trap 'rm -f "$err"' EXIT
  # The image config: a single object for a single-platform manifest, or a
  # platform -> config map for an index.
  if config=$(docker buildx imagetools inspect "$ref" --format '{{json .Image}}' 2>"$err"); then
    labels=$(jq -c 'if has("config") then .config.Labels
                    else (.["linux/amd64"] // ([.[]][0])).config.Labels end // {}' <<<"$config")
    for c in "${CLIS[@]}"; do
      v=$(jq -r --arg k "multica-runtime.$c" '.[$k] // ""' <<<"$labels")
      [ -n "$v" ] || { echo "::error::$ref exists but has no multica-runtime.$c label" >&2; exit 1; }
      got[$c]=$v
    done
    source=$ref
  elif grep -qiE 'not found|manifest unknown|name unknown' "$err"; then
    : # not published yet: resolve from npm below
  else
    cat "$err" >&2
    echo "::error::cannot tell whether $ref is already published" >&2
    exit 1
  fi
fi

if [ "$source" = npm ]; then
  for c in "${CLIS[@]}"; do
    pkg=$(package_of "$c")
    v=$(npm view "$pkg@latest" version) || { echo "::error::npm view $pkg@latest failed" >&2; exit 1; }
    got[$c]=$v
  done
fi

for c in "${CLIS[@]}"; do
  valid_version "${got[$c]}" || { echo "::error::$c version '${got[$c]}' is not a plain semver" >&2; exit 1; }
done
for c in "${CLIS[@]}"; do echo "$c=${got[$c]}"; done
echo "source=$source"
