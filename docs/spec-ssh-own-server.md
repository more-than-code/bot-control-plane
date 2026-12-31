# SSH into Deploybot's own server, one passkey for each command (api-v1 v1.145, migration 0087)

Rev 2, 2026-12-30, with the changes from the independent security review. **Approved by Joe on 2026-12-30**, with the recommended decisions below. Defect Drainer `DEF-20261230-run-commands-on-deploybot-s-own-server-o-3u5h` (requirement, P2). Tier 3: root commands on the server that runs Deploybot, a new kind of approval, a new program on that server, a migration, MCP tools. It changes decision D7 of `docs/spec-ssh-relay.md` ("Deploybot's own server: not reachable"). It is built after `docs/spec-keys-in-kms.md` is live.

Joe, 2026-12-30: "Why can't we using the relay server to SSH into [Deploybot's] VM? … for security reason … we can have each command run using the passkey."

## In short

1. An agent asks to run **one command** and says why. Nothing runs yet.
2. Joe opens the link and reads the exact command on the approval page, `approve.deploybot.dev`. The passkey signs that text.
3. **The server itself checks Joe's passkey** before it runs anything. The relay only carries the message.
4. The output has every password from the settings files taken out on the server. Then it goes to Joe, **not to the agent**, which only learns that it waits for Joe.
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
| Output and exit code | go to the agent as they come | go to Joe first |
| Internet for the command | yes | off, unless the command asks for it and the page says so. A guard against accidents, not a barrier |

There is no open session, so there is no time in which someone else could send a command into one.

## The approval

The terms are a second version of the relay's terms (`relay/wire`), with a label of their own, so an approval of one kind can never count as the other. Fields: version, relay, request, host id, host name, address, reason, agent connection, code, nonce, **the command, its time limit, whether it may use the internet, and the time the approval ends** (at most 10 minutes after it was asked for).

The page shows, from the text that it signs:

- the command in full, in a fixed-width font with line numbers. The button comes after its last line, so a long command can't hide its end;
- "It runs as root on the server that runs Deploybot itself. One command can change everything on it, this check included";
- the time limit, and the internet as a row of its own: "No internet for this command, unless it starts something else", or "May use the internet";
- the agent's reason, marked as what the agent says.

**A command** has at most 2,000 characters, on one or several lines. Only visible ASCII, line breaks and tabs are taken, so nothing in it can look like something else. The length and the 10 minutes above are part of the terms' format, as the bounds of a session are, and are the same in the page, the relay and the server. Several steps can be one short script, which is one approval.

The page also points out what deserves a second look: a command that downloads something and runs it, decodes text and runs it, starts a container with access to the host's files, or changes users, SSH or this very check. This helps the reader; it stops nothing.

**The page itself.** Everything here rests on the page showing what it signs. So before the first command:

- only Joe's own Cloudflare login can change the page's project, its address and the rules in front of it. This is proved by a change that every other login tries and is refused. If one Cloudflare account can't separate the rights that far, the page moves to an account and a domain of its own, with new passkeys;
- at each publishing the files that the page serves are compared with those of the reviewed commit.

## On the server

A person runs one block as root, once. It is the relay's host block with three differences:

- It puts the program `deploybot-relay` of one release on the server, after comparing its SHA-256, and a file owned by root with the approval passkeys' public keys, the approval page's address, this host's id and the list of settings files.
- The relay's user may run exactly one thing as root: `deploybot-relay run-approved`, with no arguments: the `sudo` rule names an empty argument list and passes no environment on. The program and its folder belong to root. The SSH server starts only that (`ForceCommand`), with `DisableForwarding yes` as in the relay's block and `PermitUserRC no`.
- Lightsail's firewall lets in the relay's address on the SSH port, and Lightsail's own terminal as today.

`run-approved` reads the terms and the passkey's answer and refuses unless all of this holds:

- the answer is from a passkey in its file, for the approval page's address, with the person present and verified, and signs exactly these terms;
- the terms are of this version and name this host;
- the approval has not ended, and ends at most 10 minutes from now;
- the request was never run before. It writes the request's id down before it starts the command, so a power cut can lose a run and never repeat one.

