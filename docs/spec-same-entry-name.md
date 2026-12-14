# Two projects' entries with the same name on one host (api-v1 v1.73)

Rev 1, 2026-12-11. Approved by Joe 2026-12-14 (decision card: "Approve: name it slug-entry"). DD `DEF-20261201-same-entry-name-in-two-projects-on-one-h-gwga`. Tier 3: changes an api-v1 rule (v1.4 "owned services": `name` = the entry name; v1.24 and v1.69 on `service.owner_conflict`). No migration, no agent-protocol change, no MCP or console change.

## Problem

On bot-ops-vm (2026-12-01), Defect Drainer's project runs image entry `serve` (container `defect-drainer-serve`). Skill Forge's project created its own entry `serve` and deployed it to the same host. The deploy succeeded and `skill-forge-serve` ran, but:

1. The host's services list has one `serve` row, Defect Drainer's.
2. Skill Forge's catalog shows **Not deployed**, `entry_status` without `host_id` finds no running copy.
3. `set_routes` stays pending: "no host running serve has the edge on".

Cause: service rows are keyed by `(host_id, name)` and an owned row is named after its entry (api-v1 v1.4). `UpsertDiscovered` → `ownerConflict` finds Defect Drainer's row `serve`, which belongs to another project, so Skill Forge's owned report is skipped and `service.owner_conflict` is audited (once a day). Nothing else in the API looks rows up by name for an entry: the console (`groupCopies`, `catalog-copies`), MCP `entry_status`, routes (`EntryHosts`, the edge config's live-listener check) and image versions all match `project_id` plus `catalog_entry`. So the only thing in the way is the row's name.

Entry names are per project, and two projects in one org sharing a host is the normal case, so short names like `serve`, `web`, `api` or `worker` will keep colliding.

## Change

When an owned report's entry name is held on that host by a row of **another project** (any source except `declared`, gone or not), the owned row is stored under another name instead of being skipped:

- The name is the first free one of `<slug>-<entry>`, `<slug>-<entry>-2`, `<slug>-<entry>-3` … (`store.Unique`, cut to 63 characters as for v1.69), where `<slug>` is the project slug the agent reported. For an image entry that is the container's own name (`skill-forge-serve`), so the row reads the same as `docker ps`.
- A name is free when no row on the host has it and it is not a name in this report, **or** the row that has it is this project's row for this entry (`project_id` equal and `catalog_entry` equal, or `catalog_entry` null with the same container or unit by `store.DifferentWorkload`). That keeps the name stable from report to report and lets the same project re-own its row, as today.
- An org-level row holding the fallback name follows the v1.69 rule (different workload: renamed `<name>-N`; same workload: conflict).
- The row is stored as any owned row: `source` `owned`, `project_id` the project, `catalog_entry` the entry name. Only `name` differs. Its `display_name` stays null, so lists show `skill-forge-serve`.
- The presence sweep uses the stored name, so the row is not marked gone on the next report.
- Audit `service.owner_renamed` (via `agent`, org of the host, the new row's `service_id`), detail `{"name","stored_as","project","entry","held_by_project"}`, once when the row is created under the fallback name. `held_by_project` is the holder's project id (no name, so no cross-project name leaks to the audit reader who sees only one project; org admins see both anyway).

Unchanged:

- The row that holds the entry's name is never touched: Defect Drainer's `serve` stays as it is.
- An org-level row of the same container or unit (after `?reassign=org`) is still a conflict: access removal is still not undone by a redeploy (batch 2 item 31).
- An org-level row of a different container or unit is still renamed out of the way (v1.69).
- `declared` rows are handled as today.
- `service.owner_conflict` stays for the cases above that remain conflicts (and if no free fallback name exists).

Which row gets the plain name is first come, first served: whichever project's row was there first keeps `serve`. When that row is later deleted for good (its entry deleted and the row gone), the other project's row keeps its fallback name; nothing renames it back. That is harmless, since every lookup goes through `catalog_entry`.

Stop, restart, logs and rollback are already addressed by project slug and entry (the agent's container `<slug>-<entry>`), not by the row name, so they act on the right container (the reporter left `skill-forge-serve` running for fear that a stop resolved by name; it does not).

## Contract diff (api-v1 v1.73)

Before (v1.4): "a `services` report entry with `owner` … is stored with `source='owned'`, `name` = the entry name, `catalog_entry` = the entry name …". Before (v1.24/v1.69): "An owned report never moves a service row away from another project …; that row stays and `service.owner_conflict` is audited."

After: "`name` = the entry name, unless that name is held on the host by a row of another project: then `name` is the first free of `<slug>-<entry>`, `<slug>-<entry>-N` on the host and in the report, and the row is audited once as `service.owner_renamed`. `catalog_entry` is always the entry name; clients find an entry's rows by `project_id` and `catalog_entry`, never by `name`. An owned report still never moves another project's row." New audit action `service.owner_renamed`.

No route, field or status code changes. Consumers (the console, MCP, edge config, image versions) already match by `catalog_entry` and simply see the second project's row.

## Rollout and the existing case

Nothing to backfill. On the first services report after the release, a stuck entry's row appears under its fallback name and its routes go live. On bot-ops-vm the old `skill-forge-serve` container appears as an owned row of Skill Forge if the `serve` entry still exists there, else as a discovered row as today; it can then be stopped from the console. Rollback: deploy the previous server; rows already stored under a fallback name stay owned and keep working until their next report, when the old code skips the entry's name again for that project (the fallback row is then left alone and marked gone by the presence sweep). Harmless.

## Alternatives

- Key rows by `(host_id, project_id, name)`. Cleaner in principle, but a migration, every `ON CONFLICT (host_id, name)` and the services list contract change, and two rows with the same name would read the same in the host view.
- Refuse a second entry of the same name on a host at deploy time with a clear message. Less code, but the user must rename an entry that is valid in its own project.
- Always name owned rows `<slug>-<entry>`. Consistent, but renames every existing row on release and changes what every list shows.

## Tests

- db and memstore (parity): project A owns `serve` on host h; project B (slug `b`) reports owned `serve` (`container_name` `b-serve`) → row `b-serve` owned by B with `catalog_entry` `serve`; A's row unchanged; one `service.owner_renamed` audit; no `service.owner_conflict`. A second report: same row (same id), no second audit, not gone.
- `EntryHosts(B)` lists h for `serve` (routes no longer pending; an edge route test with two projects).
- `b-serve` already taken by an unrelated row of A (or in the report) → `b-serve-2`.
- A's `serve` is org-level of the same workload (after `reassign=org`) → conflict as today; org-level of a different workload → v1.69 rename as today.
- Ownership ends for B's row (entry deleted) → row becomes discovered and keeps project B and its name; re-creating the entry re-owns the same row.
- As the `deploybot_api` role: the insert and audit run with the existing grants.
- Docs: `docs/contract-status.md` (one sentence), `api/docs/design.md` review rules, `api/README.md`, `CHANGELOG.md` (plain-words bullet under Unreleased).
