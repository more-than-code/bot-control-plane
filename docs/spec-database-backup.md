# Shared database backup, restore and move (api-v1 v1.91 to v1.93, migrations 0055 to 0057)

Rev 3, 2026-12-29: storage on Supabase instead of AWS, proposed, waiting for Joe ("Storage on Supabase" at the end). Rev 2, 2026-12-25 (rev 2 answers an independent security review and an architecture review of rev 1). **Approved by Joe on 2026-12-25** (decision card in the project thread: "Approve as written", so D1 to D5 as recommended). Defect Drainer `DEF-20261224-built-in-backup-and-restore-service-that-qdd3` (requirement, P2). Tier 3: new api-v1 routes, two migrations, a new container image, a new console page, and an action that replaces live data. bot-control-plane only; bot-agent and the agent protocol do not change.

Joe, 2026-12-25: "When the shared the db backup, restore, migration services will be done?" and "for the migration. I don't know if it is needed. If so, then cover all three."

Replaces `spec-backup-job.md` (PR 56, never approved, api-v1 v1.64 and migration 0042), which covered only Deploybot's own database. PR 56 is closed.

## In short

- A project names its database once: which secret holds its connection URL, which schemas, how often, how long to keep. Deploybot does the rest.
- Each backup is a short container run on the database's host. It dumps, checks, encrypts and uploads, then is removed. **Nothing stays running between backups.**
- Once a week Deploybot restores the newest backup into a throwaway Postgres to prove that it works.
- A restore over a live database needs Joe's passkey on an approval page. It takes a safety backup first, and it either completes or changes nothing.
- **Moving a database is needed, but as a mode of restore, not a third service** (next section).

## Is a move ("migration") needed?

**Yes, as a small addition to restore.** "Migration" here means moving a project's data to another database, usually on another host or another Postgres version. (Changing a database's tables at a release is also called a migration. Each product's own `migrate` job does that, and it stays as it is.)

It happens, and each time it was built by hand: Defect Drainer moved from Supabase (Postgres 17) to us1 (Postgres 18) on 2026-12-24 with its own `us1-import` job, and Skill Forge moved to us1 the same day with jobs of its own.

Restoring a backup into the other database does most of a move. Three things are missing, and each can lose data when done by hand:

| Missing from backup plus restore | What happens without it |
|---|---|
| Stop the writers before the last copy | Rows written after the backup stay behind in the old database |
| Compare both sides afterwards | A partial copy looks finished |
| Bring the old service back if the copy fails | The product stays down |

So a move is "stop, back up, restore elsewhere, compare", on the same engine and the same approval page. It adds no new image, schedule or storage. Copying without a stop (logical replication) is left out: Defect Drainer's final copy took 35 seconds for 29,416 rows, so a short stop is enough for databases this size.

## Today

| Fact | Checked |
|---|---|
| Defect Drainer and Skill Forge each run two containers on us1 only for backups: an hourly `pg_dump` loop (`backup-us1`, limit 96 MB) and an upload loop (`backup-upload-us1`, limit 64 MB). Both also have restore test jobs of their own. | Catalog, 2026-12-25 |
| us1 has 768 MB of memory and about 238 MB available, and one Postgres 18 for all three products. | Host snapshot, 2026-12-25 |
| A failed dump raises no alert beyond the container's health. | DD `w5ha` |
| Deploybot's own database has a daily plaintext dump that stays on us1. Losing us1 loses the dumps. The encrypted copy off the host was never switched on. | PR 56, Ops handoff 2026-11-26 |
| Tutored Ops runs its own Postgres 17 container. Its catalog has no backup entry. | Catalog, 2026-12-25 |
| Deploybot runs a job only when a person or agent starts it. | DD `w5ha` |

## The contract: a project's database

One row per database, on the project's new **Databases** page.

| Field | Rule |
|---|---|
| `name` | `^[a-z0-9][a-z0-9-]{0,23}$`, not ending in `-`, `-prev` or `-old`; unique in the project |
| `host_id` | the host the backup runs on; the project needs `deploy` access to it |
| `url_ref` | `<set>.<KEY>` of a secret in the project that holds a `postgres://` URL. `${KEY}` references inside the same set are resolved, as for a deploy (v1.27). The value is never shown. |
| `network` | `host` (Postgres listens on the host itself, as on us1) or `project` (Postgres is a container of the project), plus optional shared `networks` |
| `schemas` | 1 to 16 names. Required, so nobody assumes more is covered than is. Each run reports other schemas that hold tables, and the page shows them as "not backed up". |
| `schedule` | `off`, `hourly`, `daily` at a UTC time, or `weekly` on a day and time. The console shows local time. |
| `keep` | hourly copies for 1 to 7 days (default 2), one a day for 1 to 90 days (default 31) |
| `test` | `weekly` (default) or `off` |

