# The database backup as a Deploybot job

Status: **rev 1, draft for Joe's approval. No code until approved.** Tier 3:
it changes what production backups are and how they run, adds a
container image to the release, and (phase 2) adds an api-v1 contract
version and a migration.

Claims (phase 2 only): **api-v1 v1.64** and **migration 0042**. The newest
merged numbers are v1.63 (#46) and 0040; open PR #37 claims v1.61 and 0041.
Phase 1 has no contract or migration change.

Joe's direction (project thread "Run database backups as a Deploybot job",
2026-11-26): make Deploybot's own database backup a Deploybot catalog job, as
the migrate job is, so he can start a backup and see its result and history
from his phone (the computerless plan, `plans/plan-computerless.md` in the
project files).

Builds on two approved specs in the umbrella workspace:
`docs/spec-db-backup.md` rev 2 with amendment A1 (encrypted off-host copies
in Supabase Storage, daily kept 8 days, weekly kept 29 days, pi4 pull,
monthly restore drill) and `docs/spec-backup-without-metrics.md` (slim
dump: every definition, no metrics rows). This spec keeps their storage,
encryption, retention and restore. It replaces only *what runs the dump*
and adds the pre-release copy and scheduling.

## 1. Today (checked 2026-11-30)

- **The running backup** is the old systemd unit `deploybot-backup.service`
  plus `deploybot-backup.timer` on us1: daily at 03:30 UTC (up to 15 minutes
  random delay), a slim `pg_dump -Fc` as `postgres`, newest 3 kept in
  `/var/backups/deploybot/`. **Plaintext, on us1 only.** Losing us1 loses
  them.
- **Before a release** Ops runs a slim way-back dump on us1 (script
  `us1/94`), named `pre-v0.2.NN-<ts>.dump` and never rotated.
- **The encrypted off-host backup** (A1) is installed on us1 but not
  enabled: script `/usr/local/sbin/deploybot-backup`, units
  `deploybot-backup@.service`, `-hourly.timer`, `-nightly.timer`. Its first
  manual runs on 2026-11-23 uploaded encrypted objects. The timers wait for
  the **decrypt proof**: Joe decrypts one uploaded object with his private
  age key, which proves the public recipient on us1 matches it. That script
  still takes the full dump (it predates the slim amendment).
- **Deploybot jobs:** an image entry with `kind:"job"` runs once to exit
  when someone with the `deploy` grant deploys it (console, or MCP
  `deploy_entry` then `confirm`). The deploy history keeps the outcome,
  exit code, reason and a redacted 50-line log tail (api-v1 v1.47). The
  `migrate` entry in project `deploybot` is the model: image
  `ghcr.io/more-than-code/deploybot-server@sha256:…`, `network:"host"`,
  no volumes, no env, `memory_mb` 128, `timeout_sec` 600; its database
  login comes from a host env file pinned in us1's `runner.toml`
  (`host_env_files`, `host_env_images`, `host_env_command`).
- **Run pins** (agent-protocol v1.26): an entry with a host env file must
  have empty `volumes`, `files`, `env`, `secret_env`, `env_sets`,
  `entrypoint` and `user`, and its `command` must equal the pin. **So a job
  that gets the database password from the host cannot mount a host
  directory.** This drives §3.4.
- **Scheduling:** Deploybot has none. Nothing in the API starts a job on a
  timer; only people (console or MCP) do.

## 2. Goal

1. A backup is a Deploybot job on us1. Joe (or a cloud session on his yes)
   starts one from the console or MCP, and the result (succeeded or why it
   failed, object name, size) is in the entry's deploy history.
2. The daily backup runs as that same job on a schedule, so the daily
   history is in Deploybot too (phase 2).
3. Every copy is encrypted and off-host (the A1 bucket), so losing us1
   loses no backup.
4. A release starts with a backup run, and its copy is kept apart from the
   daily rotation.
5. Nothing new needs Joe's Mac (computerless plan), except the restore,
   which needs the private key (§3.10, D3).

## 3. Design

### 3.1 The image `ghcr.io/more-than-code/deploybot-backup`

