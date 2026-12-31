# Turn SSH access on again with the approval passkey (api-v1 v1.154)

Rev 2, 2026-12-31, with the points of the independent security review, which passed it. **Approved by Joe on 2026-12-31** (decision card: "Yes, build it"), with T1 and T2 as recommended. Defect Drainer `DEF-20261231-turn-ssh-access-on-again-for-a-host-with-da5i` (requirement, P2). Tier 3: api-v1 routes, the messages between the API and the relay, a second kind of approval on `approve.deploybot.dev`, and what the relay remembers. bot-control-plane only; no migration, no MCP tool, no change on a host. It builds on `docs/spec-ssh-relay.md` and replaces one sentence there: "The console can't turn access on again: that takes a new file for the relay".

Joe, 2026-12-31: "Every time we turn off from a server in [Deploybot], we have to use the script to reset, to update the status from the relay server." To the idea below he said "yes", for the design.

The security notes and the review are kept in the private repository deploybot-internal.

## Today

**Turn off** on a host's SSH tab is one press. Turning it on again takes the relay form in the console with a passkey, a changed file for the relay, and a script in Google's Cloud Shell. That is hard to do from a phone.

## In short

1. On the host's SSH tab, the person presses **Turn on again**.
2. The approval page opens, shows which host it is, and asks for the approval passkey, the one that approves sessions.
3. **The relay checks that approval itself** and turns the host on. Deploybot only carries the message and then shows what the relay says.

No script, no new file, no restart. Nothing runs on the host, and every session still needs its own approval.

```mermaid
sequenceDiagram
  participant P as Person
  participant S as Deploybot
  participant W as Approval page
  participant R as Relay
  P->>S: Turn on again
  S->>R: nonce for this request?
  R-->>S: nonce
  S-->>P: link to the approval page, with the terms
  P->>W: reads the terms, confirms with the passkey
  W-->>S: the answer, through the browser
  S->>R: turn on (terms, answer)
  R->>R: checks the answer, writes down that the host is on
  R-->>S: turned on
  S-->>P: On
```

**What stays with the script:** adding a host, changing its address or key, adding or removing a passkey, and a new version of the relay.

## What the passkey signs

One line of JSON with a fixed order of fields, made and read by `relay/wire`, with a label of its own: the challenge is the SHA-256 of `deploybot-relay/turn-on/v1\n` and exactly these bytes.

| Field | Meaning |
|---|---|
| `v` | 1 |
| `act` | `turn_on` |
| `relay` | the relay's id |
| `request` | this request's id, random, made by the API |
| `host_id`, `host`, `address` | the host, as in the relay's file |
| `nonce` | made by the relay for this request |

- The label and the fields differ from those of a session, and from those planned in `docs/spec-ssh-own-server.md`. So an approval of one kind never counts as another, in the relay and on the page alike.
- There is no free text in it: no reason, no agent, no code. The person starts this in the console; no agent can ask for it.
- The page and the relay refuse any other way to write the same terms, as for a session. Both are tested with shared examples.

## What the relay checks

It turns a host on only if all of this holds:

- the passkey's answer is valid for a passkey in the relay's file and for the approval page's address, not made in a frame, with the person present and verified. This is the same function that checks a session;
- the challenge is the one the relay computes itself from the terms;
- the terms name this relay, this request, and a host of its file with exactly that name and address;
- the nonce is one it made itself for this request, less than 5 minutes ago, and not used before. The first try spends it, whatever comes of it. Nonces are in memory only, so a restart voids them.

**Turn off voids every approval that is still on its way.** When the relay is told to turn a host off, it forgets all its nonces, those of sessions too, also when the host was off already. So an approval given before a Turn off can't count after it. Whoever was about to approve something else at that moment starts again.

**First written, then on.** The relay writes the new state to its disk, and only then lets the host in and answers. If it can't write, the host stays off at least until the relay's next start, and the person is told. A Turn off counts at once, and the relay tries again until it is saved. Both are flushed to the disk, and one lock covers checking and writing, so two changes can't pass each other.

The start of a session does not change: the relay still refuses a host that is off, whatever the API asks, and still wants an approval for each session.

## What the relay remembers

Today the relay remembers a Turn off for one exact file, so a changed file turns every host on again in the relay. The person then has to think of the hosts that are off each time another host is added.

From this version, **a host stays off until a passkey turns it on, also when the file changes.** The relay writes to Google's log at its start which hosts are off.

