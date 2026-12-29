# Copy an app's files from one server to another (api-v1 v1.141, migration 0085)

Rev 1, 2026-12-29. **Approved by Joe on 2026-12-29** (decision card in the project thread: "Approve as written", so D1 to D3 as recommended). An independent security review comes before the build. Defect Drainer `DEF-20261229-copy-an-entry-s-data-volume-to-another-h-tus7` (requirement, P2). Tier 3: new api-v1 routes, a migration, a small container image, two MCP tools and a new approval page. bot-control-plane only: bot-agent, the agent protocol, `runner.toml` and the root helper do not change.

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
  D->>O: start container (one-time token)
  D->>N: start container (one-time token)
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
```

- **Private keys never leave the container that made them.** Each container makes its own key pair and sends Deploybot the public half. Deploybot makes the copy's signing key in memory, signs one certificate, and drops the private half at once. It is never stored.
- **The certificate** is an SSH user certificate (Ed25519): key id and principal are this copy's id, no extensions, valid for the run's time limit, at most one hour. The container that accepts it lives no longer than the copy and takes one login. It offers one thing, this volume's files: no shell, no command, no forwarding.
- **Both sides are checked.** The side that connects accepts only the public key that Deploybot named for the other one.
- **This is the SSH relay's method with a key of its own.** The relay's signing key opens a root session on a host, so a copy must never carry a certificate signed with it. The shared part is the library (`golang.org/x/crypto/ssh`) and the way certificates are made.
- **The hosts' own SSH servers are not used or changed.**

### Through the firewall

One of the two servers must accept a connection. The container listens on `127.0.0.1` only. The host's Deploybot web proxy (the edge) gets a temporary route, `https://<a hostname of the project>/.deploybot-copy/<random>`, that leads to it, and SSH runs inside that HTTPS connection. The route is not a project's route: it appears in no list, nobody can edit it, and it goes away with the copy.

Which side listens:

| | Listens | Connects |
|---|---|---|
| 1. The old server has the web proxy on, and a hostname of the project is live there | old | new |
| 2. Otherwise the new server does | new | old |
| 3. Neither | the request is refused, and the answer says what is missing | |

In case 2 the connecting side, which holds the certificate, is the old server. The files go the same way, from old to new.

For case 3 the answer names the shortest fix: turn on the web proxy of one server (`propose_setup`, one approval) and give the project a hostname there. See decision D2.

**When the hostname is behind Cloudflare,** as the hostnames of our own products are, the connection passes through Cloudflare like the site's own traffic. Cloudflare sees SSH's encryption, not the files, and stores nothing.

