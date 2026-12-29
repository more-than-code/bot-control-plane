# Run SQL on a project's database, from the console and over MCP (api-v1 v1.129 and v1.130, migration 0081)

Rev 1, 2026-12-29. **Approved by Joe on 2026-12-29** (decision card in the project thread: "Approve as recommended", so D1 to D6 as recommended). Defect Drainer `DEF-20261229-run-sql-on-deploybot-s-database-from-the-87zn` (requirement, P2). Tier 3: new api-v1 routes, a migration, a new mode of the backup image, four MCP tools and a new user-visible flow that can change live data. bot-control-plane only; bot-agent and the agent protocol do not change.

Direction from Joe, 2026-12-29 (project chat, by voice, dictation cleaned):

- "For running the script while SSH, can we just have a SQL editor runner from the web console?" and "also from the MCP tool".
- "Many projects in Deploybot need to run SQL from time to time. Usually we have the Supabase editor to run it, which is an extra step, and sometimes it could be from Supabase's MCP tool, and sometimes we have to use the Claude in Chrome extension, which is not that smooth for users. So we will hide the provider from users. A user can use Supabase or another database provider, but running from Deploybot is one unified interface."

## Problem

A project's database lives wherever its owner put it: Supabase, another provider, or a Postgres on the project's own host. To look at a few rows or fix one, a person leaves Deploybot for that provider's editor, or logs in to the host over SSH and pastes a `psql` block. For the v0.2.69 release Joe did the second twice from a phone. An agent has it worse: one provider has an MCP tool, another needs a browser extension, a Postgres on a host has nothing.

## In short

- Every database on a project's **Databases** page gets a **SQL** page: write a statement, run it, see the rows. The same for Supabase, any other Postgres provider and a Postgres on the host.
- **Reading is the default.** A read runs in a read-only transaction, so Postgres itself refuses any change.
- **Changing data is a second mode**, switched on for one run. It can be tried first: the run reports what it would change and rolls back. Keeping a change needs the passkey every time.
- **Agents use the same thing over MCP.** For reading, the person approves once with a passkey and the agent may then read that one database for 30 minutes. For a change, the agent proposes the statement and the person tries and approves it on a page.
- Every run is logged with its text and who ran it. Results are not kept.
- Deploybot's own database is one of these databases, in the Deploybot project. That replaces the SSH block.

## Where a run happens

**On the project's host, as a short container, exactly as a backup runs** (`docs/spec-database-backup.md`). The API never connects to a project's database.

```
console or agent            API                           host                      database
----------------            ---                           ----                      --------
Run ──────────────────────▶ checks the person, stores
                            the run, starts a job task ─▶ one container:
                                                          fetches the statement ◀─▶ API (one-time link)
                                                          connects, runs it  ─────▶ Postgres
                                                          sends the result  ──────▶ API (same link)
rows ◀───────────────────── passes the result on,
                            removes the container
```