The URL's user needs to read every table in those schemas; for a restore it must own everything in them. Deploybot creates no database and no user: that is DD `d4zg`, and a move needs the target database to exist already.

**Limits of this version:** Postgres 17 and 18; one encrypted backup file up to 5 GB (the S3 limit for a single upload); no volumes or other files; no point-in-time recovery. A schema holding a TimescaleDB hypertable is refused with a clear message. Postgres large objects belong to no schema and are left out; a run reports how many the database holds, and the page shows it as "not backed up". Casts, transforms, foreign servers and their user mappings belong to no schema either, so a backup leaves them out, and a restore that would delete one is refused. A restore makes the extensions in the schemas again, so a REVOKE on an extension's own function has to be repeated afterwards. A table whose name has a line break in it is backed up but cannot be restored.

**Changing settings never strands or thins out old copies.** Shortening `keep` needs a passkey. After `url_ref`, `host_id`, `network`, `networks` or `schemas` changes, or while the newest restore test has failed, nothing old is deleted until a test passes (or for 30 days when tests are off).

## How a backup runs

```
API (scheduler)                      host                              storage
reads the URL, makes a one-file  ─▶  one container:
upload link and the public keys      dump ─▶ check ─▶ encrypt ─▶ PUT ─▶ <file>.dump.age
                                 ◀─  result line, exit code
checks the file's size there     ───────────────────────────────────▶  HEAD
records it, deletes old copies   ───────────────────────────────────▶  DELETE
removes the container            ─▶
```

1. **The run is an ordinary job task** (`image_deploy`, `kind: "job"`), which every current agent already runs, so no host needs an agent upgrade. The API builds the spec; it is not a catalog entry and nobody can edit it. The container is named `<project>-deploybot-backup-<database>`. Names starting `deploybot-backup-` become reserved: new entries cannot use them, and Services, the host's Check tab, image clean-up and the routes that remove, read logs of or show a container leave these containers out or refuse them. Without that, each run would show up as a stray container that someone could remove.
2. **Image:** `ghcr.io/more-than-code/deploybot-backup`, used by digest, non-root. It holds one small Go program and the Postgres 17 and 18 programs, server included (the restore test needs it), taken from the official `postgres` images by digest. It has a small workflow of its own; its digest is then committed to the server code, so a server release always names an image that exists. The package is made public once, by Joe, because hosts pull it without a login. The program uses the tools of the server's own major version, because a dump from newer tools may not load into an older server.
3. **Consistent copy:** the program opens one read-only snapshot, counts the rows of each table in it and hands the same snapshot to `pg_dump -Fc --no-owner`. A count that passes 60 seconds is skipped and marked so. `--lock-wait-timeout=60s` makes a backup fail rather than queue behind a schema change.
4. **Check while streaming:** the dump passes through `pg_restore` to nowhere, which reads the whole archive, and through encryption. **Only the encrypted file touches the disk.** The extensions these schemas depend on, the roles named in grants and policies, versions and row counts go into a small encrypted manifest beside it, with an upload link of its own.
5. **Upload, then verify:** the program reports the sizes and SHA-256 of both files in a short result (at most 40 lines, so it fits the 50 the agent returns). The API asks the storage for the object's size itself, so a run counts as good only if the file is really there.
6. **Clean up:** the API removes the container after every outcome, so no stopped container holds a database URL. A sweep repeats a removal that failed, also after a host comes back, and never removes a container whose run is still going.
7. **Nothing is lost when Deploybot restarts:** the run's task id is stored before the task is sent, a late result settles that run, and the agent is told to forget the result only once it is stored. If no result comes, the API reads the container's exit code and last lines before removing it. The program also ends itself at the time limit.

Limits per run: 96 MB of memory for a backup, 160 MB for a restore or test. A backup may take three times its last good run, at least 5 and at most 30 minutes; a restore or test 30 minutes. A run waits, and says so, when the host would be left with under 50 MB of memory.

