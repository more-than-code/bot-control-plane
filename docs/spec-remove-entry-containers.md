# Spec: remove an entry's containers over MCP, before and after the entry is deleted

Status: rev 1, approved by Joe 2026-12-17 ("Go ahead", answering the coordinator's post asking him to approve spec PR 142). Fixes DD f76v: deleting a catalog entry leaves its containers on the hosts for good (seen 2026-12-14 on bot-ops-vm: skill-forge-serve and skill-forge-scram-verifier, exited, still listed by list_services with gone_at null), and no MCP tool removes them.
Tier 3 (api-v1 contract, user-visible flow). Contract: api-v1 v1.79. No migration. No agent-protocol change: the agent's existing `image_remove` task (`{"project","entry"}`) does the removal.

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
