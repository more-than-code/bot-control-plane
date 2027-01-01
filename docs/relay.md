# The SSH relay

The relay lets an agent run commands as root on a host for a limited time, after the person approved that session with a passkey. In the same way it can open a terminal in which the person types ([spec-ssh-terminal.md](spec-ssh-terminal.md)). It is a small server of the person's own. What it does and why: `spec-ssh-relay.md`; how it is protected, for the people who use it: `ssh-access-security.md`. This page is for setting it up, running it and testing it.

## The parts

| Part | Where |
|---|---|
| The program `deploybot-relay` | `cmd/deploybot-relay`, `relay/` |
| Its messages with the API, and the terms that are signed | `relay/wire` |
| The page where the person approves, and makes the passkey | `approve/` |
| The start script of its server | `relay/scripts/server-start.sh` |
| The block that sets a host up, and the one that takes it away | `relay/scripts/host-setup.sh`, `relay/scripts/host-remove.sh` |
| The setup script for a relay of an organization's own, a file of each server release | `relay/scripts/relay-setup.sh`, `relay/scripts/relay-setup.py` |
| The part on Deploybot's own server, and its two blocks | `relay/own_server.go`, `relay/hide.go`, `relay/scripts/own-server-setup.sh`, `relay/scripts/own-server-remove.sh` |

A value between `@` signs in a script is filled in for the person.

## The relay's file

`/etc/deploybot-relay/relay.json`, written by the start script. Nothing in it is secret, and nothing that comes from Deploybot changes it.

```json
{
  "api": "https://api.example.com",
  "relay_id": "…",
  "rp_id": "approve.example.com",
  "origin": "https://approve.example.com",
  "passkeys": [{ "id": "…", "key": "…" }],
  "ca_key": "projects/…/locations/…/keyRings/…/cryptoKeys/…/cryptoKeyVersions/1",
  "address": "198.51.100.7",
  "hosts": [{ "id": "…", "name": "web-1", "address": "203.0.113.7:22", "host_key": "ssh-ed25519 …" }]
}
```

`deploybot-relay check -file relay.json` checks it and prints the short fingerprint of every passkey and host key. **Compare each value with the page it comes from**, not only with the console: the program's SHA-256 with GitHub's release page, the key with Google's page, the passkey with the approval page, a host's key with that host's own terminal, `rp_id` and `origin` with the address where you made the passkey. `api` is the server's `BOT_API_PUBLIC_ORIGIN`, which can differ from the console's address; with another one the relay is refused and never connects. The scripts come from the console too: compare them with `relay/scripts/` at the same release on GitHub, where only the values between `@` signs may differ.

A new file takes effect at a restart. A host that was turned off stays off with it, also when a file in between left the host out: only an approval passkey turns it on again ([spec-ssh-turn-on.md](spec-ssh-turn-on.md)). With a relay program older than that, a new file turns every host on in the relay, so leave out a host that must stay off. A new server for the relay remembers nothing; Deploybot tells it which hosts are off when it connects.

## Its server

The start script runs at every start. It installs the program of one release (`deploybot-relay-linux-amd64` in a server release, built twice and compared like the server) if its SHA-256 is the one in the script, writes the file, and runs the program under systemd as a user with no rights. The program opens no port. Its log is `journalctl -u deploybot-relay`; the start and end of each session, each terminal and each command on Deploybot's own server, each host turned off or on, and at each start the hosts that are off also go to Google's log, without commands.

The server stays on. After an hour with no session and no command, and at least 15 minutes after its start, the program makes `/run/deploybot-relay/off`. That is the only thing it can ask of root, and `/usr/local/sbin/deploybot-relay-restart` answers it: when the server has run for `RESTART_HOURS` (24, a line in the start script), it restarts; before that, the file is taken away and the program makes it again an hour later. An approval that begins keeps a restart away for at least 10 more minutes. Each start installs the updates, and a new kernel is used from the next start on. On days without a restart, Debian's `unattended-upgrades` installs the security updates; it never restarts the server. For the minute or two of a restart the console shows the relay as not connected.

If the program cannot be downloaded, is not the one in the script, or refuses the file, the start script stops there: the relay does not run, and the server gets no updates and no daily restart. The console shows the relay as not connected. Read the reason with `journalctl -u google-startup-scripts`, then correct the script and restart the server, or stop it in Google Cloud.

## The setup script

> **Who can use it today.** Only the server's owner, until the switch on Server settings is turned on. It belongs to the guide on an organization's tab SSH ([spec-ssh-relay-setup.md](spec-ssh-relay-setup.md)). Its commands are on the approval site's setup page (`approve/README.md`).

