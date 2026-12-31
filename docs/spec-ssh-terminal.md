# A terminal in the console that the person types in (api-v1 v1.155)

Rev 1, 2026-12-31. **Waits for Joe's approval; no code before it.** Defect Drainer `DEF-20261231-a-terminal-in-the-console-that-the-perso-tf58` (requirement, P2). Tier 3: api-v1 routes, the messages between the API and the relay, a third kind of approval on `approve.deploybot.dev`, and a page that runs a shell as root on a host. bot-control-plane, and one component from Product Kit. No migration, no MCP tool, **no change on a host**. It is step 2 of `docs/spec-ssh-relay.md` ("Where this goes").

Joe, 2026-12-29: "the user just open that terminal in the web console, then the user can freely type in it. It's controlled by the user, not from the MCP." Joe, 2026-12-31: "manual type in the relay is also needed".

The security notes and the review are kept in the private repository deploybot-internal.

## In short

1. On a host's SSH tab, the person chooses a length and presses **Open terminal**.
2. The approval page shows which host it is and for how long, and asks for the approval passkey, the one that approves an agent's sessions.
3. **The relay checks that approval itself**, logs in as it does today, and starts a shell as root.
4. The person types, on a computer or a phone. Nothing that is typed or shown is stored.
5. It ends at its time, with `exit`, with **End now**, or some minutes after the page was closed. The host itself stops what still runs.

```mermaid
sequenceDiagram
  participant P as Person
  participant S as Deploybot
  participant W as Approval page
  participant R as Relay
  participant H as Host
  P->>S: Open terminal (length)
  S->>R: nonce for this request?
  R-->>S: nonce
  S-->>P: link to the approval page, with the terms
  P->>W: reads the terms, confirms with the passkey
  W-->>S: the answer, through the browser
  S->>R: terminal (terms, answer)
  R->>R: checks the answer
  R->>H: logs in, starts the shell
  loop until the end
    P->>H: keys, through Deploybot and the relay
    H-->>P: the screen, the same way back
  end
```

## Next to an agent's session

| | An agent's session | The terminal |
|---|---|---|
| Who asks | an agent, over MCP | the person, in the console |
| Who types | the agent | the person |
| Approval | the approval passkey, checked by the relay | the same, with terms of its own |
| Rights on the host | root | root |
| Length | 15 to 120 minutes | the same |
| What is kept | every command and its output, 90 days | that it was open: who, which host, when, how it ended |
| Reaches an AI provider | yes, commands and output | no |

There is one session at a time per relay, of either kind. While a terminal is open, an agent's request is told so, and the other way round.

## What the passkey signs

One line of JSON with a fixed order of fields, made and read by `relay/wire`, with a label of its own: the challenge is the SHA-256 of `deploybot-relay/terminal/v1\n` and exactly these bytes.

| Field | Meaning |
|---|---|
| `v` | 1 |
| `act` | `terminal` |
| `relay` | the relay's id |
| `session` | this session's id, random, made by the API |
| `host_id`, `host`, `address` | the host, as in the relay's file |
| `minutes` | 15 to 120 |
| `nonce` | made by the relay for this request |

An approval of one kind never counts as another, in the relay and on the page alike. There is no reason, no agent and no code in it: the person starts it, and no agent can ask for it. The page and the relay refuse any other way to write the same terms. Both are tested with shared examples.

The relay opens a terminal only if everything holds that `docs/spec-ssh-relay.md` asks for a session: a passkey of its file, the person present and verified, the approval page's address, the host's id, name and address, a nonce of its own that is less than 5 minutes old and not used, no other session, and a host that is not off. It is the same function. A **Turn off** voids an approval that is still on its way. A host with `"only": "command"`, which is Deploybot's own server, is refused.

## On the host: nothing changes

The host's SSH settings stay as they are, with `PermitTTY no` and `restrict`. The relay asks the SSH server for no terminal. It starts the shell the way it starts an agent's command, in a systemd unit that is bound to the session's guard, and `script` from util-linux makes the terminal inside that unit:

```
systemd-run --pipe --wait --collect --unit=deploybot-relay-<session>-terminal \
  -p BindsTo=deploybot-relay-<session>.service -p After=deploybot-relay-<session>.service \
  -p TimeoutStopSec=2 -p RuntimeMaxSec=<time left> --setenv=TERM=xterm-256color … -- \
  /usr/bin/script -q -E always -c '<size, name of the terminal, /bin/bash -l>' /dev/null
```

So the guard, the end time and the lost connection work as they do for a command: systemd stops the shell and every child of it. When the window changes its size, the relay sets the new size on that one terminal (`stty -F /dev/pts/<n>`), where both numbers and the terminal's name are checked first.

Tried on 2026-12-31 through the relay's own login on Debian 12 (systemd 252, util-linux 2.38) and Debian 13 (systemd 257, util-linux 2.41), each set up with today's block:

