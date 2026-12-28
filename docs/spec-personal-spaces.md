# Your account, organization membership and project visibility (api-v1 v1.126, migration 0078)

Rev 2, 2026-12-28 (after an independent security review). DD `DEF-20261228-adopt-the-kit-s-personal-space-organizat-gf71`. Tier 3: who can see what, an API contract, a migration and user-visible flows. No agent-protocol change. **Approved by Joe on 2026-12-28** (decision card "Approve as recommended"). **The code waits for the Product Kit release that holds the shared part** (`DEF-20261228-organizations-personal-space-project-inv-azy8`, "the kit design" below).

Direction from Joe, 2026-12-28: "To borrow the concept from GitHub: 1. let user create account level project? 2. for a project under an org, must invite to a org member first, but could set project visiblity and member's permissions to projects?" Then: "let Kit do it, you adopt it". The same day he approved the kit design with its recommended choices, as recorded on azy8. That design settles the model. This spec settles what it means in Deploybot.

## Problem

- Someone can be in a project and not in its organization. The project page then names an organization that is missing from their menu. Joe read this as a bug.
- Everyone gets an organization named "X's org" at sign-up, though most people only want a place for their own projects.
- A project can't be opened to the whole organization. Each person has to be added.
- Removing someone from an organization leaves them in its projects.

## Decisions by Joe

Joe took the recommended answer to all three on 2026-12-28.

| # | Question | Recommended | Otherwise |
|---|---|---|---|
| Q1 | A project belongs to "Your account" and you want to share it. What happens? | **The account becomes an organization.** You name it. Every project, host, domain and setting stays where it is, nothing is redeployed, and you get a new, empty account. All projects of the account come along, each still private. The kit design says the same since its rev 5; if Joe answers differently there, this follows. | Move one project. Hosts belong to an organization and a project deploys only to that organization's hosts, so the project would lose its host. Moving hosts would have to be built first. |
| Q2 | "Organization can view": does it also open the host's own page? | **No.** People see the project, its deployments and its logs, and of the host only its name and whether it is online. | Yes. The host page lists every process on the machine, other projects' included. |
| Q3 | Does the project role "owner" stay? | **Yes, for now.** Rename, delete, handover, protection and passkeys are built on it. When a project's owner leaves the organization, the organization's owner becomes the project's owner. | Drop it and use admin only. That is a second change of who may do what, better made on its own. |

## Decisions

| # | Decision | Source |
|---|---|---|
| D1 | A project role counts only while the person is in the project's organization, or when that role is marked outside. | kit design |
| D2 | Leaving or being removed from an organization ends all project roles in it, in one transaction. | kit design |
| D3 | Only owners and admins of the organization bring in new people. A project admin adds people who are already in the organization. | kit design, choice 2 |
| D4 | Visibility is **Private** (default) or **Organization can view**. "Organization can work" is left out: Deploybot has no role between viewer and admin. | kit design, choice 4 |
| D5 | Project admins and the organization's owner and admins change the visibility. | kit design, choice 5 |
| D6 | Visibility gives reading only, never an action, even where an entry lets its viewers run or deploy. | this spec; the kit design says "view" |
| D7 | Emails: in the organization's list only for its owner and admins; in a project's list only for those and the project's admins. Everyone sees their own. | kit design, choice 3 |
| D8 | On adoption day nobody can open a project they couldn't open the day before, and nobody loses one. | kit design |
| D9 | A sign-up organization that was renamed or given a unique name stays an organization, also with one member. Its owner chose that name, and "Your account" would hide it. | this spec, narrower than the kit design |

## Who can do what

A person's standing on a project has a role and a source. The kit's `server/project` function answers both.

| Source | Role | Differs from today |
|---|---|---|
| `org`: owner or admin of the organization | admin | no |
| `member`: a role on the project and in the organization | owner, admin or viewer | the organization part is new |
| `visibility`: in the organization, project set to Organization can view | viewer, reading only | new |
| `outside`: a role marked outside | that role | new; the demo account only |
| none | the project answers `not_found` | no |

The highest role wins, as the access check already decides it today. On a tie the project role is named as the source. One answer changes: an organization owner or admin who is also a project viewer reads `viewer` via `member` today and will read `admin` via `org`, which is what they can already do. An outside role is also reported as `member`, because the demo server checks for that.

**Tied to a role of one's own** (`member` or `outside`), never to `org` alone or to `visibility`: showing a saved secret again, as today.

