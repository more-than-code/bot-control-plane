# Protected projects: a passkey before any change (api-v1 v1.103, migration 0063)

Rev 1, 2026-12-26. **Approved by Joe on 2026-12-26** (decision card "Approve, ask on changes only": Q1 A, with Q2 and Q3 as recommended). The build waits for the security review of this spec; no code yet. Defect Drainer `DEF-20261226-protected-projects-a-passkey-before-any-n5ok` (requirement, P2). Tier 3: new api-v1 routes and refusals, a migration, two MCP tools and a new user-visible flow. bot-control-plane only; bot-agent and the agent protocol do not change.

Direction from Joe, 2026-12-26 (project chat, by voice, with a screenshot of the Deploybot project's Catalog & services tab): "some attackers can just click on the edit MCP, edit that service … this also should be guarded … how about we just put that security layer on this Deploybot project, instead of just some single entry, single pages. Like that settings." Then, asked whether the project should move out of the More Than Code organization: "we don't move it … we just make it marked as protected", and "protected means it [is an] actual security layer. Imposed on it."

## Problem

The project `deploybot` in the organization More Than Code holds the catalog entries `api`, `mcp` and `migrate`: the running Deploybot itself. Whoever can change that project can replace the API with another image, and that image starts with the secrets key and the database.

Today a change to it needs only a signed-in session with the role, or an agent (MCP) connection of such a person. A passkey is asked for a few single steps: showing a saved secret (v1.81), deleting a project or organization (v1.96), removing a database from backups, restoring or moving a database, and changing backup storage. Editing an entry, deploying, stopping, removing, changing env values, routes, files or members ask for nothing more.

So these get all the way in:

- a stolen session cookie, or a signed-in browser left open;
- a stolen sign-in (Google, GitHub or email), which makes a new session;
- an agent connection that is stolen, or an agent that is misled by text it read.

## What Joe gets

A project can be marked **Protected**. For a protected project the server refuses every change unless the person has just passed a passkey check, whichever door the change comes through:

| Door | Today | Protected |
|---|---|---|
| Console | role | role, then the passkey check (5 minutes, as today's passkey steps) |
| API called directly with the session cookie | role | the same refusal: it is enforced in the API, the console only shows the prompt |
| Agent over MCP | role of the person | refused, unless the person approved an **unlock** for that agent with their passkey (below) |
| `deploybot` CLI | it only signs in and out (`login`, `logout`) and changes nothing | unchanged |

Reading stays as it is (Q1). Secret values already need the passkey.

The Deploybot project is the first one marked, by Joe, in its Settings, after the release. It stays in More Than Code (Joe, 2026-12-26).

## Decisions for Joe

**Q1. Is the passkey asked when the project is opened, or when something is changed?** **Only on a change** (Joe, 2026-12-26).

| | A. Only on a change (recommended) | B. Also when it is opened |
|---|---|---|
| What a thief with a session sees | The entries, their settings, env key names, logs, deploy history. Never a secret value. | Nothing of the project |
| What they can do | Nothing | Nothing |
| Joe's daily use | Looks freely; one prompt when he changes something | A prompt each time he opens the project after 5 minutes away |
| Agents | Watch the services, read logs and problems as today | Reading over MCP must be refused too, or the lock is only on one door (a session can approve a new agent connection and read through it). So release checks, problem triage and the daily reads by agents each need an unlock from Joe. |

A is recommended because the damage Joe named is a change, B costs a prompt for every look and stops agents from watching the one service that matters most. B can be added later without undoing A.

**Q2. How does a release get through?** Releases deploy `migrate`, `api` and `mcp` through the MCP tools on Joe's yes.

| | A. One unlock per release, for 30 minutes (recommended) | B. Approve an exact list |
|---|---|---|
| What Joe approves | "Claude (this connection) may change the project Deploybot for 30 minutes", with the agent's reason, such as "Release v0.2.64" | Each step: entry, action and image digest |
| Rollback when the release goes wrong | Covered: the same unlock still holds, also when the console page is broken | Needs a second approval, which may be impossible at that moment |
| If the agent connection is misused during it | It can make other changes to this one project until the time is up | Only the listed steps |
| Size | One table, two tools, one page | The same, plus a list format for every kind of change, and Joe can't check a digest by eye anyway |

A is recommended, mainly for the rollback row.

**Q3. Who can use it?** Recommended: a switch in every project's Settings, for the project's owner and the organization's owner, with the Deploybot project as the first. It costs no more than a rule for one project, and other products on Deploybot have the same worry. (The coordinator's suggestion, not Joe's words.)

## Decisions

| # | Decision | Source |
|---|---|---|
| D1 | `protected` is a flag on the project. Turning it on or off needs the role (project owner or organization owner) and a current passkey check, in a console session. Never over MCP, in neither direction. Turning it on therefore needs a passkey on the account. | Joe: "marked as protected"; Q3 |
| D2 | Enforced in the API, for every route in the table "What is guarded", and proved by a test that walks the route list (Acceptance). | Joe: "actual security layer" |
| D3 | The check is the existing one (v1.81): 5 minutes, for that console session. No new kind of check. | as v1.96 |
| D4 | The order is signed in, role, then passkey. Someone without the role gets today's answer and never learns the project is protected. | as v1.96 |
| D5 | Agents: a change to a protected project is refused with the new code `project_protected` and a sentence that names the next step, unless an unlock is open for that agent connection. | Q2 |
| D6 | An unlock is stored in the database, so it survives the API restart that a release causes. It names one project, one person and one agent connection (the OAuth grant), lasts 30 minutes from the approval, and cannot be extended; a new one needs a new approval. One per project at a time. The person can end it early. | Q2 |
| D7 | Inside an unlock the agent can do what it can do today on an unprotected project, and nothing more. The privileged steps stay the person's. | existing rule |
| D8 | Proposals stay open to agents without an unlock (asking for a secret value or a file, a setup, copy, database, restore, move or removal request, connecting a registry): they change nothing until the person acts. When the request touches a protected project, the person's Approve or Save asks for the passkey. | existing rule |
| D9 | What Deploybot does on its own is not asked: the agent's automatic restart and rollback of an unhealthy service, scheduled backups, health checks, problem emails. | this spec |
| D10 | Members: every member and every organization owner or admin who changes a protected project needs their own passkey. Adding a member, changing a role and handing over ownership are guarded like any other change. | closes DD 58iv for protected projects |
| D11 | When a person who can change a protected project starts the 24-hour removal of all their passkeys (v1.81), they also get an email, if mail is on. The bell notice stays. | this spec |
| D12 | The Server settings page (v1.102) keeps its own rule: a fresh check each time it opens. Nothing in it changes. | PR 273 |

## What is guarded

**The project.** Every route under `/v1/projects/{id}/…` that is not a read, for a protected project:

| Area | Changes |
|---|---|
| Catalog | create, edit, clone, delete an entry; its permissions |
| Running | deploy, run, stop, restart, rollback, remove an entry; remove a service's containers |
| Addresses | an entry's routes |
| Env and secrets | create, edit, delete an env set; set, delete, generate or regenerate a value; an entry's private keys |
| Files, registries, images | save or delete a managed file; add or remove a registry login; connect GitHub; delete an image version |
| Databases | add, change or remove a database (removal and shorter keeping already ask) |
| Members | add, change, remove a member; invites; join tokens; hand over ownership |
| Settings | rename; delete (already asks); protection itself |
| Services | rename a service, change its health checks (`/v1/services/{id}`, when the service belongs to the project) |

Not guarded, on purpose, each named in the code's exemption list: reads that use POST (logs, status, readiness, parse), running an extra backup or a restore test, and creating the proposals of D8.

**The hosts it runs on.** A host on which a protected project has `deploy` access is a guarded host. Otherwise the lock could be walked around through the host: changing its policy, its files or its addresses, or giving another project access to it. Guarded for such a host: host access (grant, change, remove), host policy, host files (save, apply), edge settings, rename, revoke credential, remove, image clean-up, alert settings, and agent upgrade. Agent upgrade is the only one of these an agent can do today; it needs an unlock of a protected project on that host.

**The organization around it.** In an organization that has a protected project: adding a member, changing a member's role and handing over the organization (an organization owner or admin acts as admin on every project in it); assigning a domain to a protected project or deleting a domain that is assigned to one. Deleting the organization and changing backup storage already ask.

## Unlock for an agent

```
agent (MCP)                        API                                  Joe's phone (console)
-----------                        ---                                  ---------------------
deploy_entry{…} ─────────────────▶ 403 project_protected
request_unlock{project,
  reason} ───────────────────────▶ stores the request (id hashed)
  ◀── request_id, url, expires_at
posts the link in chat
                                                                        opens /unlock/<id>
                                   GET …/page ◀──────────────────────── "Claude asks to change the project
                                                                         Deploybot for 30 minutes.
                                                                         Reason: Release v0.2.64"
                                   POST …/approve ◀──────────────────── passkey prompt, then Approve
                                   unlock open until T+30 min
get_unlock_request ──▶ approved, until T+30
deploy_entry{…} ─────────────────▶ works, audited with the unlock's id
```

- The link works once, for one hour, for the person who the agent connection belongs to. Approving needs a role that may change the project (not only the owner's) and a current passkey check. Decline needs no check.
- The page shows the agent's name as the consent page does, the project, the time, and the reason as plain text. The reason is the agent's words: shown as data, never as a link.
- While an unlock is open the project page shows "Claude can change this project until 10:42" with **Lock now**. Lock now needs no passkey, because it only closes.
- Approval, each change made under it, the end and Lock now are audited. The project's owners get a bell notice when one is approved.
- The agent's own later calls (rollback, restart, a second deploy) use the same unlock until it ends.

**Releases.** The release thread asks for the unlock when Joe says yes to the release, posts the link, and deploys `migrate`, `api` and `mcp` after he approves. The unlock outlives the API's restart (D6). If the 30 minutes run out, it asks again. The same unlock covers upgrading the agent on the host. The release steps in the Ops handoff and the release notes of each repo get this added by the build.

## API (api-v1 v1.103)

| Route | Change |
|---|---|
| `GET /v1/projects`, `GET /v1/projects/{id}` | Add `protected` (bool). The single read adds `unlock`: `null`, or `{"until", "client_name"}` while one is open. |
| `PUT /v1/projects/{id}/protection` | New. `{"protected": true}`. Project owner or organization owner, passkey check, console session only. `200` with the project. |
| every guarded route | For a protected target without a check: console session `403 step_up_required`, "confirm with your passkey to change a protected project"; agent session without an unlock `403 project_protected`, "this project is protected: ask the person to unlock it with request_unlock". Nothing changes on a refusal; the audit row is written as denied. |
| `POST /v1/projects/{id}/unlock-requests` | New. Agent sessions only. `{"reason"}` (1 to 200 characters). `201 {"request_id", "url", "expires_at"}`. Refused for a project that is not protected (`conflict`), and limited per person. |
| `GET /v1/unlock-requests/{request_id}` | New. The asking person's sessions. State `pending`, `approved` (with `until`), `declined`, `expired`, `ended`. |
| `GET /v1/unlock-requests/{request_id}/page` | New. Console only. |
| `POST /v1/unlock-requests/{request_id}/approve`, `…/decline` | New. Console only; approve needs the passkey check. |
| `DELETE /v1/projects/{id}/unlock` | New. Console only, any role that may change the project. Ends the open unlock. |

| | Before | After |
|---|---|---|
| A change to an unprotected project | works | unchanged |
| A change to a protected project, console, no check | works | `403 step_up_required` |
| The same, agent | works | `403 project_protected`, or works inside an unlock |
| Server without a console origin (passkeys not available) | works | `503 unavailable`, as the other passkey steps; protection cannot be turned on there |

`project_protected` is a new error code (status 403). Each new route says its `delegated` policy in `contractRoutes` and joins `delegated_routes_test.go`.

## Database (migration 0063)

- `app.projects`: `protected boolean not null default false`.
- `app.unlock_requests`: id hash, project, person, grant, reason, created, expires, state, decided at, `unlock_until`, ended at. Deleted with the project, the person or the grant: removing the agent's connection ends its unlock.
- Grants for `deploybot_api`, a test as that role, and the down file, as the skill `deploybot-api-change` asks. Up, down and up again are run by the author and the reviewer.

## MCP

Two tools: `request_unlock` (project, reason) and `get_unlock_request`. `list_projects` shows `protected`. Every changing tool passes the refusal on with its sentence, so an agent that meets it knows to ask. No tool turns protection on or off, approves an unlock or ends one. The server instructions are at their length limit, so the rule is explained in the tool descriptions.

## Console

- A **Protected** badge beside the project's name, and in the project menu.
- Settings gets a section "Protection": what it does in two sentences, the switch, and who can change it. Turning it on or off asks for the passkey; someone without one sees why and an Add passkey button.
- Every action on a protected project asks for the passkey when the session has no current check, then carries on. It is done in one shared place (`$lib/passkey-step` and `$lib/request-refusal`, which handle `step_up_required` today), not page by page, with `PasskeyStep` and `PasskeyNote`.
- `/unlock/{id}`: a stand-alone approve page from the kit's approval pieces, like `/remove/{id}`.
- The open-unlock line with Lock now, on the project page.
- Guarded host and organization pages ask the same way.
- All new text in English, Simplified and Traditional Chinese. Tried on a phone-sized screen.

No new kit piece is expected. If one is missing, it is filed in the Product Kit project and that part waits.

## Getting back in

| What went wrong | Way back |
|---|---|
| The phone is lost, the passkey is synced (iCloud Keychain, Google Password Manager) | Any other device on that account |
| Every passkey is lost | The v1.81 path: ask to remove all passkeys, wait 24 hours, add a new one. During that day nobody can change the protected project through Deploybot, neither Joe nor an agent. |
| A change cannot wait a day, or passkeys stop working (the console origin setting is lost) | A shell on the server's host, as root: one statement, written in `api/README.md` next to the owner step, sets `protected` to false. It is the only way around, and whoever has root there owns the server anyway. Today that is Joe's laptop or the Ops session; the phone path is the break-glass relay of the computerless plan, which is not built. |
| A deploy leaves the new API unhealthy | The agent on the host puts the previous container back by itself when the new one does not become healthy (the default, `on_deploy_failure` `rollback`); that needs neither the API nor a passkey (D9). The build checks that `api` and `mcp` keep that default and have a health check. |
| The API runs but the console is broken, so no page can approve anything | The release's unlock is still open: the agent rolls back over MCP. This is why the unlock lasts 30 minutes and is not a list of steps (Q2). After it ends: the host shell. |
| The API does not start at all | As today, with or without protection: start the previous container on the host (Ops handoff). |

## What this does not stop

- **Root on the host.** It reads the settings file and the database.
- **The account and a device together.** Someone who has Joe's sign-in and an unlocked device with his passkey passes every check.
- **The five minutes.** A stolen session cookie used within 5 minutes of Joe's own check, in that same session, passes. Asking for every single change would close it and cost a prompt per click; not proposed.
- **An open unlock.** A misused agent connection can change that one project until the unlock ends (Q2).
- **The 24-hour removal.** A thief with a session can start it. Joe is told by the bell and by email (D11) and cancels it from any session; unseen for a day, the thief adds their own passkey.
- **A member without a passkey.** A stolen session of such a member can add a first passkey and pass. Members of a protected project should each have one.
- **The image itself.** A bad image pushed to the registry and then deployed by Joe is outside this.
- **Other projects on the same host** are held apart by the host's policy file, which only root changes on the host; changing it from the console is guarded above.
- **Unprotected projects** are as today. DD 58iv stays open for them.

## Alternatives not chosen

- **Move the project to its own organization.** Not chosen by Joe. A stolen sign-in of Joe's reaches it there too; the host would have to move with it; and nothing moves a project between organizations today.
- **Guard only the Deploybot project, by a server setting.** The same work in the API and console, for one user.
- **Refuse agents completely on a protected project.** Releases would go back to Joe's hands, against the computerless plan.
- **A longer or renewable unlock.** A standing unlock is no lock.

## Acceptance and tests

- A test walks `contractRoutes`: every route that is not a GET and has a project, service, host or organization in its path is either guarded or on a named exemption list with its reason. A new route fails the test until it is placed.
- For each guarded area: without a check nothing changes and the denied audit row is written; with a check it works; a check older than 5 minutes or from another session does not count; a person without the role gets today's answer.
- Agents: refused without an unlock; work inside one; another agent connection of the same person is refused; another project is refused; the unlock ends at its time, on Lock now, and when the connection is removed; it holds across an API restart (store test against the database).
- Turning protection on and off: role, passkey, console only; refused over MCP.
- D8: each approve page asks when its target is protected. D9: automatic actions run unasked.
- Console: each state of the Settings section, the prompt on an action, the unlock page (pending, approved, expired, declined, wrong person), Lock now; three languages; phone size.
- Gates: the ones the path map selects (`go`, `db`, `console`), and the migration up, down, up.

## Build, release and rollback

Two pull requests: the API, store, migration and MCP tools; then the console. The switch is off for every project until someone turns it on, so the release needs no order and changes nothing by itself. After it, Joe turns it on for the Deploybot project; the release after that is the first to use an unlock.

Rolling the server back to an earlier version removes the check: the older API does not know the flag. The down file drops the column and the table. Rolling back is itself a change to the protected project, so it needs the passkey or an unlock.

The code change also updates `docs/contract-status.md`, `CHANGELOG.md`, both design docs, `api/README.md` (the way around), `AGENTS.md` (releases ask for an unlock) and `console/docs/i18n-terms.md`.
