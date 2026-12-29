# Copy an app's files from one server to another (api-v1 v1.141, migration 0085)

Rev 2, 2026-12-29. **Approved by Joe on 2026-12-29** as rev 1 (decision card in the project thread: "Approve as written", so D1 to D3 as recommended). Rev 2 answers the independent review of the design. It keeps what was approved and states more exactly when a copy may start, when a volume may be emptied, and how the two sides trust each other. What a user sees of it: a few more refusals before anything is stopped, and an approved copy that cannot start within half an hour ends. Defect Drainer `DEF-20261229-copy-an-entry-s-data-volume-to-another-h-tus7` (requirement, P2). Tier 3: new api-v1 routes, a migration, a small container image, two MCP tools and a new approval page. bot-control-plane only: bot-agent, the agent protocol, `runner.toml` and the root helper do not change.

Direction from Joe, 2026-12-29 (project chat): a feature for copying between servers, and, after comparing a copy through a storage bucket with a direct one, "I like this direct copy", with "the signed key method": the server that is copied from holds a public key, and the other server uses a signed certificate to get in.

## In short

1. An agent asks for a copy and posts one link. The person approves it with a passkey.
2. Deploybot starts one small container on each server. The old one trusts one signing key, made for this copy only. The new one gets a certificate signed with it.
3. The new server connects straight to the old one through port 443, which a server with Deploybot's web proxy has open already. No firewall change, no SSH key on a server, no login to either server.
4. For the real move, Deploybot checks the connection and the free space first, and only then stops the app. It copies the files and compares every one.
5. Both containers are removed. The old files stay, and the old app stays stopped until the person decides.

If anything fails, the new volume is emptied and the old app starts again.

## Today

A new host gives an entry a new, empty volume. `request_database_move` covers Postgres only. So moving an app that keeps files or SQLite on disk takes SSH to both servers, or copy jobs that the project writes itself.

On 2026-12-29 one project did the second with an 8.0 GB volume of 87,073 files: three upload runs through a storage service, the first of which reached the one-hour limit of a job, plus storage keys to set up and a file list to compare by hand.

## The connection

**Each server gets one container** of a new image, `deploybot-copy`: one Go program and nothing else. It sees one volume and has no shell. The old server's volume is mounted read-only.

```mermaid
sequenceDiagram
  participant O as Old server
  participant D as Deploybot
  participant N as New server
  D->>O: start container (run token)
  D->>N: start container (run token)
  O->>D: its public key
  N->>D: its public key
  D->>D: makes a signing key, signs one certificate, forgets the key
  D-->>O: the signing key's public half
  D-->>N: certificate and the old server's public key
  N->>O: connects over HTTPS, then SSH with the certificate
  Note over O: final only: Deploybot stops the app here
  O->>N: files
  N->>N: reads everything back and compares
  O->>O: looks again: nothing changed meanwhile
  N-->>D: compared
  D->>D: stores the success
  D-->>N: remove the marker, end
```

- **Private keys never leave the container that made them.** Each container makes its own key pair and sends Deploybot the public half. Deploybot makes the copy's signing key in memory, signs one certificate, and drops the private half at once. It is never stored.
- **The certificate** is an SSH user certificate (Ed25519): key id and principal are this copy's id, no extensions, valid from five minutes before the start, for clocks that differ a little, until the run's time limit, at most one hour. If a clock is further off, the reason says "clock". The container that accepts it lives no longer than the copy and takes one login. It offers one thing, this volume's files, as one channel of its own type. Every other channel and request is refused: no shell, no command, no forwarding.
- **How the login is checked.** The whole certificate check of the library (`CertChecker.Authenticate`: type, signing key, principal, times), with no way in for a plain key. The one login is counted when the other side has proved that it holds the private key, not before. A failed try does not end the copy: how many unfinished connections are open at once, and how long each may take, is limited, not how many there were.
- **One signing key per copy, never a second.** If Deploybot restarts between signing and handing out, the copy ends in step 1.
- **Both sides are checked.** The side that connects accepts only the public key that Deploybot named for the other one.
- **This is the SSH relay's method with a key of its own.** The relay's signing key opens a root session on a host, so a copy must never carry a certificate signed with it. The shared part is the library (`golang.org/x/crypto/ssh`) and the way certificates are made.
- **The hosts' own SSH servers are not used or changed.**

