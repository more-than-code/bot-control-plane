# A guide to set up an organization's own SSH relay (api-v1 v1.156, migration 0093)

Rev 2, 2026-12-31, with the points of the independent security review. Joe approved rev 1 and then rev 2 on 2026-12-31 (decision cards, "Yes, build it" and "Yes, with the safer steps"). The reviewer's second look asked for one more change, made here: the line that `make` prints is pasted into the setup page instead of the console. Defect Drainer `DEF-20261231-a-step-by-step-guide-in-the-console-to-s-zww3` (requirement, P2). Tier 3: a user-visible flow, who may use the relay's API routes, a migration, a new page on `approve.deploybot.dev`, and a new file in the release bundle. bot-control-plane only. No MCP tool, no change to the relay's program or to its messages. It is step 3 of `docs/spec-ssh-relay.md` ("Other users' hosts") and changes its decision D4.

Joe, 2026-12-31, on sharing one relay across organizations: "Yeah, keep one relay per organization is fine. So we also need a handy guide like for [enrolling a] host that user easily set up the relay server."

The security notes and the review are kept in the private repository deploybot-internal.

## Today

Only the server's owner can set up a relay, and only with help:

- The script that makes the Google Cloud part is private and written for one project.
- Six values are copied one by one into a form, then a release number and a checksum from GitHub.
- A start script of more than 100 lines is pasted into a form in Google Cloud.
- Each further host takes all of the second half again, with the passkeys pasted once more.

## In short

**Set up an SSH relay** on the organization's SSH tab opens a stepped screen like Add a host: every step in sight, one open.

| Step | What the person does | Done when |
|---|---|---|
| 1 Make your approval passkey | Opens the setup page on `approve.deploybot.dev` and makes a passkey there | the person says so |
| 2 Create the relay in Google Cloud | Copies one command from that page into Cloud Shell, pastes the passkey's entry there when asked, and the script's last line back into the setup page. Its button **Go on in the console** brings the values along. Looks for the test email from Google | the values have arrived |
| 3 Let it into a host | Picks the host, opens its block on the setup page, runs it there as root, pastes its last line and the host's public address, saves with the account's passkey | saved |
| 4 Start the relay | Runs a second command from the setup page, pastes the text from the console and the host's line when asked, and types a short code | the relay is connected; ticks itself |
| 5 Try it | Sends a prepared message to an AI agent and approves the session | the first login on that host; ticks itself |

A later host is steps 3 and 4 again, under **Add a host to the relay**.

**One rule, said in the guide and on the setup page: take commands only from approve.deploybot.dev. Deploybot's console gives only text to paste when the script asks for it.** The guide shows that address as text beside each button that opens the page. So the two halves of the trust come from two places, as with an approval.

## The setup page

`https://approve.deploybot.dev/relay-setup`, a page of the approval site: static, without packages, published by Joe.

- It makes the passkey, as `/passkey` does today, and shows its entry to copy. A second one on another device is suggested.
- **The person can name the passkey** (added 2027-01-01, approved by Joe on a decision card: "Yes, add it"): an optional box, here and on `/passkey`. The device then shows that name with the date, without one "Relay" and the date. The name goes only to the device: not into the entry, a link, the browser's storage or to Deploybot, and no link fills the box. It is a help to tell relays apart, never a check: the relay goes by its own keys. The approval page asks the person to choose the passkey made for the relay of this host.
- It shows the two commands, `make` and `start`. They are fixed text: nothing in the link changes them.
- **It takes the line that `make` prints,** keeps it in that browser and shows the relay's address and its key's fingerprint. **Go on in the console** opens one fixed address of the console with the values after the `#`; the guide that is open in that browser takes them, checks their form and shows them, and saves nothing by itself. In another browser the person pastes the line into the console instead.
- It shows a host's setup block. The console's link carries only the host's id. **The relay's address and key come from the kept line, never from a link:** a link that holds either is refused, and without a kept line the page asks for it (`make`, run again, prints it). The page takes only values of exactly these forms. A test keeps the block equal to `relay/scripts/host-setup.sh`.
- The commands name one release of the script and its SHA-256, and the shell checks it before the script runs. The page moves to a newer one only when the script or the relay's program changes: a small pull request after that release, which Joe publishes.
- Same headers as its neighbours; three languages.

## The setup script

`relay/scripts/relay-setup.sh`, a file of a server release. The release fills in its version, the SHA-256 of the relay's program, and **the addresses of the approval page and of the API, which are fixed there**. The commands download it to a file, check it, then run it. All of it is one function, called in the last line.

**`make`** starts from the script that made the present relay, which passed a security review, and differs in this:

