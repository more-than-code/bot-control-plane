# Spec: a Services tab on the host page

DD lm2q (`DEF-20261222-host-page-a-services-tab-listing-everyth-lm2q`). Joe asked for it on 2026-12-22 by voice: "should be a services tab", like Processes, so "user can manage the running services, remove, pause, stop, or something else". Approved by Joe on 2026-12-22 ("Approve as written").

Tier 3: a user-visible flow. No contract change, no migration, no agent change.

## 1. Goal

On a host's page, one tab lists everything running on that host across all projects, and lets the person act on it there. Today the owner of `bot-ops-vm` has to open each project to see how many containers it runs on that host.

## 2. What exists today

- Host page tabs: Overview, Processes, Config files, and Policy (org owners and admins only). The host page had a Services tab until `console/docs/spec-project-services.md` (section 3) moved it to the project page; since then `?tab=services` on a host page redirects to a project's Catalog & services tab (`$lib/host-page.ts`, `projectForServices`).
- `GET /v1/hosts/{id}/services` (api-v1 v1.0, v1.24) already returns the host's service rows, at most 500: containers and programs deployed from a catalog (`source` `owned`, with `project_id` and `catalog_entry`), and what the agent discovered by itself (other containers, systemd units, listening processes; `project_id` null). The console uses it only to label rows on the Processes tab.
- Who gets which rows is already decided by that route (`authz.ServiceProjectFilter`): an org owner or admin gets every row; a member of a project with `deploy` access gets that project's rows only; a member with `metrics` access only is refused. The route has no view filter: it also returns rows that are gone (`gone_at` set), including owned rows whose catalog entry was deleted, which the project page hides.
- Start, Stop, Restart, Logs and Remove container exist per catalog entry on the project page (`POST /v1/projects/{id}/catalog/{name}/run|stop|restart|logs|remove` with the host id), each with its confirm dialog. Who holds an action is decided per entry by its grants (`heldActions`): the project owner holds every action; everyone else holds what a grant gives their role or their user. An org owner or admin acts with the role `admin` on every project of the org, and an owned row always belongs to a project of the host's org, so with the default grants the person who owns the host may call these for every owned row; a project owner who narrowed an entry's `role:admin` grant has narrowed it for them too. Remove needs the `deploy` grant and exists for image entries only, not programs.
- The live state of a container (running, stopped, restarting, paused, restart count) comes from `POST …/catalog/{name}/status`, one read per row, as the project page's Services table does.

So the tab is a new view over routes that exist. Nothing new is allowed to anyone.

## 3. The tab

> Superseded in part by `docs/spec-host-programs-on-processes.md` (Joe, 2026-12-24): the tab lists only what was deployed from a catalog entry. "Rows shown", the filter, the Process kind, the "Not deployed by Deploybot" and "Seen" texts, "Rows Deploybot did not deploy" (section 4) and decision D3 no longer hold.

Tabs become: Overview, Processes, **Services**, Config files, Policy. URL `?tab=services`: the redirect to the project page goes, and this supersedes the "Host page: drop the Services tab" line and the redirect in `console/docs/spec-project-services.md` (section 3 and its acceptance case 6). The tests that assert the redirect and the missing tab (`project-services.test.ts`, `host-page.test.ts`) change on purpose, and the PR says so. The tab shows for whoever the list route answers: org owners and admins, and members of a project with `deploy` access. A member with only `metrics` access does not get the tab (an old link shows the existing "not available" note).

Rows shown: every row the route returns, except a gone owned row whose catalog entry no longer exists (the entry read the tab makes for its actions answers `not_found`), the rule the project page has. Above the table, one line: `N services from M projects, K not deployed by Deploybot`, counting only rows that are not gone. A filter with three choices (All, Deployed by Deploybot, Other) and the usual search box (`FilterBar`, `tableUrl('services')`).