**Schedule.** A one-minute sweep in the API starts what is due, spread by a fixed offset per database so hourly runs do not start together. If the API or host was down, one catch-up run follows; missed hours are not replayed. A run is skipped while the database's previous one is still going.

**One project cannot block another.** Each database has its own queue. A host with under 2 GB of memory, such as us1, does one run at a time; others do two backups at once. A restore or test always runs alone, also as a part of a move; the copy a move begins with is an ordinary backup. The agent has four task slots, so at least two stay free for deploys. A hung backup of a small database is ended after 5 minutes, so on us1 it delays the others by that much and no more.

The schedule code is one package with no knowledge of backups, so scheduled jobs (DD `w5ha`) can use it. That item stays separate.

## Storage and keys

**One storage per organization**, set by an organization owner or admin in the console: S3 endpoint (https), region, bucket, key id and secret (sealed like registry logins). Any S3-compatible service works.

**Projects are kept apart without a storage key for each.** No container ever holds the storage key. It gets a signed link that allows one upload to one file name, or one download, and expires after the run's time limit plus 10 minutes. A project therefore cannot list, read or delete anything else, its own older backups included.

**Encryption** uses age (`filippo.io/age`, a new dependency). Every file is encrypted to two public keys:

- **The project's key.** Deploybot makes it and stores the private half sealed. A container that makes backups gets only the public half, so it cannot read old ones. A container that restores gets the private half for that run.
- **The organization's recovery key.** Deploybot shows the private half once, when storage is set up, and does not keep it. An existing age public key can be pasted instead.

The recovery key is for the day Deploybot's own database is gone, and the project keys with it. Then a file is opened by hand with `age -d` and `pg_restore`; the steps go in `docs/database-recovery.md`. **Without the recovery key, losing Deploybot's database would make every project's backups unreadable**, so storage setup does not finish until the person has pasted the shown key back once.

File names: `<organization id>/<project id>/<database>/<UTC time>-<run id>.dump.age`.

**Deleting old copies** is done by the API from its own records, only after a good backup. It never deletes the newest three good ones of a database that is still set up. Copies taken by hand, before a restore or for a move are kept 30 days. Removing a database (with a passkey check) or its project stops the backups, and a separate sweep deletes its copies as each reaches its age limit, all of them in the end.

**Each run records which storage and which keys it used, and those are kept, sealed, until its file is deleted.** So replacing the storage or the recovery key affects new files only, and a project that moves to another organization keeps its old copies in the old storage and pauses its backups until the new organization has storage.

## Proving that a backup works

A test run downloads the newest backup, checks its SHA-256, starts a temporary Postgres inside its own container with no network listener, creates the needed extensions and empty roles, restores with stop-on-error, and compares every table's row count with the manifest. It never touches the real database. For those seconds the data is unencrypted on the host's disk, inside a container that is then removed; it is the same host that holds the database. An extension the image lacks makes the test "not possible", and the page says so; it does not count as passed.

Defect Drainer's hand-built version of this test ran on us1 within a 160 MB limit in 7 seconds.

## Restoring

`target` is the same database, or another one on a project's Databases page in the same organization.

1. An agent calls `request_restore`, or the person taps Restore on a backup. Both lead to one page, `/restore/<id>`, valid for 24 hours, open only to the person who asked.
2. The page names the backup and its age, the database to be replaced, the services that will stop, and that everything written since the backup will be lost.
3. The person types the database's name, confirms with a **passkey** and taps Restore.
4. Deploybot stops the ticked services and **holds them**: until the restore ends, starting, deploying or restarting them is refused with a message that says why.
5. One container does the rest. It downloads the whole backup, checks its SHA-256 and that it decrypts, then checks the target. Any failure stops here with nothing changed:
   - no other session is connected;
   - the user may create schemas in the database, and owns every object in the schemas to be replaced;
   - nothing outside those schemas depends on them, and replacing them deletes nothing that the backup does not hold;
   - every role named in a grant or policy exists, and every needed extension can be created by this user;
   - the target's Postgres is not older than the source's.
6. In **one transaction** it locks the tables against writes, takes a **safety backup** of exactly the schemas about to be replaced, uploads it and reads it back, then replaces those schemas, loads the backup and compares the row counts. It commits only when the whole file was loaded and the counts match. Anything else leaves the old data as it was.
7. The held services start again. The page keeps a link to restore the safety backup. In the same database, that also removes a schema which did not exist before the restore.

