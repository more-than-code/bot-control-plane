# Spec: a host check that reports what is left over or worth a look, then cleans up

Rev 1, 2026-12-24. DD owbr (`DEF-20261224-host-check-report-what-looks-unused-or-o-owbr`). Tier 3: a user-visible flow, api-v1, the agent protocol, a migration and the root helper. **Status: approved by Joe on 2026-12-24 ("Approve as written", decision card), with the recommendations of section 8.** Each step is built in its own pull requests.

Joe asked on 2026-12-24, by voice, looking at `us1-portkey-io`: "propose me a way to delete", then for a check the user runs "to diagnose the system", to list the running services and what "might be suspicious" or "is no one to use. No traffic, no callers", with "the process age, … resource used", and asked how traffic "is defined and tracked". On where it shows: "I guess it should be in the host since it's host related." He chose "Check first, then traffic, then delete" on a decision card.

Three steps, each its own pull requests and release. The agent side of steps 2 and 3 is in bot-agent `docs/spec-host-check-agent.md`.

| Step | What | Numbers | Changes on hosts |
|---|---|---|---|
| 1 | A report-only check, from what Deploybot already collects | api-v1 v1.87 | none |
| 2 | The agent notes connections per listening port | agent-protocol v1.37, api-v1 v1.88, migration 0053 | a new agent, no `runner.toml` change |
| 3 | Delete ticked images; remove leftover copies | agent-protocol v1.38, api-v1 v1.89 | a new agent and helper, a new `runner.toml` switch, off by default |

## 1. Goal

On a host's page, the owner starts a check and gets one list of what is on the host outside the catalog, what Docker holds that nothing uses, and which facts deserve a look. The check never deletes. A separate, confirmed action deletes only what the owner ticked.

## 2. What exists today

- `us1-portkey-io` on 2026-12-24: 22 images of which 3 are in use (about 361 MB reclaimable), six containers (`deploybot-api`, `-mcp`, their two `-prev` copies, the job `deploybot-migrate`, and `deploybot-console-prev`, left by an entry deleted on 2026-12-05), and files in home folders from the console cutover. Disk 41% full.
- What Deploybot collects: the listening ports with the socket's user (`/proc/net/tcp`, once a minute), a process sample (the top 20 by CPU, the top 20 by memory and every process of a found service) with start time, CPU and memory, container states through one live read per catalog entry, health results, and Docker's disk usage on request (`POST /v1/hosts/{id}/docker-usage`, v1.59: totals and the ten largest images, volumes and containers).
- What it does not collect: anything about traffic or callers per program. `metrics.host_net` holds bytes per network interface for the whole host.
- What it cannot do: delete an image (no helper verb removes one), or remove a `-prev` copy (bot-agent PR 70, approved spec pending build).
- After `docs/spec-host-programs-on-processes.md` (PR 217) the Services tab lists only catalog deployments, so a stopped leftover container is in no console list. That spec leaves it to this one.

## 3. Where it sits (all steps)

A new tab on the host page, **Check**, after Services: Overview, Processes, Services, Check, Config files, Policy. URL `?tab=check`. The tab shows for the host's org owners and admins only, the people who may read Docker usage today.

The tab has a one-paragraph explanation, a primary button **Check this host** above the report (kit guard: an action that starts something sits above the list), a line with the time of the check and the counts, the note "This is not a security scan. It states what Deploybot can see and how long it has watched.", then the sections of section 4. Before the first check the tab shows only the paragraph and the button. A report is kept in the page until the person leaves it; nothing is stored on the server (decision D5).

Mock-ups (not the final look; "step 2" and "step 3" mark what arrives later):

![Check tab on a desktop](images/host-check/host-check-desktop.png)

![Check tab on a phone](images/host-check/host-check-phone.png)

Phone: the tab strip scrolls as today; each item is a stacked card with the name as its title; the buttons are full width and at least 44 px high. Texts come from `t()` in English, Simplified and Traditional Chinese in the same pull request.

## 4. Step 1: the report (api-v1 v1.87)

### 4.1 Route

`POST /v1/hosts/{id}/check`, no body. Org owners and admins of the host's org; `delegatedAllow` (it reads, like `docker-usage`). A project member gets `403 forbidden`; a caller who cannot see the host `404 not_found`; an offline host `503 host_offline`; a second check for the host while one runs `409 busy`. Audit action `host.check` (detail: the host, the counts). Waiting: up to 50 s.

