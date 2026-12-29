#!/bin/bash
# The start script of the relay's server (Google Cloud, Debian 12 or newer).
# It runs as root at every start: it installs the program of one release if it
# is the one written here, and runs it as a user of its own.
set -euo pipefail

VERSION='@VERSION@'
SHA256='@SHA256@' # of deploybot-relay-linux-amd64, from the release's page
RELAY_FILE=$(cat <<'END_OF_FILE'
@RELAY_FILE@
END_OF_FILE
)

program=/usr/local/bin/deploybot-relay
etc=/etc/deploybot-relay
off=/run/deploybot-relay/off
umask 022

if ! echo "$SHA256  $program" | sha256sum --check --status 2>/dev/null; then
	new=$(mktemp)
	curl -fsSL --retry 5 --max-time 300 -o "$new" \
		"https://github.com/more-than-code/bot-control-plane/releases/download/$VERSION/deploybot-relay-linux-amd64"
	echo "$SHA256  $new" | sha256sum --check --status || { echo "deploybot-relay: the program is not the one in this script" >&2; rm -f "$new"; exit 1; }
	install -o root -g root -m 0755 "$new" "$program"
	rm -f "$new"
fi

mkdir -p "$etc"
printf '%s\n' "$RELAY_FILE" >"$etc/relay.json"
"$program" check -file "$etc/relay.json"

cat >/etc/systemd/system/deploybot-relay.service <<END
[Unit]
Description=Deploybot relay
Wants=network-online.target
After=network-online.target

[Service]
ExecStart=$program run -file $etc/relay.json -state /var/lib/deploybot-relay -off-file $off
Restart=always
RestartSec=5
DynamicUser=yes
StateDirectory=deploybot-relay
RuntimeDirectory=deploybot-relay
NoNewPrivileges=yes
CapabilityBoundingSet=
ProtectSystem=strict
ProtectHome=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
RestrictNamespaces=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
SystemCallFilter=@system-service
SystemCallArchitectures=native
END

# The program may ask for one thing as root, by making a file: to switch the
# server off when nobody has used it for an hour.
cat >/etc/systemd/system/deploybot-relay-off.path <<END
[Path]
PathExists=$off
END
cat >/etc/systemd/system/deploybot-relay-off.service <<END
[Service]
Type=oneshot
ExecStart=/usr/bin/systemctl --no-block poweroff
END

systemctl daemon-reload
systemctl start deploybot-relay-off.path
systemctl restart deploybot-relay.service

# Updates come last, so they do not keep the person waiting. A new kernel is
# used from the next start on.
export DEBIAN_FRONTEND=noninteractive
apt-get -q update && apt-get -qy upgrade
