# Spec: readiness forgets a policy refusal once runner.toml changes (api-v1 v1.75)

Rev 1, 2026-12-11. Defect Drainer DEF-20261206-bot-agent-refused-deploy-refused-5uk3 (P2, reported by asing1elife). Tier 3 (api-v1 readiness semantics and the `catalog.deploy` audit detail). Waits for Joe's approval before code.

Numbering: open spec PRs #116, #117 and #118 all claimed v1.72 on 2026-12-11, so this spec takes v1.75 (v1.72 to v1.74 left for those three). PR #116 (readiness `host_projects`, DD 8yg3) also edits `checkHostPolicy`'s neighbourhood in `readiness.go`; whichever merges second merges the other in.

## 1. Problem

The report (translated): after switching an entry's image to another registry domain, Deploy is refused and the panel says the host must allow the image. The person adds it to `runner.toml` and then has to restart bot-agent, but the console does not say how. After the restart, the Readiness refresh button still shows **Missing · Host policy · this host does not allow image …**. Deploy then works, and only then does the Missing line go away. "The refresh button is useless."

Two causes, both in bot-control-plane:

1. **Readiness cannot see the fix.** On a host whose root has not set `console_policy = true`, the API does not know the host's image allowlist. `checkHostPolicy` (`api/internal/api/readiness.go`) reports `host_policy` `missing` whenever the entry's newest `catalog.deploy` audit row for that host is a `policy_denied` refusal (api-v1 v1.29 item 7). That row does not change when the root edits `runner.toml` and restarts the agent, so Refresh re-reads the same answer until the next deploy writes a newer row.
2. **The restart step is vague.** The Allow on host dialog says "then restart bot-agent" with no command, and the snippet `note` says the same. bot-agent reads `runner.toml` only at startup (bot-agent `docs/install.md`), so the step is needed and must be exact.

What the API does know: every agent with a `runner.toml` sends `hello.programs.policy_hash`, the SHA-256 of the file (agent-protocol v1.3), on every connect. After an edit and a restart the hash changes. An edit without a restart leaves it unchanged, which is also right: the running agent still refuses.

## 2. Change

1. **The refusal row records the policy it was refused under.** When the API writes the `catalog.deploy` (or `catalog.rollback`) deny row for a `policy_denied` refusal, the detail gains `policy_hash`: the host's `programs.policy_hash` as the API had it when it sent the task. Only for that reason, and only when the host had one. No other row changes.
2. **Readiness treats a refusal under an older policy as unknown.** In `checkHostPolicy`, the non-managed branch reports `missing` only when the newest row is a `policy_denied` refusal **and** either the row has no `policy_hash` (rows written before this change: today's behaviour) or it equals the host's current `programs.policy_hash`. When the hashes differ, the check is `unknown` with the message "the host's runner.toml changed since the last refusal; the allowlist is checked at deploy" and fix `none`. A console-managed host is unchanged (it is already exact from `image_patterns`).
3. **Exact restart step.** The snippet `note` (`GET …/catalog/{name}/host-policy-snippet`) ends with the commands instead of "then restart bot-agent": "…then run `sudo bot-agent policy check /etc/bot-agent/runner.toml` and `sudo systemctl restart bot-agent`." The console's Allow on host dialog shows those two lines as a third copyable command block ("Then check the file and restart the agent"), followed by "Then press Refresh under Readiness." No new field in the snippet answer; MCP `host_policy_snippet` passes `note` through as now.
4. **Contract text (api-v1 v1.75).** v1.29 item 7's sentence becomes: "`host_policy` is `unknown` unless the entry's latest deploy to that host ended `policy_denied` under the host's current `runner.toml` (the row's `policy_hash` equals the host's `programs.policy_hash`, or the row has none), then `missing`." Item 427's `catalog.deploy` audit list gains `policy_hash` (policy refusals only). The snippet `note` wording is not contract.

No migration, no new route, no answer shape change, no agent change.

## 3. Alternatives

- **Compare times** (refusal time against the agent's last connect): restarting the agent without editing the file would clear the Missing line while the deploy is still refused. The hash is exact.
- **Ask the host** on Refresh (a policy check task): needs an agent-protocol change and a new agent; readiness is meant never to contact the host.
- **Tell people to turn on `console_policy`**: the right long-term path (the Policy tab edits and restarts for them), but it is the host root's choice and does not fix hosts that keep a hand-edited file.

## 4. Contract diff

| | Before (v1.29 to v1.74) | After (v1.75) |
|---|---|---|
| `host_policy`, non-managed host, newest row `policy_denied`, same policy | `missing` | `missing` |
| same, `runner.toml` changed and agent restarted since | `missing` until the next deploy | `unknown`, "the host's runner.toml changed since the last refusal; the allowlist is checked at deploy" |
| same, row written before v1.75 (no `policy_hash`) | `missing` | `missing` |
| console-managed host | exact from `image_patterns` | unchanged |
| `catalog.deploy` / `catalog.rollback` deny detail for `policy_denied` | `reason`, `entry`, `host` | adds `policy_hash` |
| snippet `note` | "…then restart bot-agent." | names `sudo bot-agent policy check …` and `sudo systemctl restart bot-agent` |

## 5. Rollout and rollback

- API only; ships in the next server release. Older agents already send `policy_hash`.
- Rollback: an older API ignores the extra detail key and reports `missing` as before. Nothing to clean up.

## 6. Tests and acceptance

1. A deploy refused `policy_denied` writes a deny row whose detail has the host's `policy_hash`; a refusal for another reason does not. (Fails on today's code.)
2. Readiness after that refusal: same hash → `missing` with the `host_policy_snippet` fix; host reconnects with a different `policy_hash` → `unknown` with the new message and fix `none`. (The second fails on today's code.)
3. A refusal row without `policy_hash` → `missing` (old rows keep today's answer).
4. A console-managed host: unchanged (existing tests keep passing).
5. The snippet `note` names both commands; the console dialog shows the restart block (`pnpm check`, `pnpm test`).
6. `CHANGELOG.md`: one plain bullet under Unreleased: "After a host's root allows an image and restarts bot-agent, Refresh under Readiness no longer keeps saying the host does not allow it; Allow on host gives the exact restart command."
7. `docs/contract-status.md` gets the v1.75 sentence; `docs/contracts/` is not edited (frozen copies).

Gates: gofmt, `go build ./...`, `go vet ./...`, `go test -count=1 ./api/... ./mcp/...` as a non-root user; console `pnpm check` and `pnpm test`. No database change (the audit detail is JSON already).
