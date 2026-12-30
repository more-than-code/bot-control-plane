# SSH into Deploybot's own server, one passkey for each command (api-v1 v1.145, migration 0087)

Rev 1, 2026-12-30. **Waits for an independent security review and Joe's approval.** Defect Drainer `DEF-20261230-run-commands-on-deploybot-s-own-server-o-3u5h` (requirement, P2). Tier 3: root commands on the server that runs Deploybot, a new kind of approval, a new program on that server, a migration, MCP tools. It changes decision D7 of `docs/spec-ssh-relay.md` ("Deploybot's own server: not reachable"). It is built after `docs/spec-keys-in-kms.md` is live.

Joe, 2026-12-30: "Why can't we using the relay server to SSH into [Deploybot's] VM? … for security reason … we can have each command run using the passkey."

## In short

1. An agent asks to run **one command** and says why. Nothing runs yet.
2. Joe opens the link and reads the exact command on the approval page, `approve.deploybot.dev`. The passkey signs that text.
3. **The server itself checks Joe's passkey** before it runs anything. The relay only carries the message.
4. The output has every password from the settings files taken out on the server. Then it goes to Joe, **not to the agent**.
5. Joe reads it and either sends it to the agent or deletes it.

```mermaid
sequenceDiagram
  participant A as Agent
  participant D as Deploybot
  participant P as Joe
  participant W as Approval page
  participant R as Relay
  participant H as Deploybot's server, as root
  A->>D: one command, with a reason
  D-->>A: link and code
  P->>W: reads the command, uses the passkey
  W-->>R: signed command, passed on by Deploybot
  R->>H: logs in, hands it over
  H->>H: checks the passkey itself, runs it once
  H-->>D: output, passwords taken out
  D-->>P: shows the output
  P->>D: send to the agent, or delete
  D-->>A: output, only if sent
```

## How it differs from a session on another host

| | Another host | Deploybot's own server |
|---|---|---|
| One approval covers | 15 minutes to 2 hours of any commands | one command, once |
| Who checks the passkey | the relay | the relay **and the server itself** |
| What the relay's login may do there | any command as root | hand over an approved command, nothing else |
| Output | goes to the agent as it comes | goes to Joe first |
| Internet for the command | yes | no, unless the command asks for it and the page says so |

There is no open session, so there is no time in which someone else could send a command into one.

## The approval

The terms are a second version of the relay's terms (`relay/wire`), with a label of their own, so an approval of one kind can never count as the other. Fields: version, relay, request, host id, host name, address, reason, agent connection, code, nonce, **the command, its time limit, whether it may use the internet, and the time the approval ends** (at most 10 minutes after it was asked for).

The page shows, from the text that it signs:

- the command in full, in a fixed-width font with line numbers. The button comes after its last line, so a long command can't hide its end;
- "It runs as root on the server that runs Deploybot itself";
- the time limit, and the internet as a row of its own;
- the agent's reason, marked as what the agent says.

**A command** has at most 2,000 characters, on one or several lines. Only visible ASCII, line breaks and tabs are taken, so nothing in it can look like something else. The length and the 10 minutes above are part of the terms' format, as the bounds of a session are, and are the same in the page, the relay and the server. Several steps can be one short script, which is one approval.

The page also points out what deserves a second look: a command that downloads something and runs it, decodes text and runs it, starts a container with access to the host's files, or changes users, SSH or this very check. This helps the reader; it stops nothing.

## On the server

A person runs one block as root, once. It is the relay's host block with three differences:

- It puts the program `deploybot-relay` of one release on the server, after comparing its SHA-256, and a file owned by root with the approval passkeys' public keys, the approval page's address, this host's id and the list of settings files.
- The relay's user may run exactly one thing as root: `deploybot-relay run-approved`, with no arguments. The SSH server starts only that (`ForceCommand`).
- Lightsail's firewall lets in the relay's address on the SSH port, and Lightsail's own terminal as today.

`run-approved` reads the terms and the passkey's answer and refuses unless all of this holds:

- the answer is from a passkey in its file, for the approval page's address, with the person present and verified, and signs exactly these terms;
- the terms are of this version and name this host;
- the approval has not ended, and ends at most 10 minutes from now;
- the request was never run before. It writes the request's id down before it starts the command, so a power cut can lose a run and never repeat one.

It then runs the command in a systemd unit of its own with the time limit (60 seconds unless asked for more, at most 15 minutes) and ends everything the command started when the limit or the connection ends. Unless the terms allow the internet, the unit may talk only to the server itself (`IPAddressDeny=any`, `IPAddressAllow=localhost`). Joe's reading remains the real check: a command that asks Docker to start something is not held by that rule.

**Taking the passwords out.** Before any output leaves the server, `run-approved` replaces every value from the settings files on its list, those of Deploybot and of the other products on this server, by `[HIDDEN]`: as it is, and in base64, URL and JSON form. Values shorter than 8 characters and plain words such as `on` are left, or the output could not be read. Deploybot then masks the saved secrets that it knows, as in every session. A command can always write a value in another way, such as backwards, so this stops accidents. What stops the rest is that Joe sees the output first, and that after the keys' change-over the settings file holds locked text.

## The output

