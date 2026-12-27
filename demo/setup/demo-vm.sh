#!/usr/bin/env bash
# Prepares the public demo's VM (bot-control-plane docs/spec-public-demo.md, "One-time setup").
# Run as root on that VM only.   Usage: demo-vm.sh look|prepare|verify|enroll [again]
#   look     shows the current state and changes nothing
#   prepare  writes the host policy, the firewall rules and Docker's name server; restarts Docker if that changed
#   verify   proves that a container has no way out; removes the test containers it starts
#   enroll   moves the host to its new organization: prints a link to approve. Refuses to undo a finished move
# The last line is always RESULT: ok or RESULT: failed (az vm run-command exits 0 either way).
set -euo pipefail
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
exec 2>&1
policy=/etc/bot-agent/runner.toml
envfile=/etc/bot-agent/env
daemon=/etc/docker/daemon.json
rules=/usr/local/sbin/deploybot-demo-firewall
unitname=deploybot-demo-firewall.service
unit=/etc/systemd/system/$unitname
oldid=/root/deploybot-demo-old-credential
installer_sha=4d10016c36f98c21a68034e6781217ad93962918c063620808722c1041a099af # install.sh of bot-agent v0.2.26
img=nginx@sha256:25a0ee122bb000ec1286aa01f6dd34c8e01fb1a2c730e723398c513093cdc2c8
stamp=$(date -u +%Y%m%d%H%M%S)
cleanup=:
say() { printf '%s\n' "$*"; }
die() { say "demo-vm: $*"; exit 1; }
finish() { local rc=$?; set +eu; $cleanup; [ "$rc" = 0 ] && say "RESULT: ok" || say "RESULT: failed"; exit "$rc"; }
trap finish EXIT
[ "$(id -u)" = 0 ] || die "run as root"

