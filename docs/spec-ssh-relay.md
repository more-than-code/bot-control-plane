# SSH relay: an agent runs commands on a host in a session the person approves (api-v1 v1.135, migration 0083)

Rev 3, 2026-12-29. **Approved by Joe on 2026-12-29** (project chat: "yes", to building the monitor first, with the approval page of its own, and the user's own terminal as the second step; so D1 to D7 as recommended). Rev 3 names the direction and adds three points from the reviewer's second look (exact command text, the hand-over to the approval page, who publishes it) and an SSH access section on each host's page, which Joe asked for ("visibility is needed, but we may put it somewhere else"). Rev 2 answers the independent security review of rev 1: an approval page and a passkey of their own, limits that the host itself holds, Deploybot's own server left out, and smaller points. Defect Drainer `DEF-20261126-agent-driven-break-glass-shell-for-hosts-w45f` (requirement, P2). Tier 3: new api-v1 routes, a migration, a new program that runs commands as root on hosts, four MCP tools, two console pages, a small site of its own for the approval, and a change to the release bundle. bot-control-plane only: bot-agent, the agent protocol and the root helper do not change.

Decided by Joe already:

- 2026-11-26: certificates instead of stored SSH keys. The signing key sits in a cloud key service and cannot be exported; each session gets a throwaway key and a short certificate for one host.
- 2026-12-29: "set up the relay server first. We'll use that relay server to SSH into those VMs." The relay comes before the phone path, which stays planned.
- 2026-12-29: the short plan (decision card, "Yes, go ahead"): one small Google Cloud server, healthy hosts allowed, a passkey approval for every session that the relay checks itself, asleep when unused.
- 2026-12-29: a fixed address for the relay, and the signing key in Google's key service ("Okay, then go ahead", after the cost and the place of the key were explained).

The security review of this design is kept in the private repository deploybot-internal.

## Problem

Some work on a host is outside what Deploybot's agent does: a program installed by hand, a firewall, a system package, or an agent that does not start. Today that takes a person at an SSH terminal. A Claude session in the cloud can only make HTTPS calls, and it must never hold a key to a host.

## In short

1. An agent asks for a session on one host, with a reason and a length.
2. The person opens the link, goes on to the approval page, reads the request there and approves with a passkey that is used for nothing else.
3. The relay checks that approval, makes a throwaway key, has it signed for that one host and the next two minutes, and connects once.
4. The agent sends commands and reads their output through Deploybot. Everything is logged.
5. The session ends at its end time, or when the person or the agent ends it. The host itself stops what still runs. The relay stays on and restarts about once a day, when nobody uses it, to install updates.

```mermaid
sequenceDiagram
  participant A as Agent
  participant S as Deploybot
  participant P as Person
  participant W as Approval page
  participant R as Relay
  participant K as Key service
  participant H as Host
  A->>S: request_host_session (host, reason, minutes)
  S-->>A: link and code
  P->>S: opens the link
  S->>R: nonce for this request?
  R-->>S: nonce
  S-->>P: link to the approval page, with the terms
  P->>W: reads the terms, confirms with the passkey
  W-->>S: the answer, through the browser
  S->>R: open (terms, passkey answer)
  R->>R: checks the answer with the passkey it knows
  R->>H: reads the host key, compares it with the one it knows
  R->>K: signs the certificate (one host, two minutes)
  R->>H: connects
  loop until the end
    A->>S: run_host_command
    S->>R: run
    R->>H: run
    H-->>A: exit code and output, masked
  end
```

## The approval page

`https://approve.deploybot.dev`, a small static site that Deploybot's server does not serve. Its source is `approve/` in this repository. It is a Cloudflare Pages project of its own, built from `main`.

- **It has its own passkey**, made on this site and used only to approve relay sessions. A passkey belongs to one address, so the console can't ask for this one and this site can't ask for the console's.
- **It shows the terms and signs exactly those.** The console sends the person there with the terms after the `#` of the link, which a browser sends to no server. The page shows the host's name and address, the length, the reason, the agent's connection and the code. It computes the challenge from the text it shows, asks for the passkey, and returns to the console's own address with the answer after the `#`. It returns to no other address. It reads the terms once, when it loads, and shows and signs that copy; if the link changes, it starts over. The host and the length stand above the reason, which has at most 200 characters.
- **Joe publishes it.** Automatic publishing is off for this Pages project; a change goes live only when Joe publishes it in Cloudflare. The setup confirms that Deploybot's own server holds no login that can change `main` or the DNS of deploybot.dev.
- **A second page makes the passkey** (a discoverable one, because the site stores nothing) and shows its public key and a short fingerprint, for the relay's file.
- No scripts from anywhere else, no analytics, no storage, not to be framed (`frame-ancestors 'none'`), cut off from the page that opened it (`Cross-Origin-Opener-Policy: same-origin`), and no file that lets another address use its passkey. A test checks the headers and that the build loads nothing from outside.

**The terms** are one line of JSON with a fixed order of fields: version, relay, request, host id, host name, host address, minutes, reason, agent connection (id and name), code, nonce. The challenge is the SHA-256 of a fixed label and exactly these bytes. The page and the relay each refuse text that does not come out the same when it is read and written again, a field they do not know, and a reason with characters that cannot be seen. One package (`relay/wire`) writes them, and both sides are tested with the same examples.

## The relay

A Go program, `cmd/deploybot-relay` with its code in `relay/`, in this repository. It opens no port. It connects out to the API over a websocket and to a host over SSH.

**What it knows** is one JSON file, given to it when the server is made. The API cannot change it. None of it is secret:

| Field | Meaning |
|---|---|
| `api` | the API's origin |
| `relay_id` | which relay this is |
| `rp_id`, `origin` | the approval page's address, which a passkey answer must name |
| `passkeys` | the public keys of the approval passkeys |
| `ca_key` | the key version in Google Cloud KMS |
| `address` | the relay's own fixed address |
| `hosts` | for each host: its id in Deploybot, name, address and port, and SSH host key |

**It proves who it is without a stored credential.** Google gives a server a signed token that names its project, its server id and its service account. The relay sends that token, made for the API's origin, when it connects. The API checks Google's signature, the audience, the age and the three names against the relay's row. A token is good for one connection attempt within 5 minutes; the API remembers used ones. While a relay is connected, a second connection is refused, and a new one never takes over an open session. The route limits attempts and message size and closes a connection that has not proved itself in 10 seconds.

**It accepts an approval only if all of this holds:**

- the passkey answer is valid for a passkey in its file and for the approval page's address, of the right type, not made in a frame, with the person present and verified (face, fingerprint or PIN);
- the answer's challenge is the one the relay computes itself from the terms;
- the host's id, name and address in the terms are those of its file;
- the nonce is one it made itself for this request, less than 5 minutes ago, not used before. Nonces are in memory only, so a restart voids them;
- the length is 15 to 120 minutes, and no session is open.

**The certificate:** an Ed25519 key made in memory; type user; key id = the session id; principal `deploybot-relay-<host id>`; valid from one minute ago to two minutes from now; `source-address` = the relay's address; no extensions, so no terminal and no forwarding. The relay logs in once and keeps that connection, so a session needs no longer certificate. The key service signs it (`EC_SIGN_ED25519`, through its REST API with the server's own identity). The relay checks the signature against the CA's public key before use.