- `build/docker/backup.Dockerfile`: `debian:bookworm-slim` pinned by
  digest; `postgresql-client-18` from the PostgreSQL apt repository (the
  server is PostgreSQL 18; `pg_dump` must not be older than the server),
  `age` and `rclone` from Debian, with exact versions pinned; one POSIX
  script `/usr/local/bin/deploybot-backup-job`; `USER 10001:10001`; no
  HEALTHCHECK (it is a job).
- The script is a cut-down port of the reviewed
  `tasks/ops/backup/deploybot-backup.sh` (umbrella): the steps of §3.4, its
  checks and error texts, without systemd, the local lock or the local
  directories. It lives in this repository as `scripts/backup-job.sh`, with
  stub tests run by `go test` (the pattern of `scripts/check_images_test.go`).
- The release workflow builds and pushes it next to the server and console
  images, with the same checks (reproducible build twice, non-root user,
  pushed digest equals built digest). That is a change to
  `.github/workflows/release.yml`, so it is its own reviewed PR (Tier 3).

### 3.2 Two catalog entries in project `deploybot`

| Entry | Command (pinned) | Prefix | Who starts it |
|---|---|---|---|
| `backup` | `["daily"]` | `daily/`, plus `weekly/` | the schedule (phase 2), or a person |
| `backup-release` | `["release"]` | `release/` | the release path (§3.8), or a person |

Both: `kind:"job"`, image by digest, `network:"host"` (Postgres listens on
127.0.0.1, as for `migrate`), no volumes, env, files or user (the run pins
demand it), `memory_mb` 256, `timeout_sec` 1800, logging 10 MB × 3.

There are two entries, not one entry with an argument, because the command
is pinned per entry in `runner.toml`: a person cannot change what a run does
by editing the entry, only by editing the host's `runner.toml` as root.

### 3.3 Credentials (from a host env file, never printed)

`/etc/deploybot/backup-job.env` on us1, `root:root` `0600`, written by Joe
in his own terminal (as `backup.env` was; values never in chat):

```
PGHOST=127.0.0.1
PGPORT=5432
PGDATABASE=deploybot
PGUSER=deploybot_backup
PGPASSWORD=…
AGE_RECIPIENT=age1…
RCLONE_CONFIG_SUPABASE_TYPE=s3
RCLONE_CONFIG_SUPABASE_PROVIDER=Other
RCLONE_CONFIG_SUPABASE_ACCESS_KEY_ID=…
RCLONE_CONFIG_SUPABASE_SECRET_ACCESS_KEY=…
RCLONE_CONFIG_SUPABASE_ENDPOINT=https://<ref>.supabase.co/storage/v1/s3
RCLONE_CONFIG_SUPABASE_REGION=ap-southeast-2
RCLONE_CONFIG_SUPABASE_FORCE_PATH_STYLE=true
RCLONE_CONFIG_SUPABASE_NO_CHECK_BUCKET=true
BACKUP_BUCKET=deploybot-backups
```

The S3 key and recipient are the ones already in `/etc/deploybot/backup.env`.

`runner.toml` on us1 gains, for each of the two entries, a `host_env_files`
line (both may name the same file; if `policy check` refuses a shared path,
two files with the same content), a `host_env_images` line with the exact
repository `ghcr.io/more-than-code/deploybot-backup`, and a
`host_env_command` line (`daily` or `release`). What protects the values
(agent-protocol v1.19, v1.26): the agent reads the file at run time and
puts the values only into the container create body; an entry whose image,
command, env, volumes or user differ from the pins is refused before the
file is read; log lines are redacted with the file's values. The script
never prints an env value, the rclone config or a URL with a host name
(A1's L1 rule).

**A new read-only database role `deploybot_backup`** (D1): `LOGIN`, member
of `pg_read_all_data`, `CONNECT` on `deploybot` only, a `pg_hba.conf` line
for `127.0.0.1/32` with `scram-sha-256`. Today's unit dumps as `postgres`
(superuser), which a container must not get; `deploybot_owner` can write
and drop. A dump only reads. Creating the role is an Ops step with Joe
(sessions never create roles). Acceptance item 2 proves a slim dump of a
TimescaleDB database works as this role.

### 3.4 What one run does

All work happens inside the container's own filesystem (`/tmp`, the
writable layer), which is deleted with the container. **Nothing is written
on us1.** A run:

