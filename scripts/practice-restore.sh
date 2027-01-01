#!/bin/bash
# Practice bringing Deploybot back on a new, empty server from a backup
# (docs/database-recovery.md, "Practice it on an empty server").
#
#   practice-restore.sh           a backup of made-up data, made here
#   practice-restore.sh real      a real backup; asks for its two links and the
#                                 recovery key, none of them shown
#   practice-restore.sh clean     deletes what a run left that was cut off, for
#                                 example by a restart of the server
#
# Run it as root on Debian 13 with nothing on it. It installs PostgreSQL 18,
# TimescaleDB, Docker and age, loads the backup, starts the Deploybot API on it
# and compares every table's row count. The API runs without any network, so it
# reaches no person, host or service. At the end, also after an error, the
# databases, the files and the container are deleted; the programs stay. With a
# real backup the swap is turned off, and the log is deleted too.
set -euo pipefail

MODE=${1:-made-up}
IMAGE=${IMAGE:-ghcr.io/more-than-code/deploybot-server@sha256:0438d45c2753fafeed2b3096a58068fd1a0c12e378fa1f7e739ebd5dc88091d3} # v0.2.79
ROLES_URL=https://raw.githubusercontent.com/more-than-code/bot-control-plane/6ac81a45/api/migrations/roles.sql.example
ROLES_SHA256=2e602de0c73d6e69c3bb42ef8613367cb424e9f8b79a7405878d0630ea300d20
PGDG_FPR=B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8
TS_FPR=1005FB68604CE9B8F6879CF759F18EDF47F24417
W=/run/deploybot-practice # memory, not the disk
NAME=deploybot-practice
LOG=/var/log/deploybot-practice.log
SOCKET=/var/run/postgresql
MARK=/var/lib/deploybot-practice # the database on this server is a practice one
export DEBIAN_FRONTEND=noninteractive LC_ALL=C.UTF-8
umask 077

say() { printf '%s\n' "$*"; }
stop() { say "STOPPED: $*"; exit 1; }
quiet() { "$@" >>"$LOG" 2>&1 || stop "$1 failed. $(why)"; }
why() { [ "$MODE" = real ] && echo "The log is deleted, because it can hold data." || echo "The reason is in $LOG on this server."; }
sql() { runuser -u postgres -- psql -XqAt -v ON_ERROR_STOP=1 "$@"; }

case $MODE in made-up | real | clean) ;; *) stop "use no word, real or clean." ;; esac
[ "$(id -u)" = 0 ] || stop "run this as root."
[ "$(. /etc/os-release && echo "$ID$VERSION_ID")" = debian13 ] || stop "this is not Debian 13."
clean() {
	code=${1:-$?}
	trap - EXIT
	set +e
	docker rm -f "$NAME" >>"$LOG" 2>&1
	if [ -e "$MARK" ]; then
		pg_dropcluster --stop 18 main >>"$LOG" 2>&1
		rm -rf /etc/postgresql/18/main /var/log/postgresql/postgresql-18-main.log*
		[ -e /var/lib/postgresql/18/main ] || rm -f "$MARK"
	fi
	rm -rf "$W"
	[ "$MODE" = made-up ] || rm -f "$LOG"
	if [ -e "$MARK" ] || [ -e "$W" ] || docker inspect "$NAME" >/dev/null 2>&1; then
		say "NOT CLEAN: some practice data is still on this server."
		code=1
	else
		say "Deleted: the practice databases, files and container."
	fi
	[ "$code" = 0 ] && say "RESULT: passed" || say "RESULT: failed"
	exit "$code"
}
[ "$MODE" != clean ] || clean 0
[ ! -e "$MARK" ] || stop "an earlier run was cut off. Run this with the word clean first."
[ -z "$(find /etc/postgresql /var/lib/postgresql -name postgresql.conf -o -name PG_VERSION 2>/dev/null)" ] ||
	stop "there is a database on this server already. Nothing was changed."
