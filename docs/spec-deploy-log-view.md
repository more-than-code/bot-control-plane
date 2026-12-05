# Spec: see why a past deploy failed, from the console and the bell

Rev 1 (2026-12-02), approved by Joe 2026-12-05 ("I would say yes", then "ok" after the briefing in the thread "Show why a deploy rolled back"). api-v1 **v1.67** (no migration, no agent-protocol change). Defect Drainer requirement `DEF-20261202-console-show-a-past-deploy-s-reason-and-mqle`. Pairs with bot-agent PR #28 (`DEF-20261202-rolled-back-deploy-stores-the-old-contai-jgrg`), which makes the stored log tail of a rolled-back deploy the failed container's instead of the restored one's.

## 1. Problem

Joe checked one real rollback (AI Hub UAT, `services-admin`, 2026-12-02): three deploys rolled back, and the cause (a Flyway migration failing on a duplicate column) could not be seen in the console.

What a person sees today:

- **Deploy drawer, right after a deploy:** outcome, reason and the agent's last log lines. Gone once the drawer closes.
- **Deploy drawer, History list:** outcome, digest, time and `reason` per row (v1.47). The stored log tail (`GET …/deploys/{deploy_id}`, v1.47 item 5) is never shown: only MCP `deploy_history` reads it.
- **Bell:** a `deploy` problem ("services-admin deploy rolled back on ip-…") with a fixed detail per outcome ("Unhealthy after deploy; the previous version is running.") and an `href` to the Catalog & services tab filtered to the entry and host. Nothing points at the deploy that failed.
- **Toast:** only problems at level `needs_action` toast (`$lib/problem-alerts`). `rolled_back` is `heads_up`, so it never toasts; `rollback_failed`, `auto_gave_up` and `auto_failed` are `needs_action` and do. Their View button follows the same catalog `href`.

So the reason is visible in two clicks, but the log of the failed deploy is not reachable from the console at all, and the bell's text does not say why.

## 2. Changes

### 2.1 API (api-v1 v1.67)

1. **`deploy` problem detail:** the reason stored on the newest finished row (`ImageDeploy.reason`, v1.47 item 3), clipped to 300 characters with "…", instead of the fixed sentence. When that row has no reason (an older row), the fixed sentence of today stays. The title and level are unchanged.
   - Safe for the bell's rule (v1.41 item 1: no token, secret, env value or log line): the agent's reason is built only from fixed words, codes, states and health-check targets (agent-protocol v1.19), and the API's own reasons are fixed sentences. Both are already exact-value redacted when stored.
2. **`deploy` problem `href`:** adds `catalog.deploy=<deploy id>` of that newest row to today's `tab=catalog&catalog.host=…&catalog.q=<entry>`. The problem is updated on every failing deploy (`DeployHook`), so the link follows the newest failure.
3. Nothing else changes: same `Problem` shape, same audience, same levels, no new route. The console reads the log through the existing `GET /v1/projects/{id}/catalog/{name}/deploys/{deploy_id}?host_id=`, which already returns `lines: null` to a caller without the `logs` or `deploy` action.

### 2.2 Console

1. **History row "Show log":** every finished row in the deploy drawer's History list (not `in_flight`) gets a small "Show log" link. It opens a **Deploy log** view inside the drawer: badge, digest, time, the stored reason, and the stored lines in the same scrolling `<pre>` the deploy result uses today. "No log lines were stored for this deploy." when `lines` is `[]` (older rows, automatic agent actions); "You need the logs or deploy permission to see this log." when `lines` is null. A Back link returns to the History list.
2. **URL state:** the Deploy log view is `catalog.deploy=<deploy id>` (with `catalog.q` and `catalog.host`, like `catalog.logs`). Opening the URL opens that entry's deploy drawer on that host with the Deploy log view; an unknown or malformed id shows the History list with a notice "That deploy was not found." Closing the drawer drops the parameter.
3. **Bell:** no code change beyond the new detail and `href`: a deploy item now reads e.g. "services-admin deploy rolled back on ip-172-31-2-30 — the container kept restarting (1 restarts); rolled back; the previous version is running again", and clicking it opens that deploy's log.
4. **Toast:** levels stay as they are. A plain rollback (`rolled_back`, `auto_rolled_back`) stays `heads_up` with no toast: the service is up, and whoever deployed already sees the result in the drawer. `rollback_failed`, `auto_gave_up` and `auto_failed` keep their toast; its View now opens the failed deploy's log through the new `href`.

### 2.3 MCP

No change. `list_problems` returns the new detail and href as data; `deploy_history` already shows the stored reason and lines.

## 3. Contract diff (api-v1)

| Interface | Before (v1.41/v1.47) | After (v1.67) |
|---|---|---|
| `Problem.detail` for kind `deploy` | fixed sentence per outcome | stored reason of the newest finished row (≤ 300 chars), else the fixed sentence |
| `Problem.href` for kind `deploy` | `/projects/{id}?tab=catalog&catalog.host=…&catalog.q=…` | the same plus `&catalog.deploy=<deploy id>` |
| Routes, shapes, audiences, levels | — | unchanged |

Consumers: the console bell and toasts (read `detail` and follow `href`), MCP `list_problems` (passes both through). An older console ignores `catalog.deploy` and lands on the filtered catalog tab as today.

## 4. Acceptance criteria

1. After a `rolled_back` deploy, the bell item's detail is that deploy's stored reason, and its link opens the deploy drawer on the Deploy log view of that deploy, showing the failed container's lines (with bot-agent PR #28 on the host).
2. Each finished History row has "Show log"; it shows the stored reason and lines, or the empty or no-permission sentence.
3. Reloading a `catalog.deploy` URL reopens the same view; closing the drawer removes the parameter.
4. `rolled_back` still does not toast; `rollback_failed` still toasts, and its View opens the failed deploy's log.
5. A reason longer than 300 characters is clipped in the problem detail; a row without a reason keeps today's fixed sentence.

## 5. Tests

- API: `problems_http_test.go` — deploy problem detail equals the stored reason; clipped at 300; falls back to the fixed sentence for a row without a reason; `href` carries `catalog.deploy` of the newest failing row and moves to the next failing row. Memstore and the DB store need no change (no new column), so no database gate beyond the existing problem tests.
- Console: `pnpm test` unit tests for the `catalog.deploy` parsing (valid, malformed, missing entry), the Deploy log view states (lines, empty, null), and that closing the drawer drops the parameter; `tests/components-reuse.test.ts` stays green (the view reuses the existing log `<pre>` and `StatusBadge`).
- `pnpm check`, Go gates as in AGENTS.md.

## 6. Rollback

No migration and no stored data change. Rolling the API back restores the fixed detail and the old `href`; rolling the console back ignores `catalog.deploy`. Either side can go first.

## 7. Out of scope

- Log lines for automatic agent actions (`auto_rolled_back`, `auto_gave_up`, `auto_failed`): those rows store no tail today, because the agent's `auto_action` frame carries none. That is `docs/spec-auto-action-logs.md` (api-v1 v1.68, agent-protocol v1.29); with it, "Show log" works for those rows with no further console change.
- New toast rules (for example a toast for the person's own rollback while the drawer is closed).
- Email or desktop notifications beyond what the bell already does.
