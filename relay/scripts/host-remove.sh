#!/bin/sh
# Takes away what relay/scripts/host-setup.sh set up. Run it as root; running it again
# changes nothing.
# It runs in a shell of its own, so that a stop does not close the one that it is
# pasted into.
(
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH

[ "$(id -u)" = 0 ] || { echo "Run this as root." >&2; exit 1; }
rm -f /etc/ssh/sshd_config.d/60-deploybot-relay.conf /etc/ssh/deploybot_relay_ca.pub \
	/etc/ssh/deploybot_relay_principals /etc/sudoers.d/60-deploybot-relay
systemctl reload ssh 2>/dev/null || systemctl reload sshd 2>/dev/null ||
	echo "The SSH server was not reloaded. If it is running, reload it." >&2
systemctl stop 'deploybot-relay-*.service'
if id deploybot-relay >/dev/null 2>&1; then
	pkill -KILL -u deploybot-relay || true
	sleep 1
	userdel deploybot-relay
fi
echo "This host no longer accepts the relay."
)