mkdir -m 0700 "$W" 2>/dev/null || stop "$W exists: another run is going on, or was cut off. If none is, run this with the word clean."
trap clean EXIT
trap 'exit 1' INT TERM HUP
: >"$LOG"

# --- programs ---------------------------------------------------------------
say "1/5 Installing the programs, a few minutes"
if [ "$MODE" = real ]; then
	swapoff -a # the key and the open backup are in memory
	[ -z "$(swapon --show --noheadings)" ] || stop "the swap could not be turned off."
elif [ -z "$(swapon --show --noheadings)" ] && [ ! -e /swapfile ]; then
	fallocate -l 2G /swapfile && mkswap /swapfile >>"$LOG" && swapon /swapfile 2>>"$LOG" &&
		echo '/swapfile none swap sw 0 0' >>/etc/fstab || { rm -f /swapfile; say "    (no swap file could be made)"; }
fi
umask 022 # what stays on the server has its usual rights; the work folder is closed
quiet apt-get update
quiet apt-get install -y --no-install-recommends ca-certificates curl gnupg jq openssl age docker.io docker-cli
repo() { # name, key address, fingerprint, source
	curl -fsSL --retry 3 -o "$W/key" "$2" || stop "the key of $1 could not be read."
	[ "$(gpg --homedir "$W" --show-keys --with-colons "$W/key" 2>/dev/null | awk -F: '$1=="fpr"{print $10; exit}')" = "$3" ] || stop "the key of $1 is not the expected one."
	[ "$(gpg --homedir "$W" --show-keys --with-colons "$W/key" 2>/dev/null | grep -c '^pub:')" = 1 ] || stop "the file of $1 holds more than one key."
	gpg --homedir "$W" --batch --yes --dearmor -o "/usr/share/keyrings/$1.gpg" "$W/key" 2>>"$LOG"
	echo "deb [signed-by=/usr/share/keyrings/$1.gpg] $4 main" >"/etc/apt/sources.list.d/$1.list"
}
repo pgdg https://apt.postgresql.org/pub/repos/apt/ACCC4CF8.asc "$PGDG_FPR" "https://apt.postgresql.org/pub/repos/apt trixie-pgdg"
repo timescaledb https://packagecloud.io/timescale/timescaledb/gpgkey "$TS_FPR" "https://packagecloud.io/timescale/timescaledb/debian/ trixie"
mkdir -p /etc/postgresql-common/createcluster.d
echo 'create_main_cluster = false' >/etc/postgresql-common/createcluster.d/deploybot.conf
quiet apt-get update
quiet apt-get install -y --no-install-recommends postgresql-18 timescaledb-2-postgresql-18
if [ -n "${IMAGE_FILE:-}" ]; then quiet docker load -i "$IMAGE_FILE"; else quiet docker pull "$IMAGE"; fi
umask 077

# --- the database server ----------------------------------------------------
say "2/5 Starting an empty database server"
# The sort order comes from PostgreSQL itself, not from the system, so a copy
# on another Debian version sorts the same. It does not start by itself after a
# restart of the server.
: >"$MARK"
quiet pg_createcluster 18 main -e UTF8 --start-conf manual -- --locale-provider=builtin --builtin-locale=C.UTF-8 --locale=C.UTF-8
cat >/etc/postgresql/18/main/conf.d/deploybot.conf <<'END'
listen_addresses = ''
shared_preload_libraries = 'timescaledb'
timescaledb.telemetry_level = off
shared_buffers = 256MB
max_connections = 60
END
chmod 644 /etc/postgresql/18/main/conf.d/deploybot.conf
sed -i '1i local all deploybot_api,deploybot_migrator scram-sha-256' /etc/postgresql/18/main/pg_hba.conf
quiet systemctl start postgresql@18-main
curl -fsSL --retry 3 -o "$W/roles.sql" "$ROLES_URL" || stop "the file with the database roles could not be read."
echo "$ROLES_SHA256  $W/roles.sql" | sha256sum -c --quiet - || stop "the file with the database roles is not the expected one."
PW=$(openssl rand -hex 24)
sed "s/CHANGE_ME/$PW/g" "$W/roles.sql" >"$W/roles"

