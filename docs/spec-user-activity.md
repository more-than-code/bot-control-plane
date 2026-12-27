# How far each user got, for the person who runs the server (api-v1 v1.113, migration 0069)

Rev 1, 2026-12-27. **Approved by Joe on 2026-12-27** (decision card in the project thread, "Approve, from our own records": the pages as drawn, from Deploybot's own records, no outside tool, organization and project names shown, one new line in the Privacy Policy). Defect Drainer `DEF-20261227-owner-view-how-far-each-user-got-and-whe-81zt` (requirement, P3). Tier 3: one new route, new fields on a route, a migration (two indexes), a console page and a Privacy Policy change. bot-control-plane, plus one deploybot-site pull request for the policy. No agent-protocol change, no MCP tool, no bot-agent PR.

**Built 2026-12-27.** Facts the build found, changed below where they stood:

- Three sources lose rows, so the audit log is read as well: enrolment requests go after 24 hours (step 4), an agent's grant goes with a password reset or a removed client (step 2), and a deploy goes with its service or project (step 6 and the count of deploys that worked).
- The name of an AI agent is text the agent, or a stranger, typed at the public registration. The page says so, and shows it cut and without characters that do not print.
- A refusal that only asks the person to go on (a passkey, an unlock) is no problem, and a deploy that failed is counted by its own rule only.
- The page shows "Seems stuck at" for a problem, or for a next step after at least one quiet day. Someone active today only sees the step marked Next.
- The Privacy Policy line also names the AI agents and the last active time, which the page shows.

Direction from Joe, 2026-12-27 (project chat, by voice): "can you check ... what project he created, how many hosts he is using, and basically the activity"; "we like to track the user's behavior"; the purpose, "to help users, help to improve the product". On tools: "maybe ... we implement ourselves. Across products from Product Kit is the better option", then "we may use the open source or use the free product first".

Pictures (drawings with made-up people, not the built page): project files `user-activity/` (`list-desktop.png`, `list-phone.png`, `user-desktop.png`, `user-phone.png`, `user-phone-dark.png`, `mock.html`).

## Problem

When the first person from outside signed up, the only way to learn what they had done was a hand-written SQL query on the live database. The Users page (v1.98) shows who has an account and when it was last used, and nothing about what they did with it. So the person who runs the server cannot tell who needs help, or which step of getting started loses people.

Deploybot already records almost all of it, for its own work: who made a project, who approved a host, every deploy and how it ended, and an audit row for every change and every refusal. This spec reads those records. It records nothing new about users.

## What the owner gets

Owner means the one account that owns the server (`docs/spec-users-page.md`), not an organization's owner.

**The Users page gains "Got to".** For each account: six dots and the name of the furthest step reached, and under it one line, the first that applies:

1. a problem, in the error colour and in words: "Deploy failed 2 times, last today";
2. the next step and how long the account has been quiet: "Next: connect a host · quiet for 4 days";
3. "All 6 steps".

Two more columns, Hosts and Deploys (how many worked). The person's name links to a page about them.

**A page about one user, `/users/{id}`**, in this order:

1. Name, email, joined, last used (as on the list).
2. The six steps, each Done with its date, or Next, or Not yet.
3. "Seems stuck at ...", only when rule 1 or 2 above applies, with the count, the time and the recorded kind of failure.
4. In numbers: organizations, projects, hosts (and how many are online), services, deploys that worked (and how many failed), AI agents connected (and their names, such as "Claude").
5. Their projects: project name, organization name, their role, hosts, services, when it was made.
6. What they did in the last 30 days: one line per day, in fixed sentences ("Tried to deploy a service, 2 times. Both failed."), with how it was done: console or their AI agent.
7. One line saying what the page never shows.

Both are view only. Nothing on them changes anything.

### The six steps

A step counts when the person did it themselves, so an invited teammate does not look further along than they are.

| # | Step | Reached when | Read from |
|---|---|---|---|
| 1 | Email confirmed | the account's address is confirmed (a Google or GitHub sign-in counts) | `app.users.email_verified` |
| 2 | AI agent connected | they ever allowed an AI agent (MCP client) to act for them | `app.oauth_grants`, name from `app.oauth_clients`; `app.audit_log` (`oauth.authorize`, `device.approve`) |
| 3 | Project made | they made a project, also one deleted since | `app.projects.created_by` |
| 4 | Host connected | they approved a host, or a host joined with a join token they made | `app.audit_log` (`host.enroll_request.approve`, allowed), `app.join_tokens.created_by` |
| 5 | Service added | they added a service to a project's catalog | `app.audit_log`, action `catalog.create`, allowed |
| 6 | Deploy worked | a deploy they started ended well | `app.audit_log` (`catalog.deploy`, result `succeeded`) |

"Got to" is the last step reached in this order; "Next" is the first one missing. A person may skip step 2 and work in the console only: the dots then show a gap, and "Got to" still names the furthest step.

### What is shown, what is not, what is new

| | |
|---|---|
| **Shown** | The steps and their dates. Counts of organizations, projects, hosts, services and deploys. The names of their organizations and projects, and their role in each. The name of each AI agent they connected. The kind of each action they took, by day, and whether it was done in the console or through an agent. For a failed deploy, its outcome from a fixed list (failed, timed out, image not available, rolled back, refused). For a refused action, its kind and its error code. |
| **Never shown** | Secret values and the names of secrets. Env sets, files and their contents. Logs, deploy log lines and the free-text reason of a deploy. Image names, tags and registries. Host names, addresses, specs and metrics. Domains and routes. Service names. Names of other members. The audit rows' `detail`. Anything a person typed, other than the names of their organizations and projects and the name each AI agent gave itself. |
| **Newly recorded** | Nothing about users. One audit row each time the owner opens the page about a user (D8), which records the owner's act. |

The server builds every sentence from a fixed table of action kinds; an action kind the table does not know is counted under "Other actions" and never printed by name. A test fails when an audit action has no row in that table or is not marked as left out.

## Decisions

| # | Question | Recommendation |
|---|---|---|
| D1 | Where the facts come from | Deploybot's own records, read when the page opens. No analytics tool now. See "Our own records or an analytics tool" below. |
| D2 | Names or only counts | Show the names of the person's organizations and projects, because Joe asked "what project he created" and helping someone starts with "which project". Nothing deeper than that. The other choice is counts only. |
| D3 | Record more than today | No. A separate choice for Joe, later, if these pages leave a question open: which console pages people open and where they leave. That is the only thing an analytics tool would add; see below. |
| D4 | Who sees it | The server's owner only, as on the Users page: everyone else gets the answer of an address that does not exist. An organization's owners see nothing new. |
| D5 | Agents | No MCP tool, and both routes are refused to agent (MCP) sessions, the owner's included. |
| D6 | Passkey first | No. Same as the Users page, which already shows every email address. The Server settings page asks for one because it is about the server's secrets. |
| D7 | Privacy Policy | Changes, before the release that carries this goes live. Today's policy lists three uses: to run the service, to keep it secure, to find and fix problems. Looking at what one person did, to help them and improve the product, is a new use and the policy must say so. Text below. |
| D8 | A record of the owner looking | Yes: one audit row `users.activity_read` per opening of a person's page, with the owner as actor and the viewed account's id. If the owner's account were ever misused, the rows show whose pages were opened. The list writes none (it already logs one line, as today). |
| D9 | Product Kit | The kit's `UserList` already takes a product's own columns, and `stat`, `record-header`, `data-table` and `activity-list` cover the page about one user. Missing in the kit: the drawn step strip and a link on the person's name (Product Kit `DEF-20261227-users-page-show-how-far-each-user-got-st-vm3x`). The first build uses what the kit has: steps as a plain list with the kit's badges, and the link in the row's menu ("See what they did"). The strip in the pictures arrives when the kit ships it. Nothing is copied or patched here. |
| D10 | Other products | Which steps exist and how they are read is each product's own. Deploybot's six are in this spec. The drawing is the kit's, so Tutored, Briefed, Defect Drainer and Skill Forge can show their own steps the same way. |

## Our own records or an analytics tool

Joe asked whether to use a third-party or open source tool. Checked on 2026-12-27:

| | Our own records (recommended) | Open source, hosted by us (Umami) | Open source, hosted by us (PostHog) | Free hosted (PostHog Cloud, Umami Cloud, Google Analytics) |
|---|---|---|---|---|
| What it sees | Everything a person or their AI agent did: projects, hosts, deploys, refusals | Pages opened and buttons clicked in a browser | The same, plus funnels and session replay | The same |
| What an agent does over MCP | Seen | Not seen: no browser | Not seen, unless the API sends events itself | Not seen |
| History | From each account's first day | From the day it is installed | From the day it is installed | From the day it is installed |
| Cost | Nothing new to run | Free (MIT). One more service and database on us1: about 1 to 2 GB of memory with Postgres | Free (MIT). About 8 GB of memory; PostHog does not support self-hosted installs | PostHog Cloud: free to 1 million events a month. Umami Cloud: free to 100,000 events a month, 1 site, 6 months kept. Google Analytics: free |
| Personal data leaving us | None | None | None | Goes to another company; the policy must name it |
| Mainland China | Works wherever the console works | Works, same server | Works, same server | Google Analytics is blocked. PostHog and Umami Cloud not tested from there |
| Ad blockers | Cannot block it | Can block the script | Can block it; a proxy on our own domain helps | Often blocked |
| Console changes | None | A script on every page; the console's content rules (`kit.csp`) and the "no third-party script" stance change | The same | The same, plus a third-party address |

Sources: posthog.com/pricing and posthog.com/docs/self-host; umami.is/pricing and docs.umami.is/docs/install. The PostHog memory figure is from deploy guides, not PostHog's own page. Reachability from mainland China was not tested.

Why our own records first: most of what a Deploybot user does goes through their AI agent, where no browser script runs, so a tool would miss the larger half; our records already hold the first user's whole history, a tool would start empty; and nothing leaves the server. A tool answers one further question, which pages people open and where they give up before doing anything. If that question comes up (D3), the order is: ask Product Kit for a small shared piece first, as Joe prefers; Umami on us1 if the kit piece is too far off; a hosted service last.

Nothing is signed up for, installed or sent anywhere by this spec.

## API (api-v1 v1.113)

| Route | Change |
|---|---|
| `GET /v1/users` | Each user gains `progress`. Additive; the answer for anyone but the owner stays `404 not_found`. |
| `GET /v1/users/{id}/activity` | New. For the owner: `200`. For anyone else: `404 not_found`, checked before anything is read. Console sessions only (`delegatedDenyRead`). An id that is not an account: `404 not_found`. |

`progress` on a listed user:

```json
{
  "steps": 6,
  "reached": ["email_confirmed", "agent_connected", "project_made", "host_connected", "service_added"],
  "got_to": "service_added",
  "next": "deploy_worked",
  "hosts": 1,
  "deploys_ok": 0,
  "last_active_at": "2026-12-27T09:14:02Z",
  "problem": {"kind": "deploy_failed", "count": 2, "last_at": "2026-12-27T09:14:02Z", "outcome": "image_unavailable"}
}
```

- Step names are a closed set, in the order of the table above. `got_to` is null when no step is reached; `next` is null when all are.
- `last_active_at` is the later of the account's last session use and its last audit row.
- `problem` is null, or the first that applies: `deploy_failed` (deploys by this person that failed in the last 14 days, with none succeeding since; `outcome` is the last one's, from the fixed list) or `refused` (their action kind refused most often in the last 14 days, with `action` and `error_code`).
- `hosts` counts hosts, not revoked or archived, of organizations where the person is owner or admin.

`GET /v1/users/{id}/activity` answers the same user object with `progress`, and:

```json
{
  "user": {"…": "as in the list"},
  "step_dates": {"email_confirmed": "2026-12-20T03:10:00Z", "agent_connected": "2026-12-20T03:15:00Z"},
  "agents": ["Claude"],
  "counts": {"orgs": 1, "projects": 2, "hosts": 1, "hosts_online": 1, "services": 1, "deploys_ok": 0, "deploys_failed": 2, "agents": 1},
  "projects": [{"name": "shop", "org": "Mira's org", "role": "owner", "hosts": 1, "services": 1, "made_at": "2026-12-20T03:20:00Z", "deleted": false}],
  "days": [{"day": "2026-12-27", "events": [{"kind": "deploy", "count": 2, "failed": 2, "via": ["mcp"]}]}]
}
```

- `days` covers the last 30 days newest first, at most 30 entries; a day is a UTC day. `kind` is from the fixed table (`deploy`, `service_added`, `project_made`, `host_approved`, `secret_saved`, `other`, and so on); reads are left out. `via` is `console`, `mcp` or `agent`.
- `agents` are the names the AI clients gave when they registered, at most 10, each cut to 60 characters and shown as text.
- `projects` holds at most 50, newest first; `counts.projects` is the full number.
- Neither route takes a query parameter, so no name lands in an address or a request log.

## Migration 0069

```sql
CREATE INDEX audit_log_actor_at_idx ON app.audit_log (actor_user_id, at DESC, id DESC) WHERE actor_user_id IS NOT NULL;
CREATE INDEX image_deploys_by_user_idx ON app.image_deploys (by_user, started_at DESC) WHERE by_user IS NOT NULL;
```

- Indexes only: no table, no column, nothing written. Today the audit log is indexed by project and by organization, and by actor only for passkey and account rows, so "what did this person do" would read the whole table.
- `deploybot_api` needs no new grant: it already reads every table named here, and this spec writes only an audit row, which it may already insert. A test runs the two new store methods as `deploybot_api`.
- The down script drops both indexes and its `app.schema_migrations` row. Run up, down and up again against the test database.
- Both tables were made by older migrations, so 0069 joins the down-and-forget test helpers.

## Server

- Store: `ListUsers` gains the progress fields (a few queries over all listed accounts, never one per account; at most 1000 accounts, the kit's `owner.ListMax`), and a new `UserActivity(ctx, id, now)`. Both in `db` and `memstore`, with a parity test.
- The handler for `/v1/users/{id}/activity` calls `authz.Authorize` with `CapSession`, then the owner check, as `handleUserList` does, and writes the `users.activity_read` audit row (D8) before it answers: no row, no page. It joins `contractRoutes` as `delegatedDenyRead` and the lists in `delegated_routes_test.go`. It changes nothing, so `unguardedRoutes`, which holds only routes that change something, does not list it.
- The table of action kinds lives in one file with the test named above. Unknown is never shown: it is counted as "other".
- Nothing about a viewed person goes to the server log.
- A deleted project counts for step 3 and is marked `deleted`; a revoked host does not count in `hosts` but still counts for step 4.

## Console

- `/users`: three Deploybot columns through the kit's `columns` and `cell` (Got to, Hosts, Deploys), and a row menu item "See what they did" linking to the page about that person.
- `/users/[id]`: the kit's `record-header`, `stat` row, `data-table` and `activity-list`; the steps as a list until the kit's strip exists (D9). A 404 shows the console's "not found" page.
- Every text through `t()`, in English, Simplified and Traditional Chinese: the six step names, the sentences for each action kind, the problem lines, the page's last line. Step and problem states use words and shapes, not colour alone.
- Checked at 390 px in light and dark, with long names, an account with no step, one with all six and one with a problem. The words-hidden test of the glanceable-pages skill is run on the page about one user.
- `demo/web` is not touched: the demo has no Users page.

## Privacy Policy (deploybot-site, paired pull request)

Under "How we use it", one more line:

> To see how far people get in setting up Deploybot, so that we can help them and improve the product. For this, the person who runs Deploybot can see which steps you have completed, how many hosts, services and deploys you have, the names of your organizations and projects, the names of the AI agents you connected, the kinds of actions you took and when you were last active. This view does not show your secret values, files or logs.

Under "Your rights", nothing changes: a person can already ask what we hold. The policy's date changes. The site pull request is opened after this spec is approved and merged on the day the release goes live, since the site may only claim what the latest release does. `api/README.md` tells people who run their own server that the page exists and that their own notice to their users should cover it.

## Alternatives not chosen

- **An analytics script in the console.** See the comparison above.
- **A new table of "events" written at each step.** The steps can already be read from records that exist; a second copy could disagree with them.
- **Charts over all users (a funnel).** With a handful of users the list is the funnel. Add it when the list is too long to read.
- **Email or a bell notice when a user gets stuck.** Useful later; this spec only shows.
- **Counting steps by membership** (anything in an organization the person belongs to). It would show an invited teammate as having deployed.
- **Showing host and service names.** They often name customers and systems; counts are enough to help someone.

## Rollout and rollback

Two pull requests after approval: bot-control-plane (migration, server, console, `CHANGELOG.md`, `api/README.md`, `api/docs/design.md`, `console/docs/design.md`, `docs/contract-status.md`), built by a build thread on the default model, and deploybot-site (the policy). Deploy order as usual: migrate, then api. Only the owner sees anything new.

To roll back, deploy the older API; 0069 can stay, since the indexes change no answer.
