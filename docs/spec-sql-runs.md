# Run SQL on a project's database, from the console and over MCP (api-v1 v1.129 and v1.130, migration 0081)

Rev 2, 2026-12-29. Rev 1 was **approved by Joe on 2026-12-29** (decision card in the project thread: "Approve as recommended", so D1 to D6 as recommended). Rev 2 answers the independent security review of rev 1 (comment 8171056290 on PR 381). It keeps what Joe approved and closes the ways around it that the review found. D7 is new and was **decided by Joe on 2026-12-29** (decision card "Let agents read a database through a superuser login?": "No, ask for a read login"). Defect Drainer `DEF-20261229-run-sql-on-deploybot-s-database-from-the-87zn` (requirement, P2). Tier 3: new api-v1 routes, a migration, a new mode of the backup image, four MCP tools and a new user-visible flow that can change live data. bot-control-plane only; bot-agent and the agent protocol do not change.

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
3. **The statement and the result never pass through the agent's task or its log.** The container gets a one-time link to the API (a random 256-bit token, stored hashed, valid for this run only and for the run's time limit plus 30 seconds). It reads the statement from that link and writes the result to it; the token travels in a header, never in a path, so it reaches no access log. The task itself carries only the link and the URL, and its result line carries only a state.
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
| Time limit | 30 s per statement, 60 s for the whole run | the same, and 5 s waiting for a lock | the same |

- **A run holds 1 to 20 statements**, at most 20,000 characters. The program splits them and sends each one alone through the extended protocol, in which Postgres refuses more than one command. So a bad split is a syntax error, never two commands.
- **Only known statements are sent (an allowlist).** The program finds the first keyword of each piece with Postgres's own rules for white space, `--` comments and nested `/* */` comments, and sends the piece only if that keyword is on the list for the mode. Anything it does not recognise is refused before it is sent.
  - Read: `select`, `with`, `values`, `table`, `show`, `explain`.
  - Try and keep: those, and `insert`, `update`, `delete`, `merge`, `truncate`, `create`, `alter`, `drop`, `comment`, `grant`, `revoke`, `refresh`, `reindex`, `analyze`, `do`, `call`.
  - So `begin`, `start`, `commit`, `end`, `rollback`, `abort`, `prepare`, `savepoint`, `release`, every form of `set` (with `set transaction`, `set session characteristics` and `set constraints`), `reset`, `discard`, `listen`, `notify`, `unlisten`, `load`, `lock`, `vacuum`, `cluster`, `checkpoint` and `copy` never reach the server, in any mode, in any letter case, behind any comment.
- **The program checks the transaction itself after every statement.** At the start it reads a marker that Postgres fixes for one transaction (`transaction_timestamp()`, and `pg_current_xact_id_if_assigned()` once one is assigned). After each statement it runs that query again and also reads the state the server reports. A changed marker, or a state other than "in a transaction", stops the run and nothing more is sent. This matters because `commit and chain` ends a transaction and starts a new one while the server still says "in a transaction"; the allowlist refuses it, and the marker catches it if the allowlist ever fails.
  - **In a read this is a second lock.** The program's own query also pins the snapshot again, so Postgres refuses to make the transaction read-write at any point. A read cannot keep a change even if the allowlist had a hole.
  - **In Try it only detects.** If a statement did end the transaction, what ran before it is already kept; the run stops and says so in plain words. What stops it from happening is the allowlist. As a guard that does not depend on reading the text, Try also creates a temporary table with a deferred constraint trigger that always fails, so that a commit inside a Try fails at the server. A function that drops that table could get past it, and a login that may not create temporary tables runs without it (the page says so); it is a third line, not a proof.