The write lock means that no row can slip in between the safety backup and the replacement, even from a program nobody ticked.

If the host is lost at the moment of the commit, the result is unknown. The run then says so, and the services stay stopped until a check of the database has shown which data it holds. Deploybot never repeats step 6 by itself. The check compares the schemas' object ids with the ones in the safety backup's manifest, which is stored before anything is replaced; a commit changes every one of them, and if that manifest is not there, nothing was replaced. If the database, its host, its networks or its secret is changed or removed before that check, the run ends as "not known" instead, because the check might look at another database. Its safety backup is kept 30 days like any other.

## Moving

The restore page with another database as the target, in two modes. Both need the passkey.

- **Rehearsal:** services keep running. Take a fresh backup, restore it into the target, compare, and show how long it took. Repeat as often as wanted.
- **Final:** stop and hold the ticked services, check that no session is left on the old database, take the last backup, restore, compare. Then look at the old database once more: if anything was written to it since the backup began (Postgres counts every insert, update and delete), the move counts as failed. After a failure the old services start again.

**How writes are noticed:** before the last copy, the run reads Postgres's own count of written rows per table, the position of each sequence, and the version of what the schemas hold (tables with their columns, defaults, constraints, indexes, triggers and policies, functions, types and the rest; not comments, column grants or default privileges). The last look compares them. TRUNCATE counts too; reading, VACUUM and ANALYZE do not. A write that lands between the first reading and the copy also fails the move, although the copy holds it. So does a server crash or a statistics reset that loses the counts, and anybody who is still connected at the last look. The run refuses a database with an open prepared transaction, and one where counting writes is switched off (`track_counts`). It cannot see a superuser who switches that off in their own session only. The same comparison tells whether the target is as a rehearsal left it.

**The target is never overwritten by surprise.** It must be empty in those schemas, or unchanged since this move's own rehearsal loaded it. If it holds anything, it gets a safety backup first. After a good final run that pair of databases is closed: moving the same way again needs a new empty target, because by then the new database is the live one.

If the two databases belong to different projects, the approver needs the right to show secrets (v1.81) in the source project and must be an owner or admin of the target. Reading a whole database is at least as much as reading one of its secrets. Both projects get the audit rows.

After a good final run the old services stay stopped and the old database is untouched. The page lists what is left: point the service's secret at the new database, deploy, and switch on the new database's schedule. Starting instead of deploying would bring the old container back with the old address. **Going back** is starting the old services, as long as nothing new was written. Deploybot does not switch the service itself, because each product names its settings differently.

## Alerts

In the bell, as v1.41 problems, resolved by the next success:

| Problem | Opens |
|---|---|
| No recent backup | newest good one older than 3 hours (hourly), 36 hours (daily) or 9 days (weekly). `needs_action`. Covers failed, missed and never-run backups, and an offline host. |
| Backup failed | two failures in a row, with the reason. `heads_up`. |
| Restore test failed | at once. `needs_action`. |
| No restore test has run | the weekly test is on, and for two weeks every try ended before it began, for example because the host had too little free memory. `needs_action`, of the same kind as a failed test. Ends when a test runs, whatever its result, or when tests are switched off. |
| Storage refused | the storage key or bucket is rejected. `needs_action`, one per organization. |

These come from Deploybot itself, so they are silent while Deploybot is down.

## API

Step 1 is v1.91, step 2 is v1.92, step 3 is v1.93. "Admin" is a project owner or admin (`CapMembers`).

