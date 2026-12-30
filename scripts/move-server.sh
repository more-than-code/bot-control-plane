#!/bin/bash
# Moves a Deploybot server (its settings, database, web certificates and demo
# files) from the server it runs on to an empty Debian 13 server, with a way
# back. The order and what each step does: docs/move-server.md.
#
#   on the new server:  setup
#   on the old server:  settings <the line that setup printed>
#   on the new server:  settings <user@old server> <code>
#   ... Deploybot deploys api, mcp and demo to the new server ...
#   on the old server:  send                 Deploybot is offline from here
#   on the new server:  load <user@old server> <code>
#
#   on the new server:  stop <code>          the way back, first half; prints a word
#   on the old server:  back <word>          the way back, second half
#   on both:            clean                deletes the keys and files of the move
#
# No value is printed. What travels is locked to the new server's key, and the
# code is the SHA-256 of the locked file, so any other file is refused.
set -Eeuo pipefail
export DEBIAN_FRONTEND=noninteractive LC_ALL=C.UTF-8
umask 077

DB=deploybot
PROJECT=deploybot
APPS="api mcp demo" # in the order they start
NAMES="api.deploybot.dev console.deploybot.dev mcp.deploybot.dev demo.deploybot.dev"
SERVER=wss://api.deploybot.dev
REGISTRY=ghcr.io/more-than-code
# Each file with its SHA-256: a new version changes both.
ROLES_URL=https://raw.githubusercontent.com/more-than-code/bot-control-plane/6ac81a45/api/migrations/roles.sql.example
ROLES_SHA256=2e602de0c73d6e69c3bb42ef8613367cb424e9f8b79a7405878d0630ea300d20
AGENT=v0.2.30
AGENT_SHA256=732a531d524b9ae589296d5236399aa091211173ae8039ac4616cf1bd4e2890d
PGDG_FPR=B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8
TS_FPR=1005FB68604CE9B8F6879CF759F18EDF47F24417
# Who may open the web pages here: Cloudflare (https://www.cloudflare.com/ips),
# and this server itself, for the check at the end of a load.
VISITORS="127.0.0.1/8 173.245.48.0/20 103.21.244.0/22 103.22.200.0/22 103.31.4.0/22 141.101.64.0/18 108.162.192.0/18 190.93.240.0/20 188.114.96.0/20 197.234.240.0/22 198.41.128.0/17 162.158.0.0/15 104.16.0.0/13 104.24.0.0/14 172.64.0.0/13 131.0.72.0/22 2400:cb00::/32 2606:4700::/32 2803:f800::/32 2405:b500::/32 2405:8100::/32 2a06:98c0::/29 2c0f:f248::/32"

W=/var/lib/deploybot-move       # only root opens it
OUT=/var/lib/deploybot-move-out # the locked files, on the old server
LOG=/root/deploybot-move.log
MARK=deploybot-move # the name of the new server's key on the old server
CERTS=/var/lib/caddy/.local/share/caddy/certificates
ENVS=/etc/deploybot
POLICY=/etc/bot-agent/runner.toml

