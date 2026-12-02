# A deployed entry takes its name back from a different container (api-v1 v1.69)

Rev 1, 2026-12-02. Approved by Joe 2026-12-02 (decision card: "Claim it if it's another container"). DD `DEF-20261202-deployed-image-shows-not-deployed-when-a-b7n7`. Tier 3: changes an api-v1 rule (v1.24 item on `service.owner_conflict`, batch 2 item 31). No migration, no agent-protocol change, no MCP or console change.

## Problem

AI Hub's image entry `adminer` deployed on ip-10-0-15-188 at 2026-12-02 03:00 UTC (deploy succeeded, container `ai-hub-adminer` running), but the catalog's Services column says **Not deployed**.

Since 2026-10-25 the host also ran a hand-run container named `adminer`. The agent reported it with no owner, so it was stored as a discovered, org-level row `adminer` (`project_id` null). After the deploy, the agent's report holds the owned container under the entry's name `adminer`, and the hand-run one as `adminer-2` (the agent keeps names unique within a report).

`UpsertDiscovered` → `ownerConflict` finds the org-level row `adminer`, treats it as a conflict, skips the owned row and audits `service.owner_conflict`. So:

1. No owned row exists. The console (`groupCopies`) and MCP (`entry_status` without `host_id`) find no copy.
2. The old row is frozen: it is skipped, so `last_seen_at` stops (02:55), yet its name is still in the report, so `gone_at` is never set.

The rule was written to stop an owned report from taking over **another project's** row, or a row that was **moved to org level** by `DELETE …/access?reassign=org`. It also catches a row of an unrelated container that only shared the name, which is the common case when someone moves hand-run containers into the catalog.

## Change

In `ownerConflict` (both stores), when the existing row with the entry's name is org-level (`project_id` null, `source` `discovered`) **and describes a different workload** than the owned report, it is not a conflict:

- A row or report names a workload when it is a `container` with a `container_name`, or `systemd` with a `systemd_unit` (with its `systemd_scope`). The two are *different* only when **both** name one and those differ (`store.DifferentWorkload`). A `process` row or report, or one without the field, names none, so it stays a conflict as today.
- The old row is **renamed out of the way** in the same transaction: its name becomes `store.Unique(name, 63, taken)`, avoiding every row on the host and every name in this report (so `adminer-3` here, since `adminer-2` exists and is reported) and `gone_at` is set to the report time (the new name is never in this report). If no free name is found, the row is a conflict as before. Its id, display name, health checks and history stay with it, at org level. The owned row is then inserted under the entry's name with a new id, as for any first report.
- Audit `service.owner_takeover` (via `agent`, org of the host, `service_id` of the renamed row), detail `{"name","renamed_to","project","entry"}`. Once per rename, so no window is needed.

Unchanged:

- A row of another project is still a conflict.
- An org-level row of the **same workload** (what `reassign=org` leaves: it keeps `container_name` `<slug>-<entry>` or the unit) is still a conflict, so access removal is not undone by a redeploy (batch 2 item 31 stands).
- `declared` rows are handled as today.

## Contract diff (api-v1 v1.69)

Before (v1.24): "An owned report never moves a service row away from another project, or from an org-level row … Known limit in phase 1: an org-level row (after `?reassign=org`, or a discovered row whose name matches an entry) is never claimed by a later owned report."

After: "An owned report never moves a service row away from another project, or from an org-level row of the same container or unit (for example after `?reassign=org`); that row stays and `service.owner_conflict` is audited. An org-level discovered row of a different container or unit that holds the entry's name is renamed (`<name>-N`, kept at org level with its history) and audited as `service.owner_takeover`, and the owned row takes the name." New audit action `service.owner_takeover`.

No route, field or status code changes. Consumers: the console and MCP read rows as before and simply see the owned row.

## Rollout and the existing case

Nothing to backfill: on the first agent report after the release (within 60 s), the stuck `adminer` row is renamed and marked gone, and the owned row appears. Rollback: deploy the previous server; rows already renamed stay renamed, which is harmless.

## Alternatives

- Keep the rule and explain it in the console ("name held by an unmanaged service on host X"). Less code, but the entry still shows no copy and the old row stays frozen.
- Re-own any org-level row. Undoes the decided `reassign=org` rule.
- Delete the stale org-level row instead of renaming it. Loses its health history and display name.

## Tests

- db and memstore (parity): an org-level container row `foo` with `container_name` `foo`, then an owned report `foo` (`container_name` `p-foo`) plus discovered `foo-2` (`container_name` `foo`) → owned row `foo` in project p with `catalog_entry` `foo`; old row renamed `foo-3`, `gone_at` set, still org-level; one `service.owner_takeover` audit.
- Same, but the org-level row has `container_name` `p-foo` (a reassigned row) → conflict as today, no rename.
- A row of another project → conflict as today.
- A systemd row versus an owned container → takeover; same container → conflict; a process row → conflict (`store` unit test for each case).
- As the `deploybot_api` role: the rename and audit run with the existing grants (`TestValueRequestsAsAPIRole` pattern).
- Docs: `api/docs/design.md` review rules, `api/README.md`, `docs/contract-status.md` (one sentence). The `CHANGELOG.md` bullet is written by the release thread, as for v1.66 (the file has no unreleased section).