| Step | Route | Who | From an agent (delegated) |
|---|---|---|---|
| 1 | `GET`, `PUT`, `DELETE /v1/orgs/{id}/backup-storage` (never returns the secret) | org owner or admin; `PUT` and `DELETE` need a passkey check | read only |
| 1 | `POST /v1/orgs/{id}/backup-storage/recovery-key` (makes a key, returns it once) | same, passkey | refused |
| 1 | `GET /v1/projects/{id}/databases`, `GET …/{name}`, `GET …/{name}/runs` | any member | allowed |
| 1 | `PUT`, `DELETE /v1/projects/{id}/databases/{name}` | admin; `DELETE`, and a `PUT` that shortens `keep`, need a passkey check | refused; through a request below |
| 1 | `POST …/{name}/backup` | admin | allowed: it changes no data; at most 6 an hour |
| 1 | `POST /v1/projects/{id}/database-requests`; `GET /v1/database-requests/{id}` | admin | allowed: a proposal and its state |
| 1 | `GET …/{id}/page`; `POST …/{id}/approve`, `…/decline` | the requester, still admin | refused |
| 2 | `POST …/{name}/test` | admin | allowed, same limit |
| 2 | database requests of kind `restore`; approve needs a passkey check | admin of source and target (another project's source: as in "Moving") | proposal only |
| 3 | kind `move`, with `mode` `rehearsal` or `final`; approve needs a passkey check | same | proposal only |

**MCP tools:** `list_databases` (settings, last runs, tests), `run_database_backup`, `request_database_setup` in step 1; `run_restore_test`, `request_restore` in step 2; `request_database_move` in step 3; `get_database_request` for all three. None returns a URL, key or signed link.

**Audit:** storage set, changed, removed; recovery key made; database added, changed, removed; each run started by a person; each request made, approved, declined; each restore and move with its outcome. Names only.

**Readiness:** the Databases page and `list_databases` say what is missing on a host: `deploy` access, the image in `runner.toml` `images`, host networking for the project, or an agent that is too old.

## Database

- **0055** (step 1): `app.backup_storage` (one current per organization, older ones kept while files use them; sealed secret, recovery public key), `app.project_databases` (settings, sealed project key, next run), `app.database_runs` (kind `backup`, `test` or `restore`; trigger; state and step; size, SHA-256, object name, counts, reason, log tail, task id; one running per database by unique index), `app.database_requests` (as `app.env_copy_requests`), and `app.instance` (one row that marks Deploybot's own database). `app.problems` accepts the kinds `backup_stale`, `backup_failed` and `backup_storage`; this changes an older table, so the down file and the test helpers that forget migrations follow.
- **0056** (step 2): the restore columns on `app.database_runs` (held services, safety backup), the test result, and problem kind `restore_test`.
- **0057** (step 3; added after rev 2, see the pull request): `app.database_moves` (the two databases, mode, state, reason and its three runs, and what the target held after a load), run kind `check` (the last look at the old database) and request kind `move`.
- Explicit `deploybot_api` grants, a test as that role, memstore parity, and the down files. A run's log tail is kept 90 days; the rows of existing backups stay as long as the file does.

## Security

| Threat | Answer |
|---|---|
| A misled agent restores over live data | It can only propose. The page, the typed name and the passkey are the person's, and a safety backup is taken first. |
| One project reads another's backups | One-file signed links and a separate key per project; the API checks the project on every run. |
| The storage is breached | Files and manifests are encrypted; the storage holds no key. |
| The storage key leaks from the API | It can read the encrypted files of the backup bucket and delete them, and reaches no other bucket. See D1 (rev 3): deleted files stay 7 days, and the login cannot change that setting. Whether it can remove an older version for good is check 3 there. |
| A file is swapped in storage | The SHA-256 kept in Deploybot's database is checked before any restore or test. |
| Deploybot is breached | It holds the database URLs already (it deploys with them). This adds the storage key and the project keys, both sealed. |
| Secrets in logs | URL, its password, links and private key travel as secret task values, which the agent redacts. The program never prints a Postgres message, because one can quote a password or a row: it prints a fixed phrase and the error code. |
| Secrets left on the host | A container's settings hold the URL until the container is removed, as for every deployed service today. These are removed after each run. |
| Someone restores Deploybot's own database elsewhere to read every organization's data | A database that holds Deploybot's `app.instance` table is refused as the source or target of any restore or move. The API also refuses the database it runs on by its address, before any service is stopped: otherwise it could stop itself. |
| A stolen session thins out the backups | Shortening `keep`, removing a database and changing the storage need a passkey. So does deleting the project or its organization since api-v1 v1.96 (`docs/spec-delete-passkey.md`), except for someone who has no passkey (v1.122, `docs/spec-delete-without-passkey.md`): a stolen session of theirs could add one anyway. |
| The endpoint is used to reach inside the network | https and public addresses only, checked at connect. A home NAS needs its own decision later. |

A project admin can already deploy a container that reads the project's database, so a backup widens no one's reach.

## Tried while writing this (Postgres 18, scratch server)

- With the write lock held, another user's insert was refused while the safety dump ran. A load cut off halfway changed nothing, although `psql` still exited 0, so the program must judge by its own commit and never by that exit code.
- A dump streams through `pg_restore` for a full read without a temporary file, and `pg_dump` accepts a snapshot opened by another session.
- **Dropping and reloading the `public` schema removes its extensions, and a schema-level dump does not contain them.** So the restore creates them again inside the same transaction. Skill Forge's own backup covers `public`, so its restore would meet this.
- A failed replace left all rows in place. After a good one the app user's grants were back.
- A database owner sees that other users are connected, so the "no other session" check works without a superuser.

Supabase documents that its S3 endpoint accepts signed links ([S3 compatibility](https://supabase.com/docs/guides/storage/s3/compatibility)). This has not been tried against a real bucket yet; the checks are under D1 (rev 3).

## Contract diff

- **Before:** no database, backup, schedule or restore in api-v1. Each project builds its own from catalog entries.
- **After:** the routes, tools, problem kinds and audit actions above; entry names starting `deploybot-backup-` are refused for new entries; kind `database` in `GET /v1/me/requests`.
- **Unchanged:** every existing route, the task the agent receives, agent-protocol, `runner.toml` keys.

## Steps

Each step is a release of its own and useful alone.

1. **Backups** (v1.91, 0055): storage, databases, schedule, encryption, alerts, page, tools, and the image with its workflow, which is its own reviewed pull request.
2. **Restore and tests** (v1.92, 0056).
3. **Move** (v1.93, 0057).

**Switching products over**, each on Joe's yes: Skill Forge, then Defect Drainer, then Deploybot, then Tutored Ops. A product's own backup containers stop only after the shared service has a week of good backups and a passed restore test (step 2). us1's `runner.toml` may need the new image allowed once, as root; the page says so if it does.

**Deploybot's own database** gets backups of its `app` schema and restore tests. It needs a read-only database user, made once by Ops. Restoring it never goes through Deploybot, to any target: the service would be replacing the database it runs on, and a copy elsewhere would expose every organization. That is the by-hand page `docs/database-recovery.md`. Metrics history is not backed up, as today. The old daily dump on us1 stays until one by-hand restore has been rehearsed.

**Rollback:** set schedules to off, or roll the API back and run the down migrations. Files already stored stay readable with the recovery key. Products keep their own containers until the switch, so there is always one working backup.

## Acceptance

1. An hourly database gets 24 good runs in a day on us1, each run's container is gone afterwards, and nothing of the service runs between them.
2. us1 keeps at least 100 MB of memory available during a backup and 50 MB during a restore test, and every product stays healthy.
3. With one project's database unreachable and another's backup hung, a third project's backup on us1 starts within 10 minutes of its time, and a deploy there still starts.
4. Captured logs, API answers, audit rows and host files contain no URL, key, link or row data once a run is over (a marker value is searched for).
5. A signed link for one file cannot read, list or replace another.
6. A stored file opens on a clean machine with only the recovery key and restores with equal row counts.
7. Stopping the schedule raises "No recent backup" in time; the next success clears it.
8. A restore interrupted at each step ends with either the old or the new data, never a mix, and says which. An API restart at each step does the same.
9. A schema with extensions, row-level security, grants and a dependent view elsewhere is restored, or refused with the reason.
10. A move from Postgres 17 to 18 between two hosts ends with equal counts; a failure at each step brings the old services back; a deploy of a held service is refused; a write to the old database during the final copy fails the move; a second final move into the live database is refused.
11. Migrations run up, down and up; new store code runs as `deploybot_api`; the pages work at phone width in three languages.

## Alternatives considered

- **A backup container per project, or one shared one that stays running:** memory on small hosts, and a shared one would hold every project's database URL at once.
- **Building backup into the host agent:** nothing per run to pull, but a new root-side feature and an agent release on every host for something a job already does.
- **Backups made from the API instead of the host:** Postgres on us1 and in project containers is not reachable from outside, and should not be.
- **pgBackRest or WAL archiving:** allows restore to any second, but works on a whole Postgres server, not one project's database, and needs root on it. Worth another look if losing up to an hour of data becomes too much.
- **Catalog entries that the project edits:** what exists today; every project repeats and maintains it.

## Decisions for Joe

**Decided (Joe, 2026-12-25, decision card "Approve as written"): D1 to D5 as recommended below.** Added the same day, after the review of PR 234 (Joe, 2026-12-25, decision card "Yes, ask for the passkey"): removing a database from backups needs the passkey check that shortening `keep` needs.

- **D1. Where do backups go?** Recommended: **a new AWS S3 bucket in Sydney**, with deleted files kept 30 days and a key that can use only that bucket. Supabase works too and is already paid for, but its S3 keys [open every bucket in the project](https://supabase.com/docs/guides/storage/s3/authentication), so a leak would also expose Defect Drainer's and Tutored's files. Either is only a setting; the code is the same.
  - **Rev 3 (2026-12-29; the login waits for Joe): Supabase Storage, in the current project, instead of AWS S3.** Joe, 2026-12-29: "I already have a pro plan in Supabase, so we can use its storage for the backup", behind Deploybot's backup service, never used by a product directly. See "Storage on Supabase" below.
- **D2. Where will you keep the recovery key?** Recommended: **a password manager, plus one printed copy**. It is the only way in if Deploybot's database is lost.
- **D3. Restoring over live data:** recommended: **only a project owner or admin, with a passkey and the typed name**, never an agent alone. Moves need the passkey too.
- **D4. Default schedule:** recommended: **hourly, keeping 2 days of hourly and 31 days of daily copies**, which is what Defect Drainer does today.
- **D5. Move:** recommended: **include it as step 3**. Dropping it leaves steps 1 and 2 as they are.

## Storage on Supabase (rev 3, replaces the AWS bucket of D1)

**Decided (Joe, 2026-12-29):** backups go to the Supabase project Joe already pays for, not to a project of their own (decision card: "No, use the current project"), and products use only Deploybot's backup service ("we'll hide this vendor behind the service"). **The rest of this section is proposed and waits for Joe.**

### Why the storage form of today is not enough

- Supabase's S3 key [opens every bucket in its project](https://supabase.com/docs/guides/storage/s3/authentication) and skips the access rules. Here that means the files of Tutored, Briefed, Skill Forge and Defect Drainer.
- S3 also takes the token of a limited login, but then **the token is part of every signed link**. The host would hold a login for the whole backup bucket for up to an hour, instead of a link for one file. That breaks "one project cannot read another's backups", so it is not used.

### What we do instead

**A login of its own**, made the way Tutored, Briefed and Skill Forge already do in this project (Product Kit README, "Files in Supabase Storage"): a database role `deploybot_backups` whose access rules name one new private bucket, `database-backups`, and one account that has this role. It can add, read and delete files there. It cannot see another bucket, and cannot change the bucket's settings. The token of any account in this project is also accepted by the project's data API, so check 2 covers that too: the role gets no rights on any product's tables or functions (read 2026-12-29: the existing storage roles can open only the schemas `public` and `storage`). No existing access rule in the project covers the new bucket (read 2026-12-29).

**Deploybot signs in itself** with that account and asks Supabase for a link to one file, over Supabase's own API. The host still gets links only, as today:

| | S3 (stays available) | Supabase |
|---|---|---|
| Upload link | one file, the run's limit plus 10 minutes | one file, always 2 hours; refused once the file is there |
| Download link | one file, the run's limit plus 10 minutes | the same |

A run lasts at most 30 minutes, so 2 hours are enough. The clean-up of a failed run's files waits until its upload link has ended, so it waits 2 hours for Supabase. If an upload's answer is lost and the program sends the file again, the storage refuses the second one and the run counts as failed; the next one is made as usual. That refusal never raises "The backup storage refused Deploybot".

**A restore and a move read their safety backup back** before they replace anything. Today the read links are signed before the file exists. The kit's `SignDownload` answers "not found" for a missing file, so on Supabase the program asks the API for these two links after its upload, over the link that SQL runs already use to reach the API (`BACKUP_API_LINK`, with a token that ends with the run). The answer holds links for that run's own two files and nothing else. This needs a new backup image.

**"Not found" is not proof.** Supabase gives the same answer for a file that is gone and for one that the login may not see, and says "done" when it deleted nothing. So Deploybot keeps one small marker file in the bucket. It records a copy as deleted, or takes a safety backup as never made, only when the login could read the marker right before; otherwise the result is "not known" and it asks again later.

**One sign-in for each stored storage row**, kept in memory with its token and never shared between organizations or between an old and a new password. Without this, each link would sign in again and could hit Supabase's sign-in limit.

**A changed password** is saved for all rows of the same project address, bucket and account, old ones too. Otherwise files made before the change could be neither restored nor deleted. A refusal by an older storage raises the storage problem in the bell too, which it does not do today.

**What an error means:** a refused sign-in, a wrong role, a missing bucket or a missing right raises the storage problem. No answer, or an answer of 5xx or "too many requests", is tried again. A file over the size limit ends the run with its own reason.

**The bucket:** private; versioning on; a lifecycle rule that removes a deleted file after 7 days (Joe, 2026-12-29). Supabase applies it about once a day, so allow 8. Its own size limit is 5 GB. The project's limit has to be at least that, and it also applies to every bucket without a limit of its own; on 2026-12-29 that is every bucket but one. So those buckets first get the project's present limit as their own.

**How long deleted data can stay:** a copy lives for its `keep` time plus those 8 days. Deploybot's own database keeps daily copies for 14 days (22 in all), inside the 30 days the Privacy Policy promises. Copies made by hand are kept 30 days whatever the setting (DD `zqi1`), so none is made of that database until this is fixed.

### Contract diff (api-v1 v1.141, migration 0085)

- `PUT /v1/orgs/{id}/backup-storage`: new optional `kind`, `s3` (default, all fields as today) or `supabase` with `url`, `publishable_key`, `email`, `password`, `role`, `bucket` and `recovery_key`. `url` must be `https://<project>.supabase.co` exactly, so it cannot point at an internal address. Before anything is stored, Deploybot signs in, checks that the token is for `role`, and writes, reads and deletes a small file. A service key, and the roles Supabase itself makes (`anon`, `authenticated`, `service_role` and the like), are refused.
- `GET` of the same route: adds `kind`; for `supabase` also `url`, `publishable_key`, `email` and `role`. The password is sealed and never returned, like the S3 secret today. Both writes keep the passkey check and stay refused to agents.
- **0085:** `app.backup_storage` gets `kind` (default `s3`), `account_email` and `account_role`; the publishable key and sealed password use the existing columns, and the API's role may update the sealed password. The project address is stored in a form that an older API refuses to use as an S3 address, so an API rolled back to an older release fails instead of recording files as deleted. The down migration refuses while a `supabase` row exists.
- **A route for the backup program only**, as for SQL runs: the read links of its own safety backup. Not for people or agents.
- **Unchanged:** every other route and MCP tool, the agent, agent-protocol and the encryption. Existing S3 storages keep working.
- **Console:** the storage form gets a choice between Supabase and another S3 storage, in three languages.
- **Product Kit first:** `server/storage` has the sign-in since v0.79.0, but no signed upload link (kit item `pj64`) no size check of a stored file, and no delete that says which files it removed. Both are built there and adopted from a release; nothing of it is written here.

### What stays weaker than the AWS plan

- [Versioning](https://supabase.com/docs/guides/storage/buckets/object-versioning) and [lifecycle rules](https://supabase.com/docs/guides/storage/buckets/lifecycle-policies) are in public alpha.
- The same vendor account holds the backups and other products' live files, so losing the account loses both.
- Whoever has the login's password can change it and lock Deploybot out until Joe sets a new one in Supabase.

### Checks, in this order

Before any code here, against Supabase's own storage server in a container:

1. An upload link and a download link work with the way the backup program sends and reads files, and neither opens another file.
2. The login cannot list, read, write or delete in another bucket, or change a bucket's settings. With its token, the data API gives it no product's table and no product's function.
3. A deleted file can be brought back, and the login cannot remove an older version for good. The delete rule names only current versions for this. **If the login still can, Joe decides again before the code is written.**

On the real bucket, before any product relies on it:

4. Checks 1 to 3 again, a file near 5 GB, and a deleted file that is gone after 8 days.
5. A backup and a restore test of an unimportant database pass.

The daily copy on us1 stays until a restore from the new place has been rehearsed by hand, as before.

**Rollback:** set an S3 storage again; files in Supabase stay readable until their time is up. An older API release cannot read them, so roll back only for a short time. Migration 0085 only adds columns and one grant.

### Review

An independent security reading of this section (2026-12-29) had 8 findings, two of them high: the read-back links of a restore, and "not found" taken as proof. All are answered above; what depends on Supabase's behaviour is in the checks.

### Not part of this change

The 6 files from 2026-11-23 in the bucket `deploybot-backups` of this project. They are full copies older than 30 days; Joe decides whether they are deleted.
