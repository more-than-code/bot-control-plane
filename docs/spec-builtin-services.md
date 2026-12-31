# Spec: Deploybot's own web server on the host's Services tab, as a built-in service

**Status:** Rev 1, 2026-12-31. Waits for Joe's approval; no code before it.
**Item:** Defect Drainer DEF-20261231-show-deploybot-s-own-web-server-on-the-h-lb1m (requirement, P3).
**Tier:** 3 (a user-visible flow; step 2 also changes the agent protocol, the root helper and api-v1).

Joe, 2026-12-31, looking for the web server of a host:

- "I cannot see it from services since it's not visible like the catalog owned service."
- "I suggest we have it also from Services tab, but different from catalog defined catalog owned services. [...] So the type will be built-in."
- "where I can see that web server for the page log"
- "And this built-in service could be opt-in for users."

**How the last one is read here:** a person chooses for each host whether it runs a built-in service, and no host gets one unasked. If Joe meant something else, such as hiding built-in rows until a person asks for them, sections 3 and 4 change.

## 1. What exists today

- A built-in service is one that Deploybot itself installs and runs on a host. There is one: the edge, a Caddy web server in the container `deploybot-edge`, which serves the apps' public addresses on ports 80 and 443.
- The agent reports it, and `GET /v1/hosts/{id}/services` returns it as `source` `discovered` with no project. The Services tab lists only what was deployed from a catalog (`docs/spec-host-programs-on-processes.md`, Joe, 2026-12-24), so it is left out. Its processes can be on Processes, and its switch is under Policy, Edge.
- **It is opt-in already, twice.** The host's own rules must allow it (`edge = true` in `runner.toml`; the default is off), and an owner or admin of the organization must switch it on (off for every new host). What is missing is a place where a person sees that the choice exists.
- Its log is nowhere in the console, the API or MCP.

This is narrower than the third type Joe dropped on 2026-12-24 (DD 18vr). That one needed someone to say which hand-installed program belongs to a product. Here Deploybot knows, because it installed the service.

## 2. Two steps

| Step | What | Where | Waits for |
|---|---|---|---|
| 1 | The built-in row, on or off | console only; no contract number, no migration | approval |
| 2 | Logs on that row | bot-agent, API, console; agent-protocol v1.43, api-v1 v1.150, no migration | approval, and DD 30kv (bot-agent PR 108) live on the host |

## 3. Step 1: the row

The rule of 2026-12-24 becomes: Services lists what was deployed from a catalog, and Deploybot's built-in services. Found programs and hand-made containers stay out.

| Column | On | Off |
|---|---|---|
| Service | Web server | Web server |
| Project | — | — |
| Kind | Built-in | Built-in |
| State | Running; Starting; Problem | Off |
| Health | — | — |
| Ports | 80, 443 | — |
| Actions | "⋯": Settings | "⋯": Turn on |

- **Name.** "Web server", since "edge" says little to someone who has not met the word. The Policy section's title becomes "Web server (edge)", so both places read as the same thing. Searching finds `edge`, `caddy` and `deploybot-edge` too.
- **State** comes from the host's `edge` summary (`enabled`, `status`), which the host page already has, and from the service row. `applied` with ports reported is Running. `pending` is Starting. `error`, or switched on while the host reports no container or no port, is Problem, and the tooltip points to Settings, where the reason is. Host offline: "No status", as for the other rows.
- **Actions.** One menu item, which opens Policy at the web server's section. Turning on and off stays there, with the confirm it has today, because turning it off takes down every public address on the host. There is no Stop, Restart or Remove on the row.
- **Place.** After the deployed rows in the default sort.
- **Count line.** "2 services from 2 projects, 1 built-in". A web server that is off is not counted, and the last part is left out when none is on. With nothing deployed the line says "Nothing has been deployed to this host from a catalog yet."
- **Who.** Owners and admins of the host's organization, as the route already decides. A project member sees no built-in row. The demo's console is unchanged.
- **Which row.** The console keeps one list of built-in services with a name, a text and a settings link for each, checked by a type. It matches `deploybot-edge` with no project. A second built-in service later is one more item in it.
- Processes, MCP and the project page are unchanged.