url() { echo "postgres://$1:$PW@/$2?host=$SOCKET"; }
migrate() { # database: every table, empty
	printf 'BOT_API_MIGRATE_DATABASE_URL=%s\nBOT_API_ORG_MAPPING_FILE=none\n' "$(url deploybot_migrator "$1")" >"$W/env"
	quiet docker run --rm --name "$NAME" --network none --env-file "$W/env" -v "$SOCKET:$SOCKET" "$IMAGE" api --migrate
}
# How a backup is read and loaded: a system user and a database user without
# special rights, so nothing in it can act on this server.
plain() { runuser -u nobody -- env PGPASSWORD="$PW" "$@"; }
owner() { plain psql -XqAt -v ON_ERROR_STOP=1 -h "$SOCKET" -U deploybot_migrator "$@"; }
create() {
	sql -c "CREATE DATABASE $1"
	sql -d "$1" <"$W/roles" >>"$LOG" 2>&1 || stop "the roles could not be made. $(why)"
	migrate "$1"
}
counts() { # database: one line for each table of app, name and rows
	owner -d "$1" -c "SELECT format('SELECT %L, count(*) FROM app.%I;', c.relname, c.relname) FROM pg_class c
		WHERE c.relnamespace = 'app'::regnamespace AND c.relkind IN ('r', 'p') ORDER BY 1" | { echo 'SET ROLE deploybot_owner;'; cat; } | owner -d "$1" -F ' ' | sort
}

# --- the backup -------------------------------------------------------------
if [ "$MODE" = made-up ]; then
	say "3/5 Making a backup of made-up data"
	create deploybot_test
	sql -d deploybot_test <<'END'
INSERT INTO app.users (email, name) SELECT 'person' || n || '@example.com', 'Person ' || n FROM generate_series(1, 2000) n;
INSERT INTO app.audit_log (at, via, action, decision, detail)
	SELECT now() - n * interval '1 minute', 'system', 'practice', 'allowed', jsonb_build_object('n', n, 'text', repeat(md5(n::text), 8))
	FROM generate_series(1, 200000) n;
CREATE ROLE practice_reader;
GRANT USAGE ON SCHEMA app TO practice_reader;
GRANT SELECT ON ALL TABLES IN SCHEMA app TO practice_reader;
ALTER DEFAULT PRIVILEGES FOR ROLE deploybot_owner IN SCHEMA app GRANT SELECT ON TABLES TO practice_reader;
END
	runuser -u postgres -- pg_dump --format=custom --no-owner --schema=app deploybot_test >"$W/dump"
	counts deploybot_test | jq -Rn '{v: 1, schemas: ["app"], roles: ["practice_reader", "deploybot_api", "deploybot_owner"], tables: [inputs | split(" ") | {schema: "app", name: .[0], rows: (.[1] | tonumber)}]}' >"$W/m"
	age-keygen -o "$W/key.txt" 2>>"$LOG"
	to=$(age-keygen -y "$W/key.txt")
	age -r "$to" -o "$W/dump.age" "$W/dump"
	jq --arg s "$(sha256sum "$W/dump.age" | cut -d' ' -f1)" '.dump = {sha256: $s}' "$W/m" | age -r "$to" -o "$W/manifest.age"
	rm "$W/dump" "$W/m"
	sql -c 'DROP DATABASE deploybot_test' -c 'DROP ROLE practice_reader'
else
	say "3/5 Fetching the real backup"
	exec 3<>/dev/tty || stop "run this in a terminal: it asks for the key."
	ask() { # question: the answer is not shown
		printf '%s (it is not shown): ' "$1" >&3
		IFS= read -rs answer <&3
		echo >&3
	}
	for f in dump manifest; do
		ask "Paste the link to the file that ends with .$f.age"
		case $answer in https://*) ;; *) stop "that is not a link." ;; esac
		case $answer in *[\"\\]*) stop "that is not a link." ;; esac
		printf 'url = "%s"\n' "$answer" | curl -fsS --retry 3 -K - -o "$W/$f.age" 2>/dev/null || stop "the .$f.age file could not be read. A link works for a short time only."
	done
	ask "Paste the recovery key"
	case $answer in AGE-SECRET-KEY-1*) ;; *) stop "that is not a recovery key." ;; esac
	printf '%s\n' "$answer" >"$W/key.txt"
	unset answer
