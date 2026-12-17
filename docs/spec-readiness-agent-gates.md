# Spec: readiness reports the image-healthcheck agent gate and whether a host is console-managed

Status: rev 1, approved by Joe 2026-12-17 ("Go ahead", answering the coordinator's post asking him to approve spec PR 142). Fixes DD mkds (check_readiness says ready, then the deploy is refused 409 unsupported_agent) and DD h22e part 3 (the host policy fix gives both the Policy tab link and the runner.toml snippet, even when only one can work).
Tier 3 (api-v1 readiness shape). Contract: api-v1 v1.77 (v1.74 and v1.75 are claimed by open spec PRs #118 and #119; #119 also touches the `host_policy` row, so whichever merges second rebases). No migration, no agent-protocol change, no console change.

## 1. Problem

- api-v1 v1.63 added a deploy and rollback gate (`imageHealthcheckReady`, `api/internal/api/catalog_image.go`): a service whose `health_policy.on_unhealthy` acts and that has no `spec.healthcheck` needs the host's hello `programs.image_healthcheck_policy` (bot-agent 0.2.20+). Readiness does not run it, so `check_readiness` says ready on an older host and the deploy then answers 409.
- The `host_policy_snippet`, `allow_project` and `allow_edge` fixes do not say whether the host is console-managed (`console_policy = true`). The API knows (`host.Programs.ConsolePolicy`); MCP cannot (the policy GET is console only). So MCP gives the agent both the Policy tab link and the snippet and leaves the choice to it.

## 2. Change

1. **Agent gate row.** With `host_id` and an image service entry, readiness runs `imageHealthcheckReady(host, img, "deploy")`. When it fails, the `host_images` row is `missing` with message `reasonNoImageHealthcheck` ("this host's agent must be upgraded to use on_unhealthy with the image's own health check") and fix `{"action":"upgrade_agent","host_id"}`. Reported under the existing check name, as v1.50 item 9 did for host networking, so readers keep their check list. When the host does not run containers at all, that row stays as today.
2. **New fix action** `upgrade_agent` (`host_id`). MCP's next step: "call upgrade_agent with host_id …, then confirm; or add spec.healthcheck to the entry".
3. **Managed flag on policy fixes.** Fixes `host_policy_snippet`, `allow_project` and `allow_edge` gain `"managed": true|false` (the host's hello `console_policy`). MCP then gives one step: managed → the Policy tab link only; not managed → `host_policy_snippet` (or the runner.toml line) only.

## 3. Contract diff (api-v1 v1.29 item 7, Readiness)

- Before: `host_images` is `ok` or `missing` ("this host does not run containers", fix none). `fix.action` is one of `create_env_set|fill_value|add_file|connect_github|add_registry_login|grant_deploy_access|host_policy_snippet|…|allow_project|none`.
- After: `host_images` can also be `missing` with the agent-gate message and fix `upgrade_agent`. `fix.action` adds `upgrade_agent` (with `host_id`). `host_policy_snippet`, `allow_project` and `allow_edge` fixes add `managed` (bool). Additive; deploy refusals unchanged.
- Consumers: MCP `check_readiness` (allowlists fix fields: add `managed` and the new action), the console Readiness panel (shows the message; an unknown action shows as no action today, so it needs only a label "Upgrade bot-agent" linking the host page).

## 4. Tests

API: readiness on a host without `image_healthcheck_policy` for an on_unhealthy service with no healthcheck → `host_images` missing + `upgrade_agent`; with a healthcheck → ok; `managed` true/false on the three fixes. MCP: projection keeps `managed` and the new action; next step per case; no snippet text on a managed host, no Policy link on an unmanaged one. Console: the label.

## 5. Rollback

Revert the commit; no stored data changes. Older MCP builds ignore the new fields and action (their next step is "").

## Recommendation

Approve as written. Low risk, additive, and it closes the "ready, then refused" gap that makes agents retry blind.