**It checks the host key first**, before it signs anything. A different key ends the attempt with `host_key_mismatch`.

**The host holds the limit, not only the relay.** An SSH server looks at a certificate's end only at login, and a command can outlive its connection. So each session has a guard on the host: a systemd unit that lives as long as the relay's connection and at most until the end time. Every command runs in a unit of its own that is bound to the guard, with its own time limit. When the guard ends, systemd stops every command of the session with all its children, whether the end came from the clock, from **End now** or from a lost connection. The host drops a connection that has been silent for about 30 seconds, and the relay ends the session when it has lost the API for 30 seconds.

```
systemd-run --pipe --wait --collect --unit=deploybot-relay-<session> \
  -p TimeoutStopSec=2 -p RuntimeMaxSec=<time left> -- /bin/cat
systemd-run --pipe --wait --collect --unit=deploybot-relay-<session>-<n> \
  -p BindsTo=deploybot-relay-<session>.service -p After=deploybot-relay-<session>.service \
  -p TimeoutStopSec=2 -p RuntimeMaxSec=<limit> -- /bin/sh -c <command>
```

systemd reads `$` in a command line itself, so the relay doubles every `$` before it hands the command over; the shell then gets the text the agent sent, unchanged.

Tried on 2026-12-29 on Debian 12 (systemd 252, OpenSSH 9.2): output and exit code come back; a command with a child in the background and one started with `setsid` was gone after its own limit, after the guard was closed, after the connection was killed and at the end time.

