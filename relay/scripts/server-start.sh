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
# The server stays on. It restarts after this many hours, once nobody has used
# the relay for an hour: each start installs the updates.
RESTART_HOURS=24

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

# The program may ask for one thing as root, by making a file when nobody has
# used it for an hour: the restart that is due. Before it is due, the file is
# taken away, and the program makes it again an hour later.
cat >/usr/local/sbin/deploybot-relay-restart <<END
#!/bin/sh
rm -f $off
read -r up rest </proc/uptime
[ "\${up%.*}" -lt $((RESTART_HOURS * 3600)) ] || exec systemctl --no-block reboot
END
chmod 0755 /usr/local/sbin/deploybot-relay-restart
cat >/etc/systemd/system/deploybot-relay-off.path <<END
[Path]
PathExists=$off
END
cat >/etc/systemd/system/deploybot-relay-off.service <<END
[Service]
Type=oneshot
ExecStart=/usr/local/sbin/deploybot-relay-restart
END

systemctl daemon-reload
systemctl start deploybot-relay-off.path
systemctl restart deploybot-relay.service

# Updates come last, so they do not keep the person waiting. --with-new-pkgs is
# for a new kernel. It is used from the next start on, and the old ones go.
export DEBIAN_FRONTEND=noninteractive
# The system's own daily run may hold the package lists for a while.
for _ in 1 2 3 4 5; do apt-get -q update && break || sleep 30; done
apt-get -qy -o DPkg::Lock::Timeout=300 --with-new-pkgs upgrade
apt-get -qy -o DPkg::Lock::Timeout=300 autoremove
apt-get clean
# Debian's daily run installs security updates on days without a restart.
apt-get -qy -o DPkg::Lock::Timeout=300 install --no-install-recommends unattended-upgrades
printf 'APT::Periodic::Update-Package-Lists "1";\nAPT::Periodic::Unattended-Upgrade "1";\n' >/etc/apt/apt.conf.d/20auto-upgrades