- prompt, echo, Tab completion, Backspace and Ctrl+C work, and `read -s` shows nothing;
- a new size reaches the shell, set in about 10 ms;
- at the end time the shell, a child in the background, one started with `setsid` and one that ignores the signal were gone after about 2 seconds.

`script` is part of every Debian and Ubuntu (package bsdutils, which can't be removed). Without it or without bash, the terminal does not open and the page says what is missing.

## The way of a key press

The browser opens a websocket to the console's own address. The API passes the bytes on to the relay's connection, the relay to the shell, and the screen comes back the same way.

- **Only this tab can type.** The answer to **Open terminal** holds a session key, kept in this browser tab only and in the API as a hash. The websocket takes the console's cookie, the console's origin, and the key as its first message, never in the address. Another tab or device can see that the terminal is open and end it, not use it.
- **When the page goes away, the shell stays for a while.** A phone cuts the connection when the person looks at another app. The shell goes on for 10 minutes (`BOT_RELAY_TERMINAL_AWAY_MINUTES`); the same tab connects again by itself and shows what came meanwhile, up to the last 256 KB, which the API holds in memory. After that the session ends. The time left does not stop.
- **Much output can't fill anything up.** The relay sends at most 256 KB that the browser has not confirmed, and then waits; the program on the host waits with it. The same bound holds for keys and pasted text that the host does not read; more is refused and the page says so. **End now** passes all of it by.
- **It ends as an agent's session does**: when the person signs out everywhere, loses the role, changes the relay's setup, turns the host off, or when the relay has lost the API for 30 seconds. So a restart of Deploybot ends it.

## What is kept

- **In Deploybot:** the row of the session (who, host, length, opened, ended and why), and the audit rows `host_session.request`, `.approve`, `.open`, `.end` and `.fail`, as for an agent's. The host's SSH tab lists it as "Terminal". Keys and screen are in no database, log or audit row, of the API or the relay.
- **In Google's log:** start and end, as today, with the kind.
- **On the host:** what the host itself writes, such as root's shell history.
- Saved secrets are not replaced in what the terminal shows: the person sees the host as it is.

What the person types and sees passes through Deploybot's server while the terminal is open, as an agent's commands do. The page says so in one line, because people type passwords in a terminal.

## Pages

**The host's page, tab SSH:** while access is on, the length (15, 30, 60 or 120 minutes, starting with the server's default) and **Open terminal**, above the list of sessions. While the relay is asleep it is disabled and says why, with the link to its server, and goes on by itself. An open terminal shows above the tabs with **End now**, as a session does today.

**The terminal**, `/host-session/<id>`, a page that stands alone:

- One line on top: the host, "root", the time left, **End now**. From 5 minutes before the end the time stands out, and the page says that everything in the terminal stops then.
- Below it the terminal, over the whole rest of the page. On a phone it fits above the keyboard, with a row of keys that a phone lacks: Esc, Tab, Ctrl, the arrows, and Paste.
- "Connecting again" while the connection is gone. After the end: how it ended, and **Open another**.
- In a tab without the key: the state and **End now**, no terminal.
- For a screen reader, the terminal's own reading mode; Tab goes to the shell, and one named key combination leaves the terminal.

**What comes from the host is only drawn.** Output can't open a link, read or fill the clipboard, change the page's title, or answer for the person. Text goes to the clipboard only when the person copies it.

**The approval page**, for this kind, in English:

> **Open a terminal as root**
> High · Full control of a host. You type on this host yourself, as root.
> Host: *name*, *address*
> For: 30 minutes, from when it opens
> - What you change there stays after the terminal closes.
> - Go on only if you pressed "Open terminal" yourself.
>
> [Open with passkey] [Back without opening]

No new script file and no change to its headers. It returns to the console's session page, as today.

Texts in English, Simplified and Traditional Chinese, at 390 px, in light and dark.

**From Product Kit:** the terminal itself (`terminal`: a wrapper around xterm.js, `@xterm/xterm`, MIT) with its colours from the theme, the row of keys for a phone, fitting to the page, and the rule that output is only drawn. It is not specific to Deploybot, so it is filed there as a work item once this spec is approved, and the console adopts it from a release. It is loaded on this page only. The server side does not wait for it.

## API (v1.155)

| Route | Who | From an agent |
|---|---|---|
| `POST /v1/hosts/{id}/terminals` `{"minutes"}` → `201 {"request_id","session_key","minutes","expires_at"}` | org owner or admin, console | refused |
| `POST /v1/host-sessions/{id}/terms`, `…/approve`, `…/decline`: also for a terminal | the person who opened it, console | refused, as today |
| `GET /v1/host-sessions/{id}/terminal` (websocket) | the same person, in the console, with the session key | refused |
| `GET /v1/host-sessions/{id}/page`: also `kind` (`agent`, `terminal`) and `away_until` | as today | refused, as today |
| `POST /v1/host-sessions/{id}/end` | as today | an agent can't end a terminal: `not_found` |
| `GET /v1/hosts/{id}/ssh-access`: also `terminal` `{"allowed","blocked","minutes"}`, and `kind` in its sessions | org owner or admin | refused, as today |