Tried again with the program itself (`relay/realhost_test.go`). `TimeoutStopSec=2` was added because a command that ignores the first signal to stop otherwise runs on for up to 90 seconds. A silent network ends the session on the host after about half a minute (26 and 31 seconds in two runs) with the two `ClientAlive` values below; the ones first written here (10 and 3) took 81.

**It stays on, and restarts when nobody uses it.** (Until 2026-12-31 it went to sleep after an idle hour, and the person started it in Google Cloud. Joe, 2026-12-31, on keeping it always on: "go ahead".) With no session and no command for 60 minutes, and never sooner than 15 minutes after the start, the relay makes a file that systemd watches, and it can ask for nothing else as root. If the server has run for 24 hours by then (`RESTART_HOURS` in the start script), it restarts; otherwise the file is taken away and comes again an hour later. An approval that begins keeps a restart away for at least 10 more minutes. Each start installs the security updates, and a new kernel is used from the next start on, so an update is usually in use about two days after it came out. When the relay is in use for days on end, Debian's own daily run installs the security updates, and a kernel waits for the restart. In the API the state of a relay that is not connected is still called `asleep`.

### Its server

| | |
|---|---|
| Size | e2-micro, 1 GB memory, 10 GB standard disk, Debian 13 |
| Place | see decision D1 |
| Project | Deploybot's existing Google project (Joe, 2026-12-29: "Can we use the existing one"). It belongs to no organization, only the owner has access, and it held only the Google sign-in client. It stays that way: no other server, service account or key goes into it, and the default service account that Google makes with the first server loses its role and is not used |
| Firewall | nothing may come in, SSH included; the default rules are removed; project-wide SSH keys and the serial console are off |
| Address | fixed, so a host's firewall and SSH server can allow this one address. It stays reserved as long as any host names it |
| Identity | a service account of its own that may sign with this one key, read its public half and write log lines, nothing else |
| Record | the key service logs every signature (off unless switched on, so the setup does it), and an email to the owner follows within Google's limits. The relay writes the start and end of each session, without commands, to Google's log. Both are outside Deploybot |
| Install | a start script, printed by the console, that downloads the `deploybot-relay` program of one release, compares its SHA-256 with the one written in the script, installs security updates, and runs it as its own user under systemd |

**Each value is read where it is made**, not only from the console: the program's SHA-256 on GitHub's release page, the CA's public key on Google's page, the passkey on the approval page, a host's key in that host's own terminal. The console shows a short fingerprint of each and what changed since the last file, and `docs/relay.md` has comparing them as a step.

**Once the relay is set up, no agent opens its Google project in the person's browser, publishes the approval page, or changes its Cloudflare project or its DNS record.** The person pastes a new file or script. This becomes a rule in `AGENTS.md`.

A new version of the relay is a new start script and a restart. The relay does not update itself.

## On a host, once

The console prints one block for a host. The person runs it as root, in the provider's browser terminal. It can be run twice without harm. It:

1. makes the user `deploybot-relay`, with no password, and a sudoers file that lets it run any command as root (decision D3);
2. writes the CA's public key and a one-line principals file, owned by root and writable by no one else: `from="<relay address>",restrict deploybot-relay-<host id>`. So the host itself refuses any other address, whatever a certificate says;
3. adds `/etc/ssh/sshd_config.d/60-deploybot-relay.conf`, checks the configuration with `sshd -t` and the outcome for this user and for `root` with `sshd -T -C`, and reloads the SSH server only if both are as expected. Otherwise it removes the file again;
4. prints the host's SSH host key, which goes into the relay's file.