It then runs the command in a systemd unit of its own with the time limit (60 seconds unless asked for more, at most 15 minutes) and ends everything the command started when the limit or the connection ends. Unless the terms allow the internet, the unit may talk only to `127.0.0.1` and `::1` (`IPAddressDeny=any` with these two allowed), which small checks need. The server's own name lookup listens on another local address and is blocked with the rest. This stops accidents and nothing more: root can always have another service start something. Joe's reading remains the real check.

**Taking the passwords out.** Before any output leaves the server, `run-approved` replaces every value from the settings files on its list, those of Deploybot and of the other products on this server, by `[HIDDEN]`: as it is, in URL and JSON form, and in base64, in each of the three forms a value takes inside a longer base64 text. Values shorter than 8 characters and plain words such as `on` are left, or the output could not be read. Deploybot then masks the saved secrets that it knows, as in every session. A command can always write a value in another way, such as backwards, so this stops accidents. What stops the rest is that Joe sees the output first, and that after the keys' change-over the settings file holds locked text.

**Did the command change the protection?** `run-approved` compares a fixed list of files before and after the command: itself and its settings, the SSH server, `sudo`, users and their SSH keys, systemd units and cron. If one differs, the output page shows above everything else "This command changed how this server is protected", with the files' names. This catches the simple case. A command written to hide such a change can do so.

## The output

- The command and its output are stored locked, like every secret (`docs/spec-keys-in-kms.md`), the first and last 32 KB of each stream.
- From the approval until Joe decides, the agent sees only "waits for Joe": not whether the command has ended, its exit code or how long the output is. The exit code comes with the output when Joe sends it. After **Delete** the agent gets neither.
- **Joe sees exactly what the agent gets.** Deploybot first turns control, direction and invisible characters, and bytes that are no text, into visible marks, and stores that text. The page shows it whole, with the place where the middle was cut. The passkey for **Send** signs the hash of this text and the exit code, and only that text is sent.
- Beside **Send** the page says that an output can hold other people's data, such as email addresses, which would then go to an agent. A look into the database goes through SQL access with its read login (`request_sql_access`), not through a command here; the tool's text says so too.
- On the command's page Joe presses **Send to agent**, which asks for the console's passkey for this one output, or **Delete**. The passkey is needed because an agent can work in a browser that is signed in, and can't use a passkey.
- An output that nobody decided on is deleted after a day (`BOT_RELAY_HELD_HOURS`, 24). One that was sent is kept as long as the outputs of sessions (`BOT_RELAY_LOG_DAYS`).
- Joe can't edit an output in this version: it is sent whole or deleted, and the agent is told which.

## API (v1.145)

| Route | Who | From an agent |
|---|---|---|
| `POST /v1/hosts/{id}/command-requests` `{"reason","command","timeout_seconds","network"}` | owner of the server and of the organization | allowed, and only for an agent: `201 {"request_id","session_key","url","code","expires_at"}` |
| `GET /v1/host-commands/{id}` | the requester | allowed with the session key; exit code and output only after they were sent |
| `GET …/page`, `POST …/terms`, `…/approve`, `…/decline` | the requester, console | refused |
| `POST …/send`, `…/delete` | the requester, console; `send` with a passkey for this output | refused |

- States: `pending`, `running`, `held`, `sent`, `deleted`, `declined`, `expired`, `failed` with a reason, `unknown` when the answer never came, because the command may have run. An agent gets `waiting` in place of `running`, `held` and `unknown` until Joe has decided; `failed` is only for a command that never started.
- `request_host_session` for this host stays refused (`deploybot_host`); its text now names `request_host_command`. That tool is refused for every other host, which has sessions.
- One command at a time, until Joe has decided about its output: before that, a new request is refused, whether the command still runs or not. Requests count in the limit that session requests have (`BOT_RELAY_PERSON_HOUR_REQUESTS`).
- Audit: `host_command.request`, `.approve`, `.decline`, `.run`, `.send`, `.delete`, with ids and never the command's text. The relay writes start and end to its own log, outside Deploybot.
- **MCP tools:** `request_host_command`, `get_host_command`. Their text says to prefer Deploybot's own tools, to ask for small commands and never to ask for passwords.
- **Migration 0087:** `app.host_commands` (request hash, code, host, person, agent connection, session key hash, reason, locked command and output, limits, state, locked exit code, changed protection files, times). A new table only.
- **The relay's file** names this host with `"only": "command"`. The relay then refuses a session there, whatever Deploybot asks.

