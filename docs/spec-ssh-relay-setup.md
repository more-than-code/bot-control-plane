# A guide to set up an organization's own SSH relay (api-v1 v1.156)

Rev 1, 2026-12-31. **Approved by Joe on 2026-12-31** (decision card "Build the relay setup guide as the preview shows?", "Yes, build it", 22:00 UTC), with G1 to G4 as recommended. **No code before the independent security review has passed it**; what the review changes for the person comes back to Joe. Defect Drainer `DEF-20261231-a-step-by-step-guide-in-the-console-to-s-zww3` (requirement, P2). Tier 3: a user-visible flow, who may use the relay's API routes, and a new file in the release bundle. bot-control-plane only. No migration, no MCP tool, no change to the relay's program, to its messages or on a host. It is step 3 of `docs/spec-ssh-relay.md` ("Other users' hosts") and changes its decision D4.

Joe, 2026-12-31, on sharing one relay across organizations: "Yeah, keep one relay per organization is fine. So we also need a handy guide like for [enrolling a] host that user easily set up the relay server."

The security notes and the review are kept in the private repository deploybot-internal.

## Today

Only the server's owner can set up a relay, and only with help:

- The script that makes the Google Cloud part is private and written for one project.
- Six values are copied one by one into a form, then a release number and a checksum from GitHub.
- A start script of more than 100 lines is pasted into a form in Google Cloud.
- Each further host takes all of the second half again, with the passkeys pasted once more.

## In short

**Set up an SSH relay** on the organization's SSH tab opens a stepped screen like Add a host: every step in sight, one open, each command ready to paste.

| Step | What the person does | Done when |
|---|---|---|
| 1 Make your approval passkey | Opens the approval page, makes a passkey, pastes what it shows | the entry reads as one |
| 2 Create the relay in Google Cloud | Pastes one command into Cloud Shell, pastes its last line back | the line reads as one |
| 3 Let it into a host | Picks the host, runs a block there as root, pastes its last line and the host's public address, saves with a passkey | saved |
| 4 Start the relay | Pastes a second command into Cloud Shell, compares what it shows, answers yes | the relay is connected; ticks itself |
| 5 Try it | Sends a prepared message to an AI agent and approves the session | the first login on that host; ticks itself |

Google Cloud is opened twice because each side needs something of the other: the host must know the relay's address and key, and the relay must know the host's key.

A later host is steps 3 and 4 again, under **Add a host to the relay**.

## The guide

- It is built from `StepList` and the pieces of `AddHostFlow`, with the same buttons, waiting lines and phone sheet.
- Before it opens, the tab says what it takes: a Google account with billing, a few US dollars a month to Google, root on one host, about 15 minutes. The amounts, with their date and source, are in the public docs only.
- **It survives switching apps.** Phones drop a page in the background, and this flow leaves it several times. What was pasted stays in this browser until the relay is saved and connected, or the person cancels. None of it is secret.
- **What was pasted is read at once.** A box takes the whole output and finds the line in it. A wrong paste says what was expected.
- Step 1 suggests a second passkey on another device and does not insist.
- Step 3 names the relay's address for the host's firewall, with a copy button. The host that runs Deploybot cannot be picked. A private address, or one that belongs to the relay, is refused with a reason.
- Step 4 shows after three minutes what to check when the relay has not connected. Step 5 turns the session's failure into a next step: `unreachable` names the firewall, `host_key_mismatch` and `login_refused` name step 3.
- When the terminal of `docs/spec-ssh-terminal.md` is live, step 5 offers it beside the message for an agent.
- Closed half way, the tab shows **Go on with the setup** at the first open step.
- **The old form stays** as "Values", folded, below the guide's result: for the owner's present relay, and to correct one value.
- Texts in English, Simplified and Traditional Chinese.

Google Cloud is named in the guide, because the person works in it. The public site keeps describing the architecture without a vendor.

## The setup script

`relay/scripts/relay-setup.sh`, a file of each server release from now on, so a person can read it on GitHub before running it. The console's commands name the release the server runs. The release fills in its own version and the SHA-256 of `deploybot-relay-linux-amd64`, so nobody types either.

**`relay-setup.sh make`** makes the Google Cloud part. It starts from the script that made the present relay, which passed a security review, and differs in this:

- It makes **a new project of its own** (`deploybot-relay-` and random letters) and works in no other. It asks which billing account to use when there are several, and stops with the exact Google page when there is none.
- It can be run again after a break and goes on in the project it made.
- It reads everything back, as today, and stops if anything differs from what was meant.
- It ends with the address, the key's fingerprint, and one line, `deploybot-relay:…`, with the six values of the form. None is secret.

**`relay-setup.sh start …`** takes one argument, the relay's file as the console put it together. It:

1. checks the argument against the fields it knows, and that the project, server, key and address are the ones it finds in Google Cloud itself;
2. shows what will change against the file in use now: hosts, addresses, key fingerprints, passkeys, the approval page's address, the program's release;
3. asks the person to compare the host's key with the host's own output and the passkey with the approval page, and goes on only on a typed `yes`;
4. puts the start script on the server, reads it back and restarts the server;
5. waits for the start script to finish and shows its reason when it stopped.

**Passkeys stay as they are.** After the first start, the script keeps the passkeys that the relay already has, whatever the argument holds, so nobody pastes them again for another host. Adding or removing one is a command of its own, `relay-setup.sh passkeys`, which asks for the entry itself and shows what changes.

