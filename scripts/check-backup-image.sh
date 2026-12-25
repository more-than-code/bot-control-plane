#!/usr/bin/env bash
# Checks a built deploybot-backup image before it is published: it does not run
# as root, declares no volume, and backs up a Postgres 17 and a Postgres 18
# (started from the image itself) within the 96 MB a run gets. The upload link
# points nowhere, so a run that dumps, checks and encrypts ends with the reason
# "upload". Usage: scripts/check-backup-image.sh IMAGE
set -euo pipefail

image="${1:?usage: $0 IMAGE}"
fail() { echo "check-backup-image: $*" >&2; exit 1; }

user=$(docker image inspect --format '{{.Config.User}}' "$image")
[ "$user" = "postgres:postgres" ] || fail "runs as '$user'"
volumes=$(docker image inspect --format '{{json .Config.Volumes}}' "$image")
[ "$volumes" = null ] || fail "declares volumes: $volumes"

out=$(docker run --rm --network none "$image" || true)
[ "$out" = 'result {"v":1,"ok":false,"reason":"config"}' ] || fail "without settings it printed: $out"

# The example public keys of the age README.
keys='["age1zvkyg2lqzraa2lnjvqej32nkuu0ues2s82hzrye869xeexvn73equnujwj","age1lggyhqrw2nlhcxprm67z43rta597azn8gknawjehu9d9dl0jq3yqqvfafg"]'
server=
trap '[ -z "$server" ] || docker rm -f "$server" >/dev/null' EXIT
for v in 17 18; do
	bin=/usr/lib/postgresql/$v/bin
	# shellcheck disable=SC2016 # expanded in the container
	server=$(docker run -d --network none --entrypoint sh "$image" -c '
		set -e
		"$0/initdb" -D /tmp/data -U postgres -A trust -N >/dev/null
		exec "$0/postgres" -D /tmp/data -c listen_addresses=127.0.0.1 -c unix_socket_directories=/tmp' "$bin")
	for _ in $(seq 60); do
		docker exec "$server" "$bin/pg_isready" -q -h 127.0.0.1 && break
		sleep 0.5
	done
	docker exec "$server" "$bin/psql" -q -h 127.0.0.1 -U postgres -v ON_ERROR_STOP=1 \
		-c 'CREATE TABLE t AS SELECT i, repeat(md5(i::text), 30) AS v FROM generate_series(1, 200000) i'
	out=$(docker run --rm --memory 96m --memory-swap 96m --network "container:$server" \
		-e BACKUP_MODE=backup -e BACKUP_TIMEOUT_SEC=120 -e BACKUP_SCHEMAS='["public"]' -e BACKUP_RECIPIENTS="$keys" \
		-e BACKUP_DATABASE_URL='postgres://postgres@127.0.0.1:5432/postgres?sslmode=disable' \
		-e BACKUP_DUMP_LINK='https://127.0.0.1:1/dump?s=1' -e BACKUP_MANIFEST_LINK='https://127.0.0.1:1/manifest?s=1' \
		"$image" || true)
	[ "$(tail -n1 <<<"$out")" = 'result {"v":1,"ok":false,"reason":"upload"}' ] || fail "Postgres $v: $out"
	docker rm -f "$server" >/dev/null
	server=
	echo "check-backup-image: Postgres $v dumped, checked and encrypted"
done
