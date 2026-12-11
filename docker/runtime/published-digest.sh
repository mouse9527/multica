#!/usr/bin/env bash
# Fork-only file (not present upstream). Used by
# .github/workflows/build-runtime-image.yml.
#
#   docker/runtime/published-digest.sh <image reference> <commit SHA>
#
# Prints the digest <image reference> resolves to, or nothing when the
# registry says it does not exist. A published image is reused only if it was
# built from <commit SHA> (its org.opencontainers.image.revision label, read
# by digest); one built from another commit fails the script, which happens
# when a release tag was deleted and recreated on a different commit after
# its runtime image had been pushed. Any registry error other than "not
# found" fails too, so a build never mistakes "cannot tell" for "not
# published yet" and overwrites a published tag.
set -euo pipefail
ref=${1:?usage: published-digest.sh <image reference> <commit SHA>}
want=${2:?usage: published-digest.sh <image reference> <commit SHA>}

err=$(mktemp)
trap 'rm -f "$err"' EXIT

if ! out=$(docker buildx imagetools inspect "$ref" 2>"$err"); then
  if grep -qiE 'not found|manifest unknown|name unknown' "$err"; then
    exit 0
  fi
  cat "$err" >&2
  echo "::error::cannot tell whether $ref is already published" >&2
  exit 1
fi

# The "Digest:" line is what a pull by this tag gets (index or manifest).
digest=$(awk '$1 == "Digest:" { print $2; exit }' <<<"$out")
[[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "::error::no digest in the inspect output for $ref" >&2; exit 1; }

# The image config: one object for a single-platform manifest, or a
# platform -> config map for an index. Read by digest, so it is the image
# just resolved even if the tag moves meanwhile.
config=$(docker buildx imagetools inspect "${ref%:*}@$digest" --format '{{json .Image}}')
got=$(jq -r 'if has("config") then . else (.["linux/amd64"] // ([.[]][0])) end
             | .config.Labels["org.opencontainers.image.revision"] // ""' <<<"$config")
if [ "$got" != "$want" ]; then
  echo "::error::$ref ($digest) was built from commit '${got:-unknown}', not $want. It is left as it is; a published runtime image tag is never replaced. Release the new commit under a new version number." >&2
  exit 1
fi
echo "$digest"
