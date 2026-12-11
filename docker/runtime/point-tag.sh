#!/usr/bin/env bash
# Fork-only file (not present upstream). Used by
# .github/workflows/build-runtime-image.yml.
#
#   docker/runtime/point-tag.sh <repository> <digest> <new tag> [<existing tag>...]
#
# Points <repository>:<new tag> at <repository>@<digest> without changing the
# digest, then checks that the new tag and every <existing tag> resolve to
# exactly <digest>. The image is pushed as a single-platform manifest, and
# `imagetools create` would wrap one in a new index (a different digest)
# unless --prefer-index=false.
set -euo pipefail
repo=${1:?usage: point-tag.sh <repository> <digest> <new tag> [<existing tag>...]}
digest=${2:?usage: point-tag.sh <repository> <digest> <new tag> [<existing tag>...]}
new_tag=${3:?usage: point-tag.sh <repository> <digest> <new tag> [<existing tag>...]}
shift 3

[[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "not a digest: $digest" >&2; exit 2; }

# The "Digest:" line of the default output is the digest of what the
# reference resolves to (index or manifest), which is what a pull by tag gets.
digest_of() {
  docker buildx imagetools inspect "$1" | awk '$1 == "Digest:" { print $2; exit }'
}

docker buildx imagetools create --prefer-index=false -t "$repo:$new_tag" "$repo@$digest"

status=0
for tag in "$new_tag" "$@"; do
  got=$(digest_of "$repo:$tag")
  if [ "$got" = "$digest" ]; then
    echo "$repo:$tag -> $got"
  else
    echo "::error::$repo:$tag resolves to '${got:-nothing}', expected $digest"
    status=1
  fi
done
exit $status