- It makes **a new project of its own** (`deploybot-relay-` and random letters) and works in no other. It asks which billing account to use when there are several, and stops with the exact Google page when there is none. It can be run again after a break and goes on in the project it made.
- **It asks for the passkey's entry itself** and keeps it with the relay. The console never carries a passkey.
- **When the project belongs to a company's Google organization,** it lists who else has rights there that reach the relay, as far as it may read them, says that others may have rights when it may not, says plainly that administrators of that organization can also log in to the hosts through this relay, and goes on only if the person accepts that. The guide recommends a Google account without a company.
- It reads everything back, stops if anything differs, and signs once, so that the person sees Google's email about signatures arrive.
- It ends with one line, `deploybot-relay:…`, with the six values of the form. None is secret.

**`start`** takes no text in the command. It asks for what it needs:

1. the text from the console: the relay's id and the hosts with id, name, address and key. A field it does not know is refused, and so are a passkey or an address of the approval page or the API;
2. for each new or changed host, the last line of its setup block: the host's id, its key, and the fingerprint of the key it now trusts. The script compares the first two with the console's text, and the last with its own key in Google. **The machine compares, not the person.**

Then it shows what changes, in plain characters only, empties what is waiting in the terminal, and asks for a few characters it has just made up. After that it puts the start script on the server, built from the values it has read, restarts it, and waits for the result.

It works only in a project that holds exactly what `make` makes, and runs the same read-back each time. It refuses a relay program older than the one in use, unless the person says so in the terminal; the console's text can't.

**`passkeys`** adds or removes a passkey. Nothing else changes them; `start` keeps those the relay has.

**The present relay** was made in a shared project, so this script refuses it. It keeps its own reviewed files. Moving it to a project of its own is a decision for later.

## On a host

The setup block's last line changes, and nothing else: it becomes `deploybot-host:` with the three values above. Running it again on a host that is set up is harmless, as today.

## The guide

- Built from `StepList` and the pieces of `AddHostFlow`, with the same buttons, waiting lines and phone sheet.
- Before it opens, the tab says what it takes: a Google account with billing, a few US dollars a month to Google, root on one host, about 20 minutes. It also says that whoever holds that Google account can reach the hosts. The amounts, with their date and source, are in the public docs only.
- **It survives switching apps.** What was pasted stays in this browser until the relay is connected or the person cancels. None of it is secret. Closed half way, the tab shows **Go on with the setup** at the first open step.
- A box takes the whole output and finds the line in it. A wrong paste says what was expected.
- Step 3 names the relay's address for the host's firewall. The host that runs Deploybot cannot be picked. A private address is refused with a reason.
- Step 4 shows after three minutes what to check. Step 5 turns a failure into a next step: `unreachable` names the firewall, `host_key_mismatch` and `login_refused` name step 3.
- When the terminal of `docs/spec-ssh-terminal.md` is live, step 5 offers it beside the message for an agent.
- The old form stays, folded, for the server's owner and the present relay only.
- Texts in English, Simplified and Traditional Chinese. Google Cloud is named in the guide, because the person works in it; the public site keeps describing the architecture without a vendor.

## Who may do what

| | Today | New |
|---|---|---|
| Set up, change and remove the relay; turn a host on again | the server's owner, for an organization they own | **an owner of the organization**, for that organization |
| Ask for a session, approve, read the log | as in `docs/spec-ssh-relay.md` | unchanged |
| Single commands on Deploybot's own server | the server's owner | unchanged |

- Every save still needs the account's passkey. The public demo's account is refused.
- **One switch for the whole server**, on Server settings, with three places. "Only me" is the default: no one else can set up a relay, and those that exist go on. "Owners of every organization". And **"Nobody": every relay's connection is closed, open sessions end at once, and so does one that is just being opened**, until the switch is moved back.
- **When the person who made the relay stops being an owner,** the tab and a notice tell the other owners: that person can still reach these hosts; run the removal block on each, or set up a new relay. The tab always shows who set it up.
- The approval page answers only to console.deploybot.dev, so the guide shows only there, not on a server that somebody else runs.

## API (v1.156, migration 0093)

| Route | Change |
|---|---|
| `GET`, `PUT`, `DELETE /v1/orgs/{id}/relay` | an owner of the organization, by the switch above; still not from an agent, whose `GET` answers what it does today |
| `GET /v1/orgs/{id}/relay` | also `may_set_up` and `set_by`. The own-server fields and scripts only for the server's owner |
| `POST /v1/hosts/{id}/ssh-access/on/terms`, `…/on` | an owner of the organization |
| `/v1/server-settings` | the switch, saved with a passkey |
| `/relay/v1/ws` | the row is found by the server's id in Google's token and the relay's id in its hello together |

