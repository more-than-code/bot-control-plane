#!/bin/sh
# Takes away what relay/scripts/own-server-setup.sh set up. Run it as root;
# running it again changes nothing. It keeps the list of the requests that were
# run, so that none can run again after another setup.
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
rm -rf /usr/local/lib/deploybot-own-server /etc/deploybot-own-server
echo "This server no longer accepts the relay."