### What the containers may ask Deploybot

Each container gets a run token, one per copy and side. It is valid only while that copy runs, is stored as a hash, travels in a header only, and is marked secret in the task (`secret_keys`). It appears in no command line, error or audit row. With it a side can make its own calls and no others.

- **The first public key a side hands in is final.** The same key again gets the same answer. A different one ends the copy, and since the keys are settled in step 1, nothing has been stopped by then.
- The route has a rate limit before it looks a token up.
- **What a container reports is data:** numbers within bounds, and a reason from a fixed list. No text of a container is shown or stored.

### Through the firewall

One of the two servers must accept a connection. On the host, the container's port is open on `127.0.0.1` only. The host's Deploybot web proxy (the edge) gets a temporary route, `https://<a hostname of the project>/.deploybot-copy/<random>`, that leads to it, and SSH runs inside that HTTPS connection, as a WebSocket. Inside the project's container network the project's other containers can reach the port too; there as everywhere, the certificate decides who gets in.

The route is not a project's route: it appears in no list, and nobody can edit it.

- **It is built from the copy's own row,** not from a running app, and keeps its hostname in the proxy's certificate list. So it stays when a final copy stops the app that the hostname belongs to.
- **The random part** has 128 bits in lower case. It is in no log or audit row, and in no API answer but the one to the side that connects.
- **The end has a fixed order:** remove the route, wait until the host confirms the new configuration, then remove the container. The port stays reserved until both are confirmed, also when the host is offline for a while.

Which side listens:

| | Listens | Connects |
|---|---|---|
| 1. The old server has the web proxy on, and a hostname of the project is live there | old | new |
| 2. Otherwise the new server does | new | old |
| 3. Neither | the request is refused, and the answer says what is missing | |

In case 2 the connecting side, which holds the certificate, is the old server. The files go the same way, from old to new.

For case 3 the answer names the shortest fix: turn on the web proxy of one server (`propose_setup`, one approval) and give the project a hostname there. See decision D2.

**When the hostname is behind Cloudflare,** as the hostnames of our own products are, the connection passes through Cloudflare like the site's own traffic. Cloudflare sees SSH's encryption, not the files, and stores nothing. Both sides send a small sign of life at a fixed interval, so that the connection is never quiet while the app stops or the files are compared. If the connection is cut all the same, the copy fails and cleans up like after any other failure.