- **A relay's server counts once it has connected.** Until then the row is a draft that keeps nobody else from using the same server id; a connected one replaces drafts. A server that can't be used gets one answer, whatever the reason.
- **What a relay sends is untrusted input.** Messages, bytes, connections and audit rows are limited for each relay, texts are checked and cut before they are kept or shown, and no end time is later than the approved one. The limits are named settings with defaults, in `api/README.md`.
- Migration 0093: `app.relays` gets `proven_at` and `set_by`; the unique server id holds for proven rows only. The present relay becomes proven, set by the organization's owner.

## Decisions (Joe)

| # | Question | Answer |
|---|---|---|
| G1 | Who can set up a relay | Every organization's owner, once Joe turns it on after the trial (approved 2026-12-31) |
| G2 | Which cloud | Google Cloud only (approved 2026-12-31) |
| G3 | Where it goes in the person's Google Cloud | A new project of its own (approved 2026-12-31) |
| G4 | Adding a host later | Steps 3 and 4 again (approved 2026-12-31) |
| G5 | Where the commands come from | approve.deploybot.dev, not the console (rev 2, approved 2026-12-31). It costs one more tab and a second paste of the host's line. In return, no setup depends on Deploybot's server alone, which is what the relay promises |

## Not in this version

Other clouds; adding a host with the passkey alone; making the relay from the console with a Google sign-in, which would give Deploybot rights in the person's cloud; a relay shared by organizations; the guide on servers other than deploybot.dev; a price or a plan for it.

## Removing it

**Remove the relay** keeps its order: remove it in Deploybot, run the removal block on each host. For a project whose name starts with `deploybot-relay-` a last line then links to its page in Google Cloud, where the person deletes it. For any other project the page never suggests that.

## Rollout and rollback

1. The reviewer passes this text. Joe approved rev 2 on 2026-12-31.
2. Pull requests, each with its own security review: the script and the host's block with the release bundle; the API with the migration and the switch; the setup page on the approval site; the console pages; the docs.
3. It builds on the relay that stays on (PR 514) and on the terminal (PR 513), and waits for both to be merged.
4. A server release, with the switch at "Only me". Then the setup page with that release's checksum, published by Joe.
5. **The trial:** Joe sets up a second relay with the guide, from a phone, for a test organization, and removes it again. The present relay is not touched.
6. Joe turns the switch. Only then do the public docs and the site say that users can have a relay.

Rollback: the switch, then the earlier server release. The migration's down step refuses while two rows name the same server.

Docs in the same pull requests: `docs/relay.md`, `docs/spec-ssh-relay.md` (D4), `docs/ssh-access-security.md`, `approve/README.md`, `api/README.md`, `api/docs/design.md`, `console/docs/design.md`, `mcp/docs/design.md` and the tool `how_to` (which gives the guide's link when an organization has no relay), `docs/contract-status.md`, `CHANGELOG.md`.

## Acceptance

1. From an iPhone, with the Google Cloud app and a host's browser terminal, a person who has never seen it gets from the button to a finished test session without help. The time is written down.
2. No command has a part to edit. The console shows no command for Google Cloud, and no link changes a command on the setup page or brings a relay's key or address to it. Without a kept line the page shows no host's block.
3. Leaving the browser at each step and coming back, also after the page was dropped, goes on where it was.
4. `make`: stopped after each of its parts and run again, it ends with the same project and one relay. With no billing account it stops with the link and leaves nothing that costs money. It changes no other project. In a company's organization it stops for the person's answer, also when it may not read the roles.
5. `start` refuses, with a test for each: an unknown field, a passkey, an address of the approval page or the API, a project that `make` did not make, a host's line for another host, with another key, or that trusts another signing key, control characters, an older program. Text that was pasted ahead never answers the last question. Without the right characters nothing changes.
6. A half-downloaded or changed script does not run.
7. With the switch at "Only me", another organization's owner sees no button and is refused by every route for a first setup. With it open, they reach their own organization's relay and no other. An admin, a member, a viewer, an agent and the demo account are refused in both cases. "Nobody" closes every connection and session at once, one that is being opened too, and no relay gets back in.
8. An organization's owner never receives the fields and scripts of Deploybot's own server, and cannot add that host.
9. Two organizations with a relay each: neither sees the other's state, hosts, sessions or log, and a session in one does not block the other. A relay that sends too much, too often or the wrong things harms neither the other organization nor the API.
10. A server id typed in by someone who does not have that server never keeps its real owner out.
11. The owner who made the relay leaves: the other owners are told, on the tab and by a notice.
12. The present relay works through the release with no step on Joe's side.
13. Three languages, 390 px and wide, light and dark, keyboard and screen reader, beside Add a host and the approval page's other pages.
14. The setup script is the same in two builds of a release, and is tested against a stand-in for `gcloud` in the change gates; the host's block runs against a real host in a container, as today.
