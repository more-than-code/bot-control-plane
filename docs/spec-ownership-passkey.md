# A passkey check before handing over ownership (api-v1 v1.109)

Rev 2, 2026-12-26. DD `DEF-20261226-handing-over-ownership-gets-around-the-p-58iv`. Tier 3: an API contract and a user-visible flow. No migration, no agent-protocol change, no MCP change. **Approved by Joe on 2026-12-26** (decision card "Approve, admins too": Q1 A). Implemented on dev.

Direction from Joe, 2026-12-26 (decision card "Should Deploybot ask for the passkey before someone hands ownership of a project or organization to another person?"): "Yes, ask for the passkey", described there as "Making someone an owner needs the passkey first."

## Problem

Deleting a project or an organization asks for a passkey (v1.96, `docs/spec-delete-passkey.md`). Handing it to someone else does not. So a stolen session gets past the check in three steps, each answered 200 today:

1. add an account the thief controls as a member;
2. make that account the owner (`POST /v1/projects/{id}/transfer-ownership` or `POST /v1/orgs/{id}/transfer-ownership`);
3. sign in as that account, add its own first passkey, and delete.

Found in the review of PR 252, which showed it with a test.

**What protected projects already cover.** PR 285 (v1.103) asks for the passkey before any member change on a project marked Protected, and before adding a member, changing a role or handing over an organization that holds one. Removing an organization member asks nothing there. Every other project and organization keeps the gap. This spec closes it for all of them, whether or not anything is marked Protected.

## Decision by Joe

**Q1. Does giving someone the admin role ask for the passkey too?** **Yes** (Joe, 2026-12-26). The first card settled only owners.

An admin can't delete a project, but can do other things that ask for a passkey, with a passkey of their own: remove a database from backups, restore over a database, and (as an admin of the project itself) show its saved secrets. An organization admin can also change where backups are stored. So the same three steps work with "admin" in place of "owner".

| | A. Admins too (recommended) | B. Owners only |
|---|---|---|
| A thief with a stolen session | Can't make their own account an owner or an admin | Can't delete, but can still remove backups or read secrets through an admin account of their own |
| Daily use | One prompt when someone is made an admin, which is rare. Adding a viewer or a member asks nothing. | One prompt when ownership changes hands |

A is recommended: it closes the same way around for the other passkey steps, at the cost of a rare tap.

## Decisions

| # | Decision | Source |
|---|---|---|
| D1 | Both handovers ask, for every project and organization. | Joe's card |
| D1a | Giving the admin role asks too, by adding, by a role change or by an invite link, in projects and organizations. | Q1 |
| D2 | The check is the one that exists: 5 minutes, in that browser session. Deleting uses the same one, so a stricter check here would protect nothing more. | v1.81, v1.96 |
| D3 | An owner without a passkey adds one first, as for deleting. | v1.96; "needs the passkey first" |
| D4 | The person who receives the role is not asked. The check is about who gives it. | this spec |
| D5 | The order is: signed in, then the role, then a readable request, then the passkey. Someone without the role gets today's answer and is never asked. | v1.96; backup storage |
| D6 | On a protected project, or an organization that holds one, the guard of v1.103 runs first and keeps its own message. Both accept the same check, so nobody is asked twice. | fits PR 285 |

## API (api-v1 v1.109)

| Route | Answers `403 step_up_required` without a current check | Message |
|---|---|---|
| `POST /v1/projects/{id}/transfer-ownership` | always | "confirm with your passkey to hand over a project" |
| `POST /v1/orgs/{id}/transfer-ownership` | always | "confirm with your passkey to hand over an organization" |
| `POST /v1/projects/{id}/members`, `PATCH /v1/projects/{id}/members/{user_id}`, `POST /v1/projects/{id}/invites`, `POST /v1/orgs/{id}/members`, `PATCH /v1/orgs/{id}/members/{user_id}` | when the body's `role` is `admin` | "confirm with your passkey to make someone an admin" |

| | Before | After |
|---|---|---|
| Request and success answer | as today | unchanged |
| Session without a check | works | `403 step_up_required`; nothing changes, and the route's usual audit row is written as denied |
| MCP session | `403 forbidden` | unchanged |
| Server without a console origin (passkeys not available) | works | `503 unavailable`, as for the other passkey steps |

The only known caller is the console, which ships in the same binary. A tab left open from before the release shows the refusal's text; after a reload it asks for the passkey.

## Console

1. **Transfer ownership of an organization**: the dialog that exists says "This asks for your passkey first."; tapping Transfer ownership opens the passkey prompt, then hands it over.
2. **Transfer ownership of a project**: today one tap does it with no question. It gets the same dialog as the organization: "Make {name} the owner? You become an admin." and the passkey line. In both, nobody is chosen until the person picks someone.
3. Someone without a passkey sees why one is needed and an Add passkey button in the dialog. Cancelling the prompt changes nothing.
4. Add member, Invite link and Change role ask in the same way when the role is Admin, and stay as they are for the other roles.
5. New text comes in English, Simplified and Traditional Chinese. Tried on a phone-sized screen.

It reuses `ConfirmAction` with its passkey option, `PasskeyStep` and `PasskeyNote`.

## What this does not stop

- A stolen session of a person who has **no** passkey can add a first one and then pass. Not new: it applies to every passkey step since v1.81.
- A stolen session can ask to remove all passkeys ("I lost my passkeys"), wait 24 hours, or 7 days for someone who can change a protected project, add its own and then pass. The bell and an email tell the person, who can cancel it during that time (`docs/spec-protected-projects.md`).
- A stolen session inside the 5 minutes after the person used their passkey passes too, as for deleting. Protecting the project does not change that.
- An admin invite made before the release still works until it expires or is revoked.
- On a project that is not marked Protected, a stolen session can still deploy and edit. Marking it Protected is the answer to that (`docs/spec-protected-projects.md`).

## Alternatives not chosen

- **Ask before adding any member.** A viewer or a plain organization member can do none of the passkey steps, and the handover that would follow asks anyway.
- **A prompt of its own each time, like turning protection off (v1.103, D13).** Deleting itself accepts the 5-minute check, so the thief would simply delete.
- **A waiting time before the new owner can delete.** It needs a table, a notice and a way to undo it, for a case the passkey already stops.

## Acceptance and tests

- API, for each route in the table: without a check it answers `step_up_required`, changes nothing and writes the denied audit row; with a check it works; a check older than 5 minutes or from another session does not count; a person without the role gets today's answer; an MCP session stays `forbidden`; a bad request does not ask.
- The three steps of the defect, as one test for a project and one for an organization, fail at the handover. Written first, to fail on today's code.
- `admin` asks in all five routes, the other roles do not, and accepting an admin invite does not.
- A protected project answers with v1.103's message, and one check passes both.
- Console: the dialog with a passkey, without one, and in a browser that cannot use one; a cancelled prompt; a refusal from the API.
- Gates: the ones the path map selects (`go`, `db`, `console`).

## Build, release and rollback

One pull request in bot-control-plane, on `dev` after PR 285 and the console part of protected projects have merged, because all three touch the same routes and member pages. No setting and no order at release. Rolling back removes the check and needs nothing else. The code change also updates `docs/contract-status.md`, `CHANGELOG.md`, `docs/spec-delete-passkey.md` and both design docs.