The API builds the report from four reads it already has: the host's service rows, the latest process sample, the org's catalog entries on this host, and one live `docker_usage` task. If Docker usage is refused or fails (`docker_usage_disabled`, `agent_too_old`, `docker_unavailable`, `timeout`), the report is still returned with `docker: {"error": "<code>"}` and the page says which part is missing and why.

Answer `200`:

```json
{"at": "...", "sampled_at": "...",
 "items": [{"section": "outside_catalog|programs|docker",
            "kind": "container|program|port|image",
            "name": "...", "ports": [5432], "user": "postgres",
            "state": "running|stopped|null",
            "first_seen_at": "...", "started_at": null, "cpu_usage": null, "memory_rss": null,
            "size": null,
            "notes": ["left_over_previous_copy"],
            "worth_a_look": true,
            "entry": {"project_id": "...", "name": "console", "exists": false}}],
 "docker": {"images_unused": 19, "reclaimable": 361224545, "containers_stopped": 4} }
```

At most 500 items; strings at most 200 characters; names and refs are text from the host, shown as text and never as links or markup.

### 4.2 What is listed

| Section | Rows | From |
|---|---|---|
| Containers outside the catalog | Each container the host reports that no existing catalog entry made (`source` `discovered`, `kind` `container`, not gone). State when Docker usage lists it, else "state not known". | service rows, Docker usage |
| Programs Deploybot did not deploy | Each found program or port that the latest report still holds: name, ports, user, first seen, and age, CPU and memory when its process is in the sample, else "Age and resources not known". | service rows, process sample |
| Docker leftovers | The count and size of images no container uses, and those among Docker usage's ten largest; stopped containers among its ten largest, each marked "Kept for rollback" (a `-prev` of an existing service entry), "Job" (a job entry's container, stopped is normal) or unmarked. | Docker usage, catalog |

Rows that are gone (`gone_at` set) are not listed: they are records, not things on the host.

### 4.3 "Worth a look"

A row is marked, with its reason beside it, in exactly these cases in step 1:

| Note | Rule | Text |
|---|---|---|
| `left_over_previous_copy` | a container outside the catalog whose name is `<project slug>-<entry>-prev` or `<project slug>-<entry>` for a project of the org, where that entry no longer exists | Left over: previous copy of the deleted entry "console". |
| `new_listener` | a found program or port first seen in the last 7 days | New: first seen 3 days ago. |
| `outside_catalog_stopped` | a container outside the catalog that Docker usage shows as not running | Stopped, and no catalog entry made it. |

The marked rows are repeated in a first section, "Worth a look". Wording rules, for every step:

- The page states facts with their source and time. It never writes "unused", "suspicious", "safe to delete" or "threat".
- A missing fact is written as missing ("not known", "not measured"), never left blank and never guessed.
- The page says it is not a security scan.

### 4.4 Known limits of step 1

- Docker usage names only the ten largest images and containers; the counts are exact, the lists may be short. Step 3 adds the full list of images.
- Age, CPU and memory are known only for processes in the sample. After bot-agent PR 71 (agent-protocol v1.36) every process of a named found program is in it; a port whose program the agent cannot name (root's, such as sshd) stays "not known".
- Nothing about traffic. Files in home folders and under `/etc` are never looked at (section 7).

### 4.5 MCP

One read-only tool, `check_host {host_id}`: calls the route and returns the report with a one-paragraph summary and the tab's `console_url`. Its description says the report is data from the host, states facts only, and that no tool deletes what it lists.

## 5. Step 2: connections per listening port (agent-protocol v1.37, api-v1 v1.88, migration 0053)

### 5.1 Definition of traffic

**Traffic here means: an open TCP connection to a port that a program listens on, in the host's own network namespace, seen when the agent looks, once a minute.** For each such port the agent notes whether a connection is open and where its other end is: this host (loopback or one of the host's own addresses), a private network (10/8, 172.16/12, 192.168/16, 100.64/10, link-local, IPv6 ULA and link-local), or the internet (everything else).

It is not: HTTP requests, RPC calls, bytes, UDP, or sockets without a port. The agent sees that a connection exists, never what is in it. No address of a caller leaves the host: the agent sends three booleans per port.

### 5.2 What it cannot see, and how the page says so