**A `visibility` viewer reads only what is on this list.** The routes on it ask for a new capability, `CapProjectView`. Every other route keeps `CapRead` or more, which visibility never gives, so a route added later is closed to them until someone opens it.

| Open to them | With this limit |
|---|---|
| the project, its member list | no emails (D7) |
| entries, their status, deployments and routes | only entries that give `role:viewer` something. The values of plain environment variables are left out: `env` is empty and the entry says `env_hidden: true` |
| an entry's logs | only if the entry gives `role:viewer` logs. Logs can hold whatever an application prints; saved secrets are hidden in them as today. The visibility dialog says that logs are included |
| project services | as a viewer |
| project hosts | `id`, `name` and `status` only: no specs, policy, versions or edge state |

- Everything else answers `forbidden`: problems and their notices, readiness, databases, unlock and copy requests, and every write. Env sets and files are for project admins today and stay so.
- Grants are read by one function that knows the source. For `visibility` it returns at most `status` and `logs`, and only from `role:viewer`: never run, stop, restart or deploy, and nothing from a `user:<id>` grant, which can outlive a removed project role. Every caller uses it, the problem list and the bell included.
- They don't count as someone who can change the project (protected projects, passkey rules, notices).
- They have no standing on any host: `HostFacts` ignores visibility, so the host page, its processes and metrics and the single-service routes answer `not_found`.

**An outside person** keeps what their role allows, except managing people: adding, removing or changing others, invite links, the list of people to add, and visibility answer `forbidden`. They may still leave. Nobody can remove their role through the product or the API (`409 outside_member`), because it could not be put back there; that is done by hand in the database.

Every query that reads `app.project_members` for access or for a list gets the rule of D1 from one shared SQL fragment: `reachSQL`, `ProjectAccess`, `Role`, `HostFacts`, `changesProject`, `ListProjectChangers`, `ListChangeableProtected`, `ListProtectionAudit`, `ListMembers`, `TransferOwnership` and the user-activity query. A test fails when a new query names the table without the fragment or a listed exception.

## API (api-v1 v1.126)

### New routes

All three are refused to MCP sessions, and each write is audited, a refused one too.

| Route | Who | Answer |
|---|---|---|
| `PUT /v1/projects/{id}/visibility` `{"visibility":"private"\|"org_view"}` | project owner or admin, org owner or admin | `Project`. In an account: `409 personal_account`. |
| `GET /v1/projects/{id}/member-candidates` | the same people | Members of the organization with no role on the project: `user_id`, `name`, picture. Paginated, no emails. In an account the list is empty. |
| `POST /v1/orgs/{id}/convert` `{"name"}` | the account's person | The organization and the new account. `409 not_personal` for an ordinary one. |

`convert` counts against the same limits as creating an organization, or it would be a way around them. It and `visibility` go through the guard of protected projects.

### Changed

| Where | Before | After |
|---|---|---|
| `Org` | — | gains `personal` (boolean) |
| `Project` | — | gains `visibility` |
| `Project.via` | `member`, `org` | also `visibility` |
| `GET /v1/orgs/{id}/members` | emails for every member | `email` only for the owner and admins, and one's own; the field is left out otherwise |
| `GET /v1/projects/{id}/members` | emails for every viewer | `email` only for project owner and admins, org owner and admins, and one's own. Each member gains `outside` |
| `POST /v1/projects/{id}/members` | `{"email","role"}`, project admins and up | Org owner or admin: `{"email","role"}`; a person not in the organization joins it as `member` in the same transaction. Anyone who may add people: `{"user_id","role"}`, only for someone already in the organization. Otherwise a `user_id` seen in some list would be enough to pull that person into an organization of one's own and read their email there. Project owner or admin: with `email` they get `forbidden`, the same for every address, so the route can't be used to test addresses. An unknown id and one outside the organization both answer `not_found`. |
| `POST /v1/projects/{id}/invites` | project admins and up | org owner and admins. See "Joining and protected projects" |
| `GET`, `DELETE` of invites | project admins and up | unchanged, so a project admin can still see and stop links |
| `POST /v1/invites/lookup` | project and role | also the organization's name and whether accepting joins it |
| `POST /v1/invites/accept` | adds the project role | joins the organization as `member`, then the project, in one transaction. `not_found` if the link's maker is not owner or admin of the organization |
| `DELETE /v1/orgs/{id}/members/{user_id}` | leaves project roles | ends them (D2), and revokes the person's open invite links in the organization. Needs an unlock when the person holds a role in a protected project, as removing them from that project does today |
| `PATCH /v1/orgs/{id}/members/{user_id}` to `member` | keeps their links | revokes their open invite links in the organization, so a later promotion doesn't bring an old link back |
| `POST /v1/projects/{id}/transfer-ownership` | to a project member | only to one whose role counts (D1), not to an outside person |
| Adding a member, an invite, handing over or deleting, on an account | allowed | `409 personal_account` |
| `POST /v1/projects` without `org_id` | the caller's only organization as owner or admin | the only such ordinary organization while the account is empty; the account if there is none; otherwise `choose an organization`, as today |
| `GET /v1/me` | — | the account comes first in `orgs`. Someone without one gets it at sign-in. |

