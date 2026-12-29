#!/usr/bin/env bash
# Checks a built deploybot-copy image before it is published: it holds one
# program and the CA certificates and nothing else, and two containers of it
# copy a volume with other owners, modes and access lists within the memory a
# run gets (volumecopy/image_test.go). Needs Docker, Go and root, because the
# test makes files of other owners. Usage: scripts/check-copy-image.sh IMAGE
set -euo pipefail

image="${1:?usage: $0 IMAGE}"
fail() { echo "check-copy-image: $*" >&2; exit 1; }
cd "$(dirname "$0")/.."

[ "$(docker image inspect --format '{{json .Config.Volumes}}' "$image")" = null ] || fail "declares volumes"
name="check-copy-image-$$"
trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT
docker create --name "$name" "$image" >/dev/null
# Docker adds empty mount points of its own to every container.
files=$(docker export "$name" | tar -tv | awk '$1 ~ /^-/ && $3 > 0 { print $NF }' | sort | tr '\n' ' ')
[ "$files" = "deploybot-copy etc/ssl/certs/ca-certificates.crt " ] || fail "holds other files: $files"

COPY_IMAGE="$image" go test -count=1 -tags copyimage -run '^TestImage' -v ./volumecopy