resolvers() { awk '$1 == "nameserver" && $2 !~ /:/ {print $2}' /etc/resolv.conf; }
open_ports() { ss -Hltn | awk '$4 ~ /^(0\.0\.0\.0|\*|\[::\]):/ {sub(/.*:/, "", $4); print $4}' | sort -nu; }
# A hash of the credential's id, empty when the file holds no credential.
credential() { [ -f "$envfile" ] || return 0; { grep -E '^BOT_AGENT_CREDENTIAL_ID=["'\'']?[^"'\'' ]' "$envfile" || true; } | { read -r l && printf '%s' "$l" | sha256sum | cut -d' ' -f1 || true; }; }
find_installer() {
	local f
	while IFS= read -r f; do
		if [ "$(sha256sum "$f" | cut -d' ' -f1)" = "$installer_sha" ]; then printf '%s\n' "$f"; return 0; fi
	done < <(find /root -xdev -type f -name install.sh 2>/dev/null | sort)
	return 1
}
need_iptables() {
	command -v iptables >/dev/null && command -v ip6tables >/dev/null || die "iptables and ip6tables are both needed"
	local info; info=$(docker info 2>/dev/null) || die "Docker does not answer"
	grep -Eq 'Firewall Backend: iptables( |$|\+)' <<< "$info" || die "Docker's firewall backend is not iptables, so DOCKER-USER would do nothing"
}

look() {
	. /etc/os-release; say "system: $PRETTY_NAME, host $(hostname), SELinux $(getenforce 2>/dev/null || echo none)"
	bot-agent version || true
	docker version --format 'docker {{.Server.Version}}' || true
	docker info 2>/dev/null | grep -i "firewall backend" || say "firewall backend: not reported"
	say "== policy"; grep -vE '^[[:space:]]*(#|$)' "$policy" || say "no policy file"
	say "== containers"; docker ps -a --format '{{.Names}} {{.Image}} {{.Status}}'
	say "== ports open to other machines: $(open_ports | tr '\n' ' ')"
	say "== name servers: $(resolvers | tr '\n' ' ')"
	say "== $daemon"; cat "$daemon" 2>/dev/null || say "none"
	say "== firewalld $(systemctl is-active firewalld || true), $unitname $(systemctl is-enabled "$unitname" || true)"
	iptables -S INPUT || true; iptables -S DOCKER-USER || true
	say "== credential: $([ -n "$(credential)" ] && echo yes || echo none), v0.2.26 installer: $(find_installer || echo none)"
}

write_policy() {
	local new; new=$(mktemp)
	{
		echo '# Public demo: only the sample app, only the 12 seat projects.'
		echo 'enabled = true'
		printf 'projects = ['; for n in $(seq -w 1 12); do [ "$n" = 01 ] || printf ', '; printf '"demo-s%s"' "$n"; done; echo ']'
		echo 'images = ["ghcr.io/more-than-code/deploybot-demo-app"]'
		echo 'max_containers = 26'
		echo 'allow_public_ports = false'
		echo 'edge = true'
	} > "$new"
	bot-agent policy check "$new" >/dev/null || { rm -f "$new"; die "the new policy is not valid; nothing was changed"; }
	if [ -e "$policy" ] && cmp -s "$new" "$policy"; then rm -f "$new"; say "policy: already in place"; return; fi
	[ ! -e "$policy" ] || cp -p "$policy" "$policy.before-demo-$stamp"
	cat "$new" > "$policy"; rm -f "$new"
	chown root:root "$policy"; chmod 0644 "$policy"
	say "policy: written; the agent reads it at its next start"
}

write_firewall() {
	cat > "$rules" <<'RULES'
#!/bin/sh
# Public demo: a container may answer, and may open no connection of its own:
# not to the internet, not to this host, not to the cloud's metadata address.
# With "check" it changes nothing and fails when a rule is missing.
set -eu
for t in iptables ip6tables; do
	# Docker keeps the rules it finds in DOCKER-USER, so they are in place before any container starts.
	[ "${1:-}" = check ] || $t -w -N DOCKER-USER 2>/dev/null || true
	for chain in DOCKER-USER INPUT; do
		for dev in docker0 br-+; do
			$t -w -C "$chain" -i "$dev" -m conntrack ! --ctstate ESTABLISHED -j DROP 2>/dev/null && continue
			[ "${1:-}" != check ] || { echo "missing: $t $chain $dev"; exit 1; }
			$t -w -I "$chain" 1 -i "$dev" -m conntrack ! --ctstate ESTABLISHED -j DROP
		done
	done
done
RULES
	chmod 0755 "$rules"
	cat > "$unit" <<UNIT
[Unit]
Description=Public demo: containers open no connections
Before=docker.service
After=network-pre.target firewalld.service
# Runs again with every restart of Docker.
PartOf=docker.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=$rules

[Install]
# Docker does not start without the rules.
RequiredBy=docker.service
UNIT
	! command -v restorecon >/dev/null || restorecon "$rules" "$unit" "$policy"
	"$rules" || die "the firewall rules could not be set; Docker's own start is unchanged"
	systemctl daemon-reload
	systemctl enable "$unitname"
	say "firewall: rules are on, and set before Docker at every start"
}

# Without this, Docker forwards a container's name lookups from the host itself, past the rules.
# With the name server written here, a lookup starts in the container and is dropped.
write_dns() {
	local new; new=$(mktemp)
	[ -n "$(resolvers)" ] || die "no IPv4 name server in /etc/resolv.conf"
	[ -z "$(resolvers | awk '/^127\./')" ] || die "/etc/resolv.conf names a resolver on this host; the edge could not use it"
	resolvers | python3 -c '
import json, os, sys
path = sys.argv[1]
conf = json.load(open(path)) if os.path.exists(path) and os.path.getsize(path) else {}
conf["dns"] = sys.stdin.read().split()
print(json.dumps(conf, indent=2))' "$daemon" > "$new"
	dockerd --validate --config-file "$new" >/dev/null || { rm -f "$new"; die "Docker refuses the new settings; its file is unchanged"; }
	if [ -e "$daemon" ] && cmp -s "$new" "$daemon"; then
		rm -f "$new"; systemctl start "$unitname"; say "docker: name server already set"; return
	fi
	mkdir -p "$(dirname "$daemon")"
	[ ! -e "$daemon" ] || cp -p "$daemon" "$daemon.before-demo-$stamp"
	cat "$new" > "$daemon"; rm -f "$new"; chmod 0644 "$daemon"
	! command -v restorecon >/dev/null || restorecon "$daemon"
	systemctl restart docker || die "Docker did not start again; see journalctl -u docker"
	say "docker: name server set, Docker restarted"
}

prepare() {
	need_iptables
	command -v python3 >/dev/null || die "python3 is needed"
	# Remember which credential is the old organization's, so enroll never throws away a newer one.
	[ -e "$oldid" ] || (umask 077; credential > "$oldid")
	write_policy; write_firewall; write_dns
	"$rules" check
}

restore_env() {
	systemctl stop bot-agent || true
	[ ! -e "$envfile" ] || mv "$envfile" "$envfile.failed-$stamp"
	mv "$1" "$envfile"; systemctl start bot-agent || true
	say "enrolment failed: the old credential is back and the agent was started again"
}

enroll() {
	local installer now kept="$envfile.before-demo-$stamp"
	grep -q demo-s01 "$policy" && [ -e "$oldid" ] || die "run prepare first"
	installer=$(find_installer) || die "the published v0.2.26 install.sh is not under /root; unpack that release there first"
	now=$(credential)
	if [ -n "$now" ] && [ "$now" != "$(cat "$oldid")" ] && [ "${1:-}" != again ]; then
		die "this host already has a new credential, so it was approved. Nothing was changed. 'enroll again' would make a new host"
	fi
	if [ -n "$now" ]; then
		systemctl stop bot-agent
		mv "$envfile" "$kept"
		cleanup="restore_env $kept"
	fi
	# Without a credential (a link nobody approved) the installer asks for a new link by itself.
	(cd "$(dirname "$installer")" && ./install.sh enroll --server wss://api.deploybot.dev --runner --approve) || die "the installer failed"
	cleanup=:
}

verify() {
	net="demo-verify-$$" had=1 # not local: the clean-up at exit reads them
	local c rc p gw v6 ports bad=0
	need_iptables
	docker image inspect "$img" >/dev/null 2>&1 || { had=0; docker pull -q "$img" >/dev/null; }
	verify_cleanup() { docker rm -f "$net-a" "$net-b" >/dev/null 2>&1; docker network rm "$net" >/dev/null 2>&1; [ "$had" = 1 ] || docker rmi "$img" >/dev/null 2>&1; }
	cleanup=verify_cleanup
	"$rules" check && say "ok: all eight firewall rules are in place" || die "a firewall rule is missing"
	[ "$(iptables -S FORWARD | awk '/^-A/ && !n++')" = "-A FORWARD -j DOCKER-USER" ] || die "DOCKER-USER is not the first rule for forwarded traffic"
	timeout 5 bash -c '</dev/tcp/1.1.1.1/443' || die "this host has no internet, so the test proves nothing"
	ports=$(open_ports); [ -n "$ports" ] || die "no port of this host is open to others, so the host test proves nothing"

	docker network create "$net" >/dev/null
	docker run -d --name "$net-a" --network "$net" -p 127.0.0.1::80 "$img" >/dev/null
	docker run -d --name "$net-b" "$img" >/dev/null
	sleep 2
	expect_blocked() { # CONTAINER WHAT ADDRESS PORT: only nc's own "no connection" (exit 1) counts
		rc=0; docker exec "$1" nc -z -w 4 "$3" "$4" >/dev/null 2>&1 || rc=$?
		case "$rc" in
		1) say "ok: blocked: $2" ;;
		0) say "OPEN: $2"; bad=1 ;;
		*) say "COULD NOT TEST: $2 (exit $rc)"; bad=1 ;;
		esac
	}
	for c in "$net-a" "$net-b"; do
		say "== container on $([ "$c" = "$net-a" ] && echo "a project-style network" || echo docker0)"
		docker exec "$c" nc -z -w 4 127.0.0.1 80 || die "the test tool does not report an open port, so the test proves nothing"
		expect_blocked "$c" "the internet" 1.1.1.1 443
		expect_blocked "$c" "the metadata address" 169.254.169.254 80
		gw=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.Gateway}}{{end}}' "$c")
		for p in $ports; do
			timeout 5 bash -c "</dev/tcp/$gw/$p" || die "this host does not answer itself on $gw:$p, so the test proves nothing"
			expect_blocked "$c" "this host, port $p" "$gw" "$p"
		done
		rc=0; docker exec "$c" timeout 15 nslookup github.com >/dev/null 2>&1 || rc=$?
		case "$rc" in
		0) say "OPEN: name lookups"; bad=1 ;;
		1 | 124 | 143) say "ok: blocked: name lookups" ;;
		*) say "COULD NOT TEST: name lookups (exit $rc)"; bad=1 ;;
		esac
		v6=$(docker exec "$c" sh -c '[ ! -e /proc/net/if_inet6 ] || awk "\$6 != \"lo\"" /proc/net/if_inet6') || die "could not read the container's IPv6 addresses"
		if [ -n "$v6" ]; then say "FAILED: the container has an IPv6 address"; bad=1; else say "ok: no IPv6 address"; fi
	done
	say "== what must work"
	if docker run --rm --network host --entrypoint nslookup "$img" github.com >/dev/null 2>&1; then say "ok: the edge can look up names"; else say "FAILED: a host-network container cannot look up names"; bad=1; fi
	p=$(docker port "$net-a" 80/tcp | awk '!n++')
	if curl -fsS -m 5 -o /dev/null "http://$p/"; then say "ok: a published port answers on this host"; else say "FAILED: a published port does not answer"; bad=1; fi
	[ "$bad" = 0 ] || die "NOT safe to open the demo"
}

case "${1:-}" in
look | prepare | verify | enroll) "$@" ;;
*) die "usage: demo-vm.sh look|prepare|verify|enroll [again]" ;;
esac
