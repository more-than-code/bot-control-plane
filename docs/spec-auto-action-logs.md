# Spec: keep the logs of a container the agent acted on by itself

Rev 2 (2026-12-05): corrects the rollout in §2 item 4, §5 and acceptance 4 (review of PR #72 found that rev 1 overstated mixed-version safety); approved by Joe 2026-12-05 ("Approve rev 2"). Rev 1 (2026-12-02), approved by Joe 2026-12-05 ("I would say yes", then "ok" after the briefing in the thread "Show why a deploy rolled back"). api-v1 **v1.68**, agent-protocol **v1.29** (bot-agent), no migration. Defect Drainer `DEF-20261202-automatic-rollbacks-and-restarts-save-no-gvwy`. Joe asked for it on 2026-12-02 ("do it") after `docs/spec-deploy-log-view.md` (api-v1 v1.67) left it out of scope.

## 1. Problem

A service with `on_unhealthy` `restart` or `rollback` (agent-protocol v1.9) is watched by the agent's supervisor. When its container stays unhealthy, the agent restarts it, rolls back to `-prev`, or gives up, and sends an `auto_action` frame: action, `reason` ("unhealthy for 90s"), result and digest. The API stores an `image_deploys` row (`auto_restarted`, `auto_rolled_back`, `auto_gave_up`, `auto_failed`) with **no log tail**.

So after an automatic rollback the unhealthy container is removed and its logs are gone; `deploy_history`, and the console's "Show log" from v1.67, have nothing to show for these rows. A restart keeps the container, but its log keeps growing and the moment it went unhealthy scrolls away.

## 2. Agent (agent-protocol v1.29, bot-agent)

1. **Read the tail before acting.** For `restart` and `rollback`, the supervisor calls helper `container_logs` for the entry (the current, unhealthy container) **before** `container_restart` / `container_rollback`, with `lines` 50. For `gave_up` it reads the same tail when it reports. A failed or refused read gives no lines; the action goes ahead as today.
2. **Redaction.** The helper redacts as for every `container_logs` call: the v1.0.1 patterns and the host's own env-file values. The supervisor holds no task, so it has no project env secret values or registry token to pass in `redact` / `redact_env`; the API redacts those before storing (§3.2), as it already does for deploy tails. The agent applies its line and byte caps (≤ 50 lines, each ≤ 2048 chars, ≤ 16 KiB in all, newest kept).
3. **`auto_action` frame** gains optional `"lines": [string]`, sent only when the server enabled it (item 4). Absent means no lines (older agents, read failed, gate off). The unacknowledged queue (cap 100) keeps the lines with the frame, so a resend after a reconnect carries them; worst case about 1.6 MiB of memory.
4. **Gate:** `hello.programs` gains `"auto_action_lines": true` from an agent that implements this section. The server sends `config.auto_action_lines: true` in `hello_ok` and `config_update` only to a host that advertised it. An older server never sends it, and the agent then never adds `lines` (an older server rejects an `auto_action` with an unknown key as a bad shape and drops the action); a queued frame is sent without its lines on a connection whose config does not enable them. **But** an API before v1.68 parses `hello.programs` strictly and refuses a programs object with an unknown key, so it treats a new agent's host as having no programs (no deploys, no automatic actions accepted) until the API is upgraded. This is the same as `image_healthcheck_policy` in v1.28 (api-v1 v1.63): the API must be released first (§5).
5. Nothing else changes: same actions, thresholds, limits, ack and replay rules; the root helper and `runner.toml` are untouched (the helper's `container_logs` verb is used as it is today).

## 3. API (api-v1 v1.68)

1. **Hello and config:** store `programs.auto_action_lines` with the other hello flags and send `config.auto_action_lines: true` to such a host.
2. **Ingest:** `ValidateAutoAction` accepts optional `lines`: an array of at most 50 strings, each valid UTF-8 and ≤ 2048 bytes; anything else rejects the frame as today ("shape"). The lines are redacted with the entry's current secret forms (`redactValues`, the same as a deploy tail) and capped by `storedTail` (newest 50 lines, ≤ 16 KiB), then written to `image_deploys.log_tail` on the auto row (`RecordAutoAction`, DB and memstore). A replayed `id` stores nothing again, as today.
3. **Reading:** no route change. `GET …/deploys/{deploy_id}` already returns `lines` for any row (re-redacted, null without `logs` or `deploy`), so auto rows now return their stored tail; rows from older agents return `[]`. MCP `deploy_history` shows them the same way, and the console's "Show log" (v1.67) works for auto rows with no further change.
4. **Permissions and grants:** unchanged. `deploybot_api` already has table-level `INSERT` on `app.image_deploys` (migration 0009), so writing `log_tail` on insert needs no new grant; a test runs `RecordAutoAction` with lines as the `deploybot_api` role.

## 4. Contract diff

| Interface | Before | After |
|---|---|---|
| agent-protocol `hello.programs` | … `docker_health`, `health_policy` | adds optional `auto_action_lines: true` |
| agent-protocol `config` (`hello_ok`, `config_update`) | … `docker_health` | adds optional `auto_action_lines: true`, sent only to a host that advertised it |
| agent-protocol `auto_action` frame | `id, t, project, entry, container, action, reason, result, digest` | adds optional `lines: [string]` (≤ 50, each ≤ 2048 bytes), only with `config.auto_action_lines` |
| api-v1 `GET …/deploys/{deploy_id}` | `lines: []` for auto rows | the stored tail of the unhealthy container |
| api-v1 host `programs` object | — | gains `auto_action_lines` (bool), like `docker_health` |

Consumers: the API's agent hub (ingest), the agent's supervisor, MCP `deploy_history` and the console (read only, no change).

## 5. Rollout and rollback

- Order: **API first** (accepts and enables), then the agent release. A new API with an old agent changes nothing: an old agent never advertises the flag.
- A new agent with an API before v1.68 is **not** safe: that API refuses the host's `programs` object (unknown key `auto_action_lines`), so the host loses deploys and automatic actions until the API is upgraded. So the agent release waits for a server release with v1.68 live on us1.
- Rolling the API back: never below v1.68 while any agent at or above the v1.29 release connects; roll those agents back first. Stored tails stay in `log_tail` (the column predates this change).
- Rolling the agent back: it stops advertising; nothing else to undo.
- Follow-up (not in this change): DD `DEF-20261205-api-should-ignore-unknown-hello-programs-yimp` asks whether the API should ignore unknown hello `programs` keys, which would make later flags safe in either order.

## 6. Acceptance criteria

1. With both sides on the new versions, an automatic rollback stores the last ≤ 50 lines of the container that was unhealthy (not of `-prev`), and `deploy_history` and the console's "Show log" show them.
2. The same for `auto_restarted` and `auto_gave_up`; `auto_failed` (the helper call failed) stores the tail read before the call.
3. A project env secret value that appears in the container's output is stored redacted.
4. An old agent with a new API behaves exactly as today (no lines, no dropped actions). A new agent is released only after the API with v1.68 is live (§5).
5. A replayed frame does not store or change lines.

## 7. Tests

- bot-agent: supervisor tests that the logs call comes before `container_restart` / `container_rollback` and that the frame carries those lines (the fake helper returns different lines after a rollback, as in `TestRollbackReportsFailedContainerLog`); no `lines` key without `config.auto_action_lines`; a failed logs read still acts and sends no lines; the queue resends lines after a reconnect; config decoding accepts the new key. Gates: `go test -race ./internal/agent/run/...`, the full suite as a non-root user.
- bot-control-plane: `ingest` validation (count, length, UTF-8, unknown keys); hub tests that lines are redacted with the entry's secret forms and capped; `config.auto_action_lines` only for an advertising host; memstore and DB parity for `RecordAutoAction` with lines, run as `deploybot_api` against the test database; the single-deploy route returns them.

## 8. Out of scope

- A richer `reason` for automatic actions (which health check failed): the supervisor only sees Docker's `unhealthy`.
- Logs for program (systemd) entries.
