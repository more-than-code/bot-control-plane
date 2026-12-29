# A passkey check before deleting a project (api-v1 v1.96)

Rev 2, 2026-12-26. DD `DEF-20261225-deleting-a-project-ends-its-database-bac-7r1l`. Tier 3: an API contract and a user-visible flow. No migration, no agent-protocol change, no new MCP tool. **Approved by Joe on 2026-12-26** (decision card "Approve, include organizations"). **Changed by v1.122** (Joe, 2026-12-27, `docs/spec-delete-without-passkey.md`): someone who has no passkey deletes with the typed name alone, unless the project is protected or the organization holds a protected one.

Direction from Joe, 2026-12-26 ("Yes to both", to "Should deleting a project ask for a passkey? I suggest yes, because it also ends the project's database backups"): deleting a project asks for a passkey.

## Problem

Removing one database from backups needs a passkey check (`docs/spec-database-backup.md`, "A stolen session thins out the backups"). Deleting the whole project does not: `DELETE /v1/projects/{id}` needs only a signed-in project owner or organization owner. It stops the backups of every database in the project, and every stored copy is deleted when it reaches its age. So a stolen session gets past the check by deleting the project instead of the database.

Deleting an organization is the same gap one level up: `DELETE /v1/orgs/{id}` deletes every project in it, and asks for no passkey either.

## Decision by Joe

**Q1. Does deleting an organization ask for the passkey too?** **Yes** (Joe, 2026-12-26). Otherwise the check on projects could be skipped by deleting the organization that holds them.

## Decisions

| # | Decision | Source |
|---|---|---|
| D1 | Every project deletion asks, whether or not the project has databases. The rule is easy to know, and deleting a project also removes its public addresses and its access to hosts. | Joe's yes was to "deleting a project", without a condition |
| D2 | The check is the one that exists: it lasts 5 minutes in that browser session, so a person who has just used their passkey is not asked again. | api-v1 v1.81 |
| D3 | Typing the name stays. It guards against the wrong project; the passkey guards against the wrong person. | this spec |

## API (api-v1 v1.96)

1. `DELETE /v1/projects/{id}` answers `403 step_up_required`, "confirm with your passkey to delete a project", unless the session has a current passkey check. Nothing changes on a refusal.
2. `DELETE /v1/orgs/{id}` does the same, with "confirm with your passkey to delete an organization" (Q1).
3. The order is: signed in, then the role, then the passkey. Someone without the role gets today's answer and is never asked for a passkey. A refusal for the passkey writes the audit row `project.delete` or `org.delete` as denied, with `step_up_required`.

| | Before | After |
|---|---|---|
| Request | no body | unchanged |
| Success | `200`, no data | unchanged |
| Session without a check | deletes | `403 step_up_required` |
| MCP session | `403 forbidden` | unchanged |
| Server without a console origin (passkeys not available) | deletes | `503 unavailable`, as for the other passkey steps |

The only known caller is the console, which ships in the same binary. A tab left open from before the release shows the refusal's text; after a reload it asks for the passkey.

## Console

4. **Delete project** (project Settings): the dialog keeps the typed name. It says "This asks for your passkey first.", as the other dialogs do; tapping Delete project opens the passkey prompt, then deletes. Someone without a passkey sees why one is needed and an Add passkey button in the dialog, as when removing a database. Cancelling the prompt deletes nothing and leaves the dialog open with the name still typed.
5. **Delete organization** (organization Settings): the same (Q1).
6. When the API refuses, the project dialog closes and the reason shows on the page, as for an organization today; opening it again asks for the passkey.
7. The project dialog also says what the check protects: "Its database backups stop, and each stored copy is deleted when it reaches its age."
8. New text comes in English, Simplified and Traditional Chinese.

It reuses `PasskeyStep` and `PasskeyNote`. `ConfirmAction` gets one optional property for the check, so its other uses stay as they are.

## What this does not stop

A stolen session of a person who has **no** passkey can add a first one and then pass the check. That limit is not new: it applies to every passkey step since v1.81, and the bell tells the person when a passkey is added. Having a passkey on the account closes this one.

Closed since v1.109: a stolen session could also add a member and hand over ownership of the project or organization, which asked for no passkey; the new owner then deleted with their own (found in the review of PR 252, DD `DEF-20261226-handing-over-ownership-gets-around-the-p-58iv`). Handing over ownership and giving the admin role now ask too: `docs/spec-ownership-passkey.md`.

Revoking a host still needs no passkey. It stops backups on that host, but the stored copies stay.

## Alternatives not chosen

- **Ask only when the project has databases with backups.** One tap less for the others, but the rule then depends on something the person may not know, and a deletion could race a database being added.
- **Keep the backups after a project is deleted.** It would need an owner, a place to show them and a way to delete them. That is a different feature.

## Acceptance and tests

- API: project and organization deletion without a check answer `step_up_required`, delete nothing and write the denied audit row; with a check they work; a check older than 5 minutes, or from another session, does not count; a person without the role gets the same answer as today; an MCP session stays `forbidden`.
- Console: the dialog with a passkey, without one, and in a browser that cannot use one; a cancelled prompt; a refusal from the API asks again. Tried on a phone-sized screen.
- Gates: the ones the path map selects (`go`, `db`, `console`).

## Release and rollback

One pull request in bot-control-plane. No order to follow and no setting. Rolling back to the earlier server removes the check and needs nothing else. The code change also updates `docs/contract-status.md`, `CHANGELOG.md`, the threat table in `docs/spec-database-backup.md` and both design docs.