say() { printf '%s\n' "$*" || true; } # also when nobody listens any more
stop() { say "STOPPED: $*"; exit 1; }
failed() { say "STOPPED: something failed at line $1. The reason is in $LOG on this server."; }
trap 'failed $LINENO' ERR
quiet() { "$@" >>"$LOG" 2>&1 </dev/null; }
sql() { runuser -u postgres -- psql -XqAt -v ON_ERROR_STOP=1 "$@" 2>>"$LOG"; }
name() { echo "$PROJECT-$1"; }
image() { docker inspect -f '{{.Config.Image}}' "$(name "$1")" | sed 's/.*@//'; }
volume() { docker inspect -f '{{range .Mounts}}{{if eq .Type "volume"}}{{.Source}}{{end}}{{end}}' "$(name demo)"; }
port() { case $1 in api | console) echo 8190 ;; mcp) echo 8191 ;; demo) echo 8092 ;; esac; }
answers() { # entry: waits until it runs and says that it is well
	local end=$((SECONDS + 120))
	until [ "$(docker inspect -f '{{.State.Running}}' "$(name "$1")")" = true ] && curl -fs --max-time 5 -o /dev/null "http://127.0.0.1:$(port "$1")/health"; do
		[ $SECONDS -lt $end ] || return 1
		sleep 1
	done
}
off() { # and it stays off after a restart of the server
	local a
	for a in demo mcp api; do
		docker inspect "$(name $a)" >/dev/null 2>&1 || continue
		quiet docker update --restart=no "$(name $a)"
		quiet docker stop -t 30 "$(name $a)"
	done
}
on() {
	local a
	for a in $APPS; do
		quiet docker update --restart=unless-stopped "$(name $a)"
		quiet docker start "$(name $a)"
		answers $a || stop "$a does not answer on this server."
	done
}
logins() { # LOGIN or NOLOGIN, for each of Deploybot's logins that has a password
	sql -d $DB -c "SELECT format('ALTER ROLE %I $1;', rolname) FROM pg_authid WHERE rolname LIKE 'deploybot\_%' AND rolpassword IS NOT NULL" | sql -d $DB
	[ "$1" = LOGIN ] || sql -d $DB -c "SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE datname = '$DB' AND usename LIKE 'deploybot\_%'" >/dev/null
}
word() { sha256sum <<<"off $1" | cut -c1-12; } # says that the new server is off, for the send with this code
counts() { # one line for each table of app: name and rows
	sql -d $DB -c "SELECT format('SELECT %L, count(*) FROM app.%I;', relname, relname) FROM pg_class
		WHERE relnamespace = 'app'::regnamespace AND relkind IN ('r', 'p')" | sql -d $DB -F ' ' | sort
}
old() { [ ! -e "$W/new" ] && grep -qs "$PROJECT/api=" $POLICY && [ -d $CERTS ] || stop "this is not the old server."; }
new() { [ -e "$W/new" ] || stop "run setup on this server first."; }