Passkey rules don't change: giving the admin role by email, by id or by link asks for the check, and handing over ownership does too. The handover of D2/Q3 asks nobody, since it goes only to the organization's owner, who already has admin rights there.

**Joining and protected projects.** Adding someone to an organization that holds a protected project needs an unlock today, because an organization member is a step closer to that project. The new ways in must not go around it:

- adding a person by email to any project asks for the organization's unlock when that person would join the organization;
- making an invite link in such an organization always asks for it;
- turning protection on for a project revokes the open invite links of the whole organization, not only of that project.

MCP: `list_orgs` shows `personal`, `list_projects` shows `visibility` and the new `via`. No tool changes visibility, people or accounts.

### At the same moment

Everything that creates or ends membership takes its locks in one order: the organization's row, then the `org_members` rows it depends on (the person's, and for a link its maker's), then the project's rows. That is: creating a project, adding a person, changing a role, making and accepting a link, handing over a project or an organization, removing and demoting a member, and `convert`. So a removal and a handover, or a demotion and an accepted link, happen one after the other, and the second sees the first.

A project row that doesn't count (written by an older server, for example) gives nothing. It must not lock its person out either: adding them again, or their accepting a link, joins them to the organization and sets the new role on that row.

## Migration 0078

Columns:

- `app.orgs.personal_of uuid NULL REFERENCES app.users`: the person whose account this is. A unique index over live rows allows one account per person. `personal` in the API means it is set. The kit's `personal` flag maps to it.
- `app.projects.visibility text NOT NULL DEFAULT 'private'`, one of the two values.
- `app.project_members.outside boolean NOT NULL DEFAULT false`.
- Table `app.org_adoption (user_id, org_id, kind, created_at, emailed_at)`: whom this migration joined (`joined`) and which accounts it made or marked (`account_made`, `account_marked`), for the emails and for undoing.

**The server can't set the outside mark.** `deploybot_api` holds table-wide rights on `project_members` today, so the migration revokes INSERT and UPDATE and grants them again by column: INSERT without `outside`, UPDATE of `role` only, so a marked row can't be pointed at another person or project either. It gets explicit grants for `visibility`, `personal_of` and, on `org_adoption`, SELECT and UPDATE of `emailed_at`.

Data, in this order, in one transaction:

1. **Demo account.** For an organization that holds all twelve projects `demo-s01` to `demo-s12`, a person who is admin in all twelve and not in the organization gets the mark on those twelve roles. No name, address or id is in the file. On another installation it finds nothing.
2. **Outside people.** Everyone else with a role on a live project whose organization they aren't in becomes its `member`, and a row is written to `org_adoption`. Their project roles don't change.
3. **Links.** Live invite links are revoked when their maker is not owner or admin of the organization.
4. **Accounts.** A sign-up organization becomes its owner's account when all of this holds: its slug is the one made for that person at sign-up, they created it, they are its owner and only member, nobody outside has a role in it, it has no live invite link, no unique name, and its name still ends in "'s org".
5. **Everyone else whose email is verified** gets a new, empty account with a random `u-` slug. A sign-up that was never confirmed gets none, as today: its row is deleted later, and an account would block that.

Every project stays Private. Down file, run by hand: takes back the `joined` memberships that are still plain members, marks the `account_made` ones that are still empty as deleted (the audit log points at them, so the rows stay), restores the grants and drops the columns. Revoked links stay revoked.

### Before the release: the list Joe sees

Joe gets one read-only query to paste, which computes steps 1 to 5 without changing anything. It shows counts, and a short line for each person who joins an organization (name, organization, projects), each revoked link, each organization that stays one under D9, and the demo account's twelve marks. Someone who was removed from that organization before and still has a project role is marked in the list: today's removal leaves such roles, and D8 keeps them, so Joe or the organization's owner decides whether to end them first. No email addresses. The release goes ahead only after Joe has seen it and the twelve marks are right.

