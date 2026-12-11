#!/usr/bin/env bash
# Fork-only file (not present upstream). Used by
# .github/workflows/build-runtime-image.yml.
#
#   docker/runtime/resolve-cli-versions.sh
#
# Prints, as KEY=VALUE lines for $GITHUB_OUTPUT, the version each coding-agent
# CLI's npm `latest` dist-tag points at right now:
#
#   claude=2.1.341
#   codex=0.177.1
#   pi=1.9.1
#   dsh=0.2.2-rc.5
#
# The workflow skips this when the image tag it would publish already exists:
# a published tag is never rebuilt (see published-digest.sh).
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

out=""
for c in "${CLIS[@]}"; do
  pkg=$(package_of "$c")
  v=$(npm view "$pkg@latest" version) || { echo "::error::npm view $pkg@latest failed" >&2; exit 1; }
  valid_version "$v" || { echo "::error::$c version '$v' is not a plain semver" >&2; exit 1; }
  out+="$c=$v"$'\n'
done
printf '%s' "$out"