## When it does not work

- **Deploybot is down:** neither the request nor the page exists. Lightsail's terminal in the browser stays the way in, and nothing in this design touches it.
- **The command restarts Deploybot:** the connection ends, so the command is stopped and its state is `unknown`. Restarts go through Deploybot's own deploy, as today.
- **To stop all of it:** take the firewall rule away in Lightsail, or run the removal block. Neither needs Deploybot.

The cases that stay accepted, and what limits them, are in deploybot-internal, `security/keys-and-own-server.md`, for the review and for Joe.

## Decisions (Joe, 2026-12-30: as recommended)

| # | Question | Recommendation |
|---|---|---|
| S1 | What one passkey covers | **One command**, which may be a short script. No sessions on this server |
| S2 | Who sees the output first | **You, always.** It costs a second passkey when you send it on. An option to send it straight away can come later, if real use asks for it |
| S3 | Internet for a command | **Off unless the command asks**, shown on the page. It guards against accidents only |
| S4 | When | **After the keys have moved to AWS KMS**, the settings file is locked, and only your login can change the approval page |

## Build order

1. `relay/wire`: the second version of the terms, with shared examples for the page, the relay and the server.
2. `run-approved` and the host block. Tried on Debian 13 (systemd 257, OpenSSH 10.0) on 2026-12-31: the network rule holds, name lookups included, `ForceCommand` with `sudo` lets nothing else through, and nothing outlives its limit. The tests are `relay/own_server_real_test.go`. The block tries the network rule on the server itself and stops if it does not hold there.
3. API, migration, tools and pages. The output panel is Product Kit's `live-output`.
4. The approval page, which Joe publishes, and before it the rights described under "The page itself".
5. An independent security review of each part, and of the finished setup before the first command.

Docs in the same pull requests: `docs/relay.md`, `docs/ssh-access-security.md`, `api/README.md`, `api/docs/design.md`, `mcp/docs/design.md`, `console/docs/design.md`, `docs/contract-status.md`, `CHANGELOG.md`.

**Way back:** the removal block on the server and the older release; the migration's way down drops the one table.

## Acceptance

1. An approved command runs once as root; the agent gets its exit code and output only after Joe sent them.
2. `run-approved` refuses, with a test for each: a changed letter in any field, a passkey it does not know, an answer from the console's address, a person not verified, an ended approval, one that ends too far ahead, a request used before (also after a restart), terms for another host, and an approval of a session.
3. With the relay's own login and no approval, nothing on the server runs as root, and no shell opens; `run-approved` with an argument is refused, and so is a forward to `127.0.0.1:5432`.
4. A command that leaves children behind, uses `setsid` or ignores the first stop: nothing runs after the limit or a cut connection.
5. A command without internet can't itself reach an outside address, by name or by number, and gets no answer from a name lookup; with it, it can.
6. Printing each settings file, `docker inspect` of each container and the environment of each process shows no value of those files, also in URL and JSON form and in base64 at each of the three offsets, and also when a value is cut between two parts of the output.
7. The agent's answer holds no output, length, exit code or sign that the command ended before `send`, and no output or exit code after `delete` and after a day. `send` without the passkey for this output is refused.
8. The page shows the whole command that it signs, at 390 px, in three languages, light and dark, and refuses hidden or non-ASCII characters.
9. The relay refuses a session on this host although Deploybot asks for it with a valid approval.
10. Lightsail's terminal works before, during and after, and after the removal block.
11. A command that changes a file on the protection list: the page says so and names it.
12. An output with control, direction and invisible characters and with bytes that are no text: the page shows the marks, and the agent gets the same text, byte for byte. A changed byte, or a passkey made for another output, is refused.
13. Before the first command: a change to the approval page's project, address or rules with any login but Joe's is refused, and the served files equal the reviewed commit.