# --- the old server ---------------------------------------------------------
lock() { # settings or data: locks the folder to the new server and prints its code
	install -d -m 711 $OUT
	tar -C "$W/$1" -cf - . | age -r "$(cat $W/to)" -o "$OUT/$1.age"
	rm -rf "${W:?}/$1"
	chmod 644 "$OUT/$1.age"
	say
	say "Code: $(sha256sum "$OUT/$1.age" | cut -d' ' -f1)"
}
env_file() { # entry: the settings file that the agent gives it
	grep '^host_env_files' $POLICY | grep -oE "\"$PROJECT/$1=[^\"]+\"" | cut -d= -f2 | tr -d '"'
}
running() {
	local a
	for a in $APPS; do [ "$(docker inspect -f '{{.State.Running}}' "$(name $a)" 2>/dev/null)" = true ] || stop "$a does not run on this server."; done
}
old_settings() { # the new server's address, lock and key (5 words)
	old
	[ $# = 5 ] && [[ "$*" =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}\ age1[a-z0-9]{58}\ ssh-ed25519\ [A-Za-z0-9+/=]{68}\ $MARK$ ]] || stop "copy the whole line that setup printed on the new server."
	[ -n "${SUDO_USER:-}" ] && [ "$SUDO_USER" != root ] || stop "run this with sudo, from your own login."
	grep -qE "^BOT_AGENT_SERVER_URL=$SERVER(/|\$)" /etc/bot-agent/env || stop "this server's agent does not use $SERVER, so it would not follow the move."
	# load can make only roles with plain names.
	[ "$(sql -d $DB -c "SELECT count(*) FROM pg_roles WHERE rolname !~ '^([a-z_][a-z0-9_]*)$' AND (has_schema_privilege(oid, 'app', 'USAGE') AND NOT rolsuper)")" = 0 ] || stop "a database user with a capital, a dash or a space in its name has rights in Deploybot's tables."
	command -v age >/dev/null || quiet apt-get -o DPkg::Lock::Timeout=300 install -y age || stop "the program age could not be installed."
	running
	local s=$W/settings e f n d keys home
	rm -rf "${W:?}/settings"
	mkdir -p "$s"
	echo "$2" >$W/to
	for e in $APPS; do image "$e" >"$s/image"; done
	for e in api migrate mcp; do
		f=$(env_file $e)
		cat "$f" >"$s/$e.env" || stop "the settings file of $e was not found."
	done
	# Deploybot's database logins with their locked passwords, and who may connect.
	runuser -u postgres -- pg_dumpall --roles-only 2>>"$LOG" | grep -E '^(CREATE|ALTER) ROLE deploybot_|^GRANT deploybot_[a-z_]+ TO deploybot_' |
		sed -E "s/^CREATE ROLE (deploybot_[a-z_]+);/SELECT 'CREATE ROLE \1' WHERE to_regrole('\1') IS NULL \\\\gexec/" >"$s/roles.sql"
	sql -d $DB >>"$s/roles.sql" <<-'END'
		SELECT 'REVOKE ALL ON DATABASE deploybot FROM PUBLIC;' FROM pg_database WHERE datname = current_database()
			AND NOT EXISTS (SELECT FROM aclexplode(coalesce(datacl, acldefault('d', datdba))) WHERE grantee = 0);
		SELECT format('GRANT %s ON DATABASE deploybot TO %I;', privilege_type, r.rolname) FROM pg_database, aclexplode(datacl)
			JOIN pg_roles r ON r.oid = grantee WHERE datname = current_database() AND r.rolname LIKE 'deploybot\_%' AND privilege_type <> 'CREATE';
	END
	[ "$(grep -c "PASSWORD 'SCRAM" "$s/roles.sql")" -ge 2 ] || stop "the database logins could not be read."
	for n in $NAMES; do
		f=$(find $CERTS -name "$n.key" | head -n 1)
		[ -s "$f" ] || stop "the web certificate of $n was not found."
		d=$(dirname "$f")
		mkdir -p "$s/certs/$(basename "$(dirname "$d")")"
		cp -R "$d" "$s/certs/$(basename "$(dirname "$d")")/"
	done
	# The new server may read the two locked files, and nothing else, until clean.
	home=$(getent passwd "$SUDO_USER" | cut -d: -f6)
	keys=$home/.ssh/authorized_keys
	[ -d "$home/.ssh" ] || install -d -m 700 -o "$SUDO_USER" -g "$(id -gn "$SUDO_USER")" "$home/.ssh"
	[ -e "$keys" ] || install -m 600 -o "$SUDO_USER" -g "$(id -gn "$SUDO_USER")" /dev/null "$keys"
	sed -i --follow-symlinks "/ $MARK\$/d" "$keys"
	[ -z "$(tail -c 1 "$keys")" ] || echo >>"$keys"
	echo "restrict,from=\"$1\",command=\"case \$SSH_ORIGINAL_COMMAND in data) cat $OUT/data.age;; *) cat $OUT/settings.age;; esac\" $3 $4 $5" >>"$keys"
	echo "$keys" >$W/keys
	lock settings
	say "Ready. Nothing was stopped here."
}
old_send() {
	old
	[ -s $W/to ] || stop "run settings on this server first."
	if [ -s $W/sent ]; then
		say "Deploybot is off here already. Code: $(cat $W/sent)"
		return
	fi
	running
	local a d=$W/data v tables
	rm -rf "${W:?}/data"
	mkdir "$d"
	for a in $APPS; do image $a; done | sort -u >"$d/image"
	[ "$(wc -l <"$d/image")" = 1 ] || stop "api, mcp and demo are not one version."
	v=$(volume)
	[ -d "$v" ] || stop "the demo's files were not found."
	say "1/3 Stopping Deploybot on this server"
	# Also when the connection is cut or someone presses Ctrl-C.
	trap 'unsend $LINENO' ERR INT TERM HUP
	off
	# From here no login of Deploybot's works, so nothing writes to this
	# database any more, even if a container is started by mistake.
	logins NOLOGIN
	say "2/3 Copying the database and the demo's files"
	counts >"$d/counts"
	tables=$(wc -l <"$d/counts")
	[ "$tables" -gt 0 ]
	runuser -u postgres -- pg_dump --format=custom --no-owner --schema=app $DB >"$d/dump" 2>>"$LOG"
	tar -C "$v" --numeric-owner -cf "$d/demo.tar" .
	say "3/3 Locking the copy"
	lock data
	sha256sum $OUT/data.age | cut -d' ' -f1 >$W/sent
	trap - INT TERM HUP
	say "Deploybot is off here: $tables tables copied. Next: load, on the new server."
}
unsend() { # line
	trap - ERR
	trap '' INT TERM HUP PIPE
	failed "$1"
	say "Starting Deploybot here again. If no line follows that it runs, run back."
	open_again
	exit 1
}
open_again() {
	logins LOGIN
	# The locked copy is out of date from now on.
	rm -f /var/lib/deploybot-move/sent /var/lib/deploybot-move-out/data.age
	on
	say "Deploybot runs on this server again."
}
old_back() { # word
	old
	# Two servers must never work on the same data.
	if [ -s $W/sent ] || [ ! -d $W ]; then
		[ "${1:-}" = the-new-server-is-gone ] || { [ -s $W/sent ] && [ "${1:-}" = "$(word "$(cat $W/sent)")" ]; } ||
			stop "run stop on the new server first, and give the word that it prints. Only if that server can't be reached any more and is switched off, use the word the-new-server-is-gone."
	fi
	open_again
}

# --- the new server ---------------------------------------------------------
repo() { # name, key address, fingerprint, source
	local got
	curl -fsSL --retry 3 -o $W/key "$2" 2>>"$LOG" || stop "the key of $1 could not be read."
	got=$(gpg --homedir $W --show-keys --with-colons $W/key 2>/dev/null)
	[ "$(awk -F: '$1=="fpr"{print $10; exit}' <<<"$got")" = "$3" ] && [ "$(grep -c '^pub:' <<<"$got")" = 1 ] || stop "the key of $1 is not the expected one."
	gpg --homedir $W --batch --yes --dearmor -o "/usr/share/keyrings/$1.gpg" $W/key 2>>"$LOG"
	echo "deb [signed-by=/usr/share/keyrings/$1.gpg] $4 main" >"/etc/apt/sources.list.d/$1.list"
	chmod 644 "/usr/share/keyrings/$1.gpg" "/etc/apt/sources.list.d/$1.list"
}
policy() { # what the agent may do here; "all" adds the lines that need the settings files
	cat <<-END
		enabled = true
		allow_shell = false
		projects = ["$PROJECT"]
		images = ["$REGISTRY/deploybot-server", "$REGISTRY/deploybot-backup"]
		max_containers = 20
		allow_public_ports = false
		agent_upgrade = true
		host_network_projects = ["$PROJECT"]
	END
	[ "$1" = all ] || return 0
	cat <<-END
		host_env_files = ["$PROJECT/api=$ENVS/api.env", "$PROJECT/migrate=$ENVS/migrate.env", "$PROJECT/mcp=$ENVS/mcp.env"]
		host_env_images = ["$PROJECT/api=$REGISTRY/deploybot-server", "$PROJECT/migrate=$REGISTRY/deploybot-server", "$PROJECT/mcp=$REGISTRY/deploybot-server"]
		host_env_command = ["$PROJECT/api=api", "$PROJECT/migrate=api --migrate", "$PROJECT/mcp=mcp"]
		host_env_healthcheck = ["$PROJECT/api=/usr/local/bin/deploybot-server health http://127.0.0.1:8190/health", "$PROJECT/mcp=/usr/local/bin/deploybot-server health http://127.0.0.1:8191/health"]
	END
}
host_id() { sed -n 's/^BOT_AGENT_HOST_ID=//p' /etc/bot-agent/env 2>/dev/null || true; }
empty() { # the logins get their real passwords with the settings
	sql -c "DROP DATABASE IF EXISTS $DB WITH (FORCE)" -c "CREATE DATABASE $DB"
	sed "s/CHANGE_ME/$(openssl rand -hex 24)/g" $W/roles | sql -d $DB >/dev/null
}
new_setup() {
	[ "$(. /etc/os-release && echo "$ID$VERSION_ID")" = debian13 ] || stop "this is not Debian 13."
	if [ ! -e $W/new ]; then
		[ -z "$(find /etc/postgresql /var/lib/postgresql \( -name postgresql.conf -o -name PG_VERSION \) 2>/dev/null)" ] || stop "there is a database on this server already. Nothing was changed."
		[ ! -e /etc/bot-agent/env ] || stop "there is an agent on this server already. Nothing was changed."
	fi
	mkdir -p $W
	: >$W/new
	say "1/4 Installing the programs, a few minutes"
	if [ -z "$(swapon --show --noheadings)" ]; then
		if [ ! -e /swapfile ]; then
			{ fallocate -l 2G /swapfile && mkswap /swapfile; } >>"$LOG" 2>&1 && echo '/swapfile none swap sw 0 0' >>/etc/fstab
		fi
		quiet swapon /swapfile || say "    (no swap file could be used)"
	fi
	quiet apt-get -o DPkg::Lock::Timeout=300 update
	quiet apt-get -o DPkg::Lock::Timeout=300 upgrade -y
	quiet apt-get -o DPkg::Lock::Timeout=300 install -y --no-install-recommends ca-certificates curl gnupg openssl age openssh-client unattended-upgrades docker.io docker-cli caddy
	[ -e $W/web ] || quiet systemctl disable --now caddy
	printf 'APT::Periodic::Update-Package-Lists "1";\nAPT::Periodic::Unattended-Upgrade "1";\n' >/etc/apt/apt.conf.d/20auto-upgrades
	chmod 644 /etc/apt/apt.conf.d/20auto-upgrades
	repo pgdg https://apt.postgresql.org/pub/repos/apt/ACCC4CF8.asc $PGDG_FPR "https://apt.postgresql.org/pub/repos/apt trixie-pgdg"
	repo timescaledb https://packagecloud.io/timescale/timescaledb/gpgkey $TS_FPR "https://packagecloud.io/timescale/timescaledb/debian/ trixie"
	mkdir -p /etc/postgresql-common/createcluster.d
	echo 'create_main_cluster = false' >/etc/postgresql-common/createcluster.d/deploybot.conf
	chmod -R a+rX /etc/postgresql-common
	quiet apt-get -o DPkg::Lock::Timeout=300 update
	quiet apt-get -o DPkg::Lock::Timeout=300 install -y --no-install-recommends postgresql-18 timescaledb-2-postgresql-18

	say "2/4 Making an empty database"
	if [ ! -e /etc/postgresql/18/main/postgresql.conf ]; then
		# The sort order comes from PostgreSQL itself, so a copy on another
		# Debian version sorts the same.
		quiet pg_createcluster 18 main -e UTF8 -- --locale-provider=builtin --builtin-locale=C.UTF-8 --locale=C.UTF-8
	fi
	cat >/etc/postgresql/18/main/conf.d/deploybot.conf <<-'END'
		listen_addresses = '127.0.0.1'
		shared_preload_libraries = 'timescaledb'
		timescaledb.telemetry_level = off
		shared_buffers = 256MB
		max_connections = 100
	END
	chmod 644 /etc/postgresql/18/main/conf.d/deploybot.conf
	quiet systemctl enable --now docker postgresql@18-main
	curl -fsSL --retry 3 -o $W/roles "$ROLES_URL" 2>>"$LOG" || stop "the file with the database roles could not be read."
	echo "$ROLES_SHA256  $W/roles" | quiet_in sha256sum -c - || stop "the file with the database roles is not the expected one."
	[ "$(sql -c "SELECT count(*) FROM pg_database WHERE datname = '$DB'")" = 1 ] || empty

	say "3/4 Installing the Deploybot agent"
	if [ ! -e $W/agent/install.sh ]; then
		curl -fsSL --retry 3 -o $W/agent.tar.gz "https://github.com/more-than-code/bot-agent/releases/download/$AGENT/bot-agent-$AGENT.tar.gz" 2>>"$LOG" || stop "the agent could not be read."
		echo "$AGENT_SHA256  $W/agent.tar.gz" | quiet_in sha256sum -c - || stop "the agent is not the expected one."
		mkdir -p $W/agent
		tar -C $W/agent --strip-components=1 -xzf $W/agent.tar.gz
	fi
	if [ ! -e $POLICY ]; then
		policy first >$W/runner.toml
		quiet $W/agent/install.sh install --runner --runner-config $W/runner.toml
	fi
	if [ -z "$(host_id)" ]; then
		$W/agent/install.sh enroll --server "$SERVER" --runner --approve 2>>"$LOG" </dev/null | tee -a "$LOG" | sed -n 's/^approve:/    Open this link and approve the server:/p'
	fi

	say "4/4 Making the keys for the move"
	[ -e $W/age ] || age-keygen -o $W/age 2>>"$LOG"
	[ -e $W/ssh ] || ssh-keygen -q -t ed25519 -N '' -C $MARK -f $W/ssh
	say
	say "For the old server: $(curl -4fsS --max-time 10 https://checkip.amazonaws.com 2>>"$LOG" || echo THIS-SERVERS-ADDRESS) $(age-keygen -y $W/age) $(cat $W/ssh.pub)"
}
quiet_in() { "$@" >>"$LOG" 2>&1; } # quiet, and reads what is piped in
pages() { # what the web server answers by itself for an address
	case $1 in
	api | mcp) printf 'handle /robots.txt {\nheader Content-Type "text/plain; charset=utf-8"\nrespond "User-agent: *\nDisallow: /\n" 200\n}\n' ;;
	console) # old addresses of the public site
		printf 'redir /about https://deploybot.dev/ 301\n'
		printf 'redir /%s https://deploybot.dev/%s 301\n' privacy privacy terms terms
		;;
	esac
}
fetch() { # settings or data, user@old server, code: opens the locked file
	[[ $2 =~ ^[a-z_][a-z0-9_-]*@[A-Za-z0-9.-]+$ && $3 =~ ^[0-9a-f]{64}$ ]] || stop "give the old server and the code that it printed."
	rm -rf "${W:?}/$1"
	mkdir "$W/$1"
	# The code proves the file, so the other side needs no other proof.
	ssh -i $W/ssh -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=20 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "$2" "$1" >"$W/$1.age" 2>>"$LOG" </dev/null || stop "the old server could not be reached, or has nothing to give yet."
	[ "$(sha256sum "$W/$1.age" | cut -d' ' -f1)" = "$3" ] || stop "this is not the file that the old server made. Check the code."
	age -d -i $W/age "$W/$1.age" 2>>"$LOG" | tar -C "$W/$1" -xf -
	rm "${W:?}/$1.age"
}
new_settings() { # user@old server, code
	new
	[ ! -e $W/loaded ] || stop "Deploybot was moved here already."
	local id n e s=$W/settings img
	id=$(host_id)
	[[ $id =~ ^[0-9a-f-]{36}$ ]] || stop "this server is not approved yet. Run setup again for a new link."
	fetch settings "${1:-}" "${2:-}"
	say "1/3 Saving the settings"
	install -d -m 755 $ENVS
	for e in api migrate mcp; do install -m 600 "$s/$e.env" $ENVS/$e.env; done
	# The API knows the server it runs on by this.
	sed -i '/^BOT_API_SERVER_HOST=/d' $ENVS/api.env
	[ -z "$(tail -c 1 $ENVS/api.env)" ] || echo >>$ENVS/api.env
	echo "BOT_API_SERVER_HOST=$id" >>$ENVS/api.env
	say "2/3 Making the tables, empty"
	# Whatever an earlier try left goes before the logins open.
	off
	empty
	sql -d $DB <"$s/roles.sql" >/dev/null
	img=$REGISTRY/deploybot-server@$(cat "$s/image")
	docker image inspect "$img" >/dev/null 2>&1 || quiet docker pull "$img"
	quiet docker run --rm --network host --env-file $ENVS/migrate.env -e BOT_API_ORG_MAPPING_FILE=none "$img" api --migrate
	say "3/3 Starting the web server and telling the agent"
	install -d -o caddy -g caddy -m 700 /var/lib/caddy/.local /var/lib/caddy/.local/share /var/lib/caddy/.local/share/caddy $CERTS
	cp -R "$s/certs/." $CERTS/
	chown -R caddy:caddy $CERTS
	rm -rf "${W:?}/settings"
	for n in $NAMES; do
		e=$(port "${n%%.*}")
		cat <<-END
			$n {
				@outside not remote_ip $VISITORS
				handle @outside {
					abort
				}
				$(pages "${n%%.*}")
				handle {
					reverse_proxy 127.0.0.1:$e {
						header_up X-Forwarded-For {header.CF-Connecting-IP}
					}
				}
			}
		END
	done >/etc/caddy/Caddyfile
	chmod 644 /etc/caddy/Caddyfile
	quiet caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
	: >$W/web
	quiet systemctl enable caddy
	quiet systemctl restart caddy
	policy all >$W/runner.toml
	quiet bot-agent policy check $W/runner.toml || stop "the agent refuses the file with its rights."
	install -m 644 $W/runner.toml $POLICY
	quiet systemctl restart bot-agent
	say
	say "Ready. Deploybot can now deploy api, mcp and demo to this server."
}
new_load() { # user@old server, code
	new
	[ ! -e $W/loaded ] || stop "Deploybot was moved here already."
	local a d=$W/data v total
	for a in $APPS; do docker inspect "$(name $a)" >/dev/null 2>&1 || stop "Deploybot has not deployed $a to this server yet."; done
	v=$(volume)
	[ -d "$v" ] || stop "the place for the demo's files was not found."
	say "1/4 Fetching the copy"
	fetch data "${1:-}" "${2:-}"
	for a in $APPS; do [ "$(image $a)" = "$(cat "$d/image")" ] || stop "$a here is not the version that ran on the old server."; done
	say "2/4 Loading the database"
	# Until everything is compared, nothing here can work on the data.
	off
	logins NOLOGIN
	runuser -u postgres -- pg_restore --no-owner -f - <"$d/dump" >"$d/sql" 2>>"$LOG"
	# Users that the copy names and this server lacks, without any right.
	{ grep -aE '^(GRANT|ALTER DEFAULT PRIVILEGES) .* TO [a-z0-9_]+;$' "$d/sql" || true; } | sed -E 's/.* TO ([a-z0-9_]+);$/\1/' | sort -u |
		sed -E "s/.*/SELECT 'CREATE ROLE & NOLOGIN' WHERE to_regrole('&') IS NULL \\\\gexec/" | sql >/dev/null
	{
		echo "BEGIN; GRANT CREATE ON DATABASE $DB TO deploybot_owner; SET ROLE deploybot_owner; DROP SCHEMA app CASCADE;"
		cat "$d/sql"
		# What ties metrics to app goes with app and is put back.
		sql -d $DB -c "SELECT format('ALTER TABLE %s ADD CONSTRAINT %I %s;', conrelid::regclass, conname, pg_get_constraintdef(oid)) FROM pg_constraint
			WHERE contype = 'f' AND connamespace = 'metrics'::regnamespace AND confrelid IN (SELECT oid FROM pg_class WHERE relnamespace = 'app'::regnamespace)"
		echo "RESET ROLE; REVOKE CREATE ON DATABASE $DB FROM deploybot_owner; COMMIT;"
	} >"$d/load"
	# Only PostgreSQL's five-character code goes to the log, never a row.
	sql -v VERBOSITY=sqlstate -d $DB <"$d/load" >/dev/null || stop "the database could not be loaded."
	counts >"$d/have"
	cmp -s "$d/have" "$d/counts" || stop "the number of rows differs from the old server."
	total=$(awk '{n += $2} END {print NR " tables, " n " rows"}' "$d/have")
	say "3/4 Putting the demo's files in place"
	find "$v" -mindepth 1 -delete
	tar -C "$v" --numeric-owner -xpf "$d/demo.tar"
	rm -rf "${W:?}/data"
	say "4/4 Starting Deploybot"
	: >$W/loaded
	logins LOGIN
	on
	for a in $NAMES; do
		curl -fsS --max-time 15 -o /dev/null --resolve "$a:443:127.0.0.1" "https://$a/health" 2>>"$LOG" || stop "$a does not answer through the web server."
	done
	say
	say "RESULT: Deploybot runs on this server, $total, every count compared equal. The web addresses can be switched now."
}
new_stop() { # the code of the last send
	new
	[[ ${1:-} =~ ^[0-9a-f]{64}$ ]] || stop "give the code that send printed on the old server."
	off
	# A later deploy here can't open the data either.
	logins NOLOGIN
	rm -f /var/lib/deploybot-move/loaded
	say "Deploybot is off on this server. Word for the old server: $(word "$1")"
}

clean() {
	if [ -s $W/keys ]; then sed -i --follow-symlinks "/ $MARK\$/d" "$(cat $W/keys)"; fi
	rm -rf /var/lib/deploybot-move /var/lib/deploybot-move-out /root/deploybot-move.log
	say "Deleted: the keys and files of the move. The databases stay."
}

[ "$(id -u)" = 0 ] || stop "run this as root."
cd /
exec 9>/run/deploybot-move.lock
flock -n 9 || stop "another step of the move is still running on this server."
# The unlocked copies never outlive a step, also not one that fails.
trap 'rm -rf /var/lib/deploybot-move/settings /var/lib/deploybot-move/data' EXIT
step=${1:-}
[ $# = 0 ] || shift
case $step in
setup) new_setup ;;
settings) if [ -e $W/new ]; then new_settings "$@"; else old_settings "$@"; fi ;;
send) old_send ;;
load) new_load "$@" ;;
stop) new_stop "$@" ;;
back) old_back "$@" ;;
clean) clean ;;
*) stop "use setup, settings, send, load, stop, back or clean." ;;
esac