### The emails

Each person joined in step 2 gets one email, in their console language: they are now a member of the organization, because they are in its project. It says what that shows them and them to others: names and pictures. The organization's owner gets one too, with the names of the people who joined and how to remove one. The server sends each once and records it in `org_adoption`.

## Console

The people panel, the visibility control, the member list and the "make it an organization" dialog are the kit's page parts. Deploybot adds texts in its three languages and wires them.

- **Menu:** "Your account" first, then the organizations. A project's organization is always in the menu. The plain-text name stays only for an outside person.
- **Project, Members:** the visibility control on top, then Add. An organization admin picks someone or types an address, and the dialog says that a new person also joins the organization. A project admin picks from the organization, with a line saying to ask an organization admin for someone new. Outside people carry the label "Outside".
- **Project in Your account:** Add opens the dialog of Q1, which lists what comes along and asks for a name.
- **Invite page:** says which organization the person joins before they accept.
- **Removing someone from an organization:** the dialog names the projects they lose and any project whose ownership passes to the organization's owner.
- **A visibility viewer:** the project pages without actions, host and service names without links, and a line in place of hidden environment values.

## What gets weaker, what gets stronger

- Weaker: people joined to an organization show each other their names and pictures, and see the projects opened to it. A project admin can open their project, logs included, to the whole organization.
- Weaker: a project admin can no longer bring in a new person alone. Fewer people can grow an organization; some will have to ask.
- Stronger: removal from an organization is complete. Emails are no longer shown to every member and viewer. Links stop working when their maker loses the right to make them.

## Alternatives not chosen

- **List the project's organization in the menu and change nothing else.** It hides the confusion and keeps people outside the organization, against Joe's direction.
- **Move the demo's projects** so that its account can be a member. It would then read the demo organization, and the demo server's own check is there to prevent that.
- **Remember the account by its slug.** After `convert` the old slug stays with the organization, so the slug can't say which one is the account.

## Acceptance and tests

- The kit's contract tests for `server/project` and `server/org` run against Postgres and the memory store.
- Access: every row of "Who can do what" against every project, entry, host and service route, on both stores. Cases that must fail: a visibility viewer with a `role:viewer` grant to deploy, one with an old `user:` grant, the same person on the host page, in the bell and in the problem list, any route off the list, the full host object, an organization admin showing a secret, a leftover project role without membership.
- Emails: each list as org owner, org admin, plain member, project admin, project viewer, visibility viewer and outside person.
- People: adding by address and by id in each role; the same refusal for a known and an unknown address; a `user_id` from outside the organization, by its owner; links whose maker was demoted, removed or promoted again; each way in to an organization with a protected project; two uses of one link at once; adding, accepting and handing over during a removal; repairing a row that doesn't count.
- Leaving: roles gone in all projects of that organization and in no other; ownership passes; a protected project asks for an unlock.
- `deploybot_api` can't write `outside`, and can do everything else the new code does (`TestPersonalSpacesAsAPIRole`).
- Migration up, down and up on data with each case of steps 1 to 5, a renamed, a shared and a deleted sign-up organization, a handed-over one, a person in no organization, a removed member who still has a project role, and an unconfirmed sign-up (its later clean-up and an email change to its address must still work). The down file runs on data with audit rows. After the migration, a comparison of who reaches which project gives the same set as before.
- The demo server's account check passes on the migrated data.
- Console: each page above on a phone and a computer, in three languages.

## Release and rollback

1. The kit releases `server/project` and the page parts, on Joe's word there.
2. Two pull requests here: server (migration, rules, API, MCP), then console. They ship in one release, because the older console doesn't know `via: visibility`.
3. Joe sees the list, then the release is deployed: migration first, then the server. Straight after, the same query must find nobody left in a project without membership or mark, and no account with a second person (either can happen on the old server between the two steps). The release notes for Joe hold the statement that repairs each, and the demo must still be signed in.
4. Rollback: the older server runs on the new tables. It ignores visibility, which only takes access away, and shows accounts as ordinary organizations. It would again let people be added from outside, so the query runs once more before going forward. The down file is for undoing the change for good.

The code updates `docs/contract-status.md`, `CHANGELOG.md`, `api/docs/design.md` (D38), `mcp/docs/design.md`, `console/docs/design.md`, `demo/README.md` and the tenancy paragraph of `AGENTS.md`.
