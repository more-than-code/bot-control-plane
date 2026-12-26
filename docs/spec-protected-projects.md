# Protected projects: a passkey before any change (api-v1 v1.103, migration 0063)

Rev 3, 2026-12-26. Rev 1 was **approved by Joe on 2026-12-26** (decision card "Approve, ask on changes only": Q1 A, with Q2 and Q3 as recommended). Rev 2 answers the security review of rev 1 (comment on PR 274): it keeps what Joe approved and closes the ways around it that the review found; removing a passkey joined D13 after the review of rev 2. Rev 3, on Joe's word, names the three ways back in, the command for the host, and a public Docs page. Joe answered **Q4 on 2026-12-26: 7 days** (decision card), so nothing waits for him. Built: the API, migration 0063 and the MCP tools in PR 285, the console in the pull request after it. Defect Drainer `DEF-20261226-protected-projects-a-passkey-before-any-n5ok` (requirement, P2). Tier 3: new api-v1 routes and refusals, a migration, a new mode of the server binary, two MCP tools and a new user-visible flow. bot-control-plane, plus one Docs page in deploybot-site; bot-agent and the agent protocol do not change.

Direction from Joe, 2026-12-26 (project chat, by voice, with a screenshot of the Deploybot project's Catalog & services tab): "some attackers can just click on the edit MCP, edit that service … this also should be guarded … how about we just put that security layer on this Deploybot project, instead of just some single entry, single pages. Like that settings." Then, asked whether the project should move out of the More Than Code organization: "we don't move it … we just make it marked as protected", and "protected means it [is an] actual security layer. Imposed on it."

## Problem

The project `deploybot` in the organization More Than Code holds the catalog entries `api`, `mcp` and `migrate`: the running Deploybot itself. Whoever can change that project can replace the API with another image, and that image starts with the secrets key and the database.

Today a change to it needs only a signed-in session with the role, or an agent (MCP) connection of such a person. A passkey is asked for a few single steps: showing a saved secret (v1.81), deleting a project or organization (v1.96), removing a database from backups, restoring or moving a database, and changing backup storage. Editing an entry, deploying, stopping, removing, changing env values, routes, files or members ask for nothing more.

So these get all the way in:

- a stolen session cookie, or a signed-in browser left open;
- a stolen sign-in (Google, GitHub or email), which makes a new session;
- an agent connection that is stolen, or an agent that is misled by text it read.

Protection stops the first and the third. It stops the second for as long as the passkeys cannot be replaced by the sign-in alone; how long that is, is Q4.

## What Joe gets

A project can be marked **Protected**. For a protected project the server refuses every change unless the person has just passed a passkey check, whichever door the change comes through:

| Door | Today | Protected |
|---|---|---|
| Console | role | role, then the passkey check (5 minutes, as today's passkey steps); a few steps that outlast those 5 minutes ask every time (D13) |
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

**Q4 (new in rev 2). How long does replacing lost passkeys take, for a person who can change a protected project?** Today anyone with a session can ask to remove all their passkeys, and after 24 hours add a new one (v1.81). So a stolen sign-in gets into a protected project after 24 hours that Joe does not notice, and the email about it would go to the mailbox the thief may hold.

| | A. 7 days (recommended) | B. Never without the host | C. Keep 24 hours |
|---|---|---|---|
| A thief with Joe's sign-in | Needs 7 days in which Joe never opens the console and no other owner reads the notice | Never gets in this way | Gets in after one unseen day |
| Joe after losing every passkey | Waits 7 days, or uses the host | Only the host: a laptop or the Ops session, which the computerless plan retires | Waits one day |

A is recommended, together with a second passkey on a second device or a hardware key, so that the wait is never needed. It applies only to people who can change a protected project; everyone else keeps 24 hours.

**Joe chose A, 7 days, on 2026-12-26** (decision card "Choose how long replacing lost passkeys takes on protected projects"). Where this spec says "Q4's wait", it is 7 days.

## Decisions

| # | Decision | Source |
|---|---|---|
| D1 | `protected` is a flag on the project. Turning it on or off needs the role (project owner or organization owner) and its own passkey prompt (D13), in a console session. Never over MCP, in neither direction. Turning it on therefore needs a passkey on the account. | Joe: "marked as protected"; Q3 |
| D2 | Enforced in the API, where the change is carried out, and proved by a test that walks every route that is not a GET (Acceptance). A change that is planned in one call and carried out in another (`POST /v1/confirmations/{id}`) is checked at the second call, for the session or connection that makes it; a plan made earlier, inside a check or an unlock, carries nothing. | Joe: "actual security layer"; review H3 |
| D3 | The check is the existing one (v1.81): 5 minutes, for that console session. No new kind of check. | as v1.96 |
| D4 | The order is signed in, role, then passkey. Someone without the role gets today's answer and never learns the project is protected. | as v1.96 |
| D5 | Agents: a change to a protected project is refused with the new code `project_protected` and a sentence that names the next step, unless an unlock is open for that agent connection. | Q2 |
| D6 | An unlock is stored in the database, so it survives the API restart that a release causes. It names one project, one person and one agent connection (the OAuth grant), lasts 30 minutes from the approval, and cannot be extended; a new one needs a new approval. One per project at a time. The person can end it early. | Q2 |
| D7 | Inside an unlock the agent can do what it can do today on an unprotected project, and nothing more. The privileged steps stay the person's. | existing rule |
| D8 | Proposals stay open to agents without an unlock (asking for a secret value or a file, a setup, copy, database, restore, move or removal request, connecting a registry): they change nothing until the person acts. When the request touches a protected project, a guarded host or the organization around one, the person's Approve or Save asks for the passkey. The same holds for approving a host's enrolment with access for a protected project, the return from GitHub that saves a registry login, and accepting an invite. | existing rule; review H3, M2 |
| D9 | What Deploybot does on its own is not asked: the agent's automatic restart and rollback of an unhealthy service, scheduled backups, health checks, problem emails. | this spec |
| D10 | Members: every member and every organization owner or admin who changes a protected project needs their own passkey. Adding a member, changing a role and handing over ownership are guarded like any other change. The Protection section lists everyone who can change the project and marks who has no passkey; turning protection on warns about them; and when such a person adds their first passkey, the project's owners get a bell notice and an email. | closes DD 58iv for protected projects; review M3 |
| D11 | When a person who can change a protected project asks to remove all their passkeys without a check (v1.81), the wait is Q4's, and the notice goes by bell and by email to them and to the project's other owners. The email is a help, not a lock: with a stolen email sign-in the thief can delete it. | Q4; review H1 |
| D12 | The Server settings page (v1.102) keeps its own rule: a fresh check each time it opens. Nothing in it changes. | PR 273 |
| D13 | Five steps get their own passkey prompt, for that one action, used once; the shared 5 minutes do not count for them: turning protection on or off, approving an unlock, adding a passkey to an account that has one, removing a passkey, and D14's steps. Otherwise a stolen cookie used inside Joe's 5 minutes could make itself permanent, for one by removing every passkey and adding its own as the first. The answer to a prompt is bound to the session, the action and its target (this project, this request, this passkey). Each sends a bell notice and an email. The prompt is the single-use one the Server settings page brings (v1.102), so this build comes after that one. | review H2 |
| D14 | For a person who has a passkey: adding or removing a sign-in method and changing the password need the passkey prompt of D13. Today a session younger than 10 minutes is enough (v1.97), which a stolen sign-in always has. It applies to every account with a passkey, not only to members of protected projects: the rule is simpler and gives nothing away about a project. | review H1 |
| D15 | Turning protection on shows the project's open invites and join tokens and revokes them, and voids every confirmation that waits for the project. Pending requests stay: their approval asks for the passkey (D8). A host whose enrolment was approved before the switch, and that has not finished enrolling, keeps that approval until it expires (noted in the review of PR 285). | review M4 |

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

**The hosts it runs on.** A host on which a protected project has `deploy` access is a guarded host. Any access change that names a protected project is guarded too, on any host, so the first grant on a new host is covered, also when it comes with a host's enrolment. Otherwise the lock could be walked around through the host: changing its policy, its files or its addresses, or giving another project access to it. Guarded for such a host: host access (grant, change, remove), host policy, host files (save, apply), edge settings, rename, revoke credential, remove, image clean-up, alert settings, and agent upgrade. Agent upgrade is the only one of these an agent can do today; it needs an unlock of a protected project on that host.

**The organization around it.** In an organization that has a protected project: adding a member, changing a member's role and handing over the organization (an organization owner or admin acts as admin on every project in it); assigning a domain to a protected project or deleting a domain that is assigned to one. Deleting the organization and changing backup storage already ask. Removing a member and deleting a join token stay open, because they only take rights away; a stolen session of an organization admin can still remove another admin (noted in the review of PR 285).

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

- The link works once, for one hour, for the person who the agent connection belongs to. Approving needs a role that may change the project (not only the owner's) and its own passkey prompt (D13). Decline needs no check.
- An unlock request is reached by its link only. It is never listed in the bell or in the person's open requests, so a request made by a thief's connection does not turn up in Joe's console at release time.
- The page shows the project, the time, the reason as plain text, the connection's name, when that connection was approved and last used, and a warning when it is younger than a day. The name and the reason are the connection's own words (anyone can register a connection called "Claude"): shown as data, never as a link.
- The page also shows a short code. The tool gives the same code to the agent, which prints it in chat beside the link. Joe approves only when the two match.
- While an unlock is open the project page shows "Claude can change this project until 10:42" with **Lock now**. Lock now needs no passkey, because it only closes.
- Approval, each change made under it, the end and Lock now are audited. The project's owners get a bell notice when one is approved.
- The agent's own later calls (rollback, restart, a second deploy) use the same unlock until it ends.
- An unlock also ends when the person signs out everywhere or asks to remove their passkeys, and when protection is turned off or on. An agent session without a grant is refused.

**Releases.** The release thread asks for the unlock when Joe says yes to the release, posts the link, and deploys `migrate`, `api` and `mcp` after he approves. The unlock outlives the API's restart (D6). If the 30 minutes run out, it asks again. The same unlock covers upgrading the agent on the host. The release steps in the Ops handoff and the release notes of each repo get this added by the build.

## API (api-v1 v1.103)

| Route | Change |
|---|---|
| `GET /v1/projects`, `GET /v1/projects/{id}` | Add `protected` (bool). The single read adds `unlock`: `null`, or `{"until", "client_name"}` while one is open. |
| `POST /v1/projects/{id}/protection/challenge`, `PUT /v1/projects/{id}/protection` | New. The first answers a passkey prompt for this one action; the second takes `{"protected": true, "credential"}`. Project owner or organization owner, console session only. `200` with the project. Turning on answers what it revoked (D15). |
| every guarded route | For a protected target without a check: console session `403 step_up_required`, "confirm with your passkey to change a protected project"; agent session without an unlock `403 project_protected`, "this project is protected: ask the person to unlock it with request_unlock". Nothing changes on a refusal; the audit row is written as denied. |
| `POST /v1/projects/{id}/unlock-requests` | New. Agent sessions only. `{"reason"}` (1 to 200 characters). `201 {"request_id", "url", "code", "expires_at"}`. Refused for a project that is not protected (`conflict`), and limited per person. |
| `GET /v1/unlock-requests/{request_id}` | New. The asking person's sessions. State `pending`, `approved` (with `until`), `declined`, `expired`, `ended`. |
| `GET /v1/unlock-requests/{request_id}/page` | New. Console only. |
| `POST /v1/unlock-requests/{request_id}/challenge`, `…/approve`, `…/decline` | New. Console only; approve takes the answer to its own prompt (D13). |
| `POST /v1/confirmations/{confirmation_id}` | Checked again when the plan is for a protected project or a guarded host (D2). |
| `POST /v1/me/passkeys/register/begin` and `finish` | A further passkey needs the prompt of D13 instead of the 5-minute check. |
| `DELETE /v1/me/passkeys/{id}` | Needs the prompt of D13 instead of the 5-minute check. |
| `POST /v1/me/passkey-prompt` | New. `{"action", "target"}` for a further passkey, removing a passkey, and a sign-in method or password change. Answers the prompt whose answer those routes take as `credential`. |
| `POST` and `DELETE /v1/me/sign-in-methods/{provider}`, the password change | For an account with a passkey: the prompt of D13 (D14). |
| `POST /v1/me/passkeys/removal` | For a person who can change a protected project: the wait is Q4's; notices as D11. The wait is judged again when the removal comes due, so a person who gained such a project meanwhile waits Q4's time. |
| `GET /v1/projects/{id}/members` | For the project's owners, each row adds `has_passkey`, and the answer adds the organization's owners and admins the same way (D10). |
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
- Settings gets a section "Protection": what it does in two sentences, the switch, and the list of who can change the project, with a mark on anyone without a passkey (D10). Turning it on or off asks for the passkey every time; turning it on first shows what will be revoked (D15) and advises a second passkey on another device. Someone without a passkey sees why one is needed and an Add passkey button.
- Every action on a protected project asks for the passkey when the session has no current check, then carries on. It is done in one shared place (`$lib/passkey-step` and `$lib/request-refusal`, which handle `step_up_required` today), not page by page, with `PasskeyStep` and `PasskeyNote`.
- `/unlock/{id}`: a stand-alone approve page from the kit's approval pieces, like `/remove/{id}`.
- The open-unlock line with Lock now, on the project page.
- Guarded host and organization pages ask the same way.
- All new text in English, Simplified and Traditional Chinese. Tried on a phone-sized screen.

No new kit piece is expected. If one is missing, it is filed in the Product Kit project and that part waits.

## Getting back in

Joe, 2026-12-26 (by voice), after hearing the passkey path: "there's a second path, to use SSH key into that server", then a third through the hosting provider, and "we have also to document these paths … this is a user-facing document as well, users will know how the security layers complement each other."

For a person who has lost every passkey there are three ways back, in this order:

| # | Way | What it needs | How long |
|---|---|---|---|
| 1 | **Replace the passkeys in the console.** Account menu, Passkeys, "I lost my passkeys". The request waits (Q4), then the person adds a new passkey. | Only the sign-in | Q4's wait |
| 2 | **A shell on the server's host** (SSH), then the command below. | The SSH key or password for that host, and root or the right to run Docker there | Minutes |
| 3 | **The hosting provider's console.** Most providers can open a root console on the machine or reset its root password from their own website. Then the same command. | The provider account | Minutes |

**How the person is warned about way 1, and stops it.** When the request is made, the bell shows it in every session, pinned, until it ends, and an email goes to the person and to the other owners of each protected project they can change (D11). The notice says when it takes effect and has a **Cancel** button; cancelling works from any console session and needs no passkey, because it only keeps the lock. The thief can ask again, and each request starts the full wait anew and sends the notices again.

**The command for ways 2 and 3.** A new mode of the server binary, run where the API's own settings are, which on a Deploybot host is inside the API's container:

```
docker exec deploybot-api deploybot-server unprotect <organization-name>/<project-slug>
```

It turns protection off for that one project, ends an open unlock, writes the audit row `project.unprotect` with `via` `host`, and tells the project's owners by bell and email. It prints one line, `protection is off for <organization-name>/<project-slug>`, and exits 0; an unknown project is exit 1 with `no such project`. It takes no other argument and does nothing else: it gives nobody a session and changes no passkey. Afterwards the person signs in as usual, changes what they need, adds a passkey when they can, and turns protection on again. It replaces the hand-written SQL statement of rev 1 and 2, so the way around is also audited.

Ways 2 and 3 get past the lock on purpose, and so does anyone else who holds them. That is why the guide says:

- **Add a second passkey before turning protection on**, on another device or a hardware key, so that way 1's wait is never needed.
- **Keep the SSH key away from the phone that holds the passkey**, and protected by its own passphrase.
- **Turn on two-step sign-in for the hosting provider account**, and know who else can sign in to it.

Other failures:

| What went wrong | Way back |
|---|---|
| The phone is lost, the passkey is synced (iCloud Keychain, Google Password Manager) | Any other device on that account |
| Passkeys stop working (the console origin setting is lost) | Way 2 or 3 |
| A deploy leaves the new API unhealthy | The agent on the host puts the previous container back by itself when the new one does not become healthy (the default, `on_deploy_failure` `rollback`); that needs neither the API nor a passkey (D9). The build checks that `api` and `mcp` keep that default and have a health check. |
| The API runs but the console is broken, so no page can approve anything | The release's unlock is still open: the agent rolls back over MCP. This is why the unlock lasts 30 minutes and is not a list of steps (Q2). After it ends: way 2 or 3. |
| The API does not start at all | As today, with or without protection: start the previous container on the host (Ops handoff). |
| The person cannot sign in at all | Outside this spec; `api/README.md` says what the host can do. |

For Joe's own server: way 2 today needs his laptop or the Ops session, which the computerless plan retires; the phone path is that plan's break-glass relay, which is not built. Whether way 3 works for his provider, and how, is checked with Joe and written in the project's own Ops notes, never in a public repository.

## The public Docs page

A page in the site's Docs (repository deploybot-site), "Security layers and getting back in", for anyone who runs Deploybot, with nothing about Joe's own server:

1. **Defense in depth: the layers and how they fit together.** The page uses that term (Joe, 2026-12-26: "keep that wording … defense in depth design in the document") and says it in plain words first: several locks behind each other, so that when one fails the next still stands, and each lock has a known way back in for its owner. Then one table: the sign-in (Google, GitHub, email); the passkey steps; a protected project; the agent's unlock; the host's own policy file, which only root on the host changes; and the server itself. For each: what it stops, and what gets past it. The point of the page is that each layer covers the one before it: a stolen sign-in stops at the passkey, a stolen session stops at the protected project, a misled agent stops at the unlock, and the host is the last word.
2. **Turning protection on**, with the checklist: a second passkey, who else can change the project, what gets revoked.
3. **Getting back in**: the three ways above, step by step, with the command, how the warning looks and how to cancel.
4. **Protecting the ways around**: the three points above.

**The landing page** (Joe, same message: "somehow to promulgate to the landing page") gets one short line on the benefit, in a visitor's words and without the mechanism, that links to the Docs page. Joe, 2026-12-26: "promote this feature in the landing page." A draft, which claims only what holds: "Built with defense in depth: on a protected project, a stolen login or a misled AI agent can't change anything without your passkey." The line is added to a section that exists; if it needs a new section or a new place in the ranking of deploybot-site `docs/site.md`, that is Joe's yes, as that file says. The wording is settled in the site pull request against the claims ledger, by the site's own rules.

Both are written in the site's languages. They go live only when protected projects are released, after a preview and with Joe's yes to publish, because every claim on the site must match the latest release. It is its own pull request into the site's `main`, paired with the code pull requests here. `api/README.md` keeps the short operator version and links to it.

## What this does not stop

- **Root on the host.** It reads the settings file and the database.
- **The account and a device together.** Someone who has Joe's sign-in and an unlocked device with his passkey passes every check.
- **The five minutes.** A stolen session cookie used within 5 minutes of Joe's own check, in that same session, can make ordinary changes: deploy, edit, stop. It cannot make itself permanent: adding or removing a passkey, approving an unlock, turning protection off and changing sign-in methods each ask again (D13, D14). Asking for every single change would close the rest and cost a prompt per click; not proposed.
- **An open unlock.** A misused agent connection can change that one project until the unlock ends (Q2).
- **The wait for new passkeys (Q4).** A thief with a session or a stolen sign-in can start it. Joe and the other owners are told (D11), and Joe cancels it from any session; if nobody notices for the whole wait, the thief adds their own passkey. Joe chose 7 days (Q4 A), so this door stays, behind that wait.
- **A member without a passkey.** A stolen session of such a member, or of an organization owner or admin without one, can add a first passkey and pass. The owners see who they are and are told when it happens (D10); nothing forces those people to have one.
- **The image itself.** A bad image pushed to the registry and then deployed by Joe is outside this.
- **Other projects on the same host** are held apart by the host's policy file, which only root changes on the host; changing it from the console is guarded above.
- **Unprotected projects** are as today. DD 58iv stays open for them.

## Alternatives not chosen

- **Move the project to its own organization.** Not chosen by Joe. A stolen sign-in of Joe's reaches it there too; the host would have to move with it; and nothing moves a project between organizations today.
- **Guard only the Deploybot project, by a server setting.** The same work in the API and console, for one user.
- **Refuse agents completely on a protected project.** Releases would go back to Joe's hands, against the computerless plan.
- **A longer or renewable unlock.** A standing unlock is no lock.

## Acceptance and tests

- A test walks every route that is not a GET, in `contractRoutes` and in the console's own routes (`console.go`): each is either guarded or on a named exemption list with its reason. A new route fails the test until it is placed.
- Confirmations: a plan for a protected project made inside a check or an unlock is refused when confirmed outside one, and by another connection.
- D13: the 5-minute check alone does not turn protection on or off, approve an unlock, add a further passkey, remove a passkey or change a sign-in method; a prompt's answer works once, and only for its session, action and target. D15: turning on revokes invites and join tokens and voids confirmations.
- Unlock requests appear in no list; the code on the page equals the tool's; an unlock ends on sign out everywhere, a removal request and a switch of protection.
- For each guarded area: without a check nothing changes and the denied audit row is written; with a check it works; a check older than 5 minutes or from another session does not count; a person without the role gets today's answer.
- Agents: refused without an unlock; work inside one; another agent connection of the same person is refused; another project is refused; the unlock ends at its time, on Lock now, and when the connection is removed; it holds across an API restart (store test against the database).
- Turning protection on and off: role, passkey, console only; refused over MCP.
- `deploybot-server unprotect`: turns one project's protection off, ends its unlock, writes the audit row and the notices; unknown project and wrong arguments exit 1 and change nothing.
- D8: each approve page asks when its target is protected. D9: automatic actions run unasked.
- Console: each state of the Settings section, the prompt on an action, the unlock page (pending, approved, expired, declined, wrong person), Lock now; three languages; phone size.
- Gates: the ones the path map selects (`go`, `db`, `console`), and the migration up, down, up.

## Build, release and rollback

Three pull requests: the API, store, migration, the `unprotect` mode and MCP tools; then the console; and the Docs page and the landing page line in deploybot-site, published at the release. Both come after the Server settings page's API (v1.102), which brings the single-use prompt. The switch is off for every project until someone turns it on, so the release needs no order and changes nothing by itself. After it, Joe turns it on for the Deploybot project; the release after that is the first to use an unlock.

Rolling the server back to an earlier version removes the check: the older API does not know the flag. The down file drops the column and the table. Rolling back is itself a change to the protected project, so it needs the passkey or an unlock.

The code change also updates `docs/contract-status.md`, `CHANGELOG.md`, both design docs, `api/README.md` (the ways back in, short), `AGENTS.md` (releases ask for an unlock) and `console/docs/i18n-terms.md`.