Columns (kit `DataTable`; on a phone the stacked row's title is Service):

| Column | Content |
|---|---|
| Service | The service label (`serviceLabel`). For an owned row the entry name, linked to its row on the project's Catalog & services tab when the person can open that project. |
| Project | The project name, linked. For a row with no project: "Not deployed by Deploybot". |
| Kind | Container, Program (systemd unit) or Process. |
| State | Owned rows: Running, Stopped, Restarting, Paused or Missing, with the restart count, read after the page shows (same reads, time limit and cap as the project page). Other rows: Seen, or "Gone since" with the time (`gone_at`). |
| Health | The health badge the project page uses. |
| Ports | The row's ports. |
| Actions | See section 4. Icons on wide screens, the "⋯" sheet on a phone (spec-console-phone). |

Sort: project name, then service name; rows with no project last. Project names come from routes that exist: `GET /v1/orgs/{id}/projects` for an org owner or admin, the session's project list for a project member.

The Processes tab's Service cell links to the row on this tab when the person cannot open the row's project (today it is plain text there).

## 4. Actions

On an owned row, the same controls as the project page's Services table, built from the same components (`ServiceRowActions`, `CatalogRunDialog`, `LogsDrawer`, the image Remove confirmation), calling the same routes with the row's project, entry and this host:

| Action | What it does | Who (unchanged rules) |
|---|---|---|
| Start / Stop | Starts or stops the container or program on this host. | The project owner; anyone else whose role or user holds the `run` or `stop` grant on the entry (by default the role `admin`, which is also how an org owner or admin acts). |
| Restart | Restarts it. | Same, with the `restart` grant. |
| Logs | Opens the logs drawer. No confirmation. | Same, with the `logs` grant. |
| Remove container | Removes the entry's container from this host. Volumes are kept. Image entries only; a program row has no Remove. | Same, with the `deploy` grant. |
| Open in project | Goes to the entry's row in its project, for deploy, rollback, image, env and routes. | Anyone who can open the project. |

Each control shows only when the API says the person holds it (`my_actions` on the entry), as on the project page. Every action is audited as today.

**Pause.** No new pause action. Deploybot has no pause task (the agent's helper has start, stop, restart and remove only), and a paused container keeps its memory and its ports while answering nothing, which is rarely what an operator wants. Stop is the answer to "pause". A container someone paused by hand shows as Paused.

**Remove and the catalog entry.** Remove here removes the running copy on this host only. The catalog entry stays in its project and can be deployed again; deleting the entry stays on the project page, where its other hosts and routes are in view. The confirmation says so: "Removes the container from `<host>`. The entry stays in `<project>`'s catalog. Volumes are kept."

**Rows Deploybot did not deploy.** Read-only. The root helper acts only on containers that carry its own labels and on units the host's `runner.toml` allows, so Deploybot cannot stop or remove a container someone started by hand, and this spec does not change that. The row says "Not deployed by Deploybot" and offers no action.

## 5. What is not in this spec

- Stopping or removing containers Deploybot did not deploy. That would widen what the root helper may do: an agent-protocol and helper change, a separate requirement if wanted.
- Live state for those rows (the services report does not carry a container's state).
- A leftover container of a deleted entry shows as a row with no project; removing it stays where it is today (the delete dialog, MCP `remove_entry`).
- Rename and health checks stay on the project page.
- MCP: no change. `list_services` and `entry_status` already cover this for agents.

## 6. Decisions (Joe approved every recommendation, 2026-12-22)

| | Question | Recommendation |
|---|---|---|
| D1 | Actions on the tab: Start/Stop, Restart, Logs, Remove container, Open in project? | Yes, as section 4. |
| D2 | A real Pause action? | No. Stop covers it. |
| D3 | Containers Deploybot did not deploy: listed read-only? | Yes, read-only. Managing them is a separate, larger requirement. |
| D4 | Project members with deploy access see the tab with their own project's rows? | Yes, the rule the API already has. |

## 7. Plan

One PR in bot-control-plane, console only (`console/src/routes/hosts/[id]/ServicesTab.svelte`, `$lib/host-page.ts`, `$lib/host-view.ts`), plus `CHANGELOG.md` and `console/docs/design.md`. No bot-agent PR.

Acceptance:

1. An org admin opens a host with owned rows from two projects and one hand-run container: all three rows show, grouped by project, the hand-run one read-only.
2. A member of one project with `deploy` access sees only that project's rows; a `metrics`-only member has no Services tab.
3. Stop, Start, Restart, Logs and Remove on a row do what the same control does on the project page, with the same confirmation, and the row's state updates.
4. A member without a grant on an entry sees its row with no action for it. An org admin on an entry whose `role:admin` grant the project owner narrowed to `logs` sees only Logs on that row.
5. At 390 px wide: no sideways scroll, stacked rows, actions in the "⋯" sheet (phone-usability measuring script).
6. A gone owned row whose entry was deleted is not shown and not counted; a gone row is not counted in the line above the table; a program row has no Remove; `?tab=services` no longer redirects.
7. An offline host: rows show, state is unknown, actions are blocked with the reason the project page gives.

Tests: unit tests for the row view (sort, filter, labels, which actions show per role and grant), `tests/components-reuse.test.ts` passes, and a rendered check of the tab against the scratch server. Gates: the path-selected `console` gates.

Rollback: revert the PR. Nothing stored changes.
