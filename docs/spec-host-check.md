# Spec: a host check that reports what is left over or worth a look, then cleans up

Rev 4, 2026-12-24 (section 6, how an image that may be final is recognised, after a measurement; approved by Joe on 2026-12-24, "Warn whenever Docker isn't sure", decision card; section 13). Rev 3, 2026-12-24 (5.2, how a published container port is recognised, after a measurement; approved by Joe on 2026-12-24, "Approve the correction", decision card. Rev 2: section 12). DD owbr (`DEF-20261224-host-check-report-what-looks-unused-or-o-owbr`). Tier 3: a user-visible flow, api-v1, the agent protocol, a migration and the root helper. **Status: approved by Joe on 2026-12-24 ("Approve as written", decision card), with the recommendations of section 8.** Each step is built in its own pull requests.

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
            "notes": ["entry_not_in_catalog"],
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

Rows that are gone (`gone_at` set) are not listed: they are records, not things on the host. Deploybot's own edge container (`deploybot-edge`) is not listed either, running or stopped: it has no catalog entry, but Deploybot runs it and the host's page shows it under Edge.

### 4.3 "Worth a look"

A row is marked, with its reason beside it, in exactly these cases in step 1:

| Note | Rule | Text |
|---|---|---|
| `entry_not_in_catalog` | a container outside the catalog whose row is named after a Deploybot entry (the host reads the entry from the container's own Deploybot labels, never from its name), where that project has no such entry now | Deploybot created this container for the entry "console", which is not in the catalog. With a name ending `-prev`: "… as a previous copy for the entry …". |
| `new_listener` | a found program or port first seen in the last 7 days | New: first seen 3 days ago. |
| `outside_catalog_stopped` | a container outside the catalog that Docker usage shows as not running | Stopped, and no catalog entry made it. |

How the server knows for `entry_not_in_catalog`: the agent sets a container's owner (project and entry) only when the container carries Deploybot's four owner labels for this host (`internal/agent/discover/containers.go`, `ownedContainer`), and it names that container's row after the entry; every other container's row is named after the container itself. The API keeps the row's name when no catalog entry matches. So a row `console` for the container `deploybot-console-prev` proves the labels (seen on `us1-portkey-io`, 2026-12-24), and the project is the one whose slug starts the container's name. The row's own project is not used: only a row that a catalog entry once owned keeps it (corrected in the step 1 build, 2026-12-24). No audit lookup is needed.

The marked rows are repeated in a first section, "Worth a look". Wording rules, for every step:

- The page states facts with their source and time. It never writes "unused", "suspicious", "safe to delete" or "threat".
- A missing fact is written as missing ("not known", "not measured"), never left blank and never guessed.
- The page says it is not a security scan.

### 4.4 Known limits of step 1

- Docker usage names only the ten largest images and containers; the counts are exact, the lists may be short. Step 3 adds the full list of images.
- Age, CPU and memory are known only for processes in the sample. After bot-agent PR 71 (agent-protocol v1.36) every process of a named found program is in it; a port whose program the agent cannot name (root's, such as sshd) stays "not known".
- A container that only has a Deploybot-like name, without the labels, gets no such mark: the name proves nothing. The page cannot say an entry was deleted, only that it is not in the catalog now.
- Nothing about traffic. Files in home folders and under `/etc` are never looked at (section 7).

### 4.5 MCP

One read-only tool, `check_host {host_id}`: calls the route and returns the report with a one-paragraph summary and the tab's `console_url`. Its description says the report is data from the host, states facts only, and that of what it lists a tool removes only an `entry_not_in_catalog` container (`remove_entry`, api-v1 v1.86), when the person asks.

## 5. Step 2: connections per listening port (agent-protocol v1.37, api-v1 v1.88, migration 0053)

### 5.1 Definition of traffic

**Traffic here means: an open TCP connection to a port that a program listens on, in the host's own network namespace, seen when the agent looks, once a minute.** For each such port the agent notes whether a connection is open and where its other end is: this host (loopback or one of the host's own addresses), a private network (10/8, 172.16/12, 192.168/16, 100.64/10, link-local, IPv6 ULA and link-local), or the internet (everything else).

It is not: HTTP requests, RPC calls, bytes, UDP, or sockets without a port. The agent sees that a connection exists, never what is in it. No address of a caller leaves the host: the agent sends three booleans per port.

### 5.2 What it cannot see, and how the page says so

| Case | Why | The page says |
|---|---|---|
| A container on a Docker network (most catalog containers, the edge's upstreams), whoever made it | traffic from other machines to a published port is forwarded by the kernel and never becomes a socket of the host. With Docker's default userland proxy the host does hold a root-owned `docker-proxy` listener for each published port, but only calls from the host itself reach it, so watching it would show "none" or "this host only" while internet traffic flows | "Connections not measured (container network)". The agent recognises such a port by its `docker-proxy` process, whose command line names the host port and which every user may read, and reports it as not measured. With the proxy off, Docker 29's own daemon holds the listener and no connection ever shows on it, so the agent takes the published ports from its container list first (measured 2026-12-24, agent spec section 1a) |
| Short calls | one look a minute sees only connections open at that moment. A program that serves a few short calls a day (a webhook, a nightly backup target) will usually read "none seen" even after 30 days | the mark's detail says: "One look a minute misses short calls. A program called briefly a few times a day can read none seen." So the mark means "look", never "idle" |
| A program reached only by a Unix socket or UDP | no TCP port | "Connections not measured" |
| A program with no port (a timer, a worker, a job) | nothing to watch | no traffic line at all |
| Published ports of Podman, or of a Docker swarm's ingress network | the agent recognises Docker's container list and `docker-proxy` only | such a port can read "none seen" although it has traffic |
| A listener on one specific address | discovery reads only `0.0.0.0`, `127.0.0.1` and `::` today | not listed, as today |

Host programs and host-network containers (on `us1-portkey-io`: Caddy, Postgres, sshd, and Deploybot's own api and mcp) are covered. Traffic for containers on Docker networks is not in this spec (decision D3). Measured before the build with Docker's userland proxy on and off: agent spec section 1a.

### 5.3 Storage and the line on the page

Migration 0053 adds one table, written by the API as agent reports arrive and readable by `deploybot_api`:

- `host_listener_activity (host_id, port, day, looks, seen_local, seen_private, seen_public)`: one row per port for each day on which that port was a measured listener. `looks` counts the reports of that day in which it was one.

Rows older than 90 days are deleted. Deleting a host deletes its rows.

Everything below is counted **per port**, never per host: `watched_since` is the port's first day with a row, a day counts as watched when the port has at least 80% of that day's possible looks (1,152 of 1,440), and `days_watched` is the number of such days in the last 30. A port that began listening last week on a host watched for months has been watched for a week.

`POST /v1/hosts/{id}/check` adds to each item with a port: `listens_on` (`loopback` or `all`), and `connections`: `{"watched_since", "days_watched", "last_seen_on", "from": ["local","private","public"]}`, or `{"measured": false, "reason": "container_network|agent_too_old"}`.

The line, by rule:

- Fewer than 14 watched days for this port in the last 30: "Watching since 2 Dec. Too early to say."
- A connection seen in the last 30 days: "Connections seen from the internet" (the widest origin seen; all origins in the detail).
- None seen on any of this port's watched days in the last 30, with at least 14 such days: "No connection seen in 16 days of watching (since 8 Dec). A hint, not proof." The number is the days actually watched; it reads 30 only when all 30 were. This row is marked worth a look (`no_connection_seen`).
- One more mark, `public_listener_outside_catalog`: a program Deploybot did not deploy that listens on all addresses and had a connection from the internet: "Reached from the internet, and not from the catalog." It says what was seen; it does not say the port is open in a firewall.

A host whose agent is older than this step shows "Connections not measured: upgrade bot-agent". A container's row reads "container network" on any agent, since an upgrade would not change it.

As built (v1.88):

- The answer carries `measured` in both shapes, and a third reason, `not_reported`: the agent has not reported since it connected (under a minute), or its latest report does not hold the port. The page says "Connections not measured".
- A row with several ports reads as its least watched one: the latest `watched_since` and the fewest `days_watched`; `from` and `last_seen_on` cover all of them. One port that is not measured makes the row not measured, so a doubt never reads as "none seen".
- Days are UTC days. The last 30 are the 30 days before today, and today: a connection today counts at once, today counts as watched once it has its 1,152 looks, and `days_watched` never exceeds 30.
- `last_seen_on` looks at all 90 kept days, `from` at the last 30. The page's "since" date is never earlier than those 30 days.
- `listens_on` comes from the agent's latest report and is not stored.

## 6. Step 3: delete what is ticked (agent-protocol v1.38, api-v1 v1.89)

What can be deleted from the Check tab, and nothing else:

1. **Images no container uses.** The tab lists all of them (a new read-only task, at most 200: id, names, size, created, and whether Docker knows a registry for it), each with a tick box; "Delete N selected (size)" above the list opens a confirmation that names every image and the total size, and names separately the images without proof that they came from a registry (built or loaded on this host, or a Docker that does not say): "Docker does not show that these came from a registry. Deleting them may be final." Under the others it says that they can be pulled again only while the registry still has them. The total reads "up to", because images share layers. After the delete the page checks the host again, for the new totals. The helper removes each image by id without force, so Docker itself refuses an image that any container, running or stopped, still points at; the previous copies of live services therefore keep their images.
2. **A previous copy left by a deleted entry.** The row's "Remove", shown only for a stopped `-prev` container of an entry that is not in the catalog, with no other container of that entry in the report (the route would remove that one too), opens the existing remove confirmation and calls the leftover remove route of `docs/spec-remove-entry-containers.md` as extended by bot-agent PR 70 (api-v1 v1.86). No new power.

Never deleted from here: volumes, build cache, a running container, the previous copy of a live service, a job's container, and any container Deploybot did not create. For those the row says what it is and, for a container Deploybot did not create, "Deploybot did not create this container and will not remove it." (the note `not_created_by_deploybot`: the agent names a container without Deploybot's labels after itself).

Route: `POST /v1/hosts/{id}/cleanup/images`, body `{"ids": ["sha256:…"]}` (1 to 50 ids, each `sha256:` and 64 hex digits). Org owners and admins; **`delegatedDeny`**: deleting is the person's step, in the console, and `check_host` returns the tab's `console_url` for it. Refusals before any task: `409 cleanup_disabled` "Deleting images needs image_cleanup turned on in this host's runner.toml", `409 agent_too_old`, `409 busy` (another delete, or a deploy, runs on the host: an image a deploy has pulled and not yet started has no container), `503 host_offline`. The route first asks the host for its list, so the audit row's names come from the host and never from the request; without the list nothing is deleted. Answer: per id `removed`, `in_use`, `refused` (Docker refused without force, such as an image with two or more names, also in one repository; the page says "Docker keeps an image that has several names"), `missing` or `failed`. Docker does not say how many bytes a delete freed. Audit action `host.image_cleanup` with each image's id, names and result (`unknown` when no answer came), so the row still says what was deleted once the image is gone.

The check (`POST /v1/hosts/{id}/check`) gains, for an agent that has the task, every image no container uses instead of those among the ten largest: an image row has `image` (`id`, `refs`, `created`, `pullable`), and the answer has `image_cleanup` (`state`: `on`, `off` or `agent_too_old`; `more`: the host has further images; `error`: why the list is missing). `CHANGELOG.md` gets a bullet at each step.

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
| api-v1 v1.88 | check items carry no connection facts | `listens_on`, `connections`; one table (migration 0053) |
| agent-protocol v1.38 | no task lists or deletes an image (the existing task `image_remove` removes an entry's container and is unchanged) | tasks `unused_image_list` and `unused_image_remove`; `runner.toml` `image_cleanup`; `hello.programs.image_cleanup` |
| api-v1 v1.89 | none | `POST /v1/hosts/{id}/cleanup/images` (`delegatedDeny`); the check lists every unused image (`image`, `image_cleanup`) and notes `not_created_by_deploybot`; audit `host.image_cleanup` |

Every change is additive. Servers from v0.2.55 ignore hello flags they do not know and an older agent rejects the two new task kinds as unknown (both names are new: neither reuses an existing kind), so no release order is needed: each part shows "upgrade bot-agent" until the host's agent has it. An agent older than step 3 rejects the `image_cleanup` key and turns programs and images off, as for every new key: upgrade the agent before adding it.

Rollback: step 1 and the routes are removed by rolling the server back. Migration 0053's down drops the table (the data is a 90-day watch and can be lost). Turning `image_cleanup` off, or leaving it off, removes step 3 on a host. A deleted image cannot be restored except by pulling it again from its registry, and one with no registry not at all; the confirmation says so.

## 10. Acceptance

Step 1:
1. An org admin opens the Check tab of a host with a leftover `-prev` container of a deleted entry, presses Check this host and sees it under Worth a look with the entry's name; a hand-run container with the same kind of name and no Deploybot labels is listed without the mark; a project member does not see the tab and gets `403` from the route.
2. With Docker usage unavailable, the report still lists programs and says Docker's part is missing and why.
3. A found port first seen two days ago is marked New; one first seen in October is not.
4. A `-prev` of an existing service entry reads "Kept for rollback" and is not marked.
5. No sentence a person reads, on the tab or in the MCP tool's description and summary, contains "unused" or "suspicious" (a test over the message catalog in the three languages and over the MCP texts). Field names such as `docker.images_unused` are not sentences and keep their names.
6. Phone, 390 px wide: no sideways scroll, buttons at least 44 px high.

Step 2:
7. A host watched for 10 days reads "Too early to say" on every port.
8. After 30 watched days with no connection to a port, the row is marked and reads 30 days; after 16 it is marked and reads 16; one connection from loopback on any day removes the mark and reads "from this host". A port that began listening 5 days ago on a host watched for 60 days reads "Too early to say".
9. A container on a Docker network reads "not measured", whether a catalog entry made it or not, and so does its published port's `docker-proxy` listener; a host-network container's port is measured.
10. The agent's report contains no remote address (a test on the frame).

Step 3:
11. With `image_cleanup` off, the tick boxes are not shown and the route answers `409 cleanup_disabled`.
12. An MCP-delegated token gets `403` from the cleanup route and an audit row `delegated.denied`.
13. Deleting two ticked images removes exactly those two; an image a stopped container points at answers `in_use` and stays. An image with no registry is named as final in the confirmation. The audit row holds the names.
14. A request naming an id that is not `sha256:` and 64 hex digits is refused whole, and nothing is deleted.

## 11. Tests and gates

Each step's pull requests run the gates their paths select (AGENTS.md "Merging into dev"). Step 1: API tests for the route's roles, refusals and each rule of 4.3; a delegated-routes entry; console tests for the tab, the three languages and the phone layout. Step 2: the migration run up, down and up; a test that runs the new store code as `deploybot_api`; the rules of 5.3 at their boundaries (13 and 14 watched days, 1,151 and 1,152 looks in a day), per port. Step 3: the route's refusals; `delegatedDeny`; the helper tests named in the agent spec.

## 12. Changes in rev 2 (review of 2026-12-24)

Corrections from the review thread; the three steps and decisions D1 to D7 are as Joe approved them.

1. The new tasks are `unused_image_list` and `unused_image_remove`. `image_remove` is an existing task kind with another meaning.
2. A published container port's `docker-proxy` listener is recognised and reported as not measured (5.2, acceptance 9).
3. The watch is counted per port, in one table (5.3).
4. The "no connection" line names the days actually watched (5.3, acceptance 8).
5. The limit for short calls is stated on the page (5.2).
6. The left-over mark goes by the container's Deploybot labels and says "not in the catalog", not "deleted" (4.3, 4.4, acceptance 1).
7. Images Docker knows no registry for are named as final in the confirmation (6, acceptance 13).
8. A result `refused` for Docker's other refusals; the audit row keeps image names (6).

## 13. Changes in rev 4 (step 3, measured before the build)

Measured with Docker 29.10.2 on a cloud machine, in both of its image stores (agent spec section 2a). What may be deleted, by whom, and the off-by-default switch are as approved.

1. With the newer (containerd) image store, an image built on the host has a registry digest too, so "no digest" would have missed it. An image counts as pullable only when Docker shows that it came from a registry; any doubt is a warning. Joe, 2026-12-24, decision card: "Warn whenever Docker isn't sure".
2. Docker does not report freed bytes: the field is dropped, and the page checks again.
3. Docker refuses an image with two or more names, also in one repository.
4. `busy` covers a running deploy. A deploy that starts during a delete is guarded by the helper's own lock, which a deploy holds while it creates its container. In the short time between its pull and that, the image could still go if a person ticked that very image; the deploy then fails and can be repeated.
5. 5.2 names Podman and swarm ingress ports (review of step 2).
