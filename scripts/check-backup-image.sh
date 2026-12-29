#!/usr/bin/env bash
# Checks a built deploybot-backup image before it is published: it does not run
# as root, declares no volume, and backs up, tests, restores and queries a Postgres
# 17 and an 18 (started from the image itself) within the memory a run gets
# (backup/image_test.go). Needs Go. Usage: scripts/check-backup-image.sh IMAGE
set -euo pipefail

image="${1:?usage: $0 IMAGE}"
fail() { echo "check-backup-image: $*" >&2; exit 1; }

user=$(docker image inspect --format '{{.Config.User}}' "$image")
[ "$user" = "postgres:postgres" ] || fail "runs as '$user'"
volumes=$(docker image inspect --format '{{json .Config.Volumes}}' "$image")
[ "$volumes" = null ] || fail "declares volumes: $volumes"

out=$(docker run --rm --network none "$image" || true)
[ "$out" = 'result {"v":1,"ok":false,"reason":"config"}' ] || fail "without settings it printed: $out"

cd "$(dirname "$0")/.."
BACKUP_IMAGE="$image" go test -count=1 -v -timeout 20m -tags image -run '^TestImage$' ./backup/