A change to another route on that host reloads its proxy. Running connections survive that for an hour (`stream_close_delay`, already in every edge's configuration), which is as long as a copy may take.

## A copy, step by step

Two modes, as for moving a database:

- **Rehearsal:** the app keeps running. Copy, compare, show how long it took, then empty the new volume again. Files that change meanwhile are counted and named as such, not treated as a failure: a rehearsal proves the way and the time, not the data. An open database file may be inconsistent in it, which is one more reason to empty it.
- **Final:** the copy that counts.

| Step | What happens | If it fails |
|---|---|---|
| 1. Check | connect; the new volume is empty; free space on the new server is the volume's size plus 10% | nothing was touched and nothing was stopped |
| 2. Stop (final) | stop every container of the project on the old server that uses this volume, and hold the volume | started again |
| 3. Copy | one stream; nothing is stored in between | new volume emptied, old app started |
| 4. Compare | the new server flushes to disk, reads every file back and compares it with the old server's list | same |
| 5. Look again | the old server reads its list again (sizes, times, change times). Any difference means that something wrote during the copy | final: same. Rehearsal: reported |
| 6. End | containers and route removed. Final: the old app stays stopped | |

**Hold.** While a final copy runs, anything that would mount the volume on either server (deploy, run, restart, rollback, automatic restart by Deploybot) is refused with a message that says why. The hold is on the volume, not on one entry, so a job that shares the volume is covered. On the new server it also applies during a rehearsal.

**Afterwards** the page lists what is left: deploy the app on the new server, point its hostname there, look at it. **Going back** is starting the old app again, as long as nothing new was written on the new server. Deploybot never deletes the old volume.

### What is copied and compared

- Files, folders, symbolic links and hard links, with numeric owner and group, all mode bits, modification time, and user attributes and access lists. Links are copied as links and never followed.
- For every item the lists hold path, type, size, mode, owner, group, time and link target, and for every file its SHA-256. All must be equal. A link's own time is not kept or compared.
- Sockets and pipes are left out and counted. A device file ends the copy with a reason.
- **The result shows counts, bytes and time, never a file's name or content.** An app's file names can be personal data.
- Both programs open everything inside the mounted folder only (Go's `os.Root`), so a link that points outside leads nowhere.

### The new volume

- It gets the **same name by default**, or another one that the request gives. An app that was already tried on the new server has filled its volume, so the answer then says to choose a new name, such as `data2`, and to use that name in the entry for the new server. **Deploybot never empties or overwrites a volume that it did not fill itself.**
- The first thing written into the empty volume is a marker file with the copy's id, and it is the last thing removed. An interrupted copy is recognised by it, so cleaning up empties only an unfinished copy of ours. Until that is done, for example because the new server went away, the volume stays held and the page says so.
- The volume is a normal project volume (`<project>-<name>`), made by the agent like any other.

### Limits

- **One hour for the whole run.** That is the agent's limit for a job (agent-protocol), not a new one. 8 GB fits from about 5 MB/s, compare included. There is no limit on the size: free space and the hour decide, and the rehearsal shows both before anything is stopped.
- A copy that is cut off starts from the beginning. Continuing one is left out until a real copy needs it.
- One volume per request, inside one project, between two hosts it may deploy to.
- **A Postgres data folder is refused** (a `PG_VERSION` file at the top or one level down) with a pointer to `request_database_move`, which also works between processor types and versions. If the two servers have different processors, the page says so.
- Named volumes only. Host folders and managed files are not volumes.
- The volumes of Deploybot's own project are refused: it would stop itself.
- On a host with little memory a copy waits like a backup run does, and never runs beside one.

## Approving

The agent calls `request_volume_copy`. The link opens `/copy/<id>`, for the person who asked only, valid for 24 hours like the other requests. The page is built from Product Kit's approval pieces and shows, in the fixed order: the app and volume, old server → new server, what stops and that it stays stopped, that nothing is deleted, and for a final the time that the last rehearsal took. In English and both Chinese.

Only a project owner or admin can approve, with a **passkey** in both modes (D3): a volume can hold keys and personal data, so it gets the check that moving a database has. A protected project keeps its own rules.

The page then shows the running step, bytes and files so far, and the outcome. An agent reads the same with `get_volume_copy_request`. Both containers' names start `deploybot-copy-`, which becomes reserved like `deploybot-backup-`: lists, host check, logs and remove leave them out.

**A server that lacks something** is named before the approval: `deploy` access, the project or the image `ghcr.io/more-than-code/deploybot-copy` in its policy, with the link that fixes it.

## Contract diff

| Surface | Before | After |
|---|---|---|
| `POST /v1/projects/{id}/volume-copy-requests` | none | project owner or admin, also delegated: `{entry, volume, from_host_id, to_host_id, to_volume?, mode}` → `{request_id, url, expires_at}` |
| `GET /v1/volume-copy-requests/{id}` | none | the asking person, also delegated: state, step, counts, reason |
| `GET …/{id}/page`, `POST …/{id}/approve`, `…/decline` | none | the asking person, still owner or admin; console only; approve needs a passkey |
| `POST /v1/volume-copy-jobs/current` | none | the two containers only, by one-time token in a header: hand in a public key, get the certificate or the key to trust, wait for the go-ahead, report progress |
| MCP | none | `request_volume_copy`, `get_volume_copy_request` |
| `GET /v1/me/requests` | kinds | plus `volume_copy` |
| Entry names | `deploybot-backup-` reserved | plus `deploybot-copy-` |
| Deploy, run, restart, rollback | | may answer `conflict` while a copy holds the volume |
| Route path | | a project may not add a route under `/.deploybot-copy` |

**Unchanged:** every existing route and tool, the task the agent receives, the edge's configuration shape, `runner.toml`, agent-protocol. Everything is additive.

**Audit:** requested, approved, declined, and the outcome with counts.

**Migration 0085:** `app.volume_copy_requests` (as `app.database_requests`) and `app.volume_copies`: hosts, volume names, mode, step, held services, the two public keys, hashed tokens, port and path of the route, counts, digest, reason, times. Explicit `deploybot_api` grants, memstore parity, a down file. No private key is in either table. Rows are kept like those of other requests.

**After a restart of Deploybot** the copy goes on: the containers ask again, and every step is stored before it is sent. A result that is lost is read from the container, as for backups. If the outcome stays unknown, the copy counts as failed: the old data was never changed, so nothing can be lost by that.

## Security

| Concern | Answer |
|---|---|
| A misled agent copies data somewhere | It can only propose, and only inside one project, between hosts that the project already deploys to. The person approves with a passkey. |
| Someone else finds the temporary address | Without this copy's certificate there is no login. One login, a short time to complete it, few attempts; the path is random as well. |
| The certificate leaks | It works only for this copy's container, which takes one login and is gone after the copy. The private key it belongs to never left its container. |
| One server is taken over | It holds no key for the other one. After the copy there is nothing left to use. |
| The container runs as root | It must, to keep owners and modes, with Docker's normal limits and no host folder, port or network of its own. A person who can approve a copy can already deploy such a container. |
| The address check of a certificate (`source-address`) | Not used: behind the proxy the listening program does not see the other server's address. The key check on both sides takes its place. |
| Data left behind | Nothing is stored between the servers. The marker rule cleans the new volume. |

`docs/spec-ssh-relay.md` stays the only way that anything logs in to a host.

## Tried while writing this

A trial program with this design on one machine (Linux, 4 cores), 87,000 files with 7.9 GB, Caddy 2.10 as the proxy with the edge's `stream_close_delay`, and only the privileges Docker gives a container:

- Copy 33 seconds, reading back and comparing 9 seconds, 24 MB of memory. Between real servers the network decides the time.
- Reloading the proxy's configuration in the middle did not end the copy.
- Refused: a key without a certificate, a certificate of another signing key, one for another copy, an expired one, and a request for a shell.
- Owners, modes (setuid included), times and links were the same on both sides. The comparison did notice one added file. It also noticed that the trial did not keep the times of symbolic links, hence the exception above.

**Not tried yet:** two real servers, the real edge container and Cloudflare in between. That is the first step of the build, with test data, before the rest is written.

One finding shaped the image: the agent's root helper refuses a task that asks for the user `root`, and takes the image's own user otherwise. The backup image runs as `postgres`, so it can't be reused; the new image names root itself.

## Steps

1. The program and its image with a workflow of its own (like the backup image), and a trial between two test hosts. Joe makes the image's package public once, so that hosts pull it without a login.
2. API, migration, MCP tools and the page, in one release.

**Rollback:** roll the API back and run the down migration when no copy is running. An unfinished copy leaves the old volume as it was.

## Acceptance

1. A volume with SQLite, uploads and a `0600` key file moves between two hosts; the app starts on the new one and finds its data.
2. A volume of 8 GB and 87,000 files moves in under an hour, with at most 96 MB of memory on each side.
3. It works with the old server listening, and with the new one listening while the old one has no web proxy.
4. With the network blocked, no space, or a volume that is not empty, the copy ends in step 1 and the app never stops.
5. Ending either container, either host's network, or the API at each step ends with either a complete new volume or an empty one, and with the old app running again after a failure.
6. A write to the old volume during a final copy fails it.
7. A deploy that would mount a held volume is refused on both servers.
8. Every refused case of "Tried while writing this" is a test. A second login with a valid certificate is refused.
9. Logs, API answers and audit rows contain no key, token, file name or file content.
10. Another route changes on the listening host during a copy, and the copy goes on.
11. It works on a host with SELinux on.
12. Migration up, down and up; new store code runs as `deploybot_api`; the page works at phone width in three languages.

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
