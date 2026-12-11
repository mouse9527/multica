#!/usr/bin/env bash
# Fork-only file (not present upstream). Used by
# .github/workflows/build-runtime-image.yml.
#
#   docker/runtime/published-digest.sh <image reference>
#
# Prints the digest <image reference> resolves to, or nothing when the
# registry says it does not exist. Any other registry error fails the script,
# so a build never mistakes "cannot tell" for "not published yet" and
# overwrites a published tag.
set -euo pipefail
ref=${1:?usage: published-digest.sh <image reference>}

err=$(mktemp)
trap 'rm -f "$err"' EXIT

if out=$(docker buildx imagetools inspect "$ref" 2>"$err"); then
  # The "Digest:" line is what a pull by this tag gets (index or manifest).
  digest=$(awk '$1 == "Digest:" { print $2; exit }' <<<"$out")
  [[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "::error::no digest in the inspect output for $ref" >&2; exit 1; }
  echo "$digest"
elif grep -qiE 'not found|manifest unknown|name unknown' "$err"; then
  exit 0
else
  cat "$err" >&2
  echo "::error::cannot tell whether $ref is already published" >&2
  exit 1
fi