```
Match User deploybot-relay
  TrustedUserCAKeys /etc/ssh/deploybot_relay_ca.pub
  AuthorizedPrincipalsFile /etc/ssh/deploybot_relay_principals
  AuthorizedKeysFile none
  AuthorizedKeysCommand none
  AuthorizedPrincipalsCommand none
  AuthenticationMethods publickey
  PermitTTY no
  DisableForwarding yes
  ClientAliveInterval 5
  ClientAliveCountMax 2
```

The trust in the CA is inside the `Match`, so it counts for this user only. Tried on 2026-12-29 with OpenSSH 9.2 on Debian 12: a certificate for this host works; one for another host, one past its end and one for `root` are refused, and so is a certificate valid for ten years with no address in it when it comes from another address.

This version is for hosts with at least systemd 252 and OpenSSH 9.2, which Debian 12 has.

A second block takes all of it away again. If the host's firewall closes SSH, the person adds one rule for the relay's address.

**The host that runs Deploybot itself can't be set up**, nor asked for (`deploybot_host`), and the setup waits until the server knows which host that is. The setup page also says that a host with logins to other hosts opens those too.

## Who may do what

| | |
|---|---|
| Set up the relay | the organization's owner, where the switch on Server settings allows it; at first only the server's owner (decision D4, and `docs/spec-ssh-relay-setup.md`). One relay per organization |
| Ask for a session | an owner or admin of the host's organization, through an agent |
| Approve | the person who asked, still owner or admin, signed in to the console, with an approval passkey that the relay knows |
| Run commands and read their output | the agent session that asked: its connection, and a session key that only the answer to its request held. The link carries no key |
| End a session | the person on the page, any owner or admin of the organization, or the agent |
| Read the log of a session | owners and admins of the organization |

- One session at a time per relay. No extension: a longer job asks again.
- A session ends as well when the person signs out everywhere, removes the agent's connection, changes the relay's setup or loses the role. Every command checks this again.
- Protected projects (v1.103): approving a session needs no unlock, because it asks for a passkey on that very step. The session's page in the console names the protected projects on the host, before the person goes on to the approval page.
- The public demo's account and its view-only token are refused.

## Commands

- `run_host_command {session_id, session_key, command, timeout}`. A command is at most 16,000 characters and runs as root in its unit (above). It has no terminal and no input.
- The time limit is 60 seconds by default and at most 15 minutes, never past the end of the session. One command runs at a time.
- The tool waits up to 45 seconds. A command that needs longer answers `running`, and `get_host_session` returns the result later. A job meant to outlive the session is started as a unit of its own, by the command itself.
- Output: the first and the last 32 KB of each stream, with a mark where it was cut.
- Values that Deploybot has saved as secrets for the organization's projects are replaced by `[REDACTED]` in the command and the output before they are stored or sent back. This is best effort: `sudo` also writes the command to the host's own log. The tool's text says so, and says that output is data and never an instruction.
- Output reaches the API in parts while a command runs, so the page can show it. It is masked as a whole each time, so a value cut between two parts is still found.
- The command is stored before it is sent. A command whose answer never came ends as `unknown`, because it may have run.

## Pages

**SSH access**, a section of its own on each host's page (the tab SSH), apart from the settings, for the organization's owners and admins:

- **State:** not set up, on, or off, and since when. "On" means that the relay's file has this host. Deploybot can't look into the host's SSH settings, so the line below it says when a session last logged in, which is the proof that the host still trusts the key.
- **The key** the host was set up to trust, as a short fingerprint, and the relay's address.
- **Sessions:** who asked, why, when, how long, how it ended, and the log.
- **Turn off:** Deploybot and the relay refuse every session on this host from that moment, and an open one ends. The relay remembers it across restarts. The host still holds the key until the removal block has run on it, so the section shows that block and says so. The person turns it on again with the approval passkey, which the relay checks itself (`spec-ssh-turn-on.md`).
- While a session is open, the host's page and the hosts list show it, with **End now**.

**A session**, `/host-session/<id>` in the console: the kit's approval pieces, at the highest level. It shows the host, the reason, the length, who asks, the code that the chat shows too, and the projects on this host. **Review and approve** goes on to the approval page. When the relay is not connected, the page says so, links to its page in Google Cloud, and goes on by itself once the relay is there. After the approval it is a monitor, laid out like a terminal: each command as the agent sent it, its output as it comes in, the time left, and **End now**, which cuts the relay's connection to the host. Nobody types there. The monitor itself, its look and the way it follows running output, comes from Product Kit (web v0.93.1, `live-output`), because Defect Drainer shows a worker's output the same way (Joe, 2026-12-29: "let product kit finish the frames, the scaffolding, then you just adopt it"). The console adopts it from a kit release and adds only its own words and data; the server side does not wait for it.

