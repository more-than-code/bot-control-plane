# Deleting without a passkey when the person has none (api-v1 v1.122)

Rev 2, 2026-12-27. DD `DEF-20261227-deleting-an-organization-forces-a-user-w-b3lk`. Tier 3: an API contract and a user-visible flow. No migration, no agent-protocol change, no MCP change. **Approved by Joe on 2026-12-27** (decision card "Yes, organizations and projects"). Implemented on dev. It changes the rule of `docs/spec-delete-passkey.md` (v1.96).

Direction from Joe, 2026-12-27, about the Delete organization dialog: "If a user has no setup for the passkey, we shall allow the user to delete organizations without passkey, since it's the user's responsibility. But we just let the user to type that organization name."

## Problem

Since v1.96 deleting an organization needs a passkey check. Someone who never set up a passkey types the name, and the button stays off until they add one, even for an organization with nothing in it.

For them the check protects little. Whoever holds their signed-in session can add a first passkey in the same dialog and pass (`docs/spec-delete-passkey.md`, "What this does not stop"). The check stops a thief only when the account already has a passkey.

## Decision by Joe

**Q1. Does deleting a project follow the same rule?** **Yes** (Joe, 2026-12-27). He first named organizations. The project dialog is the same, and deleting an organization deletes every project in it, so with organizations only, a person without a passkey could delete the whole organization but not one project in it.

## Decisions

| # | Decision | Source |
|---|---|---|
| D1 | A person with no passkey deletes with the typed name alone, whether or not the organization is empty. | Joe |
| D2 | A person with a passkey is asked for it, as today, also in a browser that can't use it. The server decides, not the page. | Joe named only people without one |
| D3 | An organization that holds a protected project still asks everyone, and someone without a passkey adds one first. The same for a protected project itself. | v1.103: a passkey before any change to a protected project |
| D4 | No copy button for the name. Typing it is what makes the person look at which one they are deleting. Pasting still works. | this spec; Joe asked |
| D5 | Every other passkey step stays: handing over ownership, giving the admin role, removing a database from backups, restore, move, backup storage, showing a secret. | not asked for |

## API (api-v1 v1.122)

`DELETE /v1/orgs/{id}` and `DELETE /v1/projects/{id}`, after the sign-in and role checks:

| Caller, console session | Before | After |
|---|---|---|
| Has a passkey, no current check | `403 step_up_required` | unchanged |
| Has a passkey, current check | deletes | unchanged |
| Has no passkey, nothing protected | `403 step_up_required` | deletes |
| Has no passkey, a protected project is touched | `403 step_up_required` | unchanged |
| Has no passkey, server without a console origin, nothing protected | `503 unavailable` | deletes |
| MCP session | `403 forbidden` | unchanged |

- "Has no passkey" is read from the database on the request, after a due removal of lost passkeys is carried out. If it can't be read, nothing is deleted.
- The audit row `org.delete` (`project.delete`) of such a delete carries the detail `passkey: "none"`.
- Request and success answers do not change.

Nobody can drop their passkey to skip the question: removing one asks for that passkey, and removing lost ones waits 24 hours (7 days for someone who can change a protected project) with a notice.

## Console

- **No passkey:** the dialog shows the text and the name field. The button turns on when the name matches. No passkey text and no Add a passkey button.
- **A passkey:** as today.
- **A protected project:** when the API asks for the passkey, the console's shared passkey question opens, offers to add one, and then deletes.
- `ConfirmAction` gets one optional property for this rule; handing over ownership, which uses the same component, keeps asking.
- No new sentences.

## What gets weaker

A stolen session of a person without a passkey deletes in one step instead of two, and the bell notice "a passkey was added" no longer appears on the way. Deleting ends the database backups of the projects in it; stored copies stay until they reach their age.

## Alternatives not chosen

- **Skip the passkey only for an empty organization.** Suggested first; Joe chose the simpler rule by person.
- **Drop the passkey for everyone.** It does protect people who have one.

## Acceptance and tests

- API: each row of the table, for the organization and the project; an old check and another session's check still fail for a person with a passkey; a failed read of the passkeys deletes nothing; the audit detail.
- Console: the dialog with no passkey, with one, and in a browser that can't use one while the account has one; a protected project; a phone-sized screen.
- Gates: the ones the path map selects (`go`, `db`, `console`).

## Release and rollback

One pull request in bot-control-plane, no order and no setting. Rolling back brings the old question back. The code change updates `docs/contract-status.md`, `CHANGELOG.md`, `docs/spec-delete-passkey.md`, the threat table in `docs/spec-database-backup.md` and both design docs.
