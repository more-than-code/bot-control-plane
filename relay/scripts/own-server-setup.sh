#!/bin/sh
# Lets the Deploybot relay hand approved commands to the server that runs
# Deploybot itself, one passkey for each command. Run it as root; running it
# again changes nothing. relay/scripts/own-server-remove.sh takes it away.
set -eu

RELAY_ADDRESS='@RELAY_ADDRESS@'
HOST_ID='@HOST_ID@'
CA_KEY='@CA_KEY@'
VERSION='@VERSION@'
SHA256='@SHA256@' # of deploybot-relay-linux-amd64, from the release's page
OWN_FILE=$(cat <<'END_OF_FILE'
@OWN_FILE@
END_OF_FILE
)

user=deploybot-relay
config=/etc/ssh/sshd_config.d/60-deploybot-relay.conf
ca=/etc/ssh/deploybot_relay_ca.pub
principals=/etc/ssh/deploybot_relay_principals
sudoers=/etc/sudoers.d/60-deploybot-relay
folder=/usr/local/lib/deploybot-own-server
program=$folder/deploybot-relay
etc=/etc/deploybot-own-server
state=/var/lib/deploybot-own-server
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
umask 022

stop() { echo "Not set up: $1" >&2; exit 1; }
effective() { sshd -T -C "user=$1,host=relay,addr=$RELAY_ADDRESS"; }

[ "$(id -u)" = 0 ] || stop "run this as root."
command -v sudo >/dev/null || stop "sudo is not installed."
mkdir -p /run/sshd
sshd -t || stop "the SSH server's own configuration has the error above. Nothing was changed."
[ "$(systemctl --version | sed -n '1s/[^0-9]*\([0-9]*\).*/\1/p')" -ge 252 ] || stop "systemd 252 or newer is needed."
[ -d /etc/ssh/sshd_config.d ] || stop "the SSH server reads no /etc/ssh/sshd_config.d."
# Some kernels do not hold the rule that keeps a command off the internet, and
# systemd only warns. 127.0.0.2 stands for any address that is not allowed.
systemd-run --quiet --pipe --wait --collect -p IPAddressDeny=any -p IPAddressAllow=127.0.0.1 \
	/bin/bash -c 'echo x >/dev/udp/127.0.0.1/9 && ! echo x >/dev/udp/127.0.0.2/9' 2>/dev/null ||
	stop "this system does not keep a command off the internet."

old=$(mktemp -d)
new=$(mktemp -d)
trap 'rm -rf "$old" "$new"' EXIT

if echo "$SHA256  $program" | sha256sum --check --status 2>/dev/null; then
	cp "$program" "$new/program"
else
	curl -fsSL --retry 5 --max-time 300 -o "$new/program" \
		"https://github.com/more-than-code/bot-control-plane/releases/download/$VERSION/deploybot-relay-linux-amd64"
	echo "$SHA256  $new/program" | sha256sum --check --status || stop "the program is not the one in this script. Nothing was changed."
fi

# What was there before, for a second run that fails.
for f in "$config" "$ca" "$principals" "$sudoers" "$program" "$etc/own-server.json"; do
	[ ! -e "$f" ] || cp -p "$f" "$old/"
done
back() {
	for f in "$config" "$ca" "$principals" "$sudoers" "$program" "$etc/own-server.json"; do
		rm -f "$f"
		[ ! -e "$old/${f##*/}" ] || cp -p "$old/${f##*/}" "$f"
	done
	stop "$1 The files are as they were."
}
root_before=$(effective root)

install -d -o root -g root -m 0755 "$folder" "$etc"
install -d -o root -g root -m 0700 "$state" "$state/used"
install -o root -g root -m 0755 "$new/program" "$program"
printf '%s\n' "$OWN_FILE" >"$new/own"
install -o root -g root -m 0644 "$new/own" "$etc/own-server.json"
"$program" check-own-server >"$new/check" || back "the program refuses its settings."
grep -qx "host id   $HOST_ID" "$new/check" || back "the settings are for another host."

id "$user" >/dev/null 2>&1 || useradd --system --no-create-home --home-dir / --shell /bin/sh "$user"
usermod -p '*' "$user" # no password, and not locked: a locked user cannot log in with a key either

# The one thing that the relay's user may do as root. sudo compares the whole
# argument list, so nothing can be added to it.
cat >"$new/sudoers" <<END
Defaults!$program env_reset, !env_keep, !env_check, !setenv, !requiretty
$user ALL=(root) NOPASSWD:NOSETENV: $program run-approved
END
visudo -cqf "$new/sudoers" || back "sudo refuses the rule."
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
  ForceCommand sudo -n $program run-approved
  PermitTTY no
  PermitUserRC no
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
	"authorizedkeyscommand none" "authorizedprincipalscommand none" "forcecommand sudo -n $program run-approved" \
	"authenticationmethods publickey" "permittty no" "permituserrc no" "disableforwarding yes" "clientaliveinterval 5" "clientalivecountmax 2"; do
	echo "$now" | grep -qx "$want" || back "another setting of the SSH server wins over \"$want\"."
done
! echo "$now" | grep -Eq '^(allow|deny)(users|groups) ' || back "the SSH server limits who may log in (AllowUsers, AllowGroups, DenyUsers or DenyGroups). Add $user there first."
# Another rule of sudo could allow more, or take the last word.
[ "$(sudo -l -U "$user" | sed -n '/may run/,$p' | sed 1d | sed 's/NOSETENV: //;s/NOPASSWD: //;s/^ *//')" = "(root) $program run-approved" ] ||
	back "sudo has another rule for $user."

systemctl reload ssh 2>/dev/null || systemctl reload sshd || back "the SSH server does not reload."

echo
cat "$new/check"
echo
echo "This server takes approved commands from the relay at $RELAY_ADDRESS."
echo "It trusts the key: $(ssh-keygen -lf "$ca" | cut -d' ' -f2)"
echo "This server's key, for the relay's file:"
cut -d' ' -f1,2 /etc/ssh/ssh_host_ed25519_key.pub