1. **Guard:** refuses when a hypertable exists outside schema `metrics`
   (`spec-backup-without-metrics.md` §3.3), or when free space in `/tmp`
   is under 3 × the newest remote object of its prefix.
2. **Dump:** `pg_dump -Fc --lock-wait-timeout=60s
   --exclude-table-data='_timescaledb_internal._hyper_*'
   --exclude-table-data='metrics.*'` to `/tmp/deploybot-<mode>-<UTC ts>.dump`
   (`mode` is `daily` or `release`). Today about 1.2 MB.
3. **Check:** `pg_restore -l` lists it; its size is at least 50% of the
   newest object in the same remote prefix (the previous run's size is read
   from the bucket, since the container keeps no state). The first run in a
   prefix is exempt. A `.counts.txt` sidecar holds the row counts of the
   main `app` tables (numbers only, best effort, as A1).
4. **Encrypt:** `age -r "$AGE_RECIPIENT"` to `….dump.age`; the plaintext is
   deleted at once.
5. **Upload and verify:** `rclone copyto` to `<prefix>/<name>.dump.age`
   and the sidecar; the remote size must equal the local size. A `daily`
   run also copies the object to `weekly/` when the current ISO week has
   none there.
6. **Prune** (§3.9).
7. **Report:** one last stdout line, for the deploy history's log tail:
   `backup ok mode=daily object=daily/deploybot-daily-20261201T033012Z.dump.age bytes=1234567 weekly=no pruned=1`.
   On failure, `backup FAILED step=<step>: <short reason>` and exit 1. The
   reason never holds a value, URL or host name.

A failure before step 5 uploads nothing and prunes nothing. A run is
`failed` in Deploybot when the script exits non-zero, and `timeout` past
`timeout_sec`; both carry the reason and log tail (v1.47).

### 3.5 Where the copies go, and how this joins A1

The same private bucket `deploybot-backups` in Supabase Storage
(ap-southeast-2), the same age recipient, the same object names as A1
(`deploybot-<mode>-<ts>.dump.age` plus `.counts.txt`), so pi4's weekly
pull and `drill.md` work unchanged.

- **The installed but never enabled A1 pieces on us1** (the script, the
  `@` units and the hourly and nightly timers) are **not enabled**; this
  job replaces them. Ops uninstalls them (`install.sh us1 --uninstall`) once
  the job's first scheduled week is clean.
- **The decrypt proof stays as a gate**, now on the job: before the schedule
  is switched on, Joe decrypts the job's first `daily/` object
  (`age -d -i <key> <object> | head -c 5` prints `PGDMP`). It proves the
  job's recipient matches his key. One proof serves both, because the
  recipient is the same.