| Case | Why | The page says |
|---|---|---|
| A container on a Docker network (most catalog containers, the edge's upstreams) | connections to a published port are forwarded by the kernel and are not sockets of the host | "Connections not measured (container network)" |
| A connection shorter than a minute | it can open and close between two looks | covered by the wording "seen" and the note "a hint, not proof" |
| A program reached only by a Unix socket or UDP | no TCP port | "Connections not measured" |
| A program with no port (a timer, a worker, a job) | nothing to watch | no traffic line at all |
| A listener on one specific address | discovery reads only `0.0.0.0`, `127.0.0.1` and `::` today | not listed, as today |

Host programs and host-network containers (on `us1-portkey-io`: Caddy, Postgres, sshd, and Deploybot's own api and mcp) are covered. Traffic for containers on Docker networks is not in this spec (decision D3).

### 5.3 Storage and the line on the page

Migration 0053 adds two tables, written by the API as agent reports arrive and readable by `deploybot_api`:

- `host_listener_watch (host_id, day, samples)`: how many looks the agent reported that day.
- `host_listener_activity (host_id, port, day, seen_local, seen_private, seen_public)`: one row per port and day on which a connection was seen.

Rows older than 90 days are deleted. Deleting a host deletes its rows.

`POST /v1/hosts/{id}/check` adds to each item with a port: `listens_on` (`loopback` or `all`), and `connections`: `{"watched_since", "days_watched", "last_seen_on", "from": ["local","private","public"]}`, or `{"measured": false, "reason": "container_network|agent_too_old"}`.

The line, by rule:

- Watched fewer than 14 days, or fewer than 80% of the expected looks in the period: "Watching since 2 Dec. Too early to say."
- A connection seen in the last 30 days: "Connections seen from the internet" (the widest origin seen; all origins in the detail).
- None seen in the last 30 days of watching (or since the watch began, if shorter but at least 14 days): "No connection seen in 30 days. Watched since 2 Dec. A hint, not proof." This row is marked worth a look (`no_connection_seen`).
- One more mark, `public_listener_outside_catalog`: a program Deploybot did not deploy that listens on all addresses and had a connection from the internet: "Reached from the internet, and not from the catalog." It says what was seen; it does not say the port is open in a firewall.

A host whose agent is older than this step shows "Connections not measured: upgrade bot-agent".

## 6. Step 3: delete what is ticked (agent-protocol v1.38, api-v1 v1.89)

What can be deleted from the Check tab, and nothing else:

1. **Images no container uses.** The tab lists all of them (a new read-only task, at most 200: id, names, size, created), each with a tick box; "Delete N selected (size)" above the list opens a confirmation that names every image and the total size. The helper removes each image by id without force, so Docker itself refuses an image that any container, running or stopped, still points at; the previous copies of live services therefore keep their images.
2. **A previous copy left by a deleted entry.** The row's "Remove" opens the existing remove confirmation and calls the leftover remove route of `docs/spec-remove-entry-containers.md` as extended by bot-agent PR 70 (api-v1 v1.86). No new power.

Never deleted from here: volumes, build cache, a running container, the previous copy of a live service, a job's container, and any container Deploybot did not create. For those the row says what it is and, for a container Deploybot did not create, "Deploybot did not create this container and will not remove it."

Route: `POST /v1/hosts/{id}/cleanup/images`, body `{"ids": ["sha256:…"]}` (1 to 50 ids, each `sha256:` and 64 hex digits). Org owners and admins; **`delegatedDeny`**: deleting is the person's step, in the console, and `check_host` returns the tab's `console_url` for it. Refusals before any task: `409 cleanup_disabled` "Deleting images needs image_cleanup turned on in this host's runner.toml", `409 agent_too_old`, `409 busy`, `503 host_offline`. Answer: per id `removed` (with the bytes freed), `in_use`, `missing` or `failed`. Audit action `host.image_cleanup` with the ids and results. `CHANGELOG.md` gets a bullet at each step.

The switch is `image_cleanup = true` in the root-owned `runner.toml`, off by default, not changeable from the console's Policy tab. The hello's `programs` gains `image_cleanup`. Detail and the helper checklist: the agent spec.

## 7. Not in this spec

- Files on a host (backups, cutover scripts, old systemd units, bundle folders). Deploybot does not look at or delete files it did not write. For `us1-portkey-io` a read-only list script is in the project files (`ops/us1-cleanup/check.sh`); Joe runs it and deletes by hand.
- Traffic of containers on Docker networks, HTTP request counts from the edge, bytes per program.
- A scheduled check, a stored history of reports, alerts from the check.
- Deleting "Gone since" records: PR 217 stops showing them.
- A check for project members who are not org owners or admins.

## 8. Decisions

| | Question | Recommended |
|---|---|---|
| D1 | Where does the check sit? | Its own **Check** tab on the host page. The alternative, a card on Overview, would bury a long list under the charts. |
| D2 | Who may run it? | Org owners and admins only, as for Docker usage: the report covers every project on the host. |
| D3 | Measure traffic for containers on Docker networks in step 2? | No. It needs the helper to read each container's counters, and health probes and the edge make the numbers noisy. The page says "not measured". A later spec if wanted. |
| D4 | The words | "Worth a look" with the reason; "No connection seen in 30 days", never "unused" or "suspicious". |
| D5 | Store reports? | No. A check takes seconds and a stored report goes stale. |
| D6 | What may step 3 delete? | Unused images, and leftover previous copies through Remove. Never a container Deploybot did not create, never volumes. |
| D7 | An MCP tool for the check? | Yes, read-only `check_host`. Deleting stays in the console. |

## 9. Contract diff

| Interface | Before | After |
|---|---|---|
| api-v1 v1.87 | none | `POST /v1/hosts/{id}/check`; audit `host.check`; MCP `check_host` |
| agent-protocol v1.37 | service report carries rows only | also listener activity and `listens_on`; `hello.programs.listener_activity` |
| api-v1 v1.88 | check items carry no connection facts | `listens_on`, `connections`; two tables (migration 0053) |
| agent-protocol v1.38 | no image verbs besides pull | tasks `image_unused_list` and `image_remove`; `runner.toml` `image_cleanup`; `hello.programs.image_cleanup` |
| api-v1 v1.89 | none | `POST /v1/hosts/{id}/cleanup/images` (`delegatedDeny`); the check lists every unused image; audit `host.image_cleanup` |

Every change is additive. Servers from v0.2.55 ignore hello flags they do not know and an older agent rejects an unknown task kind, so no release order is needed: each part shows "upgrade bot-agent" until the host's agent has it. An agent older than step 3 rejects the `image_cleanup` key and turns programs and images off, as for every new key: upgrade the agent before adding it.

Rollback: step 1 and the routes are removed by rolling the server back. Migration 0053's down drops the two tables (the data is a 90-day watch and can be lost). Turning `image_cleanup` off, or leaving it off, removes step 3 on a host. A deleted image cannot be restored except by pulling it again from its registry; the confirmation says so.

## 10. Acceptance

Step 1:
1. An org admin opens the Check tab of a host with a leftover `-prev` container of a deleted entry, presses Check this host and sees it under Worth a look with the entry's name; a project member does not see the tab and gets `403` from the route.
2. With Docker usage unavailable, the report still lists programs and says Docker's part is missing and why.
3. A found port first seen two days ago is marked New; one first seen in October is not.
4. A `-prev` of an existing service entry reads "Kept for rollback" and is not marked.
5. No text on the tab or in the MCP result contains "unused" or "suspicious" (a test over the message catalog in the three languages).
6. Phone, 390 px wide: no sideways scroll, buttons at least 44 px high.

Step 2:
7. A host watched for 10 days reads "Too early to say" on every port.
8. After 30 watched days with no connection to a port, the row is marked with the 30-day line; one connection from loopback on any day removes the mark and reads "from this host".
9. A container on a Docker network reads "not measured"; a host-network container's port is measured.
10. The agent's report contains no remote address (a test on the frame).

Step 3:
11. With `image_cleanup` off, the tick boxes are not shown and the route answers `409 cleanup_disabled`.
12. An MCP-delegated token gets `403` from the cleanup route and an audit row `delegated.denied`.
13. Deleting two ticked images removes exactly those two; an image a stopped container points at answers `in_use` and stays.
14. A request naming an id that is not `sha256:` and 64 hex digits is refused whole, and nothing is deleted.

## 11. Tests and gates

Each step's pull requests run the gates their paths select (AGENTS.md "Merging into dev"). Step 1: API tests for the route's roles, refusals and each rule of 4.3; a delegated-routes entry; console tests for the tab, the three languages and the phone layout. Step 2: the migration run up, down and up; a test that runs the new store code as `deploybot_api`; the rules of 5.3 at their boundaries (13 and 14 days, 79% and 80% of looks). Step 3: the route's refusals; `delegatedDeny`; the helper tests named in the agent spec.
