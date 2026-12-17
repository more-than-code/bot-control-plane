# Spec: remove an entry's containers over MCP, before and after the entry is deleted

Status: rev 2, approved by Joe 2026-12-17 (decision card "Approve rev 2 with migration 0050"). Rev 1 was approved the same day ("Go ahead"); rev 2 adds migration 0050 (§6), because parts 2 and 3 cannot store their plans without it. Fixes DD f76v: deleting a catalog entry leaves its containers on the hosts for good (seen 2026-12-14 on bot-ops-vm: skill-forge-serve and skill-forge-scram-verifier, exited, still listed by list_services with gone_at null), and no MCP tool removes them.
Tier 3 (api-v1 contract, user-visible flow, migration). Contract: api-v1 v1.79. Migration 0050 (rev 2, §6). No agent-protocol change: the agent's existing `image_remove` task (`{"project","entry"}`) does the removal.

## 1. What exists

- `POST /v1/projects/{id}/catalog/{name}/remove` (`{"host_id","idempotency_key"}`, grant deploy, delegated plan + confirm) runs `image_remove` on one host. It needs the entry to exist, and MCP has no tool for it.
- `DELETE /v1/projects/{id}/catalog/{name}` deletes the entry and says "running containers are not stopped".

## 2. Change

1. **`remove_entry` MCP tool** over the existing remove route (plan, then confirm), one host per call. Description: stops and removes the entry's container on that host; volumes are kept.
2. **Delete with containers.** `DELETE …/catalog/{name}` accepts `{"remove_containers": true}`. The plan lists each host where the entry has a container (from the stored services). At confirm the API runs `image_remove` on each listed host, then deletes the entry. A host that is offline or refuses keeps the entry and answers which host and why, so nothing is left without an entry that could still reach it. MCP `delete_catalog_entry` gains `remove_containers`; its result names the containers removed per host. Without the flag: today's behaviour, and the plan now says which hosts still have a container.
3. **Leftovers of a deleted entry.** `POST /v1/projects/{id}/hosts/{host_id}/services/{entry}/remove` (`{"idempotency_key"}`, project owner or admin, delegated plan + confirm) runs `image_remove {"project","entry"}` only when the host reports a Deploybot-managed container for that project and entry and no catalog entry of that name exists. MCP: `remove_entry` takes the same arguments and uses this route when the entry is gone. This clears today's two containers on bot-ops-vm.

## 3. Contract diff

- New body field `remove_containers` on the catalog DELETE (optional, default false); its plan text and result gain a per-host list.
- New route item 3. Refusals: `not_found` (no such managed container), `conflict` (an entry of that name exists: use the catalog remove route), `unavailable` (host offline).
- Delegated policy for the new route: plan + confirm, like the catalog remove route.

## 4. Tests

API: plan lists hosts; confirm removes then deletes; offline host keeps the entry; leftover route only for a managed container with no entry; delegated plan required. MCP: both tools' schemas, plan and result texts. The removal itself is the agent's tested `image_remove`.

## 5. Rollback

Revert; nothing stored changes. Containers already removed stay removed (volumes are never touched).

## Recommendation

Approve all three parts. If you want it smaller, part 1 alone needs no contract change, but it leaves today's leftovers on bot-ops-vm in place; parts 2 and 3 are what close the defect.

## 6. Rev 2: migration 0050 (found while building)

Rev 1 said "no migration". That is wrong for parts 2 and 3:

- A delegated catalog delete is stored in `app.catalog_write_confirmations`, whose shape CHECK requires `body IS NULL` for `delete`, so the plan cannot carry `remove_containers`.
- A remove is stored in `app.catalog_confirmations`, whose `entry_id` is NOT NULL with a foreign key to `app.catalog_entries`, so a deleted entry's leftover container cannot have a plan there.

Migration 0050 changes `app.catalog_write_confirmations` only:

1. The shape CHECK also allows `delete` with `body = {"remove_containers": true}`; the hosts are read again at confirm, so the plan stores no host list.
2. A new action `remove_leftover` with a new nullable `host_id uuid` column (foreign key to `app.hosts`, ON DELETE CASCADE): `entry_name` is the deleted entry's name, `body` and `base_spec_hash` are NULL, `host_id` is required for this action and NULL for every other one.
3. `deploybot_api` keeps its table grants (INSERT covers the new column). The down file deletes `remove_leftover` and `remove_containers` rows, then restores the 0043 CHECKs and drops the column.

Part 1 needs none of this and ships first. Rollback: the API before v1.79 never writes the new shapes; migrate down after rolling the API back.

Found while building part 3 (no contract change): once an entry is deleted, the host's next services report lists its container as a discovered row named `<project slug>-<entry>`, not as the owned row. The leftover route therefore looks for an owned row of the entry or a discovered container row of that name, on a host where the project has deploy access; the agent still removes only a container whose Deploybot labels name that project and entry.