fi

# --- load it ----------------------------------------------------------------
say "4/5 Loading the backup into an empty database"
began=$SECONDS
age -d -i "$W/key.txt" -o "$W/manifest" "$W/manifest.age" 2>>"$LOG" && age -d -i "$W/key.txt" -o "$W/dump" "$W/dump.age" 2>>"$LOG" || { rm -f "$W/key.txt"; stop "the key does not open this backup."; }
[ "$(jq -r .dump.sha256 "$W/manifest")" = "$(sha256sum "$W/dump.age" | cut -d' ' -f1)" ] || stop "the two files are not one backup."
[ "$(jq -c .schemas "$W/manifest")" = '["app"]' ] || stop "this is not a backup of Deploybot's own database."
create deploybot
# The backup holds app only. The migrations made metrics, empty; what ties
# metrics to app goes with app and is put back after the load.
sql -d deploybot -c "SELECT format('ALTER TABLE %s ADD CONSTRAINT %I %s;', conrelid::regclass, conname, pg_get_constraintdef(oid)) FROM pg_constraint
	WHERE contype = 'f' AND connamespace = 'metrics'::regnamespace AND confrelid IN (SELECT oid FROM pg_class WHERE relnamespace = 'app'::regnamespace)" >"$W/ties.sql"
# The backup's grants name users that only its old server has, such as the login
# that made it. They are made here without any right.
jq -r '.roles[]? | select(startswith("pg_") | not)' "$W/manifest" | while IFS= read -r role; do
	sql -v role="$role" <<<"SELECT format('CREATE ROLE %I NOLOGIN', :'role') WHERE to_regrole(quote_ident(:'role')) IS NULL \\gexec" 2>>"$LOG" || stop "the users that the backup names could not be made."
done
sql -c 'GRANT CREATE ON DATABASE deploybot TO deploybot_owner'
echo 'BEGIN; SET ROLE deploybot_owner; DROP SCHEMA app CASCADE;' >"$W/load.sql"
plain pg_restore --no-owner -f - <"$W/dump" >>"$W/load.sql" 2>>"$LOG" || stop "the backup could not be read to its end."
{ cat "$W/ties.sql"; echo 'COMMIT;'; } >>"$W/load.sql"
if ! owner -v VERBOSITY=sqlstate -d deploybot -f - <"$W/load.sql" >>"$LOG" 2>"$W/err"; then
	# Only PostgreSQL's five-character code and the object's name in the
	# backup's list, never a statement or a row.
	at=$(sed -nE 's/^psql:<stdin>:([0-9]+): ERROR: .*/\1/p' "$W/err" | head -n 1)
	code=$(sed -nE 's/^psql:<stdin>:[0-9]+: ERROR: +([0-9A-Z]{5})$/\1/p' "$W/err" | head -n 1)
	say "    code ${code:-unknown}, $(head -n "${at:-0}" "$W/load.sql" | grep -aE '^-- (Data for )?Name: [A-Za-z0-9_ ().,-]+; Type: [A-Z ]+; Schema: [a-z-]+; Owner: -$' | tail -n 1 | cut -c4-160)"
	stop "the backup could not be loaded. $(why)"
fi
rm "$W/load.sql"
sql -c 'REVOKE CREATE ON DATABASE deploybot FROM deploybot_owner'
rm "$W/dump" "$W/dump.age"
took=$((SECONDS - began))
counts deploybot >"$W/have"
jq -r '.tables[] | select(.schema == "app" and .rows != null) | "\(.name) \(.rows)"' "$W/manifest" | sort >"$W/want"
[ "$(cut -d' ' -f1 "$W/have")" = "$(jq -r '.tables[] | select(.schema == "app") | .name' "$W/manifest" | sort)" ] || stop "the loaded tables are not those of the backup."
[ -z "$(comm -13 "$W/have" "$W/want")" ] || stop "the row counts differ from the backup."