## 4. How a person turns it on

1. On the host's Services tab, the row "Web server, Built-in, Off" and its "Turn on".
2. That opens Policy at the web server's section:
   - the host allows it: the switch;
   - the host does not allow it yet and its rules are managed in the console: the link that stages `edge = true`, as today;
   - otherwise: the line the host's root adds, as today.
3. Refusals stay as they are, for example when another program holds port 80 or 443.

An AI agent asks for the same with `propose_setup` and `edge_on`, and the person approves it. Turning it off removes the container; the row goes back to Off. Certificates are kept.

The Off row is shown on a host whose agent reports whether the edge is allowed. On an older agent there is no row.

## 5. Step 2: Logs

A Logs icon on the row while the web server is on. It opens the drawer the other rows use.

**What is in this log.** The web server writes no line per visit. It writes when it starts, gets a certificate or loads its settings, and when a request fails, for example because an app is down. So it answers "why is my site down", not "who came". The drawer says so in one line. A log of every visit is not proposed.

**Order.** After DD 30kv. Until that agent runs on a host, a failure line holds the visitor's address and the page's address, and the console must not show those. The new hello flag therefore comes only with an agent that has both.

| Place | Before | After |
|---|---|---|
| Hello | `programs.edge` `{enabled, image}` | also `logs: true` |
| Task | `edge_apply`, `edge_stop`, `edge_status` | also `edge_logs` `{"lines": 1..1000}` → `{"lines": [...], "truncated": bool}` |
| Helper verb | `edge.apply`, `edge.stop`, `edge.status` | also `edge.logs`, read-only, same request |
| api-v1 | | `POST /v1/hosts/{id}/edge/logs` `{"lines"}`, the answer of the catalog logs route; host reads carry `edge.logs` |

- **Helper.** It reads the log of `deploybot-edge` only, after the ownership check `edge.status` makes (owner, host and kind labels). The request names no container, path or time. The size caps are those of `container_logs`.
- **Who.** Owners and admins of the host's organization, since the lines name the hostnames of every project on the host. Delegated (MCP) sessions are refused at first (`delegatedDenyRead`); an MCP tool is a separate wish.
- **Older agents** send no flag: no Logs icon, and the route answers that the agent needs an upgrade. The API must be released before or with the agent; an agent's unknown hello flag is ignored since v0.2.55, so either order works.
- The numbers are checked again against open pull requests before the code.
- **Rollback:** revert. Nothing is stored.

## 6. Decisions for Joe

| | Question | Recommendation |
|---|---|---|
| D1 | Show the web server on Services as Built-in, with its on or off state? | Yes, step 1. |
| D2 | Show an Off row, so that people find the choice? | Yes. One quiet row for owners and admins. |
| D3 | Also Logs on the row? | Yes, as step 2, after the visitors' data is out of the log. |

## 7. Done when

Step 1:

1. Host with two deployed rows and the edge on: three rows, the line reads "2 services from 2 projects, 1 built-in", the built-in row has kind Built-in, ports 80 and 443, and only Settings.
2. Edge off: the row says Off and offers Turn on, which opens the right part of Policy in each of the three cases of section 4.
3. Edge on but in `error`, or its container missing: Problem.
4. A hand-made container and a found program are still not on the tab.
5. A project member with `deploy` access sees no built-in row.
6. Texts in English, Simplified and Traditional Chinese; 390 px wide without sideways scroll; the new row checked beside a deployed one in light and dark.
7. `CHANGELOG.md`, `console/docs/design.md`, `console/docs/i18n-terms.md` and a note in `docs/spec-host-programs-on-processes.md` are updated.

Step 2:

8. The helper refuses a container named `deploybot-edge` without Deploybot's labels, and any request with another key.
9. Logs show for an owner on a host with the flag, are refused to a project member and to a delegated session, and the icon is missing without the flag.
10. On a real host, a request to a stopped app leaves a line in the drawer with none of the fields DD 30kv leaves out.

Gates: those the path map selects in each repo; for step 2 also the race and cross builds of bot-agent.
