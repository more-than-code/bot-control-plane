# Spec: Deploybot's jobs as built-in entries

**Status:** approved by Joe, 2026-12-31 ("Yes, as in the preview"). DD pp9o. Adds to `docs/spec-builtin-services.md`.
**Tier:** 3 (a user-visible flow and one new api-v1 version).

Joe, 2026-12-31: "And also other built-in services like backup, migration, or restore, if they exist, should also be showed. Since the principle is like the built-in service should be also visible for users."

## What Deploybot runs on a server (read in the code, 2026-12-31)

| What | Runs | Shown today |
|---|---|---|
| Web server | all the time | Policy; also Catalog & services and Services (`docs/spec-builtin-services.md`) |
| Database backup | on a schedule or when asked | Databases tab |
| Restore test | weekly or when asked | Databases tab |
| Restore | when asked and approved | Databases tab |
| Database move: a backup, a restore, and for a final move a check | when asked and approved | its request page; on the Databases tab only as a backup and a restore |
| File copy between servers, one container on each | when asked and approved | its request page only |
| SQL run | when a person or an approved agent runs SQL | the database's SQL page |

Only the web server keeps running. Every other one is a container that ends and is removed, so Deploy and Stop make no sense for it. Its containers stay hidden from Processes clean-up, Check and the catalog routes as today (`deploybot-backup-`, `deploybot-copy-`). The host agent itself is not listed: the host's page already shows it.

## What a person sees

- **Two more Built-in entries in every project**, after Web server: **Database jobs** and **File copy**. Read only, listed from the start, also when never used.
- **Database jobs**, opened: one line per database and job (Backup, Restore test, Restore, Move) with the state, last run and next run. The state is Running, Waiting, Done, Failed or Never run; Failed has the reason. The entry links to the Databases tab, where everything is started. With no database it says "Not set up" and links there.
- **File copy**, opened: the latest copies, with volume, both servers, rehearsal or final, and state.
- **On a host's Services tab:** one row for each kind of job and project with jobs on that host, with the project's link and the last result. No row for a project with none.
- **Counts:** a host's summary counts them as built-in; they never count as the project's own services.
- **A restore that belongs to a move** shows as the move only. A database never moved shows Move as never run.
- **While a job runs or waits**, the page reads the jobs again every few seconds (`JOBS_REFRESH_MS` in the console).
- **The public demo** lists none, and a project opened for viewing neither.
- **Who:** whoever may read the project. No new button, so no new right.

## Contract

api-v1 v1.151. No migration, no agent change, no new MCP tool.

| Route | Who | Answers |
|---|---|---|
| `GET /v1/projects/{id}/jobs` | whoever may read the project | the project's jobs |
| `GET /v1/hosts/{id}/jobs` | whoever may read the host's services | the jobs on that host, only of projects the caller may read |

Both are `delegatedAllow` and answer `items`, from the tables that exist (`databases`, `database_runs`, `database_moves`, `volume_copies`). Each item:

| Field | Meaning |
|---|---|
| `kind` | `backup`, `test`, `restore`, `move` or `copy` |
| `project_id` | the project it belongs to |
| `name` | the database; of a move the one that is loaded; of a copy the volume |
| `from` | the database a move reads, `""` when it belongs to another project |
| `mode` | `rehearsal` or `final` for a move and a copy |
| `host`, `to_host` | `{id, name}` or null when the host is gone or the project may not see it; `to_host` is a copy's target only |
| `state` | `never`, `queued`, `running`, `succeeded` or `failed` |
| `wait`, `reason` | `{code, msg}` or null: why it waits, why it failed |
| `created_at`, `started_at`, `finished_at` | null where it has not happened |
| `bytes` | a backup's size |
| `next_run_at` | the next planned run; null when nothing is planned |

Each database gives a backup, a test and a restore, also `never`, and a move once there was one. A host lists a move when the database it writes to is there, and a copy when it reads from or writes to that host. Copies come newest first, a bounded number of them. Never a connection URL, a file name or a log line. The answer covers what is still kept; old copies are pruned as before.

## Decisions (Joe, 2026-12-31)

| | Question | Answer |
|---|---|---|
| J1 | Database jobs and File copy as Built-in entries in every project and on the host? | Yes |
| J2 | Also SQL runs? | No: a person or agent types each one, and the SQL page has the history |

## Done when

1. A new project shows the three entries; one with backups shows the last result and next run that the Databases tab shows.
2. A failed run says why; a running one shows as running.
3. A final move shows as a move, not as a restore.
4. A person without access to a project sees none of its jobs on the host.
5. No job has Deploy, Stop, Edit or Delete. Three languages, 390 px, light and dark; the project's first steps are unchanged.

Rollback: revert. Nothing is stored.