- **The old plaintext timer** keeps running until the first restore drill
  from a job-made object passes (A1's existing rule). Then, on Joe's yes,
  it is disabled and its dumps deleted.

### 3.6 Scheduling (phase 2: api-v1 v1.64, migration 0042)

Deploybot cannot run a job on a schedule today. Two ways to run the daily
backup:

- **Phase 1 (no contract change):** the old systemd timer stays the daily
  path, as today. The job is for on-demand and pre-release runs.
- **Phase 2 (recommended, D2): the API runs scheduled jobs.**

Phase 2, briefly (the full contract text goes in the umbrella api-v1 at
implementation):

1. **Object** `JobSchedule {"entry","host_id","daily_at":"HH:MM","enabled":bool,
   "owner":"<user uuid>","next_run_at","last_run":{"deploy_id","outcome","at"}|null,
   "updated_at","updated_by"}`. One schedule per entry and host. `daily_at`
   is UTC, minute resolution. Only `kind:"job"` image entries.
2. **Routes:** `GET /v1/projects/{id}/catalog/{name}/schedules`;
   `PUT …/schedules/{host_id}` (`{"daily_at","enabled"}`);
   `DELETE …/schedules/{host_id}`. Writing needs the `deploy` grant on the
   entry. Console and MCP may read; writes are **console only**
   (`api_delegated` → `forbidden`), like alert settings: a schedule runs
   unattended with the owner's authority, so a person sets it.
3. **Runs:** an API sweep each minute starts due runs through the same path
   as a person's job run, with `by` = the schedule's `owner` and a new
   `via` value `"schedule"`. Before each run it rechecks that the owner
   still has `deploy` on the entry; if not, the schedule turns itself off
   and raises a problem. A schedule is due once per day; if the API was
   down at `daily_at`, it runs once when it comes back within 6 hours, else
   skips that day.
4. **Skips:** when another image operation (deploy, run, rollback, remove)
   in the same project is in flight on that host, the run waits and retries
   each minute for up to 30 minutes, then records a skipped day. A host
   that is offline records `failed` with reason `host offline` (no task
   is sent).
5. **A problem in the bell**, kind `job_schedule`: a scheduled run failed,
   or the newest succeeded scheduled run is more than 36 hours old. Joe
   sees it on his phone. It resolves on the next success.
6. **Migration 0042** creates `app.job_schedules` (entry, host, daily_at,
   enabled, owner, last-run columns) with grants for `deploybot_api`
   (SELECT, INSERT, UPDATE, DELETE; the sweep's `FOR UPDATE SKIP LOCKED`
   needs UPDATE), and is added to the down-and-forget test helpers if it
   touches an older table.
7. **Console:** a "Schedule" row on a job entry's page (time, on/off, next
   run, last run). **MCP:** `list_catalog` and `get_catalog_entry` show the
   schedule (read only). No agent or agent-protocol change: a scheduled
   run is an ordinary job-run task.

