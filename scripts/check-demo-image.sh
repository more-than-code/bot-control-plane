#!/usr/bin/env bash
# Checks a built deploybot-demo-app image before it is published: it holds one
# program and nothing else, does not run as root, declares no volume, works in
# 64 MB with a read-only disk and no way out, and its health check answers as
# the version should. Usage: scripts/check-demo-image.sh IMAGE v1|v2|broken
set -euo pipefail

image="${1:?usage: $0 IMAGE VERSION}"
version="${2:?usage: $0 IMAGE VERSION}"
fail() { echo "check-demo-image: $version: $*" >&2; exit 1; }

user=$(docker image inspect --format '{{.Config.User}}' "$image")
[ "$user" = "65532:65532" ] || fail "runs as '$user'"
volumes=$(docker image inspect --format '{{json .Config.Volumes}}' "$image")
[ "$volumes" = null ] || fail "declares volumes: $volumes"

name="check-demo-image-$$"
trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT
docker create --name "$name" --network none --memory 64m --read-only --cap-drop ALL --security-opt no-new-privileges "$image" >/dev/null
# Docker adds empty mount points of its own to every container; a program or
# a second file of the image would show here.
files=$(docker export "$name" | tar -tv | awk '$1 ~ /^-/ && $3 > 0 { print $NF }')
[ "$files" = deploybot-demo-app ] || fail "holds other files: $files"

docker start "$name" >/dev/null
for _ in 1 2 3 4 5 6 7 8 9 10; do
	# Read whole, not through a pipe that closes early: that would fail under pipefail.
	logs=$(docker logs "$name" 2>&1)
	[[ "$logs" == *'Listening on port 8080'* ]] && break
	sleep 0.5
done
code=0
docker exec "$name" /deploybot-demo-app health || code=$?
want=0
[ "$version" != broken ] || want=1
[ "$code" = "$want" ] || fail "health exits $code, want $want"
first=${logs%%$'\n'*}
case "$version" in
v1) text="Version 1 is starting" ;;
v2) text="Version 2 is starting" ;;
broken) text="Broken version is starting" ;;
*) fail "unknown version" ;;
esac
[[ "$first" == *"$text" ]] || fail "is another version: $first"
docker stop --time 5 "$name" >/dev/null
[ "$(docker inspect --format '{{.State.ExitCode}}' "$name")" = 0 ] || fail "did not stop cleanly"
echo "check-demo-image: $version passed"