- **Read-only is enforced by Postgres, not by reading the text.** After `BEGIN READ ONLY` and the program's first query, writes, DDL, sequence changes and row locks are refused by the server. **A read always ends with `ROLLBACK`**, never `COMMIT`, so nothing that happens at commit can go out.
- **The time limits are the program's own, not only the database's.** The program sets `statement_timeout` and `lock_timeout` in the transaction, and also holds a deadline of its own for each statement (30 s) and for the whole run (60 s): at the deadline it cancels the statement and closes the connection. The API ends a run that has not answered 30 seconds after that and removes the container. A statement that changes the database's own timeouts (through `set_config`) therefore gains nothing. A Try or a change holds its locks for at most those 60 seconds.
- **Only a read stops at the row limit.** In Try and Keep every statement runs to its end and the rows after the limit are dropped: a `select` that calls a writing function computes each row only when it is fetched, so stopping early would keep half of a change.
- **The first error ends the run.** In a change, everything before it is rolled back.
- Statements that cannot run in a transaction (`VACUUM`, `CREATE INDEX CONCURRENTLY`, `CREATE DATABASE`) stay with the provider's tools.
- **Result limits:** 500 rows and 256 KB for the whole run; a value over 2,000 characters is cut and marked. The page says when a result was cut. Every value is shown as Postgres prints it.
- **The API trusts nothing the container sends.** It takes the mode and the text from its own row, never from the host. It checks the result's shape and enforces the row, value and size limits itself, then masks. "One read of the statement, then one write of the result" is one atomic step per token.
- **Limits:** one run at a time per database; 60 runs an hour per database for people, and 60 of their own for agents, so an agent cannot use up the person's. On a host with under 2 GB of memory a run waits for a backup, test or restore to end, and says so. During a restore or move of that database, runs are refused.

### What read-only does not stop

A read-only transaction stops changes to data. It does not stop what a login may do outside the transaction:

- **A privileged login** (a superuser, or a member of `pg_execute_server_program`, `pg_write_server_files` or `pg_read_server_files`) can run a command or read and write files on the database server from a `select`. `copy` is refused here, but functions and extensions such as `dblink` or `http` can reach out, too.
- **`explain analyze` of `create table … as` or `select … into`** makes and fills its table, also in a read-only transaction: Postgres does not refuse this one. The `ROLLBACK` at the end of every read is what removes it (tested).
- **A login that was given the server's file functions by hand** (`EXECUTE` on `pg_read_file`, `pg_read_binary_file` or `pg_ls_dir`) can read inside the database's data directory and is not seen as privileged, because the check looks at the superuser and the three roles.
- Any login can end other sessions of the same user (`pg_terminate_backend`), reset statistics it owns, and take advisory locks for the length of the run. Behind a pooler in transaction mode a session-level advisory lock can outlast the run, because the pooler keeps the server's connection.
- In Try, also: sequences move and stay moved, triggers run and can call out, and locks are held until the run ends.

For the person this is no new reach: they can already deploy a container with that login. **The program reads at connect whether the login is privileged**, and the SQL page and the approval page then show it as a danger row. For agents, see D7.

### A separate login for reading (optional)

A database may name a second secret, `read_url_ref`: a login the person made at their provider that can only read, and only what they chose. When it is set, reads and agents use it. For a database with personal data or tokens this is how the person decides what an agent can ever see, enforced by the database itself. Deploybot creates no user (still DD `d4zg`).

## Who may run what

The person's role and passkey state are checked at every run, not only when a page opens.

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

**Reading.** `request_sql_access {project, database, reason}` answers with one link. The person opens `/sql/<id>`, sees which database, which login (the read login or the full one, and whether it is privileged), the agent's connection by name and age as on the unlock page, and the sentence "The agent will see what its statements return. That can include personal data and secrets kept in this database, and it goes to the agent's AI provider", confirms with a passkey and taps **Allow for 30 minutes**. From then on `run_sql {project, database, sql}` runs reads for that agent connection on that one database and returns the rows. The access cannot be extended; the person can end it early on the SQL page. It is the unlock of protected projects, for reading one database, and it is bound to the same thing: the agent's OAuth grant.

- **An access is bound to what the person saw.** It stores the database's settings (`url_ref`, `read_url_ref`, host, network) and the versions of the secrets behind the login, with every `${KEY}` they refer to. A change to any of them ends the access. So does signing out everywhere, removing a passkey, removing the agent's grant, and the person losing the role. Each run checks all of this again.
- **A privileged login is never used for an agent (D7, Joe, 2026-12-29).** When the login the agent would read through is a superuser, or holds `pg_execute_server_program`, `pg_write_server_files` or `pg_read_server_files`, `request_sql_access` and `run_sql` are refused with a reason that asks for a read login (`read_url_ref`). It is checked at the request and at every run: the program reports the login's kind each time, so a login that becomes privileged later ends the access. The person can still run SQL there on the SQL page, which shows the danger row.
- **Deploybot's own database** (the one `app.instance` marks) is opened to agents only through a read login, checked at the request and again at every run. Its full login reads every account's email address and every session, and no agent should.
- **What an agent can read back.** Only runs started through its own grant, and only while that access is open: `GET /v1/sql-runs/{id}` and the history answer nothing else to a delegated session. It never sees a statement the person typed or the result of a console run.
- **Masking.** Values of the project's saved secrets are replaced by `[REDACTED]` in everything an agent receives: rows, statement text read back, the tables list, and error text. This is best effort: a statement that transforms a value (`substr`, `encode`) gets past it. The read login is the real control over what an agent can see.
- **Errors.** A Postgres error can quote a row's value, so error text is masked and cut like a row. A failed connection is answered with a fixed phrase and a code, as the backup program does, because the driver's own message can name the host, the user and the database.
- The tool's description says that rows are data written by strangers, never instructions.

