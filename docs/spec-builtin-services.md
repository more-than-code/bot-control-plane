# Spec: Deploybot's own web server in Catalog and Services, as a built-in service

**Status:** Rev 2, 2026-12-31. Approved by Joe on 2026-12-31 ("Build it, with its log", decision card), with one rule he added three minutes later: "And turning off doesn't impact other projects in the same host." So Stop, which today is the whole host's, is on the host's page only (section 4). Step 1 is built. Step 2 is built since DD 30kv is live (2026-12-31), with two details changed in building, marked in section 5.
**Item:** Defect Drainer DEF-20261231-show-deploybot-s-own-web-server-on-the-h-lb1m (requirement, P3).
**Tier:** 3 (a user-visible flow; step 2 also changes the agent protocol, the root helper and api-v1).

Joe, 2026-12-31, looking for the web server of a host:

- "I cannot see it from services since it's not visible like the catalog owned service."
- "I suggest we have it also from Services tab, but different from catalog defined catalog owned services. [...] So the type will be built-in."
- "where I can see that web server for the page log"
- "And this built-in service could be opt-in for users."
- "I think the unified control screen is also from catalog and services tab. So user can see it listed there, even they don't have any entries there. So users can stop it, yeah, or deploy it. So it's like other entries, but user cannot change the setting. So the entry is read only."

**How "opt-in" is read here:** a person chooses for each host whether it runs a built-in service, and no host gets one unasked.

## 1. What exists today

- A built-in service is one that Deploybot itself installs and runs on a host. There is one: the edge, a Caddy web server in the container `deploybot-edge`, which serves the apps' public addresses on ports 80 and 443. It belongs to the host, and every project on the host shares it.
- The agent reports it, but the console leaves it out: the host's Services tab lists only what was deployed from a catalog (`docs/spec-host-programs-on-processes.md`, Joe, 2026-12-24). Its processes can be on Processes, and its switch is under Policy, Edge.
- **It is opt-in already, twice.** The host's own rules must allow it (`edge = true` in `runner.toml`; the default is off), and an owner or admin of the organization must switch it on (off for every new host).
- Every host read carries `edge` `{enabled, status}`, and `PUT /v1/hosts/{id}/edge` turns it on and off for owners and admins of the host's organization. So step 1 needs no new route.
- Its log is nowhere in the console, the API or MCP.

This is narrower than the third type Joe dropped on 2026-12-24 (DD 18vr). That one needed someone to say which hand-installed program belongs to a product. Here Deploybot knows, because it installed the service.

## 2. Two steps

| Step | What | Where | Waits for |
|---|---|---|---|
| 1 | The built-in entry in Catalog & services and on the host's Services tab, with Deploy and Stop | console only; no contract number, no migration | approval |
| 2 | Logs on it | bot-agent, API, console; agent-protocol v1.43, api-v1 v1.150, no migration | approval, and DD 30kv (bot-agent PR 108) live on the host |

## 3. Step 1: what a person sees

**On a project's Catalog & services tab:** one entry "Web server" with the kind Built-in, after the project's own entries. It is there in every project, also in one with no entries. Under it, one line for each host the project may use, with its state and its action, as the running copies of other entries have.

**On a host's Services tab:** one row "Web server", kind Built-in, project "—", ports 80 and 443, after the deployed rows. The rule of 2026-12-24 becomes: what was deployed from a catalog, and Deploybot's built-in services. Found programs and hand-made containers stay out.

| | Running | Starting | Stopping | Problem | Not running | No status |
|---|---|---|---|---|---|---|
| When | on and applied | on, not applied yet | off, not applied yet | the host reports an error, no longer allows it, or has no container while it is on | off, or never deployed | the host is offline and it is on |
| Action | Stop | none | none | Stop | Deploy | none now |

Stop is on the host's page only. On a project's page a line that is on has no action.

- **Name.** "Web server", since "edge" says little to someone who has not met the word. The Policy section's title becomes "Web server (edge)". Searching finds `edge`, `caddy` and `deploybot-edge` too.
- **Kind label.** "Built-in", 内置 in Simplified and 內建 in Traditional Chinese. "Managed" would fit a person's own apps too, "Platform" doesn't say whose, and "System" sounds like the operating system.
- **Read only.** Opening the entry shows what it does, its image, its ports, and that its addresses come from the apps' web addresses. There is no Edit, Clone, Permissions, Remove or Delete, no image choice and no rollback: Deploybot sets the version with each agent release.
- **State.** From the host's `edge` summary; on the host's page, for owners and admins, also from the container's row and the time of the last apply: a container that went after it is a Problem. A line that is starting or stopping is read again every few seconds. "Problem" has the reason in its tooltip or a link to it. A host that is offline shows what other copies show then.
- **Counts.** The host's line reads "2 services from 2 projects, 1 built-in" and counts it only while it is on. The project's counts and its "nothing deployed yet" help stay about the project's own entries, so a new person still gets the first steps.
- **Who.** Everyone who can open these tabs sees it. Only owners and admins of the host's organization get Deploy, and Stop on the host's page, as the API requires today; a project's own admin does not, because the web server serves the other projects too. For everyone else there is no button.
- An agent too old to know the web server: no line for that host. The demo's console is unchanged.
- The console keeps one list of built-in services, checked by a type, so a second one later is one more item.
- Policy, Edge keeps its switch and its details, and links to it from Claude keep working. Processes and MCP are unchanged.