# Every saved secret, with the recovery key alone and no network. Only counts and
# names are shown. An image from before this command can't do it.
printf 'DATABASE_URL=%s\n' "$(url deploybot_api deploybot)" >"$W/env"
if docker run --rm --network none "$IMAGE" --help 2>&1 | grep -q check-secrets; then
	secrets=$(docker run --rm -i --name "$NAME" --network none --log-driver none --env-file "$W/env" -v "$SOCKET:$SOCKET" "$IMAGE" check-secrets <"$W/key.txt" 2>>"$LOG") || { say "$secrets"; stop "the recovery key does not open every saved secret."; }
	secrets=$(grep '^The recovery key\|old keys' <<<"$secrets")
else
	secrets="NOT CHECKED: this version of Deploybot has no check"
fi
rm "$W/key.txt" "$W/env"

# --- run Deploybot on it ----------------------------------------------------
say "5/5 Starting Deploybot on it, cut off from every network"
cat >"$W/env" <<END
BOT_API_LISTEN=127.0.0.1:8190
DATABASE_URL=$(url deploybot_api deploybot)
BOT_API_GOOGLE_CLIENT_ID=practice
BOT_API_GOOGLE_CLIENT_SECRET=practice
BOT_API_OAUTH_REDIRECT_URIS=https://practice.invalid/callback
BOT_API_DEVICE_VERIFICATION_URI=https://practice.invalid/device
BOT_API_AGENT_WS_URL=wss://practice.invalid/agent/v1/ws
BOT_API_PROBLEMS=off
BOT_API_GITHUB_REFRESH=off
BOT_API_AGENT_RELEASE_CHECK=off
END
began=$SECONDS
quiet docker run -d --name "$NAME" --network none --env-file "$W/env" --memory 160m -v "$SOCKET:$SOCKET" --log-driver "$([ "$MODE" = real ] && echo none || echo local)" "$IMAGE" api
rm "$W/env"
until docker exec "$NAME" /usr/local/bin/deploybot-server health http://127.0.0.1:8190/health >/dev/null 2>&1; do
	if [ "$(docker inspect -f '{{.State.Running}}' "$NAME")" != true ] || [ $((SECONDS - began)) -gt 60 ]; then
		[ "$MODE" = real ] || docker logs "$NAME" 2>&1 | jq -r 'select(.level == "ERROR") | "    " + .msg + ": " + (.err // "")' 2>/dev/null | tail -5
		stop "Deploybot did not start on the loaded database."
	fi
	sleep 1
done
started=$((SECONDS - began))
sleep 20
[ "$(docker inspect -f '{{.State.Running}}' "$NAME")" = true ] || stop "Deploybot started and then stopped again."
[ "$(sql -c "SELECT count(*) FROM pg_stat_activity WHERE usename = 'deploybot_api'")" -gt 0 ] || stop "Deploybot is not connected to the database."

say
say "Data:      $MODE, $(wc -l <"$W/have") tables, $(awk '{n += $2} END {print n + 0}' "$W/have") rows, every count compared equal"
say "Secrets:   $secrets"
say "Time:      loaded in ${took}s, Deploybot healthy after ${started}s"
say "Database:  PostgreSQL $(sql -c 'SHOW server_version' | cut -d' ' -f1), TimescaleDB $(sql -d deploybot -c "SELECT extversion FROM pg_extension WHERE extname = 'timescaledb'"), sort order $(sql -c "SELECT datlocale || ' (' || datlocprovider::text || ')' FROM pg_database WHERE datname = 'deploybot'")"
say "Size:      $(sql -c "SELECT pg_size_pretty(pg_database_size('deploybot'))")"
say "Memory:    $(free -m | awk '/^Mem/ {print $3 " MB used, " $7 " MB available"}')"