- The command and its output are stored locked, like every secret (`docs/spec-keys-in-kms.md`), the first and last 32 KB of each stream.
- The agent sees the state, the exit code and how long the output is, and that it waits for Joe.
- On the command's page Joe presses **Send to agent**, which asks for the console's passkey for this one output, or **Delete**. The passkey is needed because an agent can work in a browser that is signed in, and can't use a passkey.
- An output that nobody decided on is deleted after a day (`BOT_RELAY_HELD_HOURS`, 24). One that was sent is kept as long as the outputs of sessions (`BOT_RELAY_LOG_DAYS`).
- Joe can't edit an output in this version: it is sent whole or deleted, and the agent is told which.

## API (v1.145)

| Route | Who | From an agent |
|---|---|---|
| `POST /v1/hosts/{id}/command-requests` `{"reason","command","timeout_seconds","network"}` | owner of the server and of the organization | allowed, and only for an agent: `201 {"request_id","session_key","url","code","expires_at"}` |
| `GET /v1/host-commands/{id}` | the requester | allowed with the session key; output only after it was sent |
| `GET …/page`, `POST …/terms`, `…/approve`, `…/decline` | the requester, console | refused |
| `POST …/send`, `…/delete` | the requester, console; `send` with a passkey for this output | refused |

- States: `pending`, `running`, `held`, `sent`, `deleted`, `declined`, `expired`, `failed` with a reason, `unknown` when the answer never came, because the command may have run.
- `request_host_session` for this host stays refused (`deploybot_host`); its text now names `request_host_command`. That tool is refused for every other host, which has sessions.
- One command at a time. Requests count in the limit that session requests have (`BOT_RELAY_PERSON_HOUR_REQUESTS`).
- Audit: `host_command.request`, `.approve`, `.decline`, `.run`, `.send`, `.delete`, with ids and never the command's text. The relay writes start and end to its own log, outside Deploybot.
- **MCP tools:** `request_host_command`, `get_host_command`. Their text says to prefer Deploybot's own tools, to ask for small commands and never to ask for passwords.
- **Migration 0087:** `app.host_commands` (request hash, code, host, person, agent connection, session key hash, reason, locked command and output, limits, state, exit code, times). A new table only.
- **The relay's file** names this host with `"only": "command"`. The relay then refuses a session there, whatever Deploybot asks.

## When it does not work

- **Deploybot is down:** neither the request nor the page exists. Lightsail's terminal in the browser stays the way in, and nothing in this design touches it.
- **The command restarts Deploybot:** the connection ends, so the command is stopped and its state is `unknown`. Restarts go through Deploybot's own deploy, as today.
- **To stop all of it:** take the firewall rule away in Lightsail, or run the removal block. Neither needs Deploybot.

The cases that stay accepted, and what limits them, are in deploybot-internal, `security/keys-and-own-server.md`, for the review and for Joe.

## Decisions for Joe

| # | Question | Recommendation |
|---|---|---|
| S1 | What one passkey covers | **One command**, which may be a short script. No sessions on this server |
| S2 | Who sees the output first | **You, always.** It costs a second passkey when you send it on. An option to send it straight away can come later, if real use asks for it |
| S3 | Internet for a command | **Off unless the command asks**, shown on the page |
| S4 | When | **After the keys have moved to AWS KMS** and the settings file is locked |

## Build order

1. `relay/wire`: the second version of the terms, with shared examples for the page, the relay and the server.
2. `run-approved` and the host block. **First try on Debian 13:** the network rule, `ForceCommand` with `sudo`, and that nothing outlives its limit. None of this has been tried yet; if the network rule does not hold there, the spec comes back to Joe.
3. API, migration, tools and pages. The output panel is Product Kit's `live-output`.
4. The approval page, which Joe publishes.
5. An independent security review of each part, and of the finished setup before the first command.

Docs in the same pull requests: `docs/relay.md`, `docs/ssh-access-security.md`, `api/README.md`, `api/docs/design.md`, `mcp/docs/design.md`, `console/docs/design.md`, `docs/contract-status.md`, `CHANGELOG.md`.

**Way back:** the removal block on the server and the older release; the migration's way down drops the one table.

## Acceptance

1. An approved command runs once as root; the agent gets its output only after Joe sent it.
2. `run-approved` refuses, with a test for each: a changed letter in any field, a passkey it does not know, an answer from the console's address, a person not verified, an ended approval, one that ends too far ahead, a request used before (also after a restart), terms for another host, and an approval of a session.
3. With the relay's own login and no approval, nothing on the server runs as root, and no shell opens.
4. A command that leaves children behind, uses `setsid` or ignores the first stop: nothing runs after the limit or a cut connection.
5. A command without internet can't reach an outside address, by name or by number; with it, it can.
6. Printing each settings file, `docker inspect` of each container and the environment of each process shows no value of those files, also in base64, URL and JSON form, and also when a value is cut between two parts of the output.
7. The agent's answer holds no output before `send`, after `delete` and after a day. `send` without the passkey for this output is refused.
8. The page shows the whole command that it signs, at 390 px, in three languages, light and dark, and refuses hidden or non-ASCII characters.
9. The relay refuses a session on this host although Deploybot asks for it with a valid approval.
10. Lightsail's terminal works before, during and after, and after the removal block.