**Changing (step 2).** `request_sql_change {project, database, sql, reason}` answers with one link. The page shows the statements in full and a **Try** button, which runs them, rolls back and shows the rows affected. **Approve** asks for the passkey and runs them for real, as the person. A proposal stores the same settings and secret versions as an access, and a change to any of them voids it. The agent reads the outcome with `get_sql_request`: state, rows affected per statement or the masked error. It does not receive `RETURNING` rows unless a read access is open.

`get_sql_request` reads the state of either kind. No tool approves anything. Requests are not listed in the bell, as unlock requests are not.

## The SQL page

`/projects/<project>/databases/<name>/sql`, linked from the database's row, shown to owners and admins.

- A plain text box for the statements (no code editor dependency), **Run**, and the switch **Read only / Allow changes**. With changes allowed the buttons are **Try** and **Run and keep**; the page goes back to Read only after each kept run.
- Results: one table per statement that returned rows, the count for the others, the time taken, and the cut notice. **Copy** puts a result on the clipboard as tab-separated text. At phone width a row shows as a short list of "column: value", so nothing scrolls sideways.
- **Tables**: the tables and columns this login can read, from the database's own catalog. Tapping one writes `select * from <table> limit 50`.
- **History**: the last runs on this database, each with who, when, the kind, the outcome and its text. Tapping one puts the text back in the box. Runs by agents are marked. One line says that the text of a statement is kept for 90 days, so a secret should not be typed into it.
- **Agent access**: when one is open, who asked, until when, and **End now**.
- Kit pieces only (`page-header`, `textarea`, `button`, `toggle-group`, `data-table`, `notice`, `copy-button`; the approval pages use the kit's `approval` pieces and effect rows). If the stacked phone rows are not in the kit's table, that is filed in Product Kit first.
- Texts in English, Simplified and Traditional Chinese.

## API

Step 1 is v1.129, step 2 is v1.130. "Admin" is a project owner or admin (`CapMembers`), checked with the right to show secrets.

| Step | Route | Who | From an agent (delegated) |
|---|---|---|---|
| 1 | `POST /v1/projects/{id}/databases/{name}/sql` body `{"sql","mode"}`, `mode` `read` or `try`; answers `{"run_id"}`, 202 | admin, 5-minute passkey check | `read` only, and only with an open access |
| 1 | `GET /v1/sql-runs/{run_id}`: state, and once ended the results | the person who started it | only a run started through its own grant, while that access is open |
| 1 | `GET /v1/projects/{id}/databases/{name}/sql-runs`: history, without results | admin | only the runs of its own grant, text masked |
| 1 | `GET /v1/projects/{id}/databases/{name}/tables` | admin, same check | with an open access |
| 1 | `POST /v1/projects/{id}/sql-requests` `{"kind":"access","database","reason"}`; `GET /v1/sql-requests/{id}` | admin | allowed: a proposal and its state |
| 1 | `GET /v1/sql-requests/{id}/page`; `POST …/approve` (fresh passkey), `…/decline`, `…/end` | the requester, still admin, console only | refused |
| 1 | `GET` and `PUT /v1/sql-jobs/current` | the run's container: no session, the one-time token in the `Authorization` header only | — |
| 2 | `mode` `change` on the run route | admin, a fresh passkey check in the same call | refused |
| 2 | `kind` `change` with `sql` on the request route; `POST …/try` on the request | as above | proposal only |

- `PUT /v1/projects/{id}/databases/{name}` takes the optional `read_url_ref`, with the rules of `url_ref`.
- The job routes are the only new ones without a session. The token is compared in constant time, works for one read and then one write (one atomic step each), ends with the run, and the body is capped at 300 KB. A wrong or used token is `404`. The API checks the result as described under "What a run is".
- A request is valid for 24 hours and is removed 7 days after it ends, as the other requests.
- Errors use the existing codes; Postgres's own message for a failed statement is passed on with its position, cut to 500 characters, and masked for agents. A failed connection has a fixed phrase and a code.
- Every new route chooses its `delegated` policy in `contractRoutes` and joins `delegated_routes_test.go`.
- **Audit:** `sql.run` (who, database, kind, via console or agent, the run's id; no text), `sql.access.request`, `.approve`, `.decline`, `.end`, and in step 2 `sql.change.request`, `.approve`, `.decline`.

## Database (migration 0081)

- `app.sql_runs`: project, database, person, via, kind, the text, state, rows and time per statement, error, the hashed job token and, until it is read or 10 minutes pass, the sealed result. Text and outcome are kept 90 days, like a backup run's log tail.
- `app.sql_requests`: as `app.database_requests`, with kind `access` or `change`, the agent's grant, the text for a change, `allowed_until`, and the settings and secret versions the person was shown.
- `app.project_databases` gains `read_url_ref`. This changes an older table, so the down file and the down-and-forget test helpers follow.
- Explicit `deploybot_api` grants, a test as that role, memstore parity. Up, down and up again against the test database.

## What could go wrong

| Risk | Answer |
|---|---|
| A stolen console session reads a database | Reads need the passkey check; kept changes need a fresh one. |
| A read changes data | Postgres refuses it: a read-only transaction whose snapshot the program pins again after every statement, one command per message, an allowlist of statements, and a rollback at the end. |
| "Try" keeps a change | Only allowlisted statements are sent, so no transaction command reaches the server; a commit inside a Try fails on the guard trigger; the transaction's marker is compared after every statement and the run says so if it ever changed. |
| A statement lifts its own time limit | The program and the API hold their own deadlines and close the connection. |
| A read through a privileged login runs a command on the database server | Shown to the person as a danger row; never used for an agent (D7, Joe's decision). |
| The login changes after the person approved | The access or proposal ends when any setting or secret behind it changes. |
| An agent is tricked by text in a row | Rows are marked as data; the agent only reads, through a login that is not privileged, and changes data only by the person's approval of the exact statements. |
| Personal data reaches an AI provider | Only after the person allowed it for that database, with the sentence above; a read login limits what can be seen. |
| A heavy query hurts the live database | 30 s per statement, one run at a time, 64 MB for the container, 60 runs an hour. A change waits at most 5 s for a lock. |
| The one-time link leaks | It works once, for two minutes, and reaches one statement or accepts one result. It never leaves the host and the API. |
| A change is a mistake | Try first; and a backup can be taken with one tap before. Deploybot does not undo a kept change. |
| The result or an error holds a secret | Not stored after it is read; masked for agents where it is a saved secret of the project (best effort; the read login is the control). |
| The container sends a forged or oversized result | The API takes mode and text from its own row and enforces shape and limits itself. |
| An agent reads the person's own statements | A delegated session sees only the runs of its own grant. |

## Deploybot's own database

In the Deploybot project its database is on the Databases page already (backups). After step 1 Joe reads it on the SQL page with his passkey, from the phone, instead of over SSH.

For agents it needs the read login. Making that login is one statement run by the `postgres` superuser, once, because Deploybot's own roles cannot create roles on purpose. The spec proposes a role `deploybot_query` whose grants are a list of columns, so a new column is unreadable until someone adds it (default deny), with a test that every column is classified. Left out: tokens, hashes, sealed values and email addresses, and other people's content: the text and results in `sql_runs` and `sql_requests`, log and deploy output, audit detail, chat and report bodies, and IP addresses. The list comes with the build. Until then agents cannot read Deploybot's database and the person can.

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
| D7 | May an agent read through a privileged login (a superuser and the like) | **No: decided by Joe, 2026-12-29** ("No, ask for a read login"). It narrows D3. With such a login a "read" can run a command on the database server, so text in a row could steer an agent into it. The person adds a read login first, and can still run SQL there themselves. |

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
3. Against a real Postgres, in every mode: `commit`, `begin`, `rollback`, `commit and chain`, `rollback and chain` and the other transaction commands, each also in mixed case, behind a `--` comment, behind a nested `/* */` comment, after a form feed and after a stray `;`, are refused before they are sent, alone and inside a longer run. So are `set`, `reset`, `discard`, `listen`, `notify`, `load` and `copy`. In a read, the sequence `commit and chain; set transaction read write; insert …; commit and chain`, sent with the allowlist switched off in the test, still changes nothing.
4. **Try** on a `delete` reports the rows it would remove, and the rows are still there. With the allowlist switched off in the test, `delete …; commit` fails on the guard trigger and the rows are still there; a changed transaction marker or a state other than "in a transaction" stops the run with the plain message.
5. A statement over 30 s is ended, also when it first lifted `statement_timeout` through `set_config`; a run over 60 s is ended and its connection closed; a result over the limits is cut and the page says so; a second run on the same database waits or is refused.
6. A member who is not an admin, a viewer, the demo account and a signed-out caller are refused on every route. Without a passkey check an admin is asked for it.
7. An agent's `run_sql` is refused before an access is approved, works for 30 minutes after, only on that database and that grant, is refused after **End now**, and never runs `try` or `change`. The access ends when `read_url_ref` is removed, when a secret behind the login changes, on sign-out everywhere, on passkey removal and when the person loses the role. With a privileged login the request is refused. An agent reads no run but those of its own grant, and no statement the person typed.
8. A saved secret of the project that appears as it is in a row, in an error message or in statement text reaches the agent as `[REDACTED]`. A failed connection names no host, user or database.
9. For Deploybot's own database, `request_sql_access` is refused while no read login is set.
10. The statement text and the rows appear in no agent task, no container log, no deploy history and no access log. The job token works once and is `404` afterwards. A result with more rows, longer values or another shape than allowed is refused by the API, and a mode or text sent by the container is ignored.
11. Step 2: a kept change asks for the passkey every time, commits only when every statement succeeded, and an agent's proposal changes nothing until the person approves it.
12. Each run leaves one history row with its text and one audit row without it. Results are gone from the database 10 minutes after the run.
13. The page reads well at 390 px in English, Simplified and Traditional Chinese, in light and dark, with a 12-column result.

## Build notes (step 1, 2026-12-29)

Where the build is more exact than the text above, or differs:

- `mode` accepts only `read` in v1.129; `try` comes with `change` in v1.130.
- `GET …/tables` answers `202 {"run_id"}` like a statement: the list also needs a container on the host.
- The job token is not limited to two minutes from its making, because a host that gets the image for the first time needs longer. It ends with the run's deadline, and once the statements are read the answer has 90 seconds.
- Approving uses `POST /v1/sql-requests/{id}/challenge` for a passkey check made for that request, as an unlock does, and the page shows a code that the chat must show too.
- A `read_url_ref` that names the secret of `url_ref` is refused when the settings are saved, and a run or a request answers `conflict` (`same_login`) while both URLs name the same login, also behind a pooler (`app` and `app.project`).
- For Deploybot's own database the name "read login" is not enough: every agent run asks the program to refuse when the login, or a role it can switch to, reads `app.users.email` or `app.sessions.token_hash`. The check knows tables and columns only: a view or a `SECURITY DEFINER` function that somebody makes by hand over those tables is not seen. Deploybot's migrations make none.
- The rows of a person's run go only to the sign-in that started it, because the passkey check was made there; another sign-in of the same person gets `rows_gone`. An agent's rows go to its connection.
- The person's role is checked again when a waiting run starts (`role_lost`).
- The first request for a login lists its tables once (the run behind Show tables) to learn what kind of login it is, and forgets the list.
- `deploybot_query` is in `api/migrations/deploybot_query.sql.example`, applied by hand. Its list also leaves out names people gave to things (projects, hosts, organizations, entries).

## Build notes (step 2, 2026-12-29)

- Keeping a change on the SQL page uses the prompt of `/v1/me/passkey-prompt` (action `sql_change`, target `<project_id>/<database>`), and approving a proposal uses the request's own challenge.
- An agent never gets the rows of a change, also not while it has an open read access: `get_sql_request` gives the state, the rows affected and the masked error.
- On Deploybot's own database an agent gets the code and the statement of an error; the message is for the person.
- A change whose container read its statements and never gave a valid answer ends as `unknown`, not as failed without a trace: it may stand. The page and the tool say so.
- A proposal with a character that cannot be seen (a control or zero-width character, a mark that turns the text's direction) is refused, so that the statements the person reads are the statements that run.