Once phase 2 is live and the decrypt proof done: the schedule for `backup`
on us1 is set to 03:30 UTC (today's time), and the old timer stays only as
the plaintext safety net until the drill (§3.5).

### 3.7 The backup guard

Today's guard (Ops handoff §4): steps that restart Postgres, deploy or
dump wait while a `deploybot-backup*.service` runs or an enabled backup
timer is within 20 minutes. With the job:

- **Deploys and job runs** in project `deploybot` never overlap a
  scheduled backup: the scheduled run waits for in-flight operations
  (§3.6 item 4), and the release path runs `backup-release` first and
  deploys only after it finishes (§3.8). Ordinary releases need no clock
  window any more.
- **Host steps outside Deploybot** (a Postgres restart, Ops' own dumps)
  read the guard from Deploybot instead of systemd: no `backup` or
  `backup-release` run in flight (deploy history), and `next_run_at` of
  the backup schedule more than 20 minutes away. Until the old timer is
  retired, the systemd check stays too.
- `pg_dump --lock-wait-timeout=60s` makes a dump fail rather than wait
  behind a migration's lock.

### 3.8 Pre-release backup in the release path

Server release path (Ops handoff §3), new step before migrate:

> 4a. **Cloud:** run `backup-release` on us1 via MCP (`deploy_entry`, then
> `confirm` on Joe's yes for the release). It must end `succeeded`; the
> object name from its log tail goes into the release thread. Then
> migrate, api, mcp, console as today.

The `release/` copy is the way back for that release. Until the first
restore drill passes, Ops also keeps taking the local slim dump
(`us1/94`), because rolling back from it needs no decrypt. After the drill,
`us1/94` is retired (D4). `docs/spec-release-image-checks.md` and the Ops
release runbook get the step.

### 3.9 Retention

| Prefix | Kept | Floor (never pruned below) |
|---|---|---|
| `daily/` | 8 days | newest 3 |
| `weekly/` | 29 days | newest 2 |
| `release/` | newest 6 (by count, not age) | newest 3 |

Pruning matches only A1's names, deletes at most 24 objects per run,
refuses when the container's clock is earlier than the newest object
(clock skew), and happens only after a successful upload. A `daily` run
prunes `daily/` and `weekly/`; a `release` run prunes `release/`. pi4 keeps
its own 8 weekly copies, which us1's key cannot delete.

### 3.10 Restore

Restore is **not** a job: it is destructive and needs the private key,
which must never reach a host or Deploybot. It stays as approved:

- **Drill**, monthly on pi4 with Joe's yes, streamed decrypt into
  `pg_restore` (`drill.md`); the first drill uses a job-made `daily/`
  object.
- **A real restore** on us1 (or a new host): download, decrypt, then
  `timescaledb_pre_restore()`, `pg_restore`, `timescaledb_post_restore()`
  (script 07's pattern); metrics start empty by design. The sealing key
  (`/etc/deploybot/bot-secrets.key`, or its KMS form from PR #37) is
  needed to read sealed secrets.

**The private age key and the computerless plan (D3).** The key exists
only where Joe put it on 2026-11-23, likely his Mac only (he has no
password manager yet). Recommended: put a copy in the password manager when
he picks one, as A1 §4 already requires. A later option is to replace age
with an AWS KMS envelope (the pattern of PR #37), so a restore needs AWS
access instead of a key file. That is out of scope here.

### 3.11 Permissions

- **Run** `backup` or `backup-release`: the entry's `deploy` grant. New
  image entries give it to project owners and admins (today: Joe). An MCP
  run needs the person's confirm, as for every deploy.
- **See history and log tail:** any catalog grant (`deploy_history`);
  log tail needs `logs` or `deploy`.
- **Edit the entries:** owners and admins. They cannot redirect a backup:
  image repository, command and the empty volumes and env are pinned on
  the host, and the credentials never leave the host env file.
- **Schedules** (phase 2): set in the console by someone with `deploy`;
  read anywhere.
- **The S3 key** can delete backups (A1 §8 answer 5, accepted); pi4's
  pulled copies are the protection.

## 4. Contract diff

- **Phase 1:** none. api-v1, agent-protocol and the agent are unchanged.
  New: an image in the release, two catalog entries, `runner.toml` lines
  and an env file on us1 (host configuration), a database role.
- **Phase 2, api-v1 v1.64:** before: no schedule; job runs start only from
  a person. After: `JobSchedule` object and three routes (§3.6 item 2);
  `ImageDeploy.via` gains `"schedule"`; problem kind `job_schedule`;
  `CatalogEntry` in list and get gains `schedules` (read only). Additive;
  older clients ignore the new fields.
- **Migration 0042:** new table `app.job_schedules`; no change to existing
  tables.

## 5. Changes by repository

- **bot-control-plane, phase 1:** `build/docker/backup.Dockerfile`,
  `scripts/backup-job.sh` and its stub tests, `docs/containers.md`. Then a
  separate Tier 3 PR for `.github/workflows/release.yml` (build, check and
  push the image).
- **bot-control-plane, phase 2:** migration 0042, store and memstore, API
  routes and sweep, problem kind, console schedule row, MCP read fields,
  `docs/contract-status.md`, api-v1 text for Main Dev's umbrella copy.
- **bot-agent:** none.
- **Ops with Joe (each on his yes):** create `deploybot_backup` and its
  `pg_hba` line; Joe writes `/etc/deploybot/backup-job.env`; the
  `runner.toml` lines (a `policy check` first); later, uninstall the unused
  A1 units, then retire the old timer and `us1/94` after the drill.
- **Cloud on Joe's yes:** create the two catalog entries via MCP, first
  runs, the release runbook step.

## 6. Acceptance criteria

1. The image builds twice to the same digest, runs as uid 10001, and
   `pg_dump --version` reports 18.
2. On the test database (PostgreSQL 18 + TimescaleDB, with hypertables and
   chunks), the script as role `deploybot_backup` (only
   `pg_read_all_data`) writes a slim dump: `pg_restore -l` shows every
   `app` table's data and no data for `metrics.*` or `_hyper_*`. A restore
   of it into a scratch database (pre/post restore) has equal `app` row
   counts.
3. Stub tests: ok daily (with and without a weekly copy), ok release; a
   failed check, a failed dump and a too-small dump upload and prune
   nothing; a size mismatch after upload fails; pruning keeps the floors,
   the 24-object cap and the clock-skew refusal; the hypertable guard
   fires; no env value, URL or host name appears in any output.
4. On us1, a manual `backup` run ends `succeeded` in the deploy history
   with the `backup ok` line in the log tail; the object and sidecar are
   in `daily/` with equal sizes; `/health` stays 200 and available memory
   stays above 150 MiB during the run; nothing new is left on us1's disk.
5. A `backup` entry edited to another command, image repository or a
   volume is refused by the host (`host_env_run` or `host_env_image`)
   without reading the file.
6. The decrypt proof passes on the job's first `daily/` object.
7. A `backup-release` run writes to `release/`, and a seventh run prunes
   the oldest.
8. Phase 2: a schedule set in the console runs the job at `daily_at` with
   `via:"schedule"`; it waits while a deploy in the project is in flight;
   a failure raises the `job_schedule` problem, and the next success
   resolves it; a schedule owner who loses `deploy` turns it off; MCP can
   read but not write schedules. The new store code runs as
   `deploybot_api` in a test.
9. The first restore drill on pi4 from a job-made object passes (A1
   acceptance 6).

## 7. Gates

- Phase 1: gofmt, build, vet, `go test ./...` (the script stub tests),
  the image built twice and compared, acceptance 2 on the cloud test
  database.
- Phase 2: the above plus the database tests for the new store code and
  migration 0042 up, down and up; console `pnpm check` and `pnpm test`.

## 8. Rollback

- **Phase 1:** remove the two `runner.toml` blocks (the host then refuses
  the entries) and delete the entries; the old timer never stopped.
  Objects already uploaded stay and are valid.
- **Phase 2:** turn the schedule off in the console; on a release
  rollback, migration 0042's down drops the table. The old timer is
  retired only after the drill, so there is always a running daily backup.

## 9. Alternatives rejected

- **A host volume for the dumps:** run pins forbid volumes on an entry
  with a host env file, and allowing them is an agent-protocol and root
  helper change (Tier 3 in bot-agent) for a 1.2 MB file. The off-host copy
  is the point; the old timer keeps local copies until the drill.
- **Passing the password as a Deploybot secret env** (`secret_env`): it
  would let anyone with project admin read it into another image's env.
  The host env file keeps it on us1, tied to one image and command.
- **Keeping the systemd timer as the only schedule** (phase 1 forever):
  the daily history would stay outside Deploybot, which is what Joe wants
  to see.
- **A timer that calls the API to start the job:** needs a stored API
  credential with deploy rights on us1, and fails exactly when the API is
  down.
- **Putting the backup into the `deploybot-server` binary:** the server
  image is distroless with no `pg_dump`, and adding S3 and age libraries
  grows the server for one job.
- **The `postgres` or `deploybot_owner` role:** more power than reading.

## 10. Decisions for Joe

- **D1 Database role:** a new read-only `deploybot_backup` (recommended),
  or reuse `deploybot_owner` (no Ops role step, but it can write and drop).
- **D2 Scheduling:** do phase 2 (API schedules, recommended), or stop at
  phase 1 and keep the systemd timer for daily runs.
- **D3 Private key:** keep age and put the key in a password manager when
  chosen (recommended now), and consider a KMS envelope later.
- **D4 Release way-back:** after the first drill, the `release/` copy
  replaces Ops' local `us1/94` dump (recommended), or keep both.
- **D5 Retention:** `release/` keeps the newest 6 (recommended), or a
  different number. `daily/` and `weekly/` stay as approved in A1.
- **D6 Schedule time:** 03:30 UTC, as today (recommended).

## 11. Risks

- **The API runs its own database's backup.** If the API is down, no
  scheduled backup runs. Mitigations: the bell problem after 36 hours, and
  the old timer stays until the drill.
- **One S3 key for the whole Supabase project** (A1 §8 question 6,
  accepted by Joe on 2026-11-23): a compromised us1 can read or delete
  other apps' buckets.
- **Container `/tmp` on us1's disk:** a dump of today's size is negligible;
  the free-space guard in §3.4 stops a run before it fills the disk.