A change to another route on that host reloads its proxy. Running connections survive that for an hour (`stream_close_delay`, already in every edge's configuration), which is as long as a copy may take.

## A copy, step by step

Two modes, as for moving a database:

- **Rehearsal:** the app keeps running. Copy, compare, show how long it took, then empty the new volume again. Files that change meanwhile are counted and named as such, not treated as a failure: a rehearsal proves the way and the time, not the data. An open database file may be inconsistent in it, which is one more reason to empty it.
- **Final:** the copy that counts.

| Step | What happens | If it fails |
|---|---|---|
| 1. Check | take the hold, then check: the approval still holds (below); no app on the new server uses the volume; the two sides connect; the new volume is empty; free space on the new server is the volume's size plus a reserve | nothing was touched and nothing was stopped |
| 2. Stop (final) | stop every container of the project on the old server that uses this volume | started again |
| 3. Copy | one stream; nothing is stored in between | new volume emptied, old app started |
| 4. Compare | the new server flushes to disk, reads every file back and compares it with the old server's list | same |
| 5. Look again | the old server reads its list again (sizes, times, change times). Any difference means that something wrote during the copy | final: same. Rehearsal: reported |
| 6. End | the outcome is stored, then the marker, the route and the containers are removed (order below). Final: the old app stays stopped | the copy has already succeeded; what is left is tidied up when the server answers |

**Hold.** While a copy runs, anything that would mount the volume (deploy, run, restart, rollback, automatic restart by Deploybot) is refused with a message that says why: on both servers for a final copy, on the new one for a rehearsal. The hold is on the volume, not on one entry, so a job that shares the volume is covered. It is taken before the checks, so no deploy slips in between. On the new server it ends only when the marker's removal or the emptying is confirmed, or a look into the volume finds no marker of this copy.

**Who uses the volume** is read from what is deployed on each server, not from the catalog entry as it stands now, and includes the kept previous containers (`-prev`).

- **New server, both modes:** refused when a container of the project has the volume and runs, or would start by itself. The answer names it.
- **Old server, final:** these are the containers to stop. They must be the ones that the approval page named.
- **An app that a restore, a move or another copy holds** is refused too, also when it is stopped: whatever holds it starts it again.
- **When it can't be told,** the copy is refused.

**Between approval and start.** An approved copy may wait for its turn no longer than a restore may (`runWaitLimit`, 30 minutes today), then it ends with nothing stopped. At the start Deploybot checks again: `deploy` access on both servers, their policy, that the person is still owner or admin, and that no container has to stop that the page did not name. One that is gone or stopped by then is no reason to refuse. If not, it ends with nothing stopped.

**If a stopped app can't be started again,** for example because the old server went offline, Deploybot keeps trying when the server is back. Until then the request's page and the agent's tool name the app as not started, as for a restore; there is no other notice.

**Afterwards** the page lists what is left: deploy the app on the new server, point its hostname there, look at it. **Going back** is starting the old app again, as long as nothing new was written on the new server. Deploybot never deletes the old volume.

### What is copied and compared

- Files, folders, symbolic links and hard links, with numeric owner and group, all mode bits, modification time, and user attributes and access lists. Links are copied as links and never followed.
- For every item the lists hold path, type, size, mode, owner, group, time and link target, and for every file its SHA-256. All must be equal. A link's own time is not kept or compared.
- Sockets and pipes are left out and counted. A device file ends the copy with a reason.
- **The result shows counts, bytes and time, never a file's name or content.** An app's file names can be personal data.
- What can't be kept (file capabilities and other system attributes) is counted, and the number is shown before the final copy is approved and in the result.
- Both programs open everything inside the mounted folder only (Go's `os.Root`), so a link that points outside leads nowhere.
- **The volume may be in use while it is read.** Each file is looked at without following links (`Lstat`), opened without waiting (`O_NONBLOCK`), and read only if the open file is the same regular file (`os.SameFile`). Otherwise it counts as changed.
- **The new side trusts no list.** It checks every path and type that it is sent by itself, and ends the copy when the number of items passes a limit or their space (contents, attributes and link targets) passes what was announced and checked against the free space.

### The new volume

- It gets the **same name by default**, or another one that the request gives. An app that was already tried on the new server has filled its volume, so the answer then says to choose a new name, such as `data2`, and to use that name in the entry for the new server. **Deploybot never empties or overwrites a volume that it did not fill itself.**
- **The marker.** The first thing written into the empty volume is a marker file with the copy's id, created only if nothing has that name, and it is the last thing removed. The new side then looks again if anything else is there, and if so ends the copy and leaves it alone. The name is reserved: an item of that name at the top of the old volume ends the copy in step 1.
- **When the volume may be emptied.** Both must be true: Deploybot has this copy stored as failed, or it is a rehearsal; **and** the marker in the volume has this copy's id. The stored state decides, and the marker only confirms. A volume that holds files and no such marker is left alone, and the page says so.
- **How a final copy ends.** The new side reports "compared", and the old side "unchanged". Deploybot stores the success. Only then is the marker removed. After a stored success a cleanup may remove the marker and nothing else, never a file.
- **One container at a time.** Before any cleanup, this copy's container on that server is confirmed gone. If the server can't be reached, the cleanup waits, the volume stays held and the page says so. The old app does not wait for this, and a new copy can use another volume name meanwhile.
- The volume is a normal project volume (`<project>-<name>`), made by the agent like any other.

### Limits

- **One hour for the whole run.** That is the agent's limit for a job (agent-protocol), not a new one. 8 GB fits from about 5 MB/s, compare included. There is no limit on the size: free space and the hour decide, and the rehearsal shows both before anything is stopped.
- **An old volume with nothing in it ends the copy in step 1.** A wrong name would otherwise look like a good copy of no files.
- A copy that is cut off starts from the beginning. Continuing one is left out until a real copy needs it.
- One volume per request, inside one project, between two hosts it may deploy to.
- **A Postgres data folder is refused** (a `PG_VERSION` file at the top or one level down) with a pointer to `request_database_move`, which also works between processor types and versions. If the two servers have different processors, the page says so.
- Named volumes only. Host folders and managed files are not volumes.
- The volumes of Deploybot's own project are refused: it would stop itself.
- Each container gets 96 MB of memory and 36 bytes more for each item that the limit allows, so 165 MB at the default: the old side remembers every item for its second look. On a host with less free memory a copy waits like a backup run does, and it never runs beside one.
- **Limits that are ours are settings of the API,** each with a default, checked at startup and shown on the owner's Server settings page: the time limit of a run (up to the agent's hour), the free-space reserve (10%), the largest number of items (2 million), the interval of the sign of life (20 seconds), and how long a request can be answered (24 hours). The trial checks these defaults. Limits on unfinished connections are technical guards and stay in the program, each with its reason.

## Approving

The agent calls `request_volume_copy`. The link opens `/copy-volume/<id>` (`/copy/` is the page for copying secrets), for the person who asked only, valid for the time that the setting `BOT_API_VOLUME_COPY_REQUEST_HOURS` gives, a day unless changed. The page is built from Product Kit's approval pieces and shows, in the fixed order: the app and volume, old server → new server, which containers stop and that they stay stopped, that nothing is deleted, and for a final the time that the last rehearsal took. In English and both Chinese.

Only a project owner or admin can approve, with a **passkey** in both modes (D3): a volume can hold keys and personal data, so it gets the check that moving a database has. A protected project keeps its own rules.

The page then shows the running step, bytes and files so far, and the outcome. An agent reads the same with `get_volume_copy_request`. Both containers' names start `deploybot-copy-`, which becomes reserved like `deploybot-backup-`: lists, host check, logs and remove leave them out.

**A server that lacks something** is named before the approval: `deploy` access, the project or the image `ghcr.io/more-than-code/deploybot-copy` in its policy, with the link that fixes it.

## Contract diff

| Surface | Before | After |
|---|---|---|
| `POST /v1/projects/{id}/volume-copy-requests` | none | project owner or admin, also delegated: `{entry, volume, from_host_id, to_host_id, to_volume?, mode}` → `{request_id, url, expires_at}` |
| `GET /v1/volume-copy-requests/{id}` | none | the asking person, also delegated: state, step, counts, reason |
| `GET …/{id}/page`, `POST …/{id}/approve`, `…/decline` | none | the asking person, still owner or admin; console only; approve needs a passkey |
| `POST /v1/volume-copy-jobs/current` | none | the two containers only, by a run token in a header, one per copy and side: hand in a public key, get the certificate or the key to trust, wait for the go-ahead, report progress and the end, learn whether to finish or to empty |
| MCP | none | `request_volume_copy`, `get_volume_copy_request` |
| `GET /v1/me/requests` | kinds | plus `volume_copy` |
| Entry names | `deploybot-backup-` reserved | plus `deploybot-copy-` |
| Deploy, run, restart, rollback | | may answer `conflict` while a copy holds the volume |
| Route path | | a project may not add a route under `/.deploybot-copy` |

**Unchanged:** every existing route and tool, the task the agent receives, the edge's configuration shape, `runner.toml`, agent-protocol. Everything is additive.

**Audit:** requested, approved, declined, and the outcome with counts.

**Migration 0085:** `app.volume_copy_requests` (as `app.database_requests`) and `app.volume_copies`: hosts, volume names, mode, step, held services, the two public keys, the certificate and the public half of the key that signed it, hashed tokens, port and path of the route, what is confirmed as removed (route, containers, marker), counts, reason, times. `app.image_deploys` gets the column `volumes`: what the deployed container has, null for a deploy from before. Explicit `deploybot_api` grants, memstore parity, a down file. No private key is in either table. Rows are kept like those of other requests.

**After a restart of Deploybot** the copy goes on: the containers ask again, and every step is stored before it is sent. A result that is lost is read from the container, as for backups. If the outcome stays unknown, the copy is stored as failed. Nothing can be lost by that: the old data was never changed, and the new volume was held the whole time, so no app has written there. What is still open at a restart (starting the app again, cleaning up, removing the route) is read from the copy's row and carried on.

## Security

| Concern | Answer |
|---|---|
| A misled agent copies data somewhere | It can only propose, and only inside one project, between hosts that the project already deploys to. The person approves with a passkey. |
| Someone else finds the temporary address | Without this copy's certificate there is no login. One login, a short time to complete it, few unfinished connections at once; the path is random as well. |
| The certificate leaks | It works only for this copy's container, which takes one login and is gone after the copy. The private key it belongs to never left its container. |
| One server is taken over | It holds no key for the other one. After the copy there is nothing left to use. |
| The container runs as root | It must, to keep owners and modes, with Docker's normal limits and no host folder. When it starts, it gives up what it does not need: the reading side keeps `DAC_READ_SEARCH`, or `DAC_OVERRIDE` where Docker does not give that one; the writing side `CHOWN`, `DAC_OVERRIDE`, `FOWNER` and `FSETID`. A person who can approve a copy can already deploy such a container. |
| The address check of a certificate (`source-address`) | Not used: behind the proxy the listening program does not see the other server's address. The key check on both sides takes its place. |
| Data left behind | Nothing is stored between the servers. The new volume is emptied after a failure or a rehearsal, by the rule in "The new volume". |
| An app's data is emptied by mistake | The stored outcome and the marker must agree, the volume is held until that is done, and no app uses it before. |
| The image is replaced | It is pinned by digest in the server's code, like the backup image. |

`docs/spec-ssh-relay.md` stays the only way that anything logs in to a host.

## Tried while writing this

A trial program with this design on one machine (Linux, 4 cores), 87,000 files with 7.9 GB, Caddy 2.10 as the proxy with the edge's `stream_close_delay`, and only the privileges Docker gives a container:

- Copy 33 seconds, reading back and comparing 9 seconds, 24 MB of memory. Between real servers the network decides the time.
- Reloading the proxy's configuration in the middle did not end the copy.
- Refused: a key without a certificate, a certificate of another signing key, one for another copy, an expired one, and a request for a shell.
- Owners, modes (setuid included), times and links were the same on both sides. The comparison did notice one added file. It also noticed that the trial did not keep the times of symbolic links, hence the exception above.

**Between two real servers** (2026-12-29, step 1 of the build): Google Cloud Sydney and Azure New South Wales, through the real edge container with Cloudflare in front, 40,001 files with 1.05 GB of made-up data. The old server listened in one run, the new one in two:

- All three runs ended with every item the same on both sides: nothing skipped, changed or left out.
- Copy, compare and the second look together took less than 20 seconds in the last run.
- The connection stayed open through two and a half minutes without data.
- Adding and removing a route of the same host while the connection was open did not end it; the data of the last run went over it afterwards.
- A host that already holds as many containers as its `max_containers` allows (20 unless its owner changed it) refuses the copy's container. That happens in step 1, before anything is stopped, and the page must say that the container limit can be the reason.

**Not tried between real servers:** a volume of many gigabytes, and a server that goes offline in the middle.

One finding shaped the image: the agent's root helper refuses a task that asks for the user `root`, and takes the image's own user otherwise. The backup image runs as `postgres`, so it can't be reused; the new image names root itself.

## Steps

1. The program and its image with a workflow of its own (like the backup image), and a trial between two test hosts. Joe makes the image's package public once, so that hosts pull it without a login.
2. API, migration, MCP tools and the page, in one release.

**Rollback:** roll the API back and run the down migration when no copy is running. An unfinished copy leaves the old volume as it was.

## Acceptance

1. A volume with SQLite, uploads and a `0600` key file moves between two hosts; the app starts on the new one and finds its data.
2. A volume of 8 GB and 87,000 files moves in under an hour, and 2 million items stay within the memory of their containers.
3. It works with the old server listening, and with the new one listening while the old one has no web proxy.
4. With the network blocked, no space, or a volume that is not empty, the copy ends in step 1 and the app never stops.
5. Ending either container, cutting either container's network while it runs on, or ending the API, between each two steps and between each two parts of the end (compared, success stored, marker removed, route removed, container removed), leaves a complete new volume or an empty one, and the old app running again after a failure. After a stored success no file is ever removed.
6. A write to the old volume during a final copy fails it.
7. A deploy that would mount a held volume is refused on both servers. A copy is refused while an idle container on the new server has the empty volume mounted, also when the catalog entry no longer names the volume, and when a stopped one would start by itself.
8. Every refused case of "Tried while writing this" is a test. A second login with a valid certificate is refused; tries that never prove a key neither use up the login nor end the copy. A second, different public key from one side ends the copy with nothing stopped. Each side's token is refused for the other side's calls and after the copy.
9. Logs, API answers and audit rows contain no key, token, file name or file content.
10. Another route changes on the listening host during a copy, and the copy goes on. It also goes on when the app that owned the hostname is stopped. At the end the port is free only after the route is confirmed gone, also when the host was offline.
11. It works on a host with SELinux on.
12. Migration up, down and up; new store code runs as `deploybot_api`; the page works at phone width in three languages.
13. An approved copy that waits too long, or whose approval no longer fits at the start (access, role, other containers), ends with nothing stopped.
14. In a volume that changes while it is read (a file turned into a pipe, a link or a folder), a rehearsal neither hangs nor takes one file for another. Paths and types that don't belong are refused by the new side.
15. A marker name in the old volume ends the copy in step 1.

## Alternatives not chosen

- **Through a storage bucket:** works when neither server accepts connections. It needs a bucket, stores the files for a while, moves the data twice and needs parts for files over 5 GB. See D2.
- **The hosts' own SSH servers:** needs a login, a trusted key and sudo on the old host, and port 22 open between the servers, all set up by hand as root on each host. That is what this feature replaces.
- **A new open port** (`allow_public_ports`, or a private network's address): root has to change `runner.toml`, for the whole host, and the provider's firewall needs a new rule. A private network can be added as one more way to connect if a product needs it.
- **Through Deploybot's server:** its memory and traffic would carry every copy.
- **Copying twice, only the changes the second time (rsync):** a shorter stop for large volumes, more to build and to prove. The rehearsal shows if a product ever needs it.

## Decisions for Joe

| | Question | Recommended |
|---|---|---|
| D1 | How do the servers reach each other? | **Through port 443 and Deploybot's web proxy**, with a signed certificate made for each copy. Nothing to open, and nothing to set up on a server |
| D2 | What if neither server can accept a connection? | **Refuse, and say what to turn on.** No bucket as a second way: it would double what has to be built and proved. It can be added later |
| D3 | What does an approval need? | **A passkey each time**, for a rehearsal and for the final copy, as for moving a database |