A new version of the relay is the `start` command of a newer release. The tab says when the relay's program is older than the server's.

**The present relay** was made in a shared project, not by this script. `make` never touches it. `start` works for it too, and is tried there only when Joe says so.

## Who may do what

| | Today | New |
|---|---|---|
| Set up, change and remove the relay; turn a host on again | the server's owner, for an organization they own | **an owner of the organization**, for that organization |
| Ask for a session, approve, read the log | as in `docs/spec-ssh-relay.md` | unchanged |
| Single commands on Deploybot's own server | the server's owner | unchanged |

- Every save still needs the account's passkey. Someone without one is sent to make it before step 1.
- The public demo's account is refused, as today.
- **One switch for the whole server**, on Server settings: who may set up an SSH relay, "Only me" (the default) or "Owners of every organization". It is checked on each request. Switched back, no new relay can be set up; those that exist keep working and can still be changed and removed. So the release changes nothing until the switch is turned, and a server that somebody else runs starts closed.
- People who may not set up a relay do not see the button. An admin sees that an owner can do it.

## API (v1.156)

| Route | Change |
|---|---|
| `GET`, `PUT`, `DELETE /v1/orgs/{id}/relay` | an owner of the organization, by the switch above for a first setup; still not from an agent, whose `GET` answers what it does today |
| `GET /v1/orgs/{id}/relay` | also `may_set_up`, and `release`, the server's version, for the commands. The own-server fields and scripts only for the server's owner |
| `POST /v1/hosts/{id}/ssh-access/on/terms`, `…/on` | an owner of the organization |
| `/v1/server-settings` | the switch, saved with a passkey like the others |

A server id that is already another organization's relay is refused, as today. Audit rows as today, and one for the switch. The hosts must be the organization's own, as today.

## Decisions (Joe, 2026-12-31: as recommended)

| # | Question | Recommendation |
|---|---|---|
| G1 | Who can set up a relay | **Every organization's owner, once you turn it on** in Server settings, after the trial below. Until then only you |
| G2 | Which cloud | **Google Cloud only.** The relay proves who it is with Google's own token and signs with Google's key service. A second cloud is a second build and a second review |
| G3 | Where it goes in the person's Google Cloud | **A new project of its own,** so nothing else there can reach the key, and removing the relay is deleting that project |
| G4 | Adding a host later | **One more paste into Cloud Shell,** as decided on 2026-12-31 in `docs/spec-ssh-turn-on.md`. With the passkey alone would be easier; it is worth a design of its own if people add hosts often |

## Not in this version

Other clouds; adding a host with the passkey alone; making the relay from the console with a Google sign-in, which would give Deploybot rights in the person's cloud; a relay shared by organizations; a price or a plan for it.

## Removing it

**Remove the relay** keeps its order: remove it in Deploybot, run the removal block on each host. For a relay in a project that the script made, a last line then links to that project's page in Google Cloud, where the person deletes it. For any other project the page never suggests that.

## Rollout and rollback

1. The security review of this design. What it changes for the person comes back to Joe.
2. Pull requests, each with its own security review: the setup script and the release bundle; the API with the switch; the console pages; the docs.
3. It builds on the relay that stays on (PR 514) and on the terminal (PR 513), and waits for both to be merged.
4. A server release, with the switch at "Only me".
5. **The trial:** Joe sets up a second relay with the guide, from his phone, for a test organization, and removes it again. His present relay is not touched.
6. Joe turns the switch. Only then do the public docs and the site say that users can have a relay.

Rollback: the switch, then the earlier server release. Relays that exist keep working under an earlier release, where only the server's owner can change them.

Docs in the same pull requests: `docs/relay.md`, `docs/spec-ssh-relay.md` (D4), `docs/ssh-access-security.md`, `api/README.md`, `api/docs/design.md`, `console/docs/design.md`, `mcp/docs/design.md` and the tool `how_to` (which gives the guide's link when an organization has no relay), `docs/contract-status.md`, `CHANGELOG.md`.

## Acceptance

1. From an iPhone, with the Google Cloud app and a host's browser terminal, a person who has never seen it gets from the button to a finished test session without help. The time is written down.
2. No command has a part to edit, and no release number, checksum or single value is typed.
3. Leaving the browser at each step and coming back, also after the page was dropped, goes on where it was.
4. `make`: stopped after each of its parts and run again, it ends with the same project and one relay. With no billing account it stops with the link and leaves nothing that costs money. It changes no other project.
5. `start`: a changed host key, address, project, approval page or program is shown before the `yes`. Without a `yes` nothing changes. An argument with an unknown field, another project's server or a broken text is refused.
6. A second `start` with another passkey in its argument keeps the relay's own passkeys and says so.
7. With the switch at "Only me", another organization's owner sees no button and is refused by every route. With it on, they reach their own organization's relay and no other. An admin, a member, a viewer, an agent and the demo account are refused in both cases.
8. An organization's owner never receives the fields and scripts of Deploybot's own server, and cannot add that host.
9. Two organizations with a relay each: neither sees the other's state, hosts, sessions or log, and a session in one does not block the other.
10. Joe's present relay works through the release with no step on his side.
11. Three languages, 390 px and wide, light and dark, keyboard and screen reader, beside Add a host.
12. The setup script is the same in two builds of a release, and is tested against a stand-in for `gcloud` in the change gates.