- This holds for every off, also for a host that a file leaves out: when a later file has it again, it is still off. A Turn off for a host that is not in the present file changes nothing in the relay, as today; Deploybot says it again when the relay connects with a file that has the host.
- An off that an older relay wrote down counts too, whichever file it was written for. At worst a host is off without need, and one press turns it on.
- What this version writes also names the current file, so an older program that is put back reads it too.
- If every approval passkey is lost, a new file with a new passkey is the way back, as today; the new passkey can then turn hosts on.
- A new server for the relay starts with nothing remembered. Deploybot tells it again which hosts are off when it connects, as today. A host that must stay off without relying on that is left out of the file.

## When the two sides differ

- **A host is off as soon as one side says so.** The SSH tab, `list_hosts` and a request for a session all follow this. Today a host that is off only in the relay shows as On with a problem.
- Deploybot marks the host as on only after the relay has said so, and only if nobody pressed Turn off meanwhile. For that, each Turn off writes its time in `off_at`, also when the host is off already (today the first time stays). The request remembers that time, and the row is cleared only while it is the same. Otherwise Deploybot sends the Turn off again.
- What Deploybot knows of the connected relay follows each `turned_on` and each `host_off` at once, not only the next connection.
- If the relay's answer is lost on the way, Deploybot still has the host as off and tells the relay so when it connects again. The host is then off on both sides, and the person tries once more. Both errors end with "off".

## Pages

**The host's page, tab SSH**, while access is off:

- **Turn on again**, in the place where **Turn off** stands, with the same shape and icon and without the red colour. Under it one line: "You confirm with the passkey you made for the relay. Each session still asks for it."
- While the relay is not connected, the button is disabled and the page says why, with the same link to its server in Google Cloud as on a session's page. It goes on by itself once the relay is connected.
- For an owner or admin who can't set up the relay, the page says who can turn it on.
- The removal block stays below, for a host that no longer needs the relay. If it has run on the host, the setup block must run there again; the page says so.
- Back from the approval page, the tab sends the answer once, takes it out of the address, and shows **On** or what went wrong.

**The approval page** decides by the terms in the link what it shows. For this kind, in English:

> **Turn SSH access on again**
> Medium · Access to a host. Agents can ask for sessions on this host again.
> Host: *name*, *address*
> - Nothing runs now. Every session still asks for your passkey.
> - Go on only if you pressed "Turn on again" yourself.
>
> [Turn on with passkey] [Back without turning on]

- The title, the level's colour and shape, and the button's words differ from those of a session, so that one is not taken for the other.
- It returns to `https://console.deploybot.dev/hosts/<host id>?tab=ssh` with the answer after the `#`, and to no other address. The host id is taken from the terms only after they were read as valid.
- No new script file and no change to its headers.

**The relay's file**, put together on the organization's SSH tab, has the hosts that are off too, marked as off: they stay off, and the passkey can turn on only a host that the file has.

**The relay's form** loses "SSH access was turned off here. Turn it on again" once the connected relay can do this itself. The confirmation of **Turn off** then says: "Turning it on again takes your approval passkey."

Texts in English, Simplified and Traditional Chinese. Both pages read well at 390 px, in light and dark.

## API (v1.154)

| Route | Who | From an agent |
|---|---|---|
| `POST /v1/hosts/{id}/ssh-access/on/terms` `{}` → `{"terms","url"}` | the server's owner who owns the organization, console (as for setting up the relay) | refused |
| `POST /v1/hosts/{id}/ssh-access/on` `{"terms","answer"}` → the state | the same person who asked for the terms | refused |
| `GET /v1/hosts/{id}/ssh-access`: also `turn_on` `{"allowed","blocked","approve_at"}`, the reason in words and the approval page's address; `state` is `off` when either side says so | org owner or admin | refused, as today |
| `PUT /v1/orgs/{id}/relay`: `turn_on` is refused with a message that names the new way when the connected relay can do it | as today | refused, as today |

- The request lives in the API's memory for as long as its nonce, like the terms of a session. There is no new table. The API sends on only the last terms it made for this person and host.
- No 5-minute passkey check of the console: this step asks for a passkey itself.
- Answers: `relay_asleep`; `conflict` when the relay refuses, when the terms are not the last ones, or when the host is not off; `not_found` for a host that is not set up. The second route waits a few seconds for the relay's answer.
- Audit: `relay.host_on` with the host and the passkey's fingerprint, also for a refusal. The relay writes "host turned on" and "host turned off" with the same facts to Google's log, outside Deploybot.
- Both routes join `contractRoutes` and `delegated_routes_test.go`.

