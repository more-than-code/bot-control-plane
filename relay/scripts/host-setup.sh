#!/bin/sh
# Lets the Deploybot relay log in to this host. Run it as root; running it
# again changes nothing. relay/scripts/host-remove.sh takes it away.
# It runs in a shell of its own, so that a stop does not close the one that it is
# pasted into.
(
set -eu

RELAY_ADDRESS='@RELAY_ADDRESS@'
HOST_ID='@HOST_ID@'
CA_KEY='@CA_KEY@'

user=deploybot-relay
config=/etc/ssh/sshd_config.d/60-deploybot-relay.conf
ca=/etc/ssh/deploybot_relay_ca.pub
principals=/etc/ssh/deploybot_relay_principals
sudoers=/etc/sudoers.d/60-deploybot-relay
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
umask 022

stop() { echo "Not set up: $1" >&2; exit 1; }
effective() { sshd -T -C "user=$1,host=relay,addr=$RELAY_ADDRESS"; }

[ "$(id -u)" = 0 ] || stop "run this as root."
[ ! -e /etc/deploybot-own-server ] || stop "this server runs Deploybot itself and has a setup block of its own."
command -v sudo >/dev/null || stop "sudo is not installed."
mkdir -p /run/sshd
sshd -t || stop "the SSH server's own configuration has the error above. Nothing was changed."
[ "$(systemctl --version | sed -n '1s/[^0-9]*\([0-9]*\).*/\1/p')" -ge 252 ] || stop "systemd 252 or newer is needed."
[ -d /etc/ssh/sshd_config.d ] || stop "the SSH server reads no /etc/ssh/sshd_config.d."

# What was there before, for a second run that fails.
old=$(mktemp -d)
new=$(mktemp -d)
trap 'rm -rf "$old" "$new"' EXIT
for f in "$config" "$ca" "$principals" "$sudoers"; do
	[ ! -e "$f" ] || cp -p "$f" "$old/"
done
back() {
	for f in "$config" "$ca" "$principals" "$sudoers"; do
		rm -f "$f"
		[ ! -e "$old/${f##*/}" ] || cp -p "$old/${f##*/}" "$f"
	done
	stop "$1 The files are as they were."
}
root_before=$(effective root)

id "$user" >/dev/null 2>&1 || useradd --system --no-create-home --home-dir / --shell /bin/sh "$user"
usermod -p '*' "$user" # no password, and not locked: a locked user cannot log in with a key either

echo "$user ALL=(root) NOPASSWD: ALL" >"$new/sudoers"
visudo -cqf "$new/sudoers" || stop "sudo refuses the rule."
echo "$CA_KEY" >"$new/ca"
echo "from=\"$RELAY_ADDRESS\",restrict deploybot-relay-$HOST_ID" >"$new/principals"
cat >"$new/config" <<END
Match User $user
  TrustedUserCAKeys $ca
  AuthorizedPrincipalsFile $principals
  AuthorizedKeysFile none
  AuthorizedKeysCommand none
  AuthorizedPrincipalsCommand none
  AuthenticationMethods publickey
  PermitTTY no
  DisableForwarding yes
  ClientAliveInterval 5
  ClientAliveCountMax 2
END
install -o root -g root -m 0440 "$new/sudoers" "$sudoers"
install -o root -g root -m 0644 "$new/ca" "$ca"
install -o root -g root -m 0644 "$new/principals" "$principals"
install -o root -g root -m 0644 "$new/config" "$config"

sshd -t || back "the SSH server refuses the new configuration."
[ "$(effective root)" = "$root_before" ] || back "the login of root would change."
now=$(effective "$user")
for want in "trustedusercakeys $ca" "authorizedprincipalsfile $principals" "authorizedkeysfile none" \
	"authorizedkeyscommand none" "authorizedprincipalscommand none" \
	"authenticationmethods publickey" "permittty no" "disableforwarding yes" "clientaliveinterval 5" "clientalivecountmax 2"; do
	echo "$now" | grep -qx "$want" || back "another setting of the SSH server wins over \"$want\"."
done
! echo "$now" | grep -Eq '^(allow|deny)(users|groups) ' || back "the SSH server limits who may log in (AllowUsers, AllowGroups, DenyUsers or DenyGroups). Add $user there first."

systemctl reload ssh 2>/dev/null || systemctl reload sshd || back "the SSH server does not reload."

echo
echo "This host accepts the relay at $RELAY_ADDRESS."
echo "It trusts the key: $(ssh-keygen -lf "$ca" | cut -d' ' -f2)"
echo "This host's key, for the relay's file:"
cut -d' ' -f1,2 /etc/ssh/ssh_host_ed25519_key.pub
echo "The same for the setup guide, in one line:"
line=$(printf '{"id":"%s","key":"%s","ca":"%s"}' "$HOST_ID" "$(cut -d' ' -f1,2 /etc/ssh/ssh_host_ed25519_key.pub)" \
	"$(ssh-keygen -lf "$ca" | cut -d' ' -f2)" | base64 | tr -d '\n=' | tr '+/' '-_')
echo "deploybot-host:$line"
)