`relay-setup.sh` sets up a relay of an organization's own in Google's Cloud Shell. It is the only provider for now; Azure and AWS are planned, without a date. `scripts/release-bundle.sh` puts it together with the release's version, the SHA-256 of its relay program, the start script and the tool that checks values (`go run ./relay/scripts/setup vX.Y.Z SHA256` prints it). The addresses of the API and of the approval page are fixed in it: it is for deploybot.dev only.

- `make` makes a project `deploybot-relay-…` with the key, the emails, the address and the server, reads everything back and prints the line `deploybot-relay:…`. Run again, it goes on in the same project. The passkeys are kept in the server's metadata as `deploybot-passkeys`.
- `start` asks for the text `deploybot-setup:…` and for the last line of each new or changed host, shows what changes, and starts the relay after the person typed the characters it shows.
- `passkeys` adds or takes away an approval passkey.

It works only in a project that holds exactly what `make` makes. For another one it stops and names each difference. The three lines are a prefix and JSON in base64url. The tests in `relay/scripts/setup_test.go` run it against a stand-in for `gcloud`, `relay/scripts/testdata/gcloud`: a new `gcloud` command in the script needs a line there. `TestSetupPaste` runs it from a shell in a terminal (`testdata/paste.py`). In a terminal the script takes Ctrl-C only at a question, and gives the terminal back about a second after the last thing that was typed or pasted.

## A host

Run the setup block as root on the host. It needs systemd 252, OpenSSH 9.2 and sudo; a terminal also needs `script` from util-linux and bash, which Debian and Ubuntu always have. It checks the result before the SSH server uses it, puts the files back when something is not as expected, and can be run again. It ends with the host's key for the relay's file, and with the line `deploybot-host:…`, which holds the host's id, that key and the fingerprint of the relay's key that the host now trusts.

The removal block ends the host's trust in the relay. Run it when a host no longer needs the relay (the organization's tab SSH lists the hosts that left a relay until its owner says that the block has run there), and on every host when the relay itself may have been broken into.

## Deploybot's own server

> **Not in use yet.** The design is [spec-ssh-own-server.md](spec-ssh-own-server.md), and the conditions it names come before the first command.

The server that runs Deploybot itself takes no sessions: in the relay's file its host has `"only": "command"` besides the other fields, and then the relay refuses a session there, whatever Deploybot asks. A relay program older than that refuses the whole file. It takes one approved command at a time, and checks the passkey itself. `relay/scripts/own-server-setup.sh` sets it up, `relay/scripts/own-server-remove.sh` takes it away; run either as root on that server. The setup installs the same program there, for `deploybot-relay run-approved`, with a file of its own:

```json
{
  "host_id": "…",
  "rp_id": "approve.example.com",
  "origin": "https://approve.example.com",
  "passkeys": [{ "id": "…", "key": "…" }],
  "settings_files": ["/etc/example/api.env"]
}
```

`/etc/deploybot-own-server/own-server.json` belongs to root. `settings_files` names every file on that server that holds passwords, those of other products too: their values, of 8 characters or more, are taken out of each output. Write them as `NAME=value` or `NAME: value`, one on a line, where a value may go on over several lines. A password inside a longer value is found in a URL, after a name such as `password=` and in `user:password`. JSON is fine with one pair on a line, as Docker writes its login file. If a file cannot be read, no command runs, so change the list when it moves.

`deploybot-relay check-own-server` checks all of this and prints what to compare with the other pages. It names each line of a settings file that it is not sure about, by file and number, and the setup stops then. It also names passwords that are too short to be taken out: make those longer. Run it again after a change to one of the files.

The server writes each request, the passkey that approved it and how the command ended to its own journal: `journalctl -t deploybot-relay`.

`/var/lib/deploybot-own-server/used` lists the requests that were run. The removal block leaves it there, so that none can run a second time after another setup.

## Stop it at once

Stop the server and disable the key in Google Cloud. Neither needs Deploybot.

## Tests

`go test ./relay/...` runs the relay against an SSH server inside the test. The tests in `relay/realhost_test.go` and `relay/terminal_real_test.go` need a real host, so they are behind a build tag. Run them after a change to the scripts or to how a session logs in, runs a command or ends:

```bash
docker run -d --name relay-host --privileged --cgroupns=host -v /sys/fs/cgroup:/sys/fs/cgroup:rw <a Debian image with systemd, openssh-server, sudo and procps>
DEPLOYBOT_TEST_RELAY_HOST=relay-host go test -count=1 -tags realhost -run TestReal ./relay
```

They check the setup and removal blocks, which certificates the host takes, that a command arrives as it was written, that a terminal behaves as one, and that nothing of either runs a few seconds after its limit, the end of the session or a cut connection, and about half a minute after the network goes silent.

The tests of the part on Deploybot's own server are named `TestRealOwn` and need a Debian 13 image with bash and cron as well.
