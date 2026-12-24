# Spec: programs found on a host show on Processes only

DD vtvm (`DEF-20261224-host-services-tab-name-found-programs-po-vtvm`). Joe, 2026-12-24, by voice, looking at `us1-portkey-io`: Postgres has no name and no status ("the state column shows seen"), found programs "should be different from … deployed service", "we have three caddies", and, asked whether programs that are on both tabs should be in one place: "just in one place, Processes is enough. Don't duplicate." Approved by Joe on 2026-12-24 ("Approve as written", decision card): the reading below and every recommendation in section 6.

Tier 3: a user-visible flow. Console only: no api-v1 number, no migration. Pairs with the agent spec bot-agent `docs/spec-listener-unit-by-user.md` (agent-protocol v1.36), which gives the names this page shows.

**How Joe's words are read here** (correct this if wrong): a program that runs directly on the host and that Deploybot did not deploy (Postgres, Caddy, sshd) leaves the Services tab and shows on the Processes tab only. Containers stay on Services, also the ones Deploybot did not deploy.

## 1. Goal

On a host's page, Services lists what Deploybot runs there (plus other containers), and Processes is the one place for everything else that runs on the host, with a name and its ports.

## 2. What exists today

- The Services tab (`docs/spec-host-services-tab.md`, approved 2026-12-22) lists every service row of the host: deployed entries, and everything the agent found by itself. A found row says "Not deployed by Deploybot", has no action, and its State is "Seen", or "Gone since" with a time. On `us1-portkey-io` that is 3 deployed rows and 16 found ones, 7 of them gone since November.
- A found program is one row per listening port when the agent cannot tell which process holds the port: `port 80 · caddy`, `port 443 · caddy`, `port 2019 · caddy`, `port 5432 · postgres`. Why, and the fix: the agent spec.
- The Processes tab lists the host's latest process sample: the top 20 by CPU, the top 20 by memory, and every process of a service the agent found (`collect.Select`). Its Service column shows the service's label, linked to the Services tab or the project page. It shows no ports. Postgres's processes are there under the name `postgres`, with no service.
- Both tabs read `GET /v1/hosts/{id}/services`; Processes also reads the process sample. Nothing here needs a new route or field.

## 3. Services tab

Rows shown: deployed rows as today, and container rows Deploybot did not deploy, read-only as today. A row of kind `systemd` or `process` that Deploybot did not deploy is not shown and not counted, gone or not. That removes the port rows and their "Gone since" history from this tab.

- The line above the table and the filter count what is left: "N services from M projects, K containers not deployed by Deploybot"; the filter's third choice reads "Other containers".
- A container Deploybot did not deploy keeps State "Seen": the services report does not say whether it runs (DD jmig, not in this spec).
- This supersedes "Rows shown" and the "Process" kind in `docs/spec-host-services-tab.md` section 3. Its actions, grants and phone layout are unchanged.

## 4. Processes tab

1. **Service column.** A process of a found program shows the program's name (after the agent change: `postgresql-18-main`, `caddy`), as plain text, since its row is no longer on Services. A process of a deployed entry or of a container keeps its link.
2. **Ports column**, new, after Service: the listening ports of the row's service, shown once, on the service's main process (the pid the service row carries), and blank on its other processes. The search box finds a port. On a phone the field is left out when blank, as the kit's table does.
3. **Ports with no known program**, one line under the table: `Ports in use by a program the agent cannot name: 22 (root), 2904 (joe)`. These are the found rows named `port-<n>` that the latest report still holds. Without the line they would be nowhere in the console, because such a listener has no process row to sit on. The line is left out when there is none.
4. **Running.** No state badge is added: every row on Processes is a running process in the sample whose time the tab already shows ("Sampled at …"). A program that stops leaves the list at the next sample, within about a minute.

What a person sees for Postgres after both changes: on Processes, the `postgres` processes with Service `postgresql-18-main` and, on the main one, Ports `5432`; Caddy once, with `80, 443, 2019`. On Services, neither.

## 5. What is not in this spec

- Naming root's listeners (sshd, nginx) and the ports of host-network containers (`port 8190 · 65532` and `port 8191 · 65532` are Deploybot's own api and mcp): both need the root helper. The second is DD 9jq4. Until then they are in the line of section 4.3.
- Running or Stopped for containers Deploybot did not deploy: DD jmig.
- Linking a found program to a project. It was offered on 2026-12-24; with found programs on Processes only, it is dropped unless Joe asks for it.
- Health checks and renaming of found programs from the host page: unchanged (not offered there today).
- The API, MCP `list_services` and the project page: unchanged. `list_services` still returns the found rows.

## 6. Decisions (Joe approved every recommendation, 2026-12-24)

| | Question | Recommendation |
|---|---|---|
| D1 | How the agent names another user's program: deduce it from the socket's user, agent only (names Postgres and Caddy, not sshd), or have the root helper read it exactly (names everything, but is new root code and a per-host switch)? | Deduce it, as the agent spec says. The helper step can follow under DD 9jq4. |
| D2 | Services keeps containers Deploybot did not deploy, read-only? | Yes. They were approved there on 2026-12-22 and a container is not one process. |
| D3 | The Ports column and the line of unnamed ports on Processes? | Yes to both, so that nothing the Services tab showed is lost. |

## 7. Plan

One PR in bot-control-plane, console only: `$lib/host-services.ts` (rows shown, summary, filter), `$lib/host-view.ts` and `routes/hosts/[id]/ProcessesTab.svelte` (Service text, Ports column, the line), the texts in English, Simplified and Traditional Chinese, `CHANGELOG.md`, `console/docs/design.md`, and a note in `docs/spec-host-services-tab.md` that section 3 is superseded here. It does not wait for the agent release: before it, Postgres shows on Processes without a service and port 5432 is in the line of unnamed ports.

Acceptance:

1. A host with two deployed rows, one hand-run container, a found unit with two ports and a `port-22` row: Services shows three rows and counts one other container; Processes shows the unit's name on its processes, both ports on its main process only, and the line names port 22 with its user.
2. A gone found program or port is on neither tab.
3. Searching Processes for `5432` finds the Postgres main process.
4. A process of a deployed entry still links to its project row; a found program's name is not a link.
5. A project member with `deploy` access sees on Processes only what the services route gives them: no ports and no line for rows they may not read.
6. At 390 px wide: no sideways scroll on either tab (phone-usability measuring script).

Tests: unit tests for the row filter, the summary, the Ports value and the line; `tests/components-reuse.test.ts` and `tests/kit-guard.test.ts` pass; a rendered check of both tabs. Gates: the path-selected `console` gates.

Rollback: revert the PR. Nothing stored changes.