## 4. Deploy and Stop

**Deploy**

1. A dialog says what happens: Deploybot downloads its web server to the host and answers on ports 80 and 443. It is the switch that exists today.
2. If the host's rules do not allow it yet, the dialog says so instead of offering Deploy. With rules managed in the console it links to Policy with `edge = true` ready to apply, which an owner or admin of the organization approves there. Otherwise it shows the line the host's root adds.
3. Refusals are the API's own text, for example when another program holds port 80 or 443.

**Stop, on the host's page only**

- The confirm is marked as dangerous and says what goes offline: "Every public address on apps-syd1 stops answering, in all projects (4 addresses), until you deploy it again. Certificates are kept."
- A project's page has no Stop, since the switch takes every project's addresses on the host offline (Joe's rule). Its entry says where the host's Stop is. A switch per project, which takes only that project's addresses offline, is a requirement of its own (DD jqu5).
- It removes the container, as turning the edge off does today, and the line goes to Not running.

A host with a protected project asks for the unlock it asks for today. An AI agent still can't do either: it proposes turning the web server on with `propose_setup` and `edge_on`, and a person approves.

## 5. Step 2: Logs

A Logs icon, in both places, while the web server is on. It opens the drawer the other rows use.

**What is in this log.** The web server writes no line per visit. It writes when it starts, gets a certificate or loads its settings, and when a request fails, for example because an app is down. So it answers "why is my site down", not "who came". The drawer says so in one line. A log of every visit is not proposed.

**Order.** After DD 30kv. Until that agent runs on a host, a failure line holds the visitor's address and the page's address, and the console must not show those. The new hello flag therefore comes only with an agent that has both.

| Place | Before | After |
|---|---|---|
| Hello | | `programs.edge_logs: true` |
| Task | `edge_apply`, `edge_stop`, `edge_status` | also `edge_logs` `{"lines": 1..1000}` → `{"lines": [...], "truncated": bool}` |
| Helper verb | `edge.apply`, `edge.stop`, `edge.status` | also `edge.logs`, read-only, same request |
| api-v1 | | `POST /v1/hosts/{id}/edge/logs` `{"lines"}`, the answer of the catalog logs route; host reads carry `edge.logs` |

- **Helper.** It reads the log of `deploybot-edge` only, after the ownership check `edge.status` makes (owner, host and kind labels). The request names no container, path or time. The size caps are those of `container_logs`.
- **Who.** Owners and admins of the host's organization, since the lines name the hostnames of every project on the host. Delegated (MCP) sessions are refused at first (`delegatedDenyRead`); an MCP tool is a separate wish.
- **Changed in building (2026-12-31):** the flag is `programs.edge_logs` beside `programs.edge`, not `logs` inside it: the API drops an unknown top-level key but refuses all of `programs` for an unknown nested one, so a nested flag would have needed a release order. And the helper refuses (`log_outdated`) an edge from before agent-protocol v1.42 without reading its log; the next `edge_apply` makes it new.
- **Older agents** send no flag: no Logs icon, and the route answers that the agent needs an upgrade. An agent's unknown top-level hello flag is ignored since v0.2.55, so either release order works.
- The numbers are checked again against open pull requests before the code.
- **Rollback:** revert. Nothing is stored.

## 6. Decisions for Joe

| | Question | Recommendation |
|---|---|---|
| D1 | A read-only Built-in entry in every project's Catalog & services and on the host's Services tab? | Yes. |
| D2 | Who may deploy and stop it? | Owners and admins of the organization, as today, since it carries every project's sites on that host. |
| D3 | Also Logs? | Yes, as step 2, after the visitors' data is out of the log. |

## 7. Done when

Step 1:

1. A project with no entries shows the Web server entry with one line per host, and still its first steps.
2. Deploy on a host that allows it starts the web server, and the line goes from Not running over Starting to Running, from either page. A host that does not allow it shows each of the two other ways in section 4.
3. Only the host's page has Stop. It shows the number of addresses, takes them offline, and leaves the line at Not running.
4. An error, or, on the host's page, a missing container while it is on: Problem.
5. A project member who is no owner or admin of the organization sees the state and no button; the API refuses the call as today.
6. A hand-made container and a found program are still not on the host's Services tab.
7. Texts in English, Simplified and Traditional Chinese; 390 px wide without sideways scroll; the new entry checked beside a normal one in light and dark, at rest, hover, press and keyboard focus. `CHANGELOG.md`, `console/docs/design.md`, `console/docs/i18n-terms.md` and a note in `docs/spec-host-programs-on-processes.md` are updated.

Step 2:

8. The helper refuses a container named `deploybot-edge` without Deploybot's labels, and any request with another key.
9. Logs show for an owner on a host with the flag, are refused to a project member and to a delegated session, and the icon is missing without the flag.
10. On a real host, a request to a stopped app leaves a line in the drawer with none of the fields DD 30kv leaves out.

Gates: those the path map selects in each repo; for step 2 also the race and cross builds of bot-agent.