**Messages** (`v: 1`, unknown fields ignored): `hello` gets `can: ["turn_on"]`; the API sends `turn_on` (request, terms, answer) only to a relay that said so; the relay answers `turned_on` (request, host, passkey) or `failed` with `approval_refused` or `not_saved`.

**MCP:** no new tool. `list_hosts` already says `off` with the host's console page. A session request for a host that is off now says that it is turned off and that the person turns it on on that page, instead of "not set up".

## Decisions (Joe, 2026-12-31: as recommended)

| # | Question | Recommendation |
|---|---|---|
| T1 | What turns a host on again | **Your approval passkey, checked by the relay.** Turn off then protects against everyone except a holder of that passkey. Today it also takes your Google sign-in. If you lose a device that holds the passkey, Turn off is not enough: stop the relay's server in Google Cloud, then take that passkey out of the file with the script |
| T2 | Whether adding a host turns the others on | **No.** A host stays off until your passkey turns it on, also when the relay gets a new file |

## Rollout and rollback

1. Pull requests: `relay/wire` with the relay program; the API; the approval page and the console pages. An independent security review of each before it merges.
2. A server release. With today's relay nothing changes: the console offers the new way only when the connected relay says it can.
3. Joe publishes the approval page in Cloudflare; the served files are compared with the reviewed commit.
4. **Last, one more run of the script**, to put the new version of the relay on its server. After that, turning a host on takes no script. It can wait for the next change of the relay's file. **A host may show as off after this step** although it was on: the older relay remembers a Turn off from an earlier file, and that counts now. On Joe's relay this is likely for ops-vm-aue. One press with the passkey turns it on.
5. The acceptance test on ops-vm-aue.

Rollback: the older relay program with its script. The way through the form and a changed file then works again, and with it the old rule: a changed file turns every host on in the relay, so Deploybot's own record is what keeps the others off, and a host that must stay off is left out of the file. An older server release works with the newer relay and doesn't show the button.

Docs in the same pull requests: `docs/spec-ssh-relay.md`, `docs/relay.md`, `docs/ssh-access-security.md`, `approve/README.md`, `api/README.md`, `api/docs/design.md`, `console/docs/design.md`, `docs/contract-status.md`, `CHANGELOG.md`.

## Alternatives not chosen

- **Deploybot turns it on after the console's passkey.** The relay would have to believe Deploybot, which is what this design avoids.
- **Turn on and open a session with one approval.** It would save one step, and hide one decision behind another.
- **Adding a host with the passkey too.** It is rare and brings a new address and a new host key into the relay's trust. It stays with the script, where each value is compared at its source.

## Acceptance

1. A host is turned off, then on again from an iPhone with the approval passkey, with no script; a session on it then opens after its own approval, and not without one.
2. The relay refuses, with a test for each, and the host stays off: an unknown passkey, a changed letter in any field, another relay, another request, a host that is not in the file, a name or address that differs from it, a used, foreign or old nonce, a person not present or not verified, an answer made in a frame or at the console's address, terms written in any other way.
3. An approved session sent as `turn_on`, and an approved turn-on sent as `open`, are refused by the relay. The page shows each kind with its own title and button and refuses a mix.
4. An approval that was given but not yet delivered is refused after a Turn off, for turning on and for a session, also when the host was off already; and after a restart of the relay.
5. After a restart, and after a new file with one more host, a host that is off is still off and one that was turned on is still on. A host that is off, left out of one file and back in the next is still off. An off that the older program wrote for another file counts. An older program reads the state of this one.
6. With a disk that can't be written, a turn-on leaves the host off and the page says so, and a Turn off counts at once and is saved when the disk works again.
7. With the relay's answer lost, with the database failing after it, and with a Turn off in the same moment, both sides end up off. One case in this order: the relay has turned the host on, somebody presses Turn off, the connection drops before the relay hears it, then the relay's first answer is handled.
8. A host that is off only in the relay shows as off, and can be turned on. The page and `list_hosts` follow a turn-on and a Turn off without a new connection.
9. An agent, a member, an admin who doesn't own the server, the demo account, and another owner with the first one's terms are refused.
10. With an older relay the button is not there and the old way works.
11. The answer leaves the browser's address at once, and a reload doesn't send it again. A changed link starts the approval page over.
12. Both pages at 390 px, in three languages, in light and dark; keyboard and focus as on their neighbours.
13. Google's log shows the turn-off and the turn-on with the host and the passkey's fingerprint.