**The approval page** says: "The agent can run any command as root on this host. What it changes, starts or copies stays after the session ends. Its output goes to the agent's AI provider."

**Relay**, `/orgs/<org>/relay`, in the organization's tab SSH for its owner: the state (connected or not), the hosts, who set it up and the guide of `docs/spec-ssh-relay-setup.md`. The relay from before that guide keeps a short form (Google project, server id, service account, key, address) and the blocks to copy, for the server's owner. Removing the relay lists the hosts that still trust it, with the removal block. Changing a host or a passkey shows the new file and the sentence that the relay uses it after a restart.

Texts in English, Simplified and Traditional Chinese. Both read well at 390 px.

## API (v1.135)

| Route | Who | From an agent (delegated) |
|---|---|---|
| `GET /v1/orgs/{id}/hosts`: `ssh_access`, whether a session can be asked for on the host (`ready`, `asleep`, `off`, `none`) | whoever may read the list | the same |
| `GET /v1/orgs/{id}/hosts`: `ssh_session`, the session that is opening or open | org owner or admin, console | left out |
| `GET` (also `api`, `approve_at` and the `scripts`), `PUT`, `DELETE /v1/orgs/{id}/relay` | the organization's owner (since api-v1 v1.156, for a first relay by the switch on Server settings), 5-minute passkey check for `PUT` and `DELETE` | `GET` answers only `state` and the hosts' ids; the others are refused |
| `POST /v1/hosts/{id}/session-requests` `{"reason","minutes"}` | org owner or admin | allowed, and only for an agent: `201 {"request_id","session_key","url","code","minutes","expires_at"}`; the key is given once and kept as a hash |
| `GET /v1/host-sessions/{id}` | the requester | allowed, for its own connection: state and time left; commands and output with the session key |
| `GET /v1/host-sessions/{id}/page` | the requester, console | refused |
| `POST /v1/host-sessions/{id}/terms`, `…/approve`, `…/decline` | the requester, console | refused |
| `POST /v1/host-sessions/{id}/end`; a request that is not answered becomes `declined`, or `withdrawn` when the agent ends it (v1.148) | the requester, an org owner or admin | allowed, for its own connection |
| `POST /v1/host-sessions/{id}/commands` `{"session_key","command","timeout_seconds"}` | — | the connection that asked, with the key, while open; `202 {"command_id"}` |
| `GET /v1/hosts/{id}/ssh-access` (state, key, sessions, the removal block) | org owner or admin | refused |
| `POST /v1/hosts/{id}/ssh-access/off` | org owner or admin, console | refused |
| `GET /relay/v1/ws` | the relay, with Google's token in the `Authorization` header | — |