- The row uses `via` `console`, which migration 0083 already allows, no agent connection, and "Terminal" as its reason.
- Requests count in `BOT_RELAY_PERSON_HOUR_REQUESTS`. A person who may open a terminal still needs a passkey that the relay's file holds.
- The websocket: binary messages are the terminal's bytes, text messages are JSON (`key`, `size`, `seen`, `state`). A size is 2 to 500 columns and rows. One browser connection per terminal; a new one with the key replaces the old one.
- `end_reason` gets `exit` (the shell ended) and `away` (nobody came back).
- `409 relay_old` while the connected relay can't do it, with the sentence that its server needs the new version.
- Every route joins `contractRoutes` and `delegated_routes_test.go`. The public demo's account and its view-only token are refused.

**Messages between the API and the relay** (`v: 1`): `hello` says `can: ["terminal"]`. The API sends `terminal` (session, terms, answer), `input` (bytes), `size` and `seen`; the relay answers `opened`, `screen` (bytes and how many came so far), `ended`, `failed`, with a new reason `no_terminal`. An older relay never gets one of them.

## Decisions for Joe

| # | Question | Recommendation |
|---|---|---|
| D1 | Are your keys and the screen recorded? | **No, only that a terminal was open.** A recording would put every password that shows on the screen into Deploybot's database. The other choice is to keep the screen for 90 days, as for an agent's session |
| D2 | How long the shell waits when the page goes away | **10 minutes**, a server setting. Long enough to copy something from another app on the phone |
| D3 | Where you type | **In the console, as you asked.** Deploybot's server then passes on what you type and see. The other choice is a page of the approval site with its own encryption to the relay, so that Deploybot sees nothing: better protected, but more to build, and you publish each change to it by hand |

## Rollout and rollback

1. Pull requests: `relay/wire` with the relay program; the API; the approval page and the console pages, once the kit has the terminal. An independent security review of each before it merges.
2. A server release. With today's relay nothing changes: the button says that the relay needs its new version.
3. Joe publishes the approval page in Cloudflare; the served files are compared with the reviewed commit.
4. One run of the relay's script, to put the new program on its server. No host is touched.
5. The acceptance test on ops-vm-aue, from a computer and an iPhone.

Rollback: the older server release, or the older relay program with its script. Either one alone takes the terminal away and leaves everything else. There is nothing to undo on a host or in the database.

Docs in the same pull requests: `docs/spec-ssh-relay.md`, `docs/relay.md`, `docs/ssh-access-security.md`, `approve/README.md`, `api/README.md`, `api/docs/design.md`, `console/docs/design.md`, `docs/contract-status.md`, `CHANGELOG.md`, and `AGENTS.md` with one rule: no agent opens a terminal, types in one or reads one in the person's browser; it asks for a session of its own.

## Not in this version

Deploybot's own server, more than one session at a time, a longer time without a new approval, sending or fetching files, watching together, a terminal for a user other than root, other users' hosts (step 3), the phone app.

## Alternatives not chosen

- **A terminal from the SSH server** (`PermitTTY yes`). It needs the setup block again as root on every host and loosens settings that hold for agents too. The way above needs neither.
- **An ordinary SSH program in the browser with the person's own key.** The key would live in the browser, and the host would have to be open to the internet.
- **Typing into an agent's session.** Two hands in one shell, and a log that no longer says who did what.

## Acceptance

1. On a computer and on an iPhone: open, approve, type, run `top` and an editor, turn the phone, `exit`.
2. The relay refuses, with a test for each: an unknown passkey, a changed letter in any field, another relay, session or host, a used, foreign or old nonce, a person not present or not verified, an answer made in a frame or at the console's address, a host that is off or takes single commands only, terms written in any other way.
3. An approval of a session, of a single command or of a turn-on, sent as `terminal`, is refused, and the reverse. The page shows each kind with its own title and button.
4. After the end time, **End now**, `exit`, a cut connection and a silent network, nothing that was started in the terminal runs, on a real Debian 12 and 13. Only a unit that the person started on purpose with `systemd-run` goes on.
5. The websocket is refused without the cookie, from another origin, without the key or with a wrong one, for another person, an agent, a member and the demo account. A second tab without the key can't read or type.
6. The connection is cut for 5 minutes: the same tab goes on and shows what came meanwhile. After the away time the session has ended with `away`.
7. A program that writes without end neither grows the API's or the relay's memory past the bound nor delays **End now**. Pasting more than the bound is refused with a message.
8. A typed and a shown marker word is in no table, log or audit row of the API and in no log of the relay.
9. Output with control sequences for links, clipboard, title and questions to the terminal changes nothing outside the terminal and sends nothing that the person did not type, except the answers that programs such as an editor need.
10. While a terminal is open an agent's request is told so, and an agent can neither see nor end it.
11. With an older relay the button says why it is not there yet. With an older server the new relay works as before.
12. The three pages at 390 px with the keyboard open, in three languages, in light and dark, with a keyboard and a screen reader.