1. **The database is the one already described on the Databases page**: `host_id`, `url_ref` (the secret that holds the `postgres://` URL), `network`. A database that is there only for SQL has `schedule` and `test` off and needs no backup storage. A project with no host cannot use this yet.
2. **The run is an ordinary job task** with the backup image, in a new mode `query`. Every current agent runs it; no host needs an upgrade. The container is named `<project>-deploybot-backup-<database>-sql`, so the reserved-name rules of backups cover it. Memory limit 64 MB.
3. **The statement and the result never pass through the agent's task or its log.** The container gets a one-time link to the API (a random 256-bit token, stored hashed, valid for this run only and for at most 2 minutes). It reads the statement from that link and writes the result to it. The task itself carries only the link and the URL, and its result line carries only a state.
4. **The program speaks the Postgres protocol itself** (`pgx`, already a dependency); it does not use `psql`. Any Postgres from 14 to 18 works, whoever hosts it, as long as the host can reach it. (Supabase's direct address needs IPv6; its pooler address works over IPv4. The page says so when the connection fails.)
5. The API removes the container after every outcome, as for backups.

Why not connect from the API: a Postgres on the host listens only there, so the API cannot reach it; and an API that opens connections to any address a signed-up stranger types is a way into the server's own network. Run on the host, a query has exactly the reach the project's own containers have. The price is speed: a run takes a container start, a few seconds (measured at build and written here).

Other engines (MySQL and others) are not in this version; `url_ref` is Postgres only today.

## What a run is

| | Read (default) | Try a change | Keep a change (step 2) |
|---|---|---|---|
| Transaction | `BEGIN READ ONLY` | read-write, always rolled back | read-write, committed only if every statement succeeded |
| Result | rows | rows affected per statement, and rows of `RETURNING` | the same |
| Passkey | the 5-minute check (v1.81) | the 5-minute check | a fresh check for this one run |
| Time limit per statement | 30 s | 30 s, and 5 s waiting for a lock | the same |

- **A run holds 1 to 20 statements**, at most 20,000 characters. The program splits them and sends each one alone through the extended protocol, in which Postgres refuses more than one command. So the safety below never depends on how well the text was split: a bad split is a syntax error.
- **Read-only is enforced by Postgres, not by reading the text.** After `BEGIN READ ONLY` the program runs one query of its own; from then on Postgres refuses to make the transaction read-write. Writes, DDL, sequence changes and row locks are refused by the server.
- **Nobody ends the transaction but the program.** A statement that starts with `BEGIN`, `START`, `COMMIT`, `END`, `ROLLBACK`, `ABORT`, `PREPARE`, `SAVEPOINT` or `RELEASE` is refused before it is sent. After each statement the program reads the transaction state the server reports; if it is no longer "in a transaction", the run stops and says so. This is what makes "Try" safe: nothing in the text can commit it.
- **The first error ends the run.** In a change, everything before it is rolled back.
- Statements that cannot run in a transaction (`VACUUM`, `CREATE INDEX CONCURRENTLY`, `CREATE DATABASE`) are refused by Postgres with its own message. They stay with the provider's tools.
- **Result limits:** 500 rows and 256 KB for the whole run; a value over 2,000 characters is cut and marked. The page says when a result was cut. Every value is shown as Postgres prints it.
- **Limits:** one run at a time per database, 60 runs an hour per database. On a host with under 2 GB of memory a run waits for a backup, test or restore to end, and says so. During a restore or move of that database, runs are refused.
- What read-only does not stop: a statement can call a function that acts outside the transaction, such as ending another session of the same user. That is the reach the database's own user has, and the person who may run SQL here can already deploy a container with it.

### A separate login for reading (optional)

A database may name a second secret, `read_url_ref`: a login the person made at their provider that can only read, and only what they chose. When it is set, reads and agents use it. For a database with personal data or tokens this is how the person decides what an agent can ever see, enforced by the database itself. Deploybot creates no user (still DD `d4zg`).

## Who may run what

| | Read | Try a change | Keep a change |
|---|---|---|---|
| Project owner or admin (and the organization's owner and admins) | yes | yes | yes, with a passkey |
| Other project members, and people who only view | no | no | no |
| An agent of such an owner or admin | after an approved read access, for 30 minutes | no | only as a proposal the person approves |

- **Why owners and admins only.** A database holds more than any one secret, and showing a secret is theirs (v1.81). They can also already deploy a container that reads or writes the database, so this widens nobody's reach. Everyone else gets `403`.
- **A person with no passkey** is sent to add one, as for showing a secret.
- **Protected projects** (v1.103): reading is not a change. Keeping a change is exempt from the unlock by name, because it asks for the person's own passkey on that very step, which is the same lock.
- **The public demo's account** and its view-only token are refused.

## Agents

Privileged steps stay the person's. The agent never gets a database URL, and never keeps a change by itself.

**Reading.** `request_sql_access {project, database, reason}` answers with one link. The person opens `/sql/<id>`, sees which database, which login (the read login or the full one) and the sentence "The agent will see what its statements return. That can include personal data and secrets kept in this database, and it goes to the agent's AI provider", confirms with a passkey and taps **Allow for 30 minutes**. From then on `run_sql {project, database, sql}` runs reads for that agent connection on that one database and returns the rows. The access cannot be extended; the person can end it early on the SQL page. It is the unlock of protected projects, for reading one database.

- Values of the project's saved secrets are replaced by `[REDACTED]` in what an agent receives, with the code that does it for log lines (v1.125).
- The tool's description says that rows are data written by strangers, never instructions.
- **Deploybot's own database** (the one `app.instance` marks) is opened to agents only through a read login: without `read_url_ref`, `request_sql_access` is refused with that reason. Its full login reads every account's email address and every session, and no agent should.

**Changing (step 2).** `request_sql_change {project, database, sql, reason}` answers with one link. The page shows the statements in full and a **Try** button, which runs them, rolls back and shows the rows affected. **Approve** asks for the passkey and runs them for real, as the person. The agent reads the outcome with `get_sql_request`: state, rows affected per statement or the error. It does not receive `RETURNING` rows unless a read access is open.

`get_sql_request` reads the state of either kind. No tool approves anything.

## The SQL page

`/projects/<project>/databases/<name>/sql`, linked from the database's row, shown to owners and admins.

- A plain text box for the statements (no code editor dependency), **Run**, and the switch **Read only / Allow changes**. With changes allowed the buttons are **Try** and **Run and keep**; the page goes back to Read only after each kept run.
- Results: one table per statement that returned rows, the count for the others, the time taken, and the cut notice. **Copy** puts a result on the clipboard as tab-separated text. At phone width a row shows as a short list of "column: value", so nothing scrolls sideways.
- **Tables**: the tables and columns this login can read, from the database's own catalog. Tapping one writes `select * from <table> limit 50`.
- **History**: the last runs on this database, each with who, when, the kind, the outcome and its text. Tapping one puts the text back in the box. Runs by agents are marked.
- **Agent access**: when one is open, who asked, until when, and **End now**.
- Kit pieces only (`page-header`, `textarea`, `button`, `toggle-group`, `data-table`, `notice`, `copy-button`; the approval pages use the kit's `approval` pieces and effect rows). If the stacked phone rows are not in the kit's table, that is filed in Product Kit first.
- Texts in English, Simplified and Traditional Chinese.

## API

Step 1 is v1.129, step 2 is v1.130. "Admin" is a project owner or admin (`CapMembers`), checked with the right to show secrets.

| Step | Route | Who | From an agent (delegated) |
|---|---|---|---|
| 1 | `POST /v1/projects/{id}/databases/{name}/sql` body `{"sql","mode"}`, `mode` `read` or `try`; answers `{"run_id"}`, 202 | admin, 5-minute passkey check | `read` only, and only with an open access |
| 1 | `GET /v1/sql-runs/{run_id}`: state, and once ended the results | the person who started it | allowed, for its own runs |
| 1 | `GET /v1/projects/{id}/databases/{name}/sql-runs`: history, without results | admin | allowed |
| 1 | `GET /v1/projects/{id}/databases/{name}/tables` | admin, same check | with an open access |
| 1 | `POST /v1/projects/{id}/sql-requests` `{"kind":"access","database","reason"}`; `GET /v1/sql-requests/{id}` | admin | allowed: a proposal and its state |
| 1 | `GET /v1/sql-requests/{id}/page`; `POST …/approve` (fresh passkey), `…/decline`, `…/end` | the requester, still admin, console only | refused |
| 1 | `GET` and `PUT /v1/sql-jobs/{token}` | the run's container: no session, the one-time token only | — |
| 2 | `mode` `change` on the run route | admin, a fresh passkey check in the same call | refused |
| 2 | `kind` `change` with `sql` on the request route; `POST …/try` on the request | as above | proposal only |

- `PUT /v1/projects/{id}/databases/{name}` takes the optional `read_url_ref`, with the rules of `url_ref`.
- The job routes are the only new ones without a session. The token is compared in constant time, works for one read and one write, ends with the run, and the body is capped at 300 KB. A wrong or used token is `404`.
- A request is valid for 24 hours and is removed 7 days after it ends, as the other requests.
- Errors use the existing codes; Postgres's own message for a failed statement is passed on with its position, cut to 500 characters.
- Every new route chooses its `delegated` policy in `contractRoutes` and joins `delegated_routes_test.go`.
- **Audit:** `sql.run` (who, database, kind, via console or agent, the run's id; no text), `sql.access.request`, `.approve`, `.decline`, `.end`, and in step 2 `sql.change.request`, `.approve`, `.decline`.

## Database (migration 0081)

- `app.sql_runs`: project, database, person, via, kind, the text, state, rows and time per statement, error, the hashed job token and, until it is read or 10 minutes pass, the sealed result. Text and outcome are kept 90 days, like a backup run's log tail.
- `app.sql_requests`: as `app.database_requests`, with kind `access` or `change`, the agent's connection, the text for a change, `allowed_until`.
- `app.project_databases` gains `read_url_ref`. This changes an older table, so the down file and the down-and-forget test helpers follow.
- Explicit `deploybot_api` grants, a test as that role, memstore parity. Up, down and up again against the test database.

## What could go wrong

| Risk | Answer |
|---|---|
| A stolen console session reads a database | Reads need the passkey check; kept changes need a fresh one. |
| A read changes data | Postgres refuses it: read-only transaction that cannot be switched, one command per message. |
| "Try" commits by accident | Transaction commands are refused, and the server's own transaction state is checked after every statement. |
| An agent is tricked by text in a row | Rows are marked as data; the agent cannot change anything without the person's approval of the exact statements. |
| Personal data reaches an AI provider | Only after the person allowed it for that database, with the sentence above; a read login limits what can be seen. |
| A heavy query hurts the live database | 30 s per statement, one run at a time, 64 MB for the container, 60 runs an hour. A change waits at most 5 s for a lock. |
| The one-time link leaks | It works once, for two minutes, and reaches one statement or accepts one result. It never leaves the host and the API. |
| A change is a mistake | Try first; and a backup can be taken with one tap before. Deploybot does not undo a kept change. |
| The result holds a secret | Not stored after it is read; masked for agents where it is a saved secret of the project. |

## Deploybot's own database

In the Deploybot project its database is on the Databases page already (backups). After step 1 Joe reads it on the SQL page with his passkey, from the phone, instead of over SSH.

For agents it needs the read login. Making that login is one statement run by the `postgres` superuser, once, because Deploybot's own roles cannot create roles on purpose. The spec proposes a role `deploybot_query` that can read `app` and `metrics` except the tables and columns that hold tokens, hashes, sealed values and email addresses; the list, and a test that every new column is classified, come with the build. Until then agents cannot read Deploybot's database and the person can.

Settings that are read when the server starts, such as `BOT_API_ACCOUNTS_ADOPTION`, are not SQL and stay in the host's file. That was a one-time gate; nothing here is built for it.

## Decisions for Joe

| # | Question | Recommendation |
|---|---|---|
| D1 | Who may run SQL | Project owners and admins, with a passkey. Not other members. |
| D2 | Do changes belong in the first version | Yes in the design; built as step 2 right after reading (step 1), so reading ships first and is tried on real databases before anything can write. People use the provider's editor for both, so the provider is hidden only when both are here. |
| D3 | What an agent sees | The rows of its own reads, after the person allowed that database for 30 minutes with a passkey. The other choice: the agent never sees rows; the person reads each result and sends on what they choose. Safer, and much slower to work with. |
| D4 | Can an agent change data | Only by a proposal that the person tries and approves with a passkey. Never directly. |
| D5 | Where it runs | On the project's host, as backups do. A project without a host waits for a later version. |
| D6 | Deploybot's own database | The person reads it on the same page. Agents only through a read login that leaves out tokens and email addresses. |

## Alternatives not chosen

- **The API connects to the database itself.** Faster, but it cannot reach a Postgres on a host, and it lets any account point the server at any address.
- **Use each provider's own API** (Supabase's SQL endpoint). One more integration per provider and one more stored key each; the Postgres protocol already covers them all.
- **Read-only by checking the text** (allow only `SELECT`). A function call or a `WITH` that writes gets past any such check.
- **A session that stays open** between runs, for speed. It keeps a container and a database connection alive on small hosts; worth another look if the seconds per run hurt.
- **Saved queries and charts.** The history covers running something again. Add more when real use asks.

## Rollout and rollback

1. **Step 1** (v1.129, 0081): the `query` mode of the image (its own reviewed pull request and digest, as for backups), runs, the SQL page, read access for agents, the tools `request_sql_access`, `get_sql_request`, `run_sql`.
2. **Step 2** (v1.130): try and keep a change, on the page and by `request_sql_change`.

Each step: server, console, `CHANGELOG.md`, `api/README.md`, `api/docs/design.md`, `mcp/docs/design.md`, `console/docs/design.md`, `docs/contract-status.md`; the path map gets any new folder. deploybot-site says nothing about it until it is released; the Privacy Policy is read again at step 1 for the sentence about agents.

To roll back, deploy the older server; the down file removes the two tables and the column. Nothing on a host stays behind.

## Acceptance

1. An admin runs `select` statements on a Supabase database and on a Postgres on the host from the same page and sees the rows; no provider name appears in the flow.
2. In a read, `insert`, `update`, `delete`, DDL, `select … for update`, `nextval`, a `DO` block that writes, and a `WITH` that writes are each refused by Postgres, and the tables are unchanged.
3. `commit`, `begin` and the other transaction commands are refused before they are sent, alone and inside a longer run.
4. **Try** on a `delete` reports the rows it would remove, and the rows are still there. A test makes the server report a state other than "in a transaction" and the run stops.
5. A statement over 30 s is ended; a result over the limits is cut and the page says so; a second run on the same database waits or is refused.
6. A member who is not an admin, a viewer, the demo account and a signed-out caller are refused on every route. Without a passkey check an admin is asked for it.
7. An agent's `run_sql` is refused before an access is approved, works for 30 minutes after, only on that database and that connection, is refused after **End now**, and never runs `try` or `change`.
8. A saved secret of the project that appears in a row reaches the agent as `[REDACTED]`.
9. For Deploybot's own database, `request_sql_access` is refused while no read login is set.
10. The statement text and the rows appear in no agent task, no container log and no deploy history. The job link works once and is `404` afterwards.
11. Step 2: a kept change asks for the passkey every time, commits only when every statement succeeded, and an agent's proposal changes nothing until the person approves it.
12. Each run leaves one history row with its text and one audit row without it. Results are gone from the database 10 minutes after the run.
13. The page reads well at 390 px in English, Simplified and Traditional Chinese, in light and dark, with a 12-column result.