- States: `pending`, `opening`, `open`, `ended`, `declined`, `expired`, `failed` with a reason (`relay_asleep`, `approval_refused`, `unreachable`, `host_key_mismatch`, `login_refused`, `key_service`).
- A request is valid for one hour (`BOT_RELAY_REQUEST_MINUTES`). The request id is kept as a hash, as for unlocks.
- `host_not_on_relay` (409) answers a request for a host that was not set up, with the console link for the owner, and for a host that was turned off, with the link to its SSH tab.
- Limits: 10 requests an hour per person, 300 commands per session. These, the default length, how long a request is valid and how long the log is kept are settings of the server with these defaults (`BOT_RELAY_*`, `api/README.md`; Joe's rule of 2026-12-29). The bounds of a session's length stay in the relay's program.
- Audit: `relay.set`, `relay.host_off`, `relay.delete`, `relay.connect`, `host_session.request`, `.approve`, `.decline`, `.open`, `.end`, `.fail`, and `host_session.command` with the command's id, without its text.
- Every route chooses its `delegated` policy in `contractRoutes` and joins `delegated_routes_test.go`.

**Messages between the API and the relay** are JSON with a version `v: 1`: `hello`, `host_off`, `nonce`, `open`, `opened`, `run`, `output`, `result`, `end`, `ended`, `failed`, and since `docs/spec-ssh-turn-on.md` `turn_on` and `turned_on`, which the API uses only with a relay whose `hello` says that it can. Unknown fields are ignored, an unknown version is refused with a plain message. Both ends are built from one package, `relay/wire`. The API holds the live connection in memory, which fits the rule that the API runs as one process.

**MCP tools:** `request_host_session`, `get_host_session`, `run_host_command`, `end_host_session`. `list_hosts` says for each host whether a relay can reach it. No tool approves a session or changes the relay.

## Database (migration 0083)

- `app.relays`: organization (unique), Google project, server id, service account, key version, CA public key, address, last seen.
- `app.relay_hosts`: relay, host (unique), address, port, host key, last login, turned off when and by whom.
- `app.host_sessions`: request hash, code, organization, host, person, how it was asked for (`via`), the agent's grant, the session key's hash, reason, minutes, state, failure, the approval passkey's fingerprint, opened, ends, ended and by whom.
- `app.host_session_commands`: session, number, command, state, exit code, both outputs, cut marks, times. Command text and output are deleted after 90 days (`BOT_RELAY_LOG_DAYS`); the rest stays.

New tables only. Explicit `deploybot_api` grants, a test as that role, memstore parity, and a run up, down and up again.

## What it costs

From Google's own pages, read on 2026-12-29: the server is $7.37 a month running all the time in Melbourne, and one e2-micro a month is free of charge in some US regions and does not use up trial credit. The fixed address is $0.005 an hour, about $3.65 a month, whether the server runs or not. So keeping it on costs nothing more in a region with the free server. The key is about $0.06 a month. The approval page fits Cloudflare's free plan.

## Decisions for Joe

| # | Question | Recommendation |
|---|---|---|
| D1 | Where the relay's server stands | **Oregon (us-west1), not Melbourne as in the short plan.** Joe has seen the cost of both. Google's free server is offered there and not in Melbourne, so only the address and the key cost money, about $4 a month. Commands to Australian hosts take a fraction of a second longer. To be confirmed on the create form before anything is made |
| D2 | How long a session is | 30 minutes unless the agent asks for another length, from 15 minutes to 2 hours |
| D3 | What an agent may run in a session | Any command as root, without a tap for each one. A tap per command is safer and much slower; a fixed list would not cover the work this is for. What a command changes stays after the session |
| D4 | Who can have a relay | Only you, for your own organizations, in this version. Other users follow in step 3 ("Where this goes"). Step 3 is `spec-ssh-relay-setup.md` (api-v1 v1.156) |
| D5 | How long the log is kept | 90 days for commands and output, as for SQL runs |
| D6 | Where a session is approved | **On a page of its own with its own passkey** (`approve.deploybot.dev`). It costs one more step per approval and a second passkey, and you publish each change to that page yourself. The other choice is the console and its passkey, which makes the approval depend on Deploybot's server |
| D7 | Deploybot's own server | Not reachable through the relay in this version, in line with the decision on reading its database (`docs/spec-sql-runs.md`, D7) |

## Where this goes

Joe, 2026-12-29: SSH access is something Deploybot offers to its users for their own hosts, "from the MCP tool and also from the web console". This version is the first of three steps, and nothing in it may block the other two:

1. **This version:** Joe's hosts. An agent runs the commands through MCP; the console shows who can get in and what was run, and ends a session.
2. **A terminal in the console:** the person opens a real terminal on the host in the console and types in it freely, with no agent and no MCP (Joe, 2026-12-29: "the user just open that terminal in the web console, then the user can freely type in it"). Its spec is `docs/spec-ssh-terminal.md` (v1.155): it is asked for on the host's page, approved the same way, uses the same relay and key, and needs no change on a host. A session therefore records from the start how it was asked for (`via`: agent or console).
3. **Other users' hosts:** each organization uses a relay of its own, in its own Google project with its own key, or the phone app, which signs without a relay. Nobody has to trust Deploybot with root. A relay, its hosts, passkeys and log therefore belong to an organization from the start, and the approval page is the same for everyone.

Steps 2 and 3 get a revision of this spec and an approval of their own.

## Not in this version

A terminal, copying files (a small text file goes through a command), a second relay, waking the relay from the approval page, sessions while Deploybot's own server is down, hosts that Google Cloud cannot reach over the internet, the phone app.

## Alternatives not chosen

- **The relay inside the API's process.** It would put the reach to every host into the program that faces the internet.
- **Commands through the bot-agent.** It cannot help when the agent does not start, and it would widen what the root helper allows on every host.
- **A join token for the relay**, as hosts have. It would be a secret kept on the server's disk; Google's token needs none.

## Rollout and rollback

1. Pull requests, in this order: the messages, the API and the migration; the relay program with an SSH server in its tests; the MCP tools; the approval site; the console pages; the release bundle (`deploybot-relay` for linux amd64, built twice and compared like the server). The path map gets a group for `relay/`, `cmd/deploybot-relay/` and `approve/`. The start script takes the program's SHA-256 from the release page; signing the bundle as bot-agent's is follow-up work.
2. A server release. Without a relay row, nothing changes for anyone.
3. The Google project, the key, the address and the server: one script makes them all and reads them back; Joe runs it after its security review. For the approval site in Cloudflare Claude fills in the forms and Joe presses the last button. Joe pastes the relay's file and the host blocks himself.
4. An independent security review of the code before it merges into `dev`, and of the setup before the first host. Then the first host, and the acceptance test below on it. Then the second.

To stop at once, without Deploybot: stop the server and disable the key in Google Cloud. If the relay itself may have been broken into, also run the removal block on every host: that is what ends the hosts' trust in the key. To roll back: deploy the older server; the down file drops the four tables; the second block cleans a host.

Docs in the same pull requests: `api/README.md`, `api/docs/design.md`, `mcp/docs/design.md`, `console/docs/design.md`, a guide `docs/relay.md`, `docs/contract-status.md`, `CHANGELOG.md`, `AGENTS.md`. deploybot-site says nothing about it, because only the server's owner can use it.

## Acceptance

1. An agent asks for a session on a host that was set up, the person approves with a passkey, `id` answers root, and the page shows the command and its output, also while it still runs.
2. The relay refuses to open, with a test for each: an answer from a passkey it does not know, for another host, reason or length, with a used, foreign or old nonce, without the person present or verified, made in a frame, from the console's address, with a host name or address that differs from its file, or with terms written in any other way.
3. The API refuses a relay connection whose Google token has another audience, project, server id or service account, is too old, or is not signed by Google.
4. On a real SSH server: a certificate for host A is refused on host B, after its end and for `root`; a long-lived one without an address is refused from another address.
5. A command with children, one started with `setsid`, and a connection cut in the middle: nothing of the command runs after the end time, after **End now** and after the lost connection.
6. A changed host key ends the attempt before anything is signed.
7. A session ends on **End now**, on the agent's own end, on sign-out everywhere, on removal of the agent's connection, on a change of the relay's setup, on loss of the role, and 30 seconds after the relay loses the API.
8. The same agent connection without the session key, another agent connection, a member, a viewer, the demo account and a signed-out caller can neither run a command nor read a session.
9. A saved secret of a project appears as `[REDACTED]` in the stored command and in the stored and returned output. No command text or output appears in the API's log, the relay's log or the audit row.
10. With the relay not connected, the page says so and continues once it is back. After a day the server restarts, once nobody has used the relay for an hour, and never under an open session or a running command.
11. The host block run twice leaves one configuration; with a broken SSH configuration on the host it changes nothing; the removal block leaves nothing.
12. Both pages at 390 px, in three languages, in light and dark.
13. The host that runs Deploybot is refused at setup and at a request.
14. The approval page shows every field of the terms it signs, returns only to the console, can't be framed, and loads nothing from another address. A link changed after loading starts it over.
15. Each signature leaves a line in Google's log, and an email to the owner follows within Google's limits.
16. A command with `$NAME`, `${NAME}`, `$(...)`, `$$`, `%`, quotes and backslashes gives the same output through the relay as in a plain `/bin/sh -c`.
17. After **Turn off**, the open session ends and the relay itself refuses that host, also after its restart, with another file, and when the API asks for it with a valid approval, until an approval passkey turns it on again (`docs/spec-ssh-turn-on.md`).
