# bot-api-server REST API v1 (phase 1 contract)

**Status:** Frozen for wave 1 (2026-10-13), v1.0.1 (clarifications at the end). Source of truth: umbrella `docs/contracts/api-v1.md`. Each repo gets a copy at `docs/contracts/api-v1.md`, and copies must not be edited. Report a contract problem in `NOTES.md` instead of changing it.
**Design:** umbrella `docs/design-bot-agent-deploy.md` (§2 permissions, §3 auth, §6 server).
**Consumers:** bot-console (BFF server routes), bot-mcp-server, the `deploybot login` CLI.

## Conventions

- Base path `/v1`. JSON in and out (UTF-8). All times are RFC3339 UTC strings. All ids are UUID strings.
- Envelope on every response: `{"code": "<string>", "msg": "<human text>", "payload": <object|null>}`.

| `code` | HTTP |
|---|---|
| `ok` | 200 (201 on create) |
| `bad_request` | 400 |
| `unauthorized` | 401 |
| `forbidden` | 403 |
| `not_found` | 404 |
| `conflict` | 409 |
| `unavailable` | 503 (host offline or asleep) |
| `timeout` | 504 (agent did not answer within 30 s) |
| `error` | 500 |
| `rate_limited` | 429 (v1.5) |
| `not_implemented` | 501 (v1.6) |
| `registry_unavailable` | 502 (v1.16: a container registry lookup failed; `payload.reason`) |

  The device token endpoint also uses `authorization_pending`, `slow_down`, `expired_token`, and `access_denied`, all with HTTP 400.
- **Auth:** `Authorization: Bearer <session token>` on every route except those marked public. A missing, expired, or unknown token, or a disabled user, gives `unauthorized`.
- **Permission failures:** `forbidden` when the user is a member but the role is too low. `not_found` when the user is not a member of the project that owns the resource, so the server does not reveal that it exists.
- **Lists:** `payload = {"items": [...], "next_cursor": "<opaque>|null"}`. Optional query `limit` (1–200, default 50) and `cursor`.
- `GET /health` (public, no `/v1`) → `{"status": "ok"}`, no envelope.
- **Roles:** `owner` > `admin` > `viewer`. "viewer+" means any member.

## Objects

```jsonc
User      {"id","email","name","avatar_url"}
Project   {"id","name","slug","role","created_at"}          // role = caller's role
Member    {"user_id","email","name","role","created_at"}
JoinToken {"id","host_name_hint","created_by","created_at","expires_at","used_at","used_by_host_id","revoked_at"}
Host      {"id","project_id","name","node_type","os","arch","always_on","agent_version",
           "status","last_seen_at","enrolled_at","revoked_at"}
           // status: "online" | "offline" | "asleep" (offline + always_on=false) | "revoked"
Service   {"id","host_id","name","source","kind","ports","systemd_unit","systemd_scope",
           "container_name","process_name","first_seen_at","last_seen_at","health"}
           // source: discovered|declared|owned ; kind: container|systemd|process
           // health: {"status":"up|down|unknown","last_checked_at","latency_ms"} (unknown when no check or stale > 2 min)
HealthCheck {"id","service_id","protocol","port","path","interval_sec",
             "expect_status_min","expect_status_max","enabled"}
             // protocol http|tcp; path required for http (starts with "/"), null for tcp
             // interval_sec 30..300 (default 60); expect 200..399 default
AuditEntry {"id","at","actor_user_id","via","project_id","host_id","service_id",
            "action","decision","task_id","result","error_code","detail"}
```

## Auth (public unless noted)

| Method | Path | Body / query | Payload |
|---|---|---|---|
| GET | `/v1/auth/google/start` | query `redirect_uri` (must be in server allowlist `BOT_API_OAUTH_REDIRECT_URIS`) | `{"authorize_url","state"}` |
| POST | `/v1/auth/google/callback` | `{"code","state","redirect_uri"}` | `{"token","expires_at","user":User}`. The session kind is `console`. |
| POST | `/v1/auth/signout` | — (session) | `null` (deletes this session) |
| GET | `/v1/me` | — (session) | `{"user":User,"identities":[{"provider","email"}],"projects":[Project]}` |
| POST | `/v1/auth/device/code` | `{"client_name"}` (1–100 chars) | `{"device_code","user_code","verification_uri","verification_uri_complete","expires_in":600,"interval":5}` |
| POST | `/v1/auth/device/token` | `{"device_code"}` | `{"token","expires_at"}` (session kind `mcp`, 30 days; **since v1.4** kind `mcp_access`, see oauth-v1 §9), or one of the four device codes |
| GET | `/v1/auth/device/{user_code}` | — (session) | `{"user_code","client_name","expires_at","status":"pending|approved|denied|expired"}` |
| POST | `/v1/auth/device/{user_code}/approve` | — (session) | `null` |
| POST | `/v1/auth/device/{user_code}/deny` | — (session) | `null` |

- `user_code`: 8 characters from `BCDFGHJKLMNPQRSTVWXZ`, shown as `XXXX-XXXX`. Input is case-insensitive and the hyphen is optional.
- `verification_uri` = `BOT_API_DEVICE_VERIFICATION_URI` (the console `/device` page). `verification_uri_complete` = that URI plus `?code=XXXX-XXXX`.
- Polling faster than `interval` returns `slow_down` and adds 5 s to that device code's interval.
- `state` and the PKCE verifier are kept server-side for 10 minutes and are single use. Only Google `email_verified=true` is accepted (`forbidden` otherwise).

## Projects and members

| Method | Path | Role | Body | Payload |
|---|---|---|---|---|
| POST | `/v1/projects` | session | `{"name"}` (1–80) | Project (creator = owner), 201 |
| GET | `/v1/projects` | session | — | list of Project the caller belongs to |
| GET | `/v1/projects/{id}` | viewer+ | — | Project |
| PATCH | `/v1/projects/{id}` | owner | `{"name"}` | Project |
| DELETE | `/v1/projects/{id}` | owner | — | `null` (soft delete; its hosts' credentials are revoked) |
| GET | `/v1/projects/{id}/members` | viewer+ | — | list of Member |
| POST | `/v1/projects/{id}/members` | admin+ | `{"email","role":"admin|viewer"}` | Member, 201. `not_found` if no user has that email yet; `conflict` if already a member. |
| PATCH | `/v1/projects/{id}/members/{user_id}` | admin+ | `{"role":"admin|viewer"}` | Member. The owner's role cannot be changed here (`forbidden`). |
| DELETE | `/v1/projects/{id}/members/{user_id}` | admin+, or self | — | `null`. The owner cannot be removed. |
| POST | `/v1/projects/{id}/transfer-ownership` | owner | `{"user_id"}` (an existing member) | `null`. The old owner becomes admin. |

`slug` is derived from the name (lowercase, `[a-z0-9-]`, unique; a `-2`, `-3`, … suffix is added on collision) and does not change on rename.

## Join tokens and hosts

| Method | Path | Role | Body | Payload |
|---|---|---|---|---|
| POST | `/v1/projects/{id}/join-tokens` | admin+ | `{"host_name_hint"?: string, "expires_in_sec"?: 300..604800 (default 86400)}` | `JoinToken` + `"token"` (plaintext, **only here**) + `"install_command"`, 201 |
| GET | `/v1/projects/{id}/join-tokens` | admin+ | — | list of JoinToken (never the token) |
| DELETE | `/v1/projects/{id}/join-tokens/{token_id}` | admin+ | — | `null` (sets `revoked_at`) |
| GET | `/v1/projects/{id}/hosts` | viewer+ | — | list of Host |
| GET | `/v1/hosts/{id}` | viewer+ | — | Host |
| DELETE | `/v1/hosts/{id}/credential` | admin+ | — | `null` (revokes all credentials; the agent connection is closed with `forbidden`) |

`install_command` is exactly `sudo -u bot-agent bot-agent init --server '<BOT_API_AGENT_WS_URL>' --join-token '<token>'`.

## Services, health, metrics

| Method | Path | Role | Notes |
|---|---|---|---|
| GET | `/v1/hosts/{id}/services` | viewer+ | list of Service (not paginated; at most 500) |
| GET | `/v1/services/{id}` | viewer+ | Service + `"health_checks":[HealthCheck]` |
| PUT | `/v1/services/{id}/health-checks` | admin+ | Body `{"checks":[HealthCheck without id/service_id]}`. Replaces the whole set (max 10). Each `port` must be in `Service.ports`, otherwise `bad_request`. Pushed to the agent as `config_update`. |
| GET | `/v1/hosts/{id}/metrics` | viewer+ | Query `m` ∈ `cpu,mem,disk,diskio,net,system,temp`; `from`, `to` (RFC3339; default last 1 h; span ≤ 31 days); `step` (seconds, 10–3600; default chosen so there are ≤ 500 points). Payload `{"m","from","to","step","series":[{"name","unit","points":[["<t>", <number|null>], ...]}]}`. |
| GET | `/v1/hosts/{id}/processes` | viewer+ | Latest process sample (≤ 90 s old): `{"sampled_at","items":[{"pid","process_name","user","cmdline","service_id","cpu_usage","memory_rss","memory_usage","num_threads","started_at"}]}`. Query `sort=cpu|memory` (default cpu), `limit` ≤ 200. |
| GET | `/v1/services/{id}/health` | viewer+ | Query `from`, `to`. `{"items":[{"t","check_id","result","http_status","latency_ms"}]}`. Newest first, ≤ 1000. |

Series names per `m`:

| `m` | Series (`unit`) |
|---|---|
| `cpu` | `usage_percent` (%) = 100 − `usage_idle` |
| `mem` | `used_percent` (%), `used` (bytes), `total` (bytes) |
| `disk` | `used_percent` (%) for path `/` |
| `diskio` | `read_bps`, `write_bps` (bytes/s; counter deltas; negative deltas dropped) |
| `net` | `rx_bps`, `tx_bps` (bytes/s; all interfaces except `lo`; negative deltas dropped) |
| `system` | `load1`, `load5`, `load15` (`""`), `uptime` (s) |
| `temp` | `celsius` (°C) |

## Live calls (phase 1)

| Method | Path | Role | Body | Payload |
|---|---|---|---|---|
| POST | `/v1/hosts/{id}/snapshot` | viewer+ | — | Snapshot (agent protocol §Payloads) |
| POST | `/v1/services/{id}/probe` | viewer+ | `{"check_id"}`, or `{"protocol","port","path"}` (same validation as HealthCheck) | ProbeResult (agent protocol §Payloads) |

The server waits up to 30 s for the agent. An offline or asleep host gives `unavailable` immediately; no task is queued. Every live call is written to `audit_log` (`via` = `console` or `mcp`, taken from the session kind).

## Audit

| Method | Path | Role | Notes |
|---|---|---|---|
| GET | `/v1/projects/{id}/audit` | admin+ | list of AuditEntry, newest first |

## v1.0.1 clarifications (2026-10-13)

Raised by the wave 1 workers and decided by the orchestrator. They take precedence over anything above that conflicts.

1. **Audit ids:** `AuditEntry.id` is a decimal string (from `bigserial`), not a UUID. All other ids are UUIDs.
2. **Services list:** `GET /v1/hosts/{id}/services` uses the list envelope `{"items":[...],"next_cursor":null}`. It never paginates (≤ 500 items).
3. **Health history:** `GET /v1/services/{id}/health` returns `{"items":[...]}` with no cursor.
4. **One-sided windows:** `from` only → `to` = now. `to` only → `from` = `to` − 1 h. `from` ≥ `to` → `bad_request`.
5. **Live call outcomes:**
   - The agent answered with `succeeded` → `ok` with the payload. A probe whose `result` is not `success` is still `ok`: the probe ran.
   - The agent answered `failed` → `error` (HTTP 500), with the agent's payload if present.
   - The agent answered `timed_out` → `timeout` (504).
   - `task_reject`: `forbidden` → `forbidden`; `unknown_service` → `not_found`; `bad_spec` → `bad_request`; `wrong_host`/`expired` → `error`.
6. **Token formats:** session tokens, join tokens, device codes, and host credentials are 43-character unpadded base64url. OAuth `state` is 43-character base64url. `user_code` is as stated above.
7. **Probe/health-check `path`:** must start with `/`, must not start with `//`, ≤ 512 bytes, and contain no `@ \ ? #`, spaces, or control characters.
8. **Server-side redaction:** the server applies the agent-protocol redaction regex again to `cmdline` on ingest and on snapshot payloads (defense in depth).

## v1.0.2 amendments (2026-10-14)

1. **`install_command`** is now exactly `printf '%s' '<token>' | sudo -u bot-agent bot-agent init --server '<BOT_API_AGENT_WS_URL>' --join-token-stdin`. `printf` is a shell builtin, so the token never appears in any process argv.
2. Agent `task_reject` `busy` → `unavailable` (503).
3. Server-side redaction uses the agent-protocol v1.0.2 patterns.

## v1.1 shared hosts (2026-10-14, approved spec `docs/spec-shared-hosts.md`)

These take precedence over earlier sections. Permission matrix: spec §4.

1. **Host** gains `"relation": "owner" | "shared"` and `"share_level": "metrics" | "deploy" | null` (null when `relation` = owner). `project_id` stays the owning project.
2. **Service** gains `"project_id"` (the project the service belongs to; defaults to the host's owning project).
3. **`GET /v1/projects/{id}/hosts`** returns hosts owned by project `id` **and** hosts shared with it. Owned hosts come first, then shared ones, each sorted by name.
4. **Filtering:**
   - Owner-project members see everything.
   - A `metrics` share: host, status, and metrics are allowed; services, processes, snapshot, probe, and health history are `forbidden` (403).
   - A `deploy` share: services and processes are filtered to the sharing project's own services (processes whose `service_id` belongs to those services); probe, health history, and (admin+) health-check edits apply only to its own services (`forbidden` otherwise); snapshot is `forbidden`.
   - No relation: `not_found` (404).
   - A user in both the owner and a sharing project gets the owner relation.
5. **New endpoints:**
   - `GET /v1/hosts/{id}/shares` (owner admin+) → `{"items":[{"project_id","project_name","level","created_by","created_at"}]}` (not paginated).
   - `PUT /v1/hosts/{id}/shares/{project_id}` (owner admin+), body `{"level":"metrics"|"deploy"}`: creates or updates the share; 200 with the share object. The caller must also be a member (any role) of `project_id`, otherwise `not_found`. Sharing with the owning project itself → `bad_request`.
   - `DELETE /v1/hosts/{id}/shares/{project_id}` (owner admin+, or admin+ of `project_id`) → 200 `null`. `conflict` (409) if that project still has services on the host, unless the query has `reassign=owner`, which moves those services to the owning project in the same transaction.
6. **Audit actions:** `host.share`, `host.share_update`, `host.unshare` (with `detail` naming the project and level).
7. **Project deletion** cascades its shares. Services of a deleted sharing project on others' hosts move to the owner. Deleting the owning project revokes its hosts' credentials (unchanged), and their shares go too.


## v1.1.1 host-level visibility (2026-10-14, Joe: "processes per host should be visible to all members")

Supersedes v1.1 item 4 for processes and snapshot only.

1. **`GET /v1/hosts/{id}/processes`** returns the full, unfiltered latest sample to every user with any relation to the host: owner-project members (any role) and members of any sharing project (any share level, any role). No `service_id` filtering. No relation: `not_found` (404), unchanged.
2. **`POST /v1/hosts/{id}/snapshot`** is allowed for the same set of users.
3. Unchanged: services list, service get, probe, health history and health-check edits follow v1.1 item 4 (a `metrics` share gets 403; a `deploy` share is limited to its own project's services). `service_id` on a process row may name a service the caller cannot open; clients must treat a 403/404 on that service as normal.

## v1.2 service names (2026-10-14, Joe: "service name is meaningless")

1. **Service** gains `"display_name": string | null` (set by people; 1–64 printable characters, trimmed) and `"owner_user": string | null` (the account owning the listening socket, as reported by the agent).
2. **`PATCH /v1/services/{id}`**, body `{"display_name": "<name>" | null}`, sets or clears the name; returns the updated Service. Permission = the *edit* capability of spec-shared-hosts §4 (owner admin+, or a `deploy`-share admin for its own services). Audit action `service.rename` (detail: old → new). `display_name` is unique per host, case-insensitive; a duplicate is `conflict`.
3. The name survives rediscovery: services stay keyed by (host_id, discovered `name`), and `display_name` is never overwritten by the agent.
4. Suggested label for clients: `display_name` → else the discovered `name` unless it is `port-<n>` → else `port <n> · <owner_user>` (or `port <n>` when `owner_user` is null).

## v1.3 project services (2026-10-14, approved spec `docs/spec-project-services.md`)

These take precedence over earlier sections for the routes they name. v1.2 is implemented in the same release.

1. **`GET /v1/projects/{id}/services`**: the caller must be a member (any role) of project `id`; otherwise `not_found`.
   - **Rows:** every service on hosts owned by `id` (whatever the service's `project_id`), plus services with `project_id = id` on hosts shared with `id` at level `deploy`. Services with `project_id = id` on a host shared with `id` at level `metrics` are not returned.
   - **Row:** `Service` (with the v1.1 and v1.2 fields) plus `"host_name"`, `"host_status"`, and `"project_name"` (the name of the service's project).
   - **Query:**
     - `q`: case-insensitive substring over `display_name`, `name`, `kind`, `host_name`, `owner_user`, and ports as decimal text. Trimmed; empty means no filter; more than 100 characters → `bad_request`. `%`, `_` and `\` match literally.
     - `host_id`: a UUID of a host that the row rules reach for this project; otherwise `bad_request`.
     - `sort` ∈ `name` (by `lower(coalesce(display_name, name))`), `host` (host name), `kind`, `status` (`health.status`: up, down, unknown; then name), `last_seen` (`last_seen_at`). Default `name`.
     - `dir` ∈ `asc`, `desc`. Default `asc`; for `sort=last_seen` the default is `desc`.
     - `limit` 1–200, default 50.
     - `cursor` (opaque).
     - Any other value → `bad_request`.
   - **Ordering:** ties are broken by `id` ascending. `NULL`s sort last in both directions.
   - **Payload:** `{"items":[...], "next_cursor": "<opaque>"|null, "prev_cursor": "<opaque>"|null, "total": <int>}`. `total` counts every matching row and is recomputed per request.
   - **Cursors:** a cursor is bound to the `q`, `host_id`, `sort`, and `dir` it was issued for. Reusing it with different values → `bad_request` "cursor does not match query". Cursors are offset-based: a row inserted or deleted between pages may be skipped or repeated.
2. `GET /v1/hosts/{id}/services` is unchanged apart from the v1.2 fields on each row.
3. Every row returned by (1) is a service the caller may read with `GET /v1/services/{id}`; (1) never widens access.

## v1.4 OAuth for MCP (2026-10-14, approved spec `docs/spec-mcp-oauth.md`)

The full contract is `docs/contracts/oauth-v1.md` (frozen). Changes to this API:

1. **Audience rule:** on every `/v1/*` route, a token of session kind `mcp_access` or `mcp_refresh` → 401 `invalid_token` (oauth-v1 §8). `api_delegated` tokens act as their user; audit rows they cause carry `via='mcp'`.
2. **New console-only routes** (they need a `console` session; other kinds → 401):
   - `GET /v1/oauth/requests/{id}`, `POST /v1/oauth/requests/{id}/approve`, `POST /v1/oauth/requests/{id}/deny` (oauth-v1 §3.1);
   - `GET /v1/me/grants`, `DELETE /v1/me/grants/{id}` (oauth-v1 §11).
3. **Device flow:** `POST /v1/auth/device/token` issues an MCP-audience `mcp_access` token (oauth-v1 §9).
4. **Audit actions:** `oauth.client_register`, `oauth.authorize`, `oauth.token_revoke`, `oauth.refresh_reuse`.
5. **Cut-over:** legacy `mcp` sessions are revoked by migration 0005.
6. **v1.4.1:** the device-approval routes (`GET /v1/auth/device/{user_code}`, `/approve`, `/deny`) need a `console` session; other kinds → 401. Other v1.4.1 changes are in oauth-v1 "v1.4.1 amendments".

## v1.5 project invite links (2026-10-14, approved spec `docs/spec-project-invites.md`)

Types: `Invite {"id","role","created_by","created_at","expires_at","max_uses","uses","revoked_at"}`. An invite is **usable** when `revoked_at` is null, `expires_at` > now, and `uses` < `max_uses`.

| Method | Path | Who | Body | Result |
|---|---|---|---|---|
| POST | `/v1/projects/{id}/invites` | admin+ | `{"role":"admin"\|"viewer","expires_in_sec"?:3600..2592000 (default 604800),"max_uses"?:1..50 (default 1)}` | `Invite` + `"token"` + `"url"`, 201. Both appear **only here**. |
| GET | `/v1/projects/{id}/invites` | admin+ | — | list of `Invite`, newest first, never the token. Includes unusable invites. |
| DELETE | `/v1/projects/{id}/invites/{invite_id}` | admin+ | — | `null`; sets `revoked_at` (idempotent). An invite of another project → `not_found`. |
| POST | `/v1/invites/lookup` | any signed-in console user | `{"token"}` | `{"project_id","project_name","role","already_member":bool}` |
| POST | `/v1/invites/accept` | any signed-in console user | `{"token"}` | `{"project_id","role"}`, 200 |

1. **Token:** 43-character unpadded base64url (256 bits), stored as SHA-256 and compared by hash. `url` is exactly `<BOT_API_CONSOLE_ORIGIN>/invite/<token>`. The token is only ever sent in request bodies to the API.
2. **Validation:** `role` `owner` or any other value → `bad_request`. Values out of range → `bad_request`. Viewer → `forbidden`; non-member → `not_found` (general rule).
3. **Lookup and accept:** a token that is unknown, malformed, expired, revoked, or used up → `not_found` with one identical body for all of them. Lookup never changes state.
4. **Accept** runs in one transaction that locks the invite row (`SELECT … FOR UPDATE`):
   - if the caller is already a member → 200 with their current role; `uses` is unchanged and the role is never changed;
   - otherwise it inserts the membership with the invite's role and increments `uses`.
   Concurrent accepts never exceed `max_uses`.
5. **Session kinds:** lookup and accept need a `console` session; other kinds → 401.
6. **Rate limit:** lookup and accept together: 30/min per user and 60/min per source IP, in memory → new envelope error code `rate_limited` with HTTP 429 (added to the error table by this version).
7. **Audit:** `invite.create` (role, max_uses, expires_at), `invite.revoke`, `invite.accept` (invite id, user id). No audit row contains the token.
8. **Deletion:** deleting a project deletes its invites.
9. **Unchanged:** `POST /v1/projects/{id}/members` by email, and every other route.

## v1.6 project catalog, programs (2026-10-15, approved spec `docs/spec-project-catalog.md`, wave 1)

Additive. Container (`image`) entries, `secret_env` and the `docker run` form are wave 2: until then they are refused with the new envelope code **`not_implemented` (HTTP 501)**.

### Objects

```jsonc
CatalogEntry {"id","project_id","name","kind":"program","spec":ProgramSpec,"spec_hash","command_display",
              "created_by","created_at","updated_at","my_actions":["run","stop","restart","logs","status"]}
ProgramSpec  {"dir","exec","args":[string],"shell":bool,"run_as","env":{KEY:value},"port":int|null,
              "restart":"on-failure"|"no"}
CatalogGrant {"subject":"role:viewer"|"role:admin"|"user:<uuid>","actions":[Action]}   // Action ∈ run|stop|restart|logs
Approval     {"entry_id","entry_name","project_id","project_name","host_id","spec_hash","command_display",
              "dir","run_as","shell","status":"pending"|"approved","requested_by","requested_at",
              "approved_by","approved_at"}
ProgramStatus {"unit","active_state","sub_state","main_pid":int|null,"started_at":string|null,"ports":[int]}
ProgramLogs  {"unit","lines":[string],"truncated":bool}
HostPrograms {"enabled":bool,"run_as":[string],"allow_shell":bool,"policy_hash":string}   // from the agent's hello; null when the agent reports none
```

- `name`: `^[a-z0-9][a-z0-9-]{0,47}$`, unique per project, immutable (rename = delete + create).
- `my_actions` is what the caller may do on that entry. `status` is included whenever any action is.
- `command_display` is the argv re-joined with POSIX quoting (or the raw line in shell mode). Display only.
- `spec_hash` is lowercase hex SHA-256 of the canonical JSON of `{"kind","spec"}` (keys sorted, no whitespace).
- `Host` gains `"programs": HostPrograms|null`. `Service` gains `"catalog_entry": string|null` (the entry name when `source='owned'`).

### Writing a program entry

Create and replace take `{"name","kind":"program","command":string,"shell":bool,"dir","run_as","env"?,"port"?,"restart"?}` (`name` only on create).
1. **`command`** (1–4096 bytes, one line) is split into argv on the server with POSIX shell-word rules: single quotes, double quotes and backslash escapes are honoured; nothing else is interpreted.
2. With `shell=false`, the line is refused with `bad_request` and a message naming the feature if it contains, outside quotes: `|`, `&`, `;`, `<`, `>`, `$`, a backquote, `*`, `?`, `[`, `(`, `)`, `{`, `}`, `~` at word start, or a newline. A first word `cd` is refused ("use the working directory field").
3. Leading words of the form `KEY=value` (KEY matching the env key rule) are moved into `env`; a duplicate key is `bad_request`. The next word is `exec`; the rest are `args`.
4. With `shell=true`, nothing is split: `exec` = `/bin/sh`, `args` = `["-c", <line>]`.
5. **`exec`** is an absolute path or a bare name matching `^[A-Za-z0-9._+-]{1,128}$`; absolute paths match `^/[A-Za-z0-9._+/-]{1,255}$` with no `..` segment. `args`: ≤ 32, each ≤ 4096 bytes, no NUL or newline.
6. **`dir`**: absolute, ≤ 255 bytes, no `..` segment, no NUL, no newline.
7. **`run_as`**: `^[a-z_][a-z0-9_-]{0,31}$`, not `root`.
8. **`env`**: ≤ 64 keys; key `^[A-Z_][A-Z0-9_]{0,63}$`; value ≤ 4096 bytes, no NUL or newline. A key matching `(?i)(password|passwd|token|secret|credential|api[_-]?key|private[_-]?key)` is `bad_request` ("use secret_env", which is wave 2). `PATH` and `HOME` are reserved (`bad_request`).
9. `port` 1–65535 or null; `restart` default `on-failure`.
10. `secret_env` present, or `kind` other than `program` → `not_implemented`.

The API does not check host paths or accounts; the host policy and helper do (agent-protocol v1.3).

### Routes

| Method | Path | Who | Body | Result |
|---|---|---|---|---|
| GET | `/v1/projects/{id}/catalog` | viewer+ | — | `{"items":[CatalogEntry]}`; viewers see only entries where `my_actions` is non-empty |
| POST | `/v1/projects/{id}/catalog/parse` | owner | `{"command","shell"}` | `{"exec","args","env","command_display"}` or `bad_request` (rules 1–5; the preview for the form) |
| POST | `/v1/projects/{id}/catalog` | owner | create body | CatalogEntry, 201; `conflict` if the name exists |
| GET | `/v1/projects/{id}/catalog/{name}` | viewer+ with any action | — | CatalogEntry |
| PUT | `/v1/projects/{id}/catalog/{name}` | owner | replace body | CatalogEntry. A changed `spec_hash` voids every host approval of the entry. |
| DELETE | `/v1/projects/{id}/catalog/{name}` | owner | — | `null`. Running units are not stopped (stop first); approvals and grants are deleted. |
| GET | `/v1/projects/{id}/catalog/{name}/permissions` | owner | — | `{"grants":[CatalogGrant]}` |
| PUT | `/v1/projects/{id}/catalog/{name}/permissions` | owner | `{"grants":[CatalogGrant]}` | the stored grants. A `user:` subject must be a current member (else `bad_request`); ≤ 100 grants. |
| GET | `/v1/hosts/{id}/catalog-approvals` | admin+ of the host's owning project | — | `{"items":[Approval]}` (pending and approved; voided ones are gone) |
| POST | `/v1/hosts/{id}/catalog-approvals` | admin+ of the host's owning project | `{"entry_id","spec_hash"}` | Approval; `conflict` if `spec_hash` is no longer the entry's current hash |
| DELETE | `/v1/hosts/{id}/catalog-approvals/{entry_id}` | admin+ of the host's owning project | — | `null` |
| POST | `/v1/projects/{id}/catalog/{name}/run` · `/stop` · `/restart` | grant for that action | `{"host_id","idempotency_key"}` | ProgramStatus, or 202 PendingConfirmation (below) |
| POST | `/v1/projects/{id}/catalog/{name}/logs` | grant `logs` | `{"host_id","lines"?:1..1000 (default 200)}` | ProgramLogs |
| POST | `/v1/projects/{id}/catalog/{name}/status` | any grant | `{"host_id"}` | ProgramStatus |
| POST | `/v1/confirmations/{confirmation_id}` | the same user | `{}` | the result the original call would have returned |

**Default grants** of a new entry: `role:admin` → run, stop, restart, logs; `role:viewer` → logs. The owner always has every action and cannot be listed as a subject.

**Action checks, in order** (the first failure answers):
1. The caller is a member of project `{id}` (`not_found`) with a grant for the action (`forbidden`).
2. Host relation: the host is owned by `{id}`; or it is shared with `{id}` at level `deploy` **and** has an approval for (entry, host) with the entry's current `spec_hash`. Otherwise `not_found` if the host is not visible to the project at all, `forbidden` for a `metrics` share, and for a `deploy` share without a valid approval: `forbidden` with message "waiting for the host owner's approval" — this upserts a pending Approval (requested_by = caller) for the current `spec_hash`.
3. Host policy: `Host.programs` is non-null, `enabled`, lists `run_as`, and allows shell when `shell=true` — otherwise `forbidden` with the reason. Host offline → `unavailable`.
4. **Confirmation (D25):** if the caller's session kind is `api_delegated` (a call through MCP), run/stop/restart do nothing and answer **202** `{"confirmation_id","plan","expires_at"}`. `plan` is a sentence such as "will restart program tra-backend (pnpm run dev, as joe) on pi1". The id is 43-char base64url, stored hashed, single use, valid 5 min, bound to the user, route, entry `spec_hash` and body. `POST /v1/confirmations/{confirmation_id}` re-runs checks 1–3 and then acts; an unknown, used, expired or foreign id → `not_found`; a changed `spec_hash` → `conflict`. Console sessions skip this step. logs and status never need it.
5. **Idempotency:** run/stop/restart (and the confirm call) require `idempotency_key` (1–128 chars `[A-Za-z0-9._:-]`). The server stores (user, key) → request hash and response for 24 h. The same key with the same request returns the stored response without acting; with a different request → `conflict`.
6. The task goes to the agent (agent-protocol v1.3) and waits up to 30 s; outcomes map as in v1.0.1 item 5, plus `task_reject` `policy_denied` → `forbidden` and agent `error_code` `policy_denied` → `forbidden`.

**Audit:** `catalog.create`, `catalog.update` (old and new `spec_hash`), `catalog.delete`, `catalog.permissions`, `catalog.approve`, `catalog.approval_revoke`, `program.run`, `program.stop`, `program.restart` (host, entry, outcome; `via='mcp'` from delegated tokens), `program.confirmation_issued`. Reads (logs, status) are not audited.

**Owned services:** a `services` report entry with `owner` (agent-protocol v1.3) is stored with `source='owned'`, `name` = the entry name, `catalog_entry` = the entry name, and `project_id` = the project whose slug the agent reports. If no such project/entry exists, the item is stored as `discovered` with its unit name.

**Migration** 0007 adds the catalog, grants, approvals, confirmations and idempotency tables, `hosts.programs` (jsonb), and `services.catalog_entry`, with `deploybot_api` grants in the house style and a hand-run down script.

### v1.6.1 amendments (2026-10-15, from the wave 1 review)

1. **Confirm body:** `POST /v1/confirmations/{confirmation_id}` takes `{"idempotency_key"}` (rule 5 already required it; the table's `{}` was wrong).
2. **Environment that changes what runs is refused** (`bad_request`, "this variable changes what the program runs"): keys starting `LD_` or `DYLD_`, and `NODE_OPTIONS`, `NODE_PATH`, `BASH_ENV`, `ENV`, `IFS`, `PYTHONPATH`, `PYTHONSTARTUP`, `PERL5OPT`, `PERL5LIB`, `RUBYOPT`, `RUBYLIB`. This applies to hoisted `KEY=value` words too.
3. **Approvals show the environment:** `Approval` gains `"env":{KEY:value}` and `"exec","args"`, so the host owner sees everything that will run.
4. **Idempotency is reserved before acting:** the server inserts the (user, key, request hash) row first; a second request with the same key while the first is still running → `conflict` ("request in progress"); after the outcome the stored response is filled in. A failed dispatch stores its error response too, so a retry with the same key replays it.

## v1.7 service presence and views (2026-10-15, approved spec `docs/spec-services-view.md`; additive)

1. **`Service` gains `"gone_at"`**: RFC 3339 time or `null`. `null` means the service was in its host's latest services report (`hello.services` or a `services` frame).
2. **Ingest:** every services report from a host is that host's full set. In the same transaction as the upsert, the server sets `gone_at = <report time>` on that host's rows that are not in the report and still have `gone_at = null`, and sets `gone_at = null` on every reported row. Rows of other hosts are never touched. A host that sends no report changes nothing. `display_name`, health checks and ids are unaffected.
3. **`GET /v1/projects/{id}/services`** gains the query parameter `view`:
   - `all` (default): every row, as in v1.3.
   - `deploybot`: rows with `source` in (`owned`, `declared`), gone or not.
   - `deploybot_and_discovered`: the `deploybot` rows plus rows with `source = 'discovered'` and `gone_at IS NULL`.
   - Any other value → `bad_request`.
   - `q`, `host_id`, `sort`, `dir`, `limit`, `cursor` and `total` apply within the view. A cursor carries its view; using it with a different `view` → `bad_request`.
   - `sort=status`: rows with `gone_at` set come after all rows with `gone_at = null`, for both values of `dir`; within each group the v1.3 order applies.
4. Other routes are unchanged; `GET /v1/hosts/{id}/services` and `GET /v1/services/{id}` simply include `gone_at`.
5. Migration `0008_service_gone.sql` backfills: for each host, rows whose `last_seen_at` is earlier than that host's greatest `last_seen_at` get `gone_at = last_seen_at`.

## v1.8 catalog images (2026-10-15, approved spec `docs/spec-catalog-images.md` rev 3, wave 2a; additive)

`kind:"image"` entries are now accepted. `not_implemented` remains only for managed files (wave 2b). The `docker run` paste prefill is console-side; the API has no parse route for it.

### Objects

```jsonc
CatalogEntry   // kind "program" unchanged; for kind "image": "spec":ImageSpec, "command_display" = the image reference
ImageSpec {"kind":"service"|"job","image":string,"command":[string]|null,"entrypoint":[string]|null,
           "ports":[{"host":int,"container":int,"public":bool}],"env":{KEY:value},"env_sets":[string],
           "secret_env":{KEY:"<set>.<KEY>"},"volumes":[{"name":string,"target":string,"read_only":bool}],
           "restart":"no"|"on-failure"|"unless-stopped","user":string,"healthy_after_sec":int,
           "memory_mb":int|null,"timeout_sec":int}
ImageDeploy {"id","entry_id","host_id","digest","spec_hash","outcome","exit_code":int|null,
             "started_at","finished_at","by":"<user uuid>","via":"console"|"mcp"}
ImageStatus {"container":string|null,"state":"running"|"exited"|"created"|"paused"|"restarting"|"dead"|"missing",
             "exit_code":int|null,"restart_count":int,"started_at":string|null,"finished_at":string|null,
             "digest":string|null,"ports":[int]}
EnvSet      {"name","keys":[{"key","is_secret":bool,"value":string|null}],"updated_at","updated_by"}   // value only when !is_secret
Registry    {"host","username","updated_at","updated_by"}
Outcome     ∈ succeeded|unchanged|failed|timeout|rolled_back|rollback_failed|image_unavailable|forbidden_spec|conflict
```

- `HostPrograms` gains `"images":bool,"docker":bool` (from the agent's hello).
- `Service` gains `"container_name":string|null` and `"image_digest":string|null`; owned image services have `catalog_entry` set and `kind:"container"`.
- `CatalogGrant` actions gain **`deploy`** (deploy, redeploy, job run, rollback, remove). New image entries default to owner/admin `[run,stop,restart,logs,deploy]`, viewer `[logs]`. `my_actions` may include `deploy`.

### Writing an image entry

Create/replace take `{"name","kind":"image","spec":ImageSpec}` (`name` on create only). Validation (`bad_request` with the field named, never echoing a value):
1. `name` as v1.6, and additionally must not end with `-` or `-prev`.
2. `image`: a Docker reference (`[registry/]path[:tag][@sha256:<64 hex>]`), ≤ 255 bytes, lowercase path; a reference with neither tag nor digest is stored with `:latest` appended.
3. `command`, `entrypoint`: null or ≤ 32 strings, each ≤ 4096 bytes, no NUL/newline.
4. `ports`: ≤ 16; host/container 1–65535; host ports unique within the entry.
5. `env`: the v1.6 item 8 rules (including the secret-looking-key refusal) and the v1.6.1 denylist.
6. `env_sets`: ≤ 8 names of sets in the **same project** (`^[a-z0-9][a-z0-9-]{0,47}$`); unknown → `bad_request`.
7. `secret_env`: ≤ 64; key as env; value `<set>.<KEY>`, split at the first `.`, set in the same project and in `env_sets` or not (either is allowed), KEY present in that set; unknown → `bad_request`.
8. `volumes`: ≤ 8; `name` `^[a-z0-9][a-z0-9-]{0,47}$` (the host volume is `<project-slug>-<name>`); `target` absolute, ≤ 255 bytes, no `.`/`..` segment; targets unique.
9. `restart`: default `unless-stopped` for services; forced `no` for jobs.
10. `user`: empty, a name `^[a-z_][a-z0-9_-]{0,31}$`, a positive uid, or `name|uid:name|gid`; uid/gid 0, `root` in either position and leading-zero numbers are refused.
11. `healthy_after_sec` 5–600 (default 30, service only); `timeout_sec` 10–3600 (default 600, job only); `memory_mb` null or 16–65536.
12. Env precedence when resolving: `env_sets` in order < `secret_env` < `env`.

`spec_hash` for image entries = SHA-256 of canonical `{"kind","spec"}` **plus** `"env_keys": {<set>: sha256(sorted key names joined by "\n")}` for every referenced set, so a key added to or removed from a set changes the hash (and voids shared-host approvals). Values never enter the hash.

### Routes

| Method | Path | Who | Body | Result |
|---|---|---|---|---|
| POST | `/v1/projects/{id}/catalog/{name}/deploy` | grant `deploy` | `{"host_id","force"?:bool,"idempotency_key"}` | `{"deploy":ImageDeploy,"status":ImageStatus,"lines":[string]}` |
| POST | `/v1/projects/{id}/catalog/{name}/rollback` | grant `deploy` | `{"host_id","digest","idempotency_key"}` | same |
| POST | `/v1/projects/{id}/catalog/{name}/remove` | grant `deploy` | `{"host_id","idempotency_key"}` | `{"status":ImageStatus}` |
| GET | `/v1/projects/{id}/catalog/{name}/deploys?host_id=` | any grant | — | `{"items":[ImageDeploy]}` newest first, ≤ 50 |
| GET | `/v1/projects/{id}/env-sets` | admin+ | — | `{"items":[EnvSet]}` |
| GET / PUT / DELETE | `/v1/projects/{id}/env-sets/{set}` | admin+ | PUT `{"dotenv":string}` | EnvSet / EnvSet / `{}` |
| PATCH | `/v1/projects/{id}/env-sets/{set}/keys/{key}` | admin+ | `{"is_secret":bool}` | EnvSet |
| GET | `/v1/projects/{id}/registries` | admin+ | — | `{"items":[Registry]}` |
| PUT / DELETE | `/v1/projects/{id}/registries/{host}` | admin+ | PUT `{"username","token"}` | Registry / `{}` |

- run/stop/restart/logs/status (v1.6 routes) dispatch by kind; for images, status/run/stop/restart return `ImageStatus`, logs return `{"container","lines","truncated"}`.
- Deploy/rollback/remove follow the v1.6 check order (permission → host relation/approval → `HostPrograms.images && docker` else `bad_request` "this host does not run containers" → D25 confirmation for `api_delegated` → idempotency) and additionally: one in-flight deploy/rollback/remove per (host, entry) → `conflict`. `rollback.digest` must be one of the last 3 distinct `succeeded`/`unchanged` digests for (entry, host) → else `bad_request`. Outcomes are in the 200 body (`deploy.outcome`), not HTTP codes; only request-level failures use envelope errors.
- D25 `plan` for deploy/rollback: "will deploy <entry> (<image or digest>) on <host>"; it never contains env values.
- **dotenv grammar** (PUT): UTF-8, ≤ 256 KiB, ≤ 256 keys. Each line is blank, a `#` comment (after optional whitespace), or `[export ]KEY=value`. KEY as env rule and denylist (the secret-looking-key refusal does **not** apply: these are secrets). value is the rest of the line, optionally wrapped in one pair of matching `'` or `"` (removed); no escapes, no interpolation, no NUL; a value ≤ 4096 bytes. Duplicates or malformed lines → `bad_request` listing `"line N"` and the key if parsed, never a value. PUT replaces the set; every key becomes `is_secret:true`. *(v1.9.1, 2026-10-17, Joe: a key that already exists in the set keeps its `is_secret`; only keys new to the set start `is_secret:true`. Keys left out of the PUT are removed as before.)* *(v1.19: `mode` `create` and `merge` amend this; "replaces" holds for `replace`.)* `DELETE` of a set referenced by any entry → `conflict`.
- Registry `{host}`: a registry hostname[:port], lowercase; `username` ≤ 255, `token` ≤ 4096, no CR/LF/NUL. GET never returns tokens.
- Secret values and tokens are AES-256-GCM encrypted with `BOT_SECRETS_KEY` (key_version), a random 96-bit nonce per ciphertext, associated data `project_id|set|key` (or `project_id|registry|host`); they are decrypted only to build an `image_deploy`/`image_rollback` task for a host of the entry's project (or an approved shared host), and only the registry whose host equals the image reference's registry host is attached.
- No MCP-facing route returns env values; there are no MCP tools for env sets or registries.

**Audit:** `catalog.deploy`, `catalog.rollback`, `catalog.remove` (entry, host, digest, outcome, `via`; *v1.9.1, 2026-10-17: the row's `error_code` is the outcome when it is not `succeeded` or `unchanged`*), `env_set.replace`, `env_set.key_visibility`, `env_set.delete` *(v1.19 adds `env_set.merge`, item 3)*, `registry.put`, `registry.delete` — key names, set names and registry hosts only.

### v1.8.1 amendment (2026-10-16, Joe approved; from the wave 2a browser smoke)

`ImageStatus.state` gains **`unknown`**: the API did not receive the container's state in time (a deploy or rollback whose task ran past its budget, outcome `timeout`). With `unknown`, `container`, `exit_code`, `started_at`, `finished_at` and `digest` are null, `restart_count` is 0 and `ports` is `[]`. An empty string is never sent. Consumers show it as "unknown".

### v1.8.2 amendment (2026-10-16, Joe approved; from the dev console after the wave 2a cleanup)

`view=deploybot` (and so `deploybot_and_discovered`) no longer lists an **owned** row that is gone **and** whose `catalog_entry` no longer exists in the row's project: nothing can start it again. Such a row stays in the database and in `view=all`, with its `display_name` and health checks. If an entry with the same name is created and deployed, the next report clears `gone_at` and the row is listed again. Declared rows, owned rows with `gone_at = null`, and owned rows with `catalog_entry = null` are unchanged. `total` and cursors follow the narrower set. Before (v1.7): `deploybot` = `source` in (`owned`, `declared`), gone or not.

## v1.9 managed files (2026-10-16, approved spec `docs/spec-catalog-files.md` rev 1, wave 2b; additive)

The v1.8 line "`not_implemented` remains only for managed files" no longer applies: `files` is accepted in ImageSpec.

### Objects

```jsonc
ProjectFile  {"name","is_secret":bool,"size":int,"sha256":string|null,"updated_at","updated_by"}   // sha256 (hex of the content) only when !is_secret
ProjectFileContent {"name","content":string,"size":int,"sha256":string,"updated_at","updated_by"} // plain files only
ImageSpec    gains "files":[{"file":string,"target":string}]   // default []
```

- `HostPrograms` gains `"files":bool` (from the agent's hello, agent-protocol v1.5); absent = false.

### Project files

1. **Name:** `^[a-z0-9][a-z0-9._-]{0,63}$`, not `.` or `..`.
2. **Content:** valid UTF-8, 1–65536 bytes, no NUL. Secret content is stored as AES-256-GCM ciphertext with `key_version` (the env-set key, `BOT_SECRETS_KEY_FILE`); plain content as text. At most **64 files per project** (a new name beyond that → `bad_request`).
3. **Routes** (owner/admin of the project, **console sessions only**: an `api_delegated` token → `forbidden` before any decrypt; `mcp_access` / `mcp_refresh` tokens are already 401 `invalid_token` on every `/v1` route by the audience rule; a non-member → `not_found`):

| Method | Path | Body | Payload |
|---|---|---|---|
| GET | `/v1/projects/{id}/files` | — | `{"items":[ProjectFile]}` sorted by name, not paginated |
| GET | `/v1/projects/{id}/files/{name}` | — | `ProjectFileContent`; a secret file → `forbidden` |
| PUT | `/v1/projects/{id}/files/{name}` | `{"content":string,"secret":bool}` (`secret` omitted = `true`) | `ProjectFile`; creates or replaces content and flag |
| DELETE | `/v1/projects/{id}/files/{name}` | — | `null`; `conflict` listing the entry names while any image entry of the project references it |

   Errors never echo content. An unknown name on GET/DELETE → `not_found`.
4. **Audit:** `file.put` (`name`, `is_secret`, `size`), `file.delete` (`name`). Never content or `sha256` of a secret file.

### Writing an image entry: rule 13

13. `files`: ≤ 16 rows. `file` must name a file of the **same project** (unknown → `bad_request`), and each `file` appears at most once per entry (a slot holds one copy per name). `target`: absolute, ≤ 255 bytes, normalised (no empty, `.` or `..` segment, no trailing `/`), not `/`, not `/proc`, `/sys`, `/dev` or under them; unique among `files` targets and `volumes` targets; not under a volume target, and no volume target under it.

`spec_hash` covers `files` as written (names and targets), as part of `spec`. File content never enters `spec_hash`, so a content change does not void a shared-host approval.

### Deploy and rollback

- The API resolves each `spec.files[i].file` to its current content when it builds an `image_deploy` / `image_rollback` task (agent-protocol v1.5). *(v1.9.1, 2026-10-17: the API still sends the current content on every rollback. When the digest is the entry's kept `-prev` container, the agent restores that container with its own previous files and spec instead (agent-protocol v1.5.2).)* A file deleted since the entry was saved → `bad_request` "file <name> no longer exists", and no task is sent.
- The v1.4.1 frame-size check includes the resolved files: an oversized frame → `bad_request` "the resolved environment and files are too large for one task".
- `GET` of a catalog entry and task records show `files` as names and targets only. MCP `list_catalog` shows file names only (targets are dropped, as for volumes).

### Env-set values and redaction (Joe 2026-10-16, from the pi3 mirror)

1. **dotenv values are literal:** `$` and `\` are allowed and taken as-is (no escapes, no interpolation means nothing is interpreted). NUL is still refused, and the 4096-byte value limit stays. Inline `env` in an ImageSpec keeps the v1.6 item 8 rules.
2. **Image tasks send `secret_keys`** (agent-protocol v1.5), and the API's own redaction of image results and logs uses the same secret-only set: secret env-set values after precedence, the registry token, and secret-file items. Structured fields of `ImageStatus`, `ImageDeploy`, `outcome`, `digest` and `exit_code` are never redacted. Only free-text `lines` are. *(v1.9.1: the API's own exact-value pass uses the agent's marker `[REDACTED]`; a refused file delete is audited as `file.delete` (`name`, `outcome`:`"conflict"`); a completed one adds `outcome`:`"deleted"`.)*

### Migration

`0010_project_files.sql` (+ hand-run `.down.sql`): table `app.project_files` (`project_id` uuid FK → projects ON DELETE CASCADE, `name`, `is_secret`, `content_plain` text NULL, `nonce` bytea NULL, `content_cipher` bytea NULL, `key_version` int NULL (the env-set sealing scheme: a fresh 12-byte nonce per write, AAD `project_id|file|name`), `sha256` text, `size` int, `updated_by` uuid, `updated_at` timestamptz; PK `(project_id, name)`; CHECK exactly one of `content_plain` / `content_cipher` per `is_secret`). Grants to `deploybot_api` as for `app.env_values`.


## v1.10 health-check edits over MCP (2026-10-18, approved spec `docs/spec-health-check-editor.md` rev 1; additive)

1. **Body:** `PUT /v1/services/{id}/health-checks` takes `{"checks":[HealthCheck without id/service_id],"idempotency_key"?}`. `idempotency_key` (v1.6 rule 5 format) is **required** for an `api_delegated` session and ignored for a console session.
2. **Console sessions:** unchanged; the set is replaced at once and pushed as `config_update`.
3. **`api_delegated` sessions (D25):** after the existing checks (permission, share rules, body rules: max 10, port in `Service.ports`, protocol/path/interval/expect), nothing changes and the answer is **202** `{"confirmation_id","plan","expires_at"}`. `plan` lists protocol, port, path and interval only: "will set 2 health checks on <service label> (<host>): tcp 443, http 8080 /health every 60 s", or "will remove all health checks from <service label> (<host>)". When the set has a tcp and an http check on the same port, the plan adds "(tcp <port> is redundant with http <port>)"; the set is still applied as given.
4. **Binding:** the confirmation is bound to the user, the service, a hash of the request body, and a hash of the service's check set at issue time; 5-minute expiry; single use; the id has the same format as catalog confirmations.
5. **Confirm:** `POST /v1/confirmations/{confirmation_id}` (`{"idempotency_key"}`) re-runs permission and share checks; the check set changed since issue → `conflict`; unknown, used, expired or foreign id → `not_found`; otherwise it replaces the set, pushes `config_update`, and returns the same body as the console PUT (`{"checks":[HealthCheck]}` as today).
6. **Audit:** `health_checks.replace` as today (`via='mcp'` for delegated), plus `health_checks.confirmation_issued` (service, host, check count). No path query strings are added; paths are stored as given.
7. **Migration 0011** (+ hand-run `.down.sql`): `app.service_confirmations` (`token_hash` bytea PK, 32 bytes; `user_id` uuid; `project_id` uuid; `service_id` uuid FK → `app.services` ON DELETE CASCADE; `action` text CHECK = `'health_checks'`; `request_hash` bytea 32; `current_hash` bytea 32; `checks` jsonb NOT NULL (an array: the normalized request checks in request order, applied on confirm, never returned); `idempotency_key` text; `created_at`, `expires_at` timestamptz; `used_at` timestamptz NULL). Grants to `deploybot_api` as for `app.catalog_confirmations`. The confirm route looks an id up in `catalog_confirmations` first, then `service_confirmations`.
8. **MCP:** a new mutating tool `set_health_checks` (`service_id`, `checks`, `idempotency_key`, all required) issues the plan through this route; the existing `confirm` tool applies it with the same `idempotency_key`, as for the catalog tools. The tool checks `expect_status_min`/`max` within 200–399 like the API. A read-only tool `get_health_checks` (`service_id`) returns the service's current checks from `GET /v1/services/{id}` (Joe 2026-10-18), so a client reads the set before proposing a replacement.
9. **Amendment (Joe 2026-10-18, from the w17 worker notes):** item 7 gains the `checks` column; item 8 takes the caller's `idempotency_key` (rev 1 said the tool generates it, which left the plan unconfirmable) and the 200–399 expect bounds. From the w17 security review: in `plan` the service label and each HTTP path are Go-quoted (`on "swag" (pi3): tcp 443, http 8080 "/health" every 60 s`), and a disabled check ends with ` (disabled)`; confirm's compare, mark-used and replace run in one transaction holding the service row lock.

## v1.10.1 service rows of revoked hosts, and ownership that ends (2026-10-20, approved spec `docs/spec-service-rows.md` rev 1)

1. **Revoke marks rows gone:** every path that sets a host's `revoked_at` (`DELETE /v1/hosts/{id}/credential`, project soft delete) also sets `gone_at = <revoke time>` on that host's service rows whose `gone_at` is null, in the same transaction. Migration `0012_revoked_host_rows.sql` backfills `gone_at = hosts.revoked_at` for rows of hosts revoked earlier (no schema change; the down script is a no-op).
2. **Views:** `view=deploybot` and `view=deploybot_and_discovered` exclude rows whose host is revoked. `view=all` (default) still returns them, now with `gone_at` set. `total` and cursors follow the view.
3. **Ownership ends with the report:** when a services report places an item as `discovered` (no owner, or an owner whose catalog entry no longer exists) and the existing row for that `(host_id, name)` is `owned`, the row becomes `source = discovered`, `catalog_entry = null`, `project_id` = the host's project. Its `id`, `display_name` and health checks are kept. An owned report still upgrades a discovered row to owned; `declared` rows are unchanged by reports. Before: the row stayed `owned` with its old `catalog_entry`.

## v1.11 Docker health status (2026-10-18, approved spec `docs/spec-docker-health.md` rev 1; additive)

1. **Ingest:** accepts the agent-protocol v1.6 docker health sample only from a host whose `hello.programs.docker_health` is true, and stores it in `metrics.health_results` with `protocol='docker'`, `check_id`, `port`, `http_status` and `latency_ms` NULL. No migration.
2. **Config:** `config.docker_health: true` is sent (in `hello_ok` and `config_update`) only to a host that advertised `hello.programs.docker_health: true`.
3. **Precedence (Joe 2026-10-18, "Docker wins"):** `Service.health` derives from the latest docker row when one is at most 2 minutes old; otherwise from the latest non-docker row, as before (`unknown` when none or stale). Docker `success` → `up`, `unhealthy` → `down`.
4. **`Service.health`** gains `"source": "docker"|"check"|null` (the kind of row the status came from; `null` when there is no row). `latency_ms` is null for docker. The project services list sorts by the derived status as before.
5. **Health history** (`GET /v1/services/{id}/health`, MCP `service_health_history`) includes docker rows: `protocol:"docker"`, `check_id`, `port`, `http_status`, `latency_ms` null, `result` `success|unhealthy`.
6. **Console and MCP:** the health badge says the source; the health-check dialog notes that the checks apply only when Docker reports nothing; MCP passes `source` through.
7. **ImageSpec `healthcheck`** *(rev 2, approved 2026-10-20)*: optional `{"test":[argv…],"interval_sec","timeout_sec","retries","start_period_sec"}` on image entries. `test` 1–32 strings, each 1–1024 bytes, no NUL (Docker `CMD` form; no shell form). `interval_sec` 5–300 (default 30), `timeout_sec` 1–60 (default 5, must be < `interval_sec`), `retries` 1–10 (default 3), `start_period_sec` 0–600 (default 0). On a job → `bad_request` (`healthcheck applies to services`). Errors name the field and never echo the argv. Part of `spec_hash`. v1.12 plans show it like `command`.
8. **Gate** *(rev 2)*: deploy or rollback of an entry with `healthcheck` to a host whose `hello.programs.healthcheck` is not true → `bad_request` with message `this host's agent does not support healthcheck`, before confirmation and before any task. An entry without it sends no key.
9. **Deploy wait** *(rev 2)*: for a service with `healthcheck` the outcome is `succeeded` only after Docker reports `healthy` (and any configured checks pass); `unhealthy` or timeout → rollback, outcome as today. MCP `list_catalog` shows `healthcheck: true|false`, not the argv.

## v1.12 catalog writes over MCP (2026-10-20, approved spec `docs/spec-mcp-catalog-writes.md` rev 1)

1. **Delegated writes are planned (D25):** for an `api_delegated` session, `POST /v1/projects/{id}/catalog`, `PUT /v1/projects/{id}/catalog/{name}` and `DELETE /v1/projects/{id}/catalog/{name}` run every existing check (owner, image rules 1–13, name conflict, entry exists), change nothing, and answer **202** `{"confirmation_id","plan","expires_at"}`. Console sessions are unchanged.
2. **Image only:** a delegated create/replace with `kind` ≠ `image`, or an update/delete of a program entry → `forbidden` ("program entries are edited in the console").
3. **Idempotency:** `idempotency_key` (v1.6 rule 5) is required for delegated sessions — in the create/replace body, and as JSON body `{"idempotency_key"}` on DELETE; ignored for console sessions. Same key + same body → the same pending confirmation; same key + different body → `conflict`.
4. **Plan** (never env-set values, `secret_env` values or file contents): create lists image, kind, ports (loopback/public), env set names, inline `env` as `KEY="value"` (non-secret by rule 5), `secret_env` keys with their `<set>.<KEY>` source, volumes, files, command, **entrypoint** (when set), **restart** (when not the kind's default), user, memory; update lists only changed fields (inline env with old and new values) and the number of host approvals it voids; delete states the approvals and grants removed and that running containers are not stopped. Every caller- or user-controlled text in the plan (project name, image, argv elements, user, restart, names, targets, env values) is Go-quoted (`strconv.Quote`) when it is not a plain token, so no `;`, space, U+2028 or U+202E appears raw. *(Amended 2026-10-20 from the w22 reviews.)*
5. **Confirm:** `POST /v1/confirmations/{confirmation_id}` re-runs the checks and applies the stored normalized body exactly as a console write (same `spec_hash`, approval voiding, audit). Create requires the name still free, update/delete require the entry's current `spec_hash` to equal the plan's, else `conflict`; referenced env sets, files and volumes must still exist, else `bad_request`. Single use, 5 min, bound to user, project, route, entry name and request hash; unknown/used/expired/foreign → `not_found`.
6. **Console-only for delegated sessions:** `PUT /v1/projects/{id}/catalog/{name}/permissions`, host catalog approvals (`POST /v1/hosts/{id}/catalog-approvals`, `DELETE /v1/hosts/{id}/catalog-approvals/{entry_id}`; corrected 2026-10-20, the route table never had `PUT`) and the catalog env routes → `forbidden`.
7. **Migration 0013** (+ hand-run `.down.sql`): `app.catalog_write_confirmations` (`token_hash` bytea PK 32; `user_id`, `project_id` (FK ON DELETE CASCADE); `action` CHECK in (`create`,`update`,`delete`); `entry_name` text; `base_spec_hash` text NULL; `body` jsonb NULL, never returned; `request_hash` bytea 32; `idempotency_key` text; `created_at`, `expires_at`, `used_at`). Grants to `deploybot_api` as for `app.service_confirmations`. The confirm route also looks ids up here. A row is deleted when its write is applied, and expired rows are deleted when a new plan is stored; project delete deletes the project's rows. *(Amended 2026-10-20.)*
8. **Audit:** `catalog.create|update|delete` with `via='mcp'` whenever applied from a confirmation, whatever session confirms it; a delegated call refused by item 6 is audited with `decision=denied`, `via='mcp'`; new `catalog.write_confirmation_issued` (action, entry name).
9. **MCP tools:** `create_catalog_entry(project_id, name, spec, idempotency_key)`, `update_catalog_entry(project_id, name, spec, idempotency_key)` (replace), `delete_catalog_entry(project_id, name, idempotency_key)`; each returns the plan and confirmation id; `confirm` applies it.

## v1.12.1 console-only write routes for delegated sessions (2026-10-20, approved spec `docs/spec-delegated-routes.md` rev 1)

1. **Refused for `api_delegated`:** `POST /v1/projects`; `PATCH` and `DELETE /v1/projects/{id}`; `POST /v1/projects/{id}/members`; `PATCH` and `DELETE /v1/projects/{id}/members/{user_id}`; `POST /v1/projects/{id}/transfer-ownership`; `POST /v1/projects/{id}/join-tokens`; `DELETE /v1/projects/{id}/join-tokens/{token_id}`; `POST /v1/projects/{id}/invites`; `DELETE /v1/projects/{id}/invites/{invite_id}`; `DELETE /v1/hosts/{id}/credential`; `PUT` and `DELETE /v1/hosts/{id}/shares/{project_id}`; `PATCH /v1/services/{id}`. Each → `403 forbidden` (message `forbidden`), nothing written, before membership is checked (a non-member or unknown id gets the same answer).
2. **Audit:** one row per refusal: action `delegated.denied`, `decision=denied`, `via='mcp'`, `error_code=forbidden`, detail `{"route":"<METHOD pattern>"}`, `project_id` and `host_id` null.
3. **Default deny:** a mutating route added after v1.12.1 is refused for `api_delegated` in the same way unless this contract names it as allowed or as deciding in its handler.
4. **Unchanged:** console sessions; GET routes; `POST /v1/hosts/{id}/snapshot`, `POST /v1/services/{id}/probe`, catalog `logs`, `status` and `parse`, `POST /v1/auth/signout` and `POST /v1/confirmations/{confirmation_id}` stay allowed; the D25 routes and the v1.12 console-only routes keep their own behaviour and audit actions.

## v1.13 env-set editing, secret previews, admin catalog edit (2026-10-20, approved spec `docs/spec-env-editing.md` rev 1)

1. **Preview rule:** `preview(v)` is the first 4 runes of `v` followed by `…` when `v` has at least 16 runes, otherwise `••••`. It never exposes more than 4 runes.
2. **`GET /v1/projects/{id}/env-sets/{set}`:** each key is `{key, is_secret, value, preview}`. A secret key has `value: null` and `preview` = `preview(v)`; a plain key has `preview: null`.
3. **`PUT /v1/projects/{id}/env-sets/{set}/keys/{key}`** (new), body `{"value": string, "is_secret"?: bool}`: sets one key, creating the set if needed. `is_secret` applies only to a new key (default `true`); for an existing key it must be absent or equal to the stored flag, else `bad_request` with message `secret flag is fixed; delete and re-add the key`. Key and value rules are the dotenv rules (key grammar, no NUL, no line break, value ≤ 4096 bytes); errors never echo the value. Response: the key as item 2 shows it. Audit `env_set.key_put` (`set`, `key`, `created`), no value.
4. **`DELETE /v1/projects/{id}/env-sets/{set}/keys/{key}`** (new): removes one key; an unknown key is `not_found`. Audit `env_set.key_delete` (`set`, `key`).
5. **`PATCH /v1/projects/{id}/env-sets/{set}/keys/{key}`** is removed (`404 not_found`). A key's secret flag is fixed once created.
6. **`PUT /v1/projects/{id}/env-sets/{set}`** (dotenv) accepts optional `new_keys_secret` (bool, default `true`) for keys new to the set; existing keys keep their flag.
7. **Auth:** all env-set routes stay owner or admin, console session only. Items 3 and 4 are refused for `api_delegated` by v1.12.1 item 3 (`delegated.denied`). Adding or deleting a key changes the set's key list and voids host approvals of entries that use the set, as a whole-set replace does; a value-only change does not.
8. **`PUT /v1/projects/{id}/catalog/{name}`:** owner or admin (was owner), for console sessions and for the delegated D25 plan and its confirm. Create, delete and permissions stay owner-only.
9. **Redaction:** in log lines, status text (including the `ImageStatus`/`ImageDeploy` string fields) and error strings, an env-set secret value of at least 6 bytes (raw, base64 and JSON-escaped forms; the floor is unchanged from v1.4) is replaced by `preview(v)` instead of `[REDACTED]`. Audit rows keep their fixed phrases. Registry tokens and secret-file pieces keep `[REDACTED]`. Text already redacted by an older agent (`[REDACTED]`) is accepted as is.

## v1.14 container log limit (2026-10-21, approved spec `docs/spec-container-logging.md` rev 1; additive)

1. **ImageSpec `logging`** (optional; services and jobs): `{"max_size_mb": int 1–100, "max_files": int 1–10}`. When present, both keys are required; an unknown key, a missing key, a non-integer or an out-of-range value → `bad_request` naming the field (`logging.max_size_mb`, `logging.max_files`). `null` or absent means the agent default (10 MB × 3). It is part of `spec_hash`.
2. **Gate:** a deploy, rollback or job run of an entry whose spec has `logging` to a host whose `programs.logging` is not `true` → `bad_request` with message `this host's agent does not support log settings`, and no task is sent. Entries without `logging` are not gated. `HostPrograms` gains `logging` (bool, false when absent).
3. **Plans (v1.12 delegated writes):** create lists `logging max_size_mb=<n> max_files=<k>` when set; update lists it when it changes (old → new, or added/removed).
4. Catalog GET returns `logging` inside the spec as stored. No migration.
5. **Rollback note:** an older API's strict stored-spec parser cannot read an entry with `logging`; clear it before rolling the API back.

## v1.15 health failure policy (2026-10-23, approved spec `docs/spec-health-policy.md` rev 1; additive, one migration)

1. **ImageSpec `health_policy`** (optional; **services only**): `{"on_deploy_failure":"rollback"|"stop"|"keep","on_unhealthy":"none"|"restart"|"rollback","unhealthy_after_sec":int 15–600,"max_actions_per_hour":int 1–10}`.
   - **Keys are optional; defaults** `rollback`, `none`, `45`, `3`. Stored as written.
   - **Errors** → `bad_request` naming the field (`health_policy.on_unhealthy`, …): unknown key, bad enum, non-integer or out of range. A `job` with the key → `bad_request` (`health_policy applies to services`). `on_unhealthy` other than `none` without `healthcheck` → `bad_request` (`health_policy.on_unhealthy needs a healthcheck`).
   - **`spec_hash`:** `null` or absent means all defaults. It is part of `spec_hash` only when present and different from all-defaults, so an entry at the defaults keeps its hash.
2. **Gate:** a deploy, rollback or run of an entry whose `health_policy` differs from the defaults, to a host whose `programs.health_policy` is not `true` → `bad_request` `this host's agent does not support health policies`, and no task is sent. `HostPrograms` gains `health_policy` (bool, false when absent). Entries at the defaults are not gated, and their stored `health_policy` key (if any) is dropped from the task sent to an older agent.
3. **`auto_action` ingest** (agent-protocol v1.9 item 5).
   - **Validation:** the server checks the frame. `project` must be a project the host belongs to, `entry` an image entry in it, plus the enums and the `reason` length. An invalid frame is acknowledged and dropped, with one `warn` log line.
   - **Storage:** a valid frame writes:
     - an `audit_log` row: `action` `catalog.auto_<action>`, `via` `agent`, `actor_user_id` null, target = the entry, detail = host, container, reason, result;
     - an `image_deploys` row: `outcome` `auto_restarted` | `auto_rolled_back` | `auto_gave_up`, `via` `agent`, `by` null, `digest` from the frame (or the entry's last digest when null), `spec_hash` of the entry's last deploy to that host, and `started_at` = `finished_at` = `t`.
   - **Replay:** the frame `id` is stored, and a replayed `id` is acknowledged without a second row.
4. **Migration 0014.** `app.image_deploys.by_user` becomes nullable, with a CHECK that `by_user` is null only when `via = 'agent'`. `via` allows `agent`, and `outcome` allows the three `auto_*` values. A new unique column `auto_action_id uuid NULL` makes replays idempotent. Down migration: delete the `via='agent'` rows, then restore the old constraints.
5. **Shapes.** `ImageDeploy` gains `"via":"console"|"mcp"|"agent"` and `"by":"<user uuid>"|null`. `Outcome` gains `auto_restarted|auto_rolled_back|auto_gave_up`. Deploy history lists them like any other row.
6. **Plans (v1.12):** create lists `health_policy on_deploy_failure=… on_unhealthy=… unhealthy_after_sec=… max_actions_per_hour=…` when present and not all defaults; update lists the change.
7. **Rollback note:** an older API's strict stored-spec parser cannot read an entry with `health_policy`, and an older API stores a host as programs-disabled when its hello carries `health_policy`. Roll back the agents first, clear `health_policy` from every entry, then roll back the API and migration 0014.

### v1.15 rev 2 amendments (2026-10-23, Joe "yes" after the w31 reviews; these replace the matching rules above)
- **Item 1:** `on_deploy_failure: "keep"` combined with `on_unhealthy` other than `none` → `bad_request` (`health_policy.on_unhealthy cannot be combined with keep`). The unknown-key error names the key: `unknown field health_policy.<key>` when the key is at most 64 bytes of `[a-z_]`, else `invalid health_policy`.
- **Item 3, ingest authority.** A frame is stored only when **all** of these hold. Otherwise it is acknowledged, dropped, and logged once at `warn`:
  - the entry is an image `service`;
  - its stored effective `on_unhealthy` equals the action (`restart` ↔ `restart`, `rollback` ↔ `rollback`); `gave_up` and `auto_failed` need any value other than `none`;
  - `container` equals `<project>-<entry>`;
  - the entry has at least one `succeeded` or `unchanged` deploy row on this host.
- **Item 3, rate.** At most **20** stored frames per (entry, host) per rolling hour. Beyond that, frames are acknowledged and dropped, with one `warn` per hour. Rows use **server time** for `started_at` and `finished_at`. The frame's `t` goes into the audit detail only. The host flag check comes before any database read.
- **Item 3, outcome.** `result: "error"` is stored as outcome `auto_failed`, with a null digest, whatever the action.
- **Item 4, migration 0014:**
  - `outcome` also allows `auto_failed`;
  - CHECK `(via = 'agent') = (auto_action_id IS NOT NULL)`;
  - CHECK `outcome NOT IN (auto outcomes) OR via = 'agent'`;
  - agent rows have `in_flight = false`;
  - the down migration runs in one transaction.
- **Item 5, history.**
  - Deploy history returns the newest 50 non-automatic rows, plus at most the newest 20 automatic rows that are newer than the oldest returned row, merged by time.
  - Automatic rows are never rollback candidates.
  - Clients treat the newest `auto_rolled_back` as the current digest for display. They do not count automatic rows toward the "same image" rule.
  - MCP's short history lists non-automatic rows only.

### v1.15 rev 3 amendment (2026-10-23, agent-protocol v1.9 rev 3b)
- **Entry names:** an image entry `name` must not end with `-old` either. The rule is the same as for `-prev`, and it applies on create and replace (`bad_request`). The agent uses `<project>-<entry>-old` while it rolls back. Neither dev nor production has an entry name ending in `-old` (checked 2026-10-23).

## v1.16 registry tags and tag digests (2026-10-23, approved spec `docs/spec-registry-tags.md` rev 4; additive, no migration)

1. **`GET /v1/projects/{id}/image-tags?image=<ref>`**: owner or admin, console session only. Other session kinds, including MCP-delegated tokens, get 403. These routes are not under `/catalog/`, so they cannot shadow catalog entry names.
   - `image` is parsed like a catalog image reference. Its tag and digest are ignored.
   - The registry host must be either a host stored in **this** project's registries, or one of `docker.io`, `ghcr.io`, `quay.io`, `gcr.io`, `registry.gitlab.com`, `public.ecr.aws`, `mcr.microsoft.com`. Any other host → `bad_request`, msg `registry not allowed`. `docker.io` is fetched from `registry-1.docker.io`.
   - **Outbound:**
     - HTTPS on **port 443 only**. A stored host with another port gets no lookups; deploys are unaffected.
     - Every connection is checked after DNS resolution, on the IP actually dialled: the registry, token realms, redirects (at most 3) and `Link` next pages. Each must use HTTPS, port 443 and have no userinfo.
     - Refused addresses (an IPv6 address with a zone is always refused):
       - loopback, private, link-local, CGNAT, multicast, unspecified, `0.0.0.0/8` and broadcast;
       - the reserved and documentation ranges (`192.0.0.0/24`, `192.0.2.0/24`, `198.18.0.0/15`, `198.51.100.0/24`, `203.0.113.0/24`, `240.0.0.0/4`) and `168.63.129.16`;
       - IPv6 ULA, link-local, site-local, `100::/64`, NAT64 (`64:ff9b::/96`, `64:ff9b:1::/48`), IPv4-compatible (`::/96`), 6to4 (`2002::/16`), and IPv4-mapped forms of all of these.
     - Next pages must stay on the same host. A redirect to another host (including a subdomain) drops `Authorization`.
     - Limits: 5 s per request, 12 s per lookup, 32 KiB of response headers, 1 MiB per body, at most 5 pages and 500 tags read.
     - At most 32 lookups run at once across all users. Beyond that → `rate_limited`.
     - Proxy settings are ignored. `BOT_API_REGISTRY_ALLOW_PRIVATE=1` (dev only) lifts the address and port checks, not HTTPS.
   - **Auth:**
     - The Distribution v2 Bearer flow, with scope `repository:<path>:pull`.
     - The stored username and token are sent as Basic only to a realm whose host and port equal the registry's, or to `auth.docker.io` for `docker.io`. Otherwise the token is requested anonymously.
     - A plain `Basic` challenge from the registry host itself is answered with that host's stored credential.
   - **Response** in the standard envelope: `payload {"items":[{"tag":string}],"truncated":bool}`, at most 200 items.
     - Tags must match `^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`; others are dropped.
     - Order: semver-like tags descending, then `latest`, then the rest in reverse lexical order.
     - `truncated` is also true when the page or tag cap left tags unread.
2. **`GET /v1/projects/{id}/image-digest?image=<repo>:<tag>`**: same access, hosts, outbound rules, auth, errors and logging as item 1. It shares item 1's rate bucket.
   - `image` must have a tag and no digest, otherwise `bad_request` `invalid image`.
   - The API sends `HEAD /v2/<path>/manifests/<tag>` with Accept for the OCI index, the Docker manifest list v2, the OCI manifest and the Docker manifest v2, and reads `Docker-Content-Digest`. If that header is missing, it sends a GET (body ≤ 4 MiB) and uses the sha256 of the body.
   - **Response:** `payload {"digest":"sha256:<64 hex>"}`.
3. **Errors:**
   - `bad_request` (400): `invalid image` or `registry not allowed`.
   - `rate_limited` (429) with `Retry-After`: the per-user limit or the global concurrency cap.
   - A missing secrets key while a registry is stored → the same response the deploy routes give.
   - `registry_unavailable` (502) with `payload {"reason"}`:
     - `auth_failed`: a stored credential that was sent and refused.
     - `not_found`: a missing repository or tag. This includes a 401 or 403 after the token flow when no stored credential was sent.
     - `timeout`.
     - `unreachable`: DNS, connect, TLS, an address or port refusal, or a registry answering 429 or 5xx.
     - `bad_response`: a malformed answer or an invalid digest.
   - Registry bodies are never echoed.
4. **Cache, rate limit and logging:**
   - Results are cached 60 s per (project, host, path), and per (project, host, path, tag) for digests. At most 1024 entries; when full, a new result is not stored. Errors are not cached.
   - 20 uncached lookups per user per minute, shared by both routes.
   - Each lookup logs kind, host, path, outcome (`cache` for hits), duration, and `auth: stored|anonymous|cache` (whether the credential was sent; `cache` on a hit). Tokens are never logged. No audit row.
5. **Registry tokens** (amends the v1.8 sealing paragraph): besides building `image_deploy`/`image_rollback` tasks, a stored token is decrypted for items 1 and 2, and only for an image whose registry host equals the stored host in the same project.
6. **Unchanged:** no MCP tools for registries or tags. The stored image reference and the deploy path are unchanged; a picked `repo:tag@sha256:…` is stored as typed. An older API answers 404, and clients fall back to a plain input.

## v1.17 plain env-set keys made secret (2026-10-25, approved spec `docs/spec-env-make-secret.md` rev 1; additive, no migration)

1. **`POST /v1/projects/{id}/env-sets/{set}/secret`**, body `{"keys":[KEY,...]}`: marks plain keys secret. Owner or admin, console session only; refused for `api_delegated` (`delegated.denied`) like v1.13 items 3 and 4. No MCP tool.
   - `keys`: 1–200 entries, each matching the dotenv key grammar, no duplicates; otherwise `bad_request`. An unknown set or any key not in the set → `not_found` naming the key; nothing changes.
   - One transaction: each named plain key's stored value is sealed with the current secrets key and stored as secret (`value` cleared). Keys already secret are skipped. The set's `updated_at`/`updated_by` change when any key changed.
   - Response: the set as v1.13 item 2 shows it.
   - Audit: one `env_set.key_secret` row per changed key (`set`, `key`), never the value. Skipped keys get no row.
2. **Amends v1.13 item 5:** a secret key stays secret; a plain key becomes secret only through item 1. `PUT …/keys/{key}` still refuses any flag change (`secret flag is fixed; delete and re-add the key`).
3. **Approvals and hash:** unchanged. `spec_hash` covers key names only, so item 1 voids no host approvals (as a value-only change, v1.13 item 7). The next `image_deploy`/`image_rollback` lists the key in `secret_keys` (agent-protocol v1.5).
4. **Rollback note:** keys marked secret stay secret under an older API, which reads them normally.

## v1.18 input guards and services list health checks (2026-10-26, approved spec `docs/spec-api-input-guards.md` rev 1; no migration)

1. **Amends v1.11 item 7 (`healthcheck.test`):** `test` is the command and its arguments; Deploybot sends Docker `["CMD", test…]`. A `test` whose **first** item is exactly `CMD`, `CMD-SHELL` or `NONE` (case-sensitive) → `bad_request` with message `invalid healthcheck.test: give the command itself, without CMD, CMD-SHELL or NONE`. A later item with those words is allowed. Applies to `POST /v1/projects/{id}/catalog`, `PUT /v1/projects/{id}/catalog/{name}` and the catalog write confirm (`POST /v1/confirmations/{confirmation_id}`). Stored entries are not rewritten: an entry stored before v1.18 keeps deploying as stored, and its next save is refused until fixed. For a shell, use `["sh","-c","…"]`.
2. **Amends v1.13 item 3 (`PUT /v1/projects/{id}/env-sets/{set}/keys/{key}`):** for an **existing secret** key, `"value": ""` → `bad_request` with message `a secret value cannot be empty; delete the key instead`. Nothing is stored and no `env_set.key_put` audit row is written. An existing plain key and a new key (secret or plain) still accept `""`. The whole-set `PUT` (v1.13 item 6) in `replace` mode and v1.17 item 1 are unchanged (merge mode: v1.19 item 1).
3. **Amends v1.3 (`GET /v1/projects/{id}/services`):** optional query parameter `include=health_checks` adds `"health_checks": [HealthCheck]` to every row: the same objects and order as `GET /v1/services/{id}` (ordered by id), `[]` when the service has none. Any other `include` value → `bad_request` `invalid include`. Without `include`, rows are unchanged. `include` is not part of the cursor's query hash. Access is unchanged: every row is one the caller may read with `GET /v1/services/{id}` (v1.3 item 3). `GET /v1/hosts/{id}/services` is unchanged.
4. **Unchanged:** agent-protocol; MCP `list_services` does not send `include`, so its output is unchanged; `get_health_checks` still reads `GET /v1/services/{id}`.
5. **Rollback note:** an older API ignores the unknown `include` parameter (v1.3 refuses only bad values of the parameters it lists), so a v1.18 console against a v1.17 API gets rows without `health_checks` (each row shows that its checks could not be read). Ship the API before or with the console. Items 1 and 2 store nothing new.

## v1.19 env set paste modes (2026-10-26, approved spec `docs/spec-env-set-merge.md` rev 1; no migration)

1. **Amends v1.13 item 6 (`PUT /v1/projects/{id}/env-sets/{set}`, dotenv):** optional `"mode": "replace" | "create" | "merge"` (absent or `null` means `"replace"`; any other value → `bad_request`).
   - `replace`: unchanged (creates or replaces the set; keys left out are removed).
   - `create`: creates the set; if a set with that name exists → `conflict` with message `env set {set} already exists`, and nothing changes. The existence check and the insert are one transaction.
   - `merge`: the set must exist, else `not_found` with message `no env set {set}`. Each pasted key is upserted as `PUT …/keys/{key}` would: an existing key keeps `is_secret` and takes the new value; a new key is secret when `new_keys_secret` (default `true`). Keys not in the paste are kept. An empty value for an existing **secret** key → `bad_request` `a secret value cannot be empty; delete the key instead` (as v1.18 item 2). All pasted keys apply in one transaction; any error writes nothing.
   - Grammar and limits (v1.9.1 dotenv grammar, ≤ 256 KiB, ≤ 256 keys per paste), permissions (owner/admin, console sessions only; delegated/MCP refused) and the response (the EnvSet) are unchanged for every mode.
2. **Approvals and hash:** as today. A merge that adds a key name changes `spec_hash` of entries using the set and voids their host approvals (v1.13 item 7); a value-only merge does not.
3. **Audit:** `replace` and `create` keep `env_set.replace` (`set`, `keys`). `merge` writes `env_set.merge` with `set`, `keys` (the pasted names) and `created` (the names new to the set). Never values. A delegated (MCP) call is refused `forbidden` before the body is read, and audited `env_set.replace` (denied, `via` mcp) for every mode.
4. **Rollback note:** a v1.18 API refuses the unknown `mode` field (`bad_request "invalid json"`), so the console that sends `mode` ships after this API and rolls back first.

## v1.27 (renumbered from v1.20, spec-env-generate rev 4) generated env values, show-once reveal, env set creation over MCP, `${KEY}` references (2026-10-28, approved spec `docs/spec-env-generate.md` rev 1, rev 2 §3.7, rev 3; migration 0017)

*Status: items 1–3, 7, 8, 10 implemented on dev 2026-11-15 (merge 6d0613b, in v0.2.34); items 4–6 (phase B) implemented on dev 2026-11-16 (bot-control-plane merge 04b5e67), not yet released. Before a release with phase B, `POST …/env-sets` is 404, delegated env-set GETs are refused, and `needs_value` is always false.*

1. **Generate (amends v1.13 item 3, `PUT /v1/projects/{id}/env-sets/{set}/keys/{key}`):** the body may carry `"generate": {"kind": "password"|"hex"|"base64url", "length"?: int}` instead of `value` (`value` and `generate` together, an unknown kind, or `length` outside 16–64 or given for a kind other than `password` → `bad_request`). `password` = `length` (default 32) characters from `[A-Za-z0-9]`; `hex` = 32 random bytes as 64 lowercase hex; `base64url` = 32 random bytes, unpadded base64url (43 characters). Values come from a CSPRNG in the API and are sealed at once. A generated key is secret: on a new key it is created secret (any `is_secret: false` → `bad_request`); on any existing key → `bad_request` `{KEY} already has a value; edit it to change it` and nothing changes (rev 3, Joe 2026-10-28: no regenerate; the one exception, from phase B, is an item 4 `needs_value` placeholder, which `generate` fills). Audit `env_set.key_put` gains `generated: "<kind>"`. Console sessions only (delegated: v1.12.1 item 3, unchanged). Other messages: `send value or generate, not both`; `a generated value is secret`; `generate.kind must be "password", "hex" or "base64url"`; `generate.length must be 16 to 64`; `generate.length is only for kind password`. A body with neither keeps the v1.19 meaning (value `""`).
2. **Key flags (amends v1.13 item 2):** each env key object gains `reveal_pending` (bool) and `needs_value` (bool). A generated secret's `preview` is always `••••` (a stored `generated` flag, cleared by any typed value write), so no part of a generated value appears outside reveal. Redaction of agent output (deploy, rollback and logs results, the deploys list, audit reasons) likewise replaces a generated value, or a value that references one, with `••••` rather than a preview. Generation sets `reveal_pending: true`; any other value write (key PUT with `value`, set PUT in any mode, make secret) sets it false. `needs_value` is set only by item 4 placeholders and cleared by the key's first value write (value or generate).
3. **Reveal (new, amends api-v1:424 and design D31):** `POST /v1/projects/{id}/env-sets/{set}/keys/{key}/reveal`, owner or admin, **console session only** (refused for `api_delegated` by the route, `delegated.denied`). Atomically clears `reveal_pending` and returns `200 {"key","value"}` with `Cache-Control: no-store`; if the key was not pending → `conflict` `the value of {KEY} was already shown or was not generated; edit it to set a new value`; unknown set or key → `not_found`. At most one 200 per generated value. Audit `env_set.key_reveal` (`set`, `key`). This is the only route that returns a secret env value to a client.
4. **Create with key names only (new):** `POST /v1/projects/{id}/env-sets`, body `{"name", "keys": [{"key", "generate"?: <item 1 object>, "is_secret"?: bool}], "idempotency_key"}`; 1–64 keys, valid and distinct names; there is no value field (unknown fields → `bad_request "invalid json"`). Owner or admin. A key with `generate` is created as item 1 (always secret; `"is_secret": false` with `generate` → `bad_request` `a generated value is secret`); a key without is a **placeholder**: empty value, `needs_value: true`, secret unless the caller sends `"is_secret": false` (default true; spec rev 3 §3.4: the secret status comes from the caller, and secret is preferred because plain → secret is one way). An existing set name → `conflict` `env set {set} already exists`. Console session: applied at once, `201` with the EnvSet. **Delegated session (decides in its handler, v1.12.1 item 3):** `202 {"confirmation_id","plan","expires_at"}`; the plan lists each key as `KEY (generated <kind>[, <n> characters], secret)` or `KEY (empty; fill it in the console)`, never a value; `POST /v1/confirmations/{confirmation_id}` with the same `idempotency_key` creates the set (expiry 5 minutes, single use, same user; replay and key-mismatch rules as catalog writes, v1.12). Audit `env_set.create` (`set`, `keys`, `generated` names with kinds, `placeholders`, `via`) and `env_set.write_confirmation_issued` for a plan.
5. **Delegated read (amends api-v1:425):** `GET /v1/projects/{id}/env-sets` and `GET …/env-sets/{set}` answer an `api_delegated` session (owner or admin, as for the console reads; others → `forbidden`) with each key's `key`, `is_secret`, `reveal_pending`, `needs_value` only — no `value` (even for plain keys) and no `preview`. MCP tools `create_env_set` and `list_env_sets` use items 4 and 5; there is still no MCP route or tool that returns an env value or preview.
6. **Needs value at deploy or run:** image `deploy` and `rollback`, and program `run` and `restart` (console and delegated, at issue and at confirm; `stop` is not affected) are refused with `bad_request` `env {KEY} in set {set} has no value yet; set it in the console` when any key the entry resolves (its env sets and `secret_env` sources) has `needs_value`. No task is sent.
7. **`${KEY}` references (image entries; amends v1.9.1 "no interpolation" and api-v1:481):** after the rule-12 merge, every resolved value is scanned once: `${NAME}` (NAME matching the env key rule) is replaced by the final merged value of NAME for that entry; `$${` produces a literal `${`; any other `$` is literal; a referenced value is inserted as stored and is not scanned again. An unknown NAME → `bad_request` `env {KEY} references ${NAME}, which is not set for this entry`; an unterminated `${` → `bad_request` `env {KEY} has an unterminated ${`; a result over 4096 bytes → `bad_request` `env {KEY} is longer than 4096 bytes after references`. Never a value in a message. These messages hold only key names and fixed text, so they are returned and audited without the command-line redaction (which would otherwise rewrite `env SECRET_URL has …` as `env SECRET_URL=[REDACTED] …`). A key whose value references a secret key is treated as secret for that task (`secret_keys`, redaction). Errors apply to console deploys and rollbacks and to delegated ones at issue (no plan is stored) and at confirm. If the key holding the reference is secret, the unknown-name message does not echo NAME: `env {KEY} has a reference that is not set for this entry`. The 4096-byte check runs on the resolved value, so a catalog editor can learn a referenced secret's length class; accepted (2026-10-28). Plans, `list_catalog`, the stored spec and previews show the unresolved text. Program entries' env stays literal. *(Rev 2026-10-28, implementation: `${…}` whose inside is not a valid key name — e.g. `${lower}`, `${A:-b}`, `${}` — stays literal, as any other `$`. Precisely: when the text after `${` up to the next `}` is not a valid key name, those two characters `${` are literal and scanning continues right after them, so in `${A${B}` the inner `${B}` is resolved. A `${` with no `}` after it is an error even if the name would be invalid.)*
8. **Env hash (agent-protocol v1.14, renumbered from v1.10):** to an agent whose `hello.programs.env_hash` is true, `image_deploy` and `image_rollback` carry `env_hash` = lowercase hex HMAC-SHA256 over the resolved env (after item 7) as `KEY=value\n` lines in byte order of KEY, keyed by HKDF-SHA256(`BOT_SECRETS_KEY`, no salt, info `deploybot env hash v1`). Not stored by the API; omitted when no secrets key is configured. The host object's `programs` gains `env_hash` (bool) from the agent's hello.
9. **Unchanged:** permissions of all other env routes, the dotenv grammar and limits, the response shapes apart from items 2 and 5, and MCP's lack of any value-returning tool.
10. **Rollback note:** an API older than v1.27 refuses `generate` and the new routes and deploys `${…}` literally; replace references with literal values before rolling the API back. Migration 0017 down drops `reveal_pending`, `needs_value`, `generated` and `app.env_set_confirmations`.

## v1.21 last deployed time on catalog entries (2026-10-30, approved spec `docs/spec-catalog-last-deployed.md` rev 1; no migration required, an index may be added)

1. **CatalogEntry** gains `"last_deployed_at": RFC3339 | null`. It is read-only, set by the server, and returned by `GET /v1/projects/{id}/catalog`, `GET /v1/projects/{id}/catalog/{name}` and the replace response (`PUT …/catalog/{name}`). A create response, and the delegated catalog-write confirm response (create or update), carry `null`. On a replace, a failure to read the time does not fail the request; the field is then `null`. A write body that contains it is refused as an unknown field, like other server-set fields.
2. **Image entry:** the newest `started_at` of the entry's image deploys on any host and with any outcome, counting only deploys started `via` `console` or `mcp`. Rows written by the agent (automatic restart, rollback or give-up) never count. `null` when there is none.
3. **Program entry:** the newest time of an allowed `program.run` audit row for the entry's name in its project, `via` `console` or `mcp`, at or after the entry was created (so an entry re-created under an old name starts empty). An allowed run that then failed or found the host offline still counts. Denied runs, stop and restart don't count. `null` when there is none.
4. **Visibility and order are unchanged.** The list keeps its name order and viewer filtering. The value is computed per list request with a fixed number of queries, not one per entry.
5. **MCP `list_catalog`** returns `last_deployed_at` for each item.
6. **Unchanged:** all writes, `spec_hash`, deploy, run and rollback, and the agent protocol.

## v1.22 secrets for program entries (2026-11-13, approved spec `docs/spec-program-secrets.md` rev 1; additive, no migration)

1. **ProgramSpec** gains `"env_sets":[string]` and `"secret_env":{KEY:"<set>.<KEY>"}`, with the image rules 6, 7 and 12 (v1.8): at most 8 sets from the entry's project; `secret_env` at most 64 keys, each set and key existing; precedence `env_sets` in order < `secret_env` < `env`; the merged env is at most 64 keys. The write body takes the same two fields. Rule 10 no longer refuses `secret_env` for `kind: "program"`. Inline `env` keeps rule 8, including the secret-looking-key refusal ("use secret_env").
2. **Program `spec_hash`** adds `"env_keys":{<set>: sha256(sorted key names)}` for each referenced set, as images (v1.8 line on `spec_hash`). Env-set values never enter it; inline `env` values stay in it. Deleting a set referenced by a program entry is `conflict`; adding or deleting a key re-hashes program entries that reference the set and voids their host approvals (v1.13 rule, now for both kinds). A value-only change does neither.
3. **Run.** For an entry with non-empty `env_sets` or `secret_env`, `program_start` carries the resolved, merged `env` and `"secret_keys":[KEY]` (agent-protocol v1.11): the keys whose final value comes from an env-set key with `is_secret: true`; a key overridden by inline `env` is not secret. An entry without sets keeps the v1.6 frame exactly (no `secret_keys`). `program_restart` is unchanged and reuses the host's stored spec: a changed value takes effect at the next Run.
4. **Gates, before any task is sent:** host `programs.secrets` not true → `bad_request` "this host's agent does not support program secrets"; no server secrets key → `unavailable` (as images); resolved spec over 64 KiB → `bad_request` "the resolved environment is too large for one task".
5. **HostPrograms** gains `"secrets":bool` (from `hello.programs.secrets`; absent = false).
6. **Redaction.** Program results (`lines` of run, logs and status) are redacted with the entry's secret value forms (raw, base64, JSON-escaped; values of 6 bytes or more), shown as `preview(v)` (v1.13 item 9), on top of the keyword regex. Audit rows never hold values. `Approval` for a program entry shows inline `env` values and the `env_sets` and `secret_env` references, never a resolved secret.
7. **Unchanged:** program entries stay console-only over MCP (v1.12 item 2); `list_catalog` returns no program env; no route returns a value; `${KEY}` references stay image-only (v1.27 item 7, renumbered from v1.20).

## v1.23 the host's projects allowlist covers programs (2026-11-13, approved spec `docs/spec-projects-gate-programs.md` rev 1; additive, no migration)

1. **HostPrograms** gains `"projects":[string]|null` (from `hello.programs.projects`, agent-protocol v1.12; null when the agent did not send it). It is returned only to members of the host's owning project. Every project's view of the host gains `"project_listed":bool|null`: whether that project's slug is in the list (null when the list is unknown). A sharing project never sees the other slugs.
2. **Pre-check before any task.** When the list is known and does not contain the entry's project slug: a program Run, and an image deploy, rollback or restart, are `forbidden` "this host's allowlist does not include project <slug>". For a shared host the check comes after the approval check (v1.6 item 2). When the list is unknown the request goes on as before.
3. **Agent policy refusals.** A `task_reject` or failed `task_result` with `policy_denied`, for program or image tasks, maps to `forbidden` with the message "the host refused this under its policy (runner.toml)" instead of "forbidden". The agent's `reason` stays out of the message.
4. **Unchanged:** the host relation, share levels and approvals; all other refusal mappings.

### v1.22 and v1.23 amendments (2026-11-14, approved by Joe "Approve all three"; from the API slice reviews; still additive, no migration)

Before release; nothing of v1.22 or v1.23 has shipped.

1. **Plain set values are part of a program's approval (amends v1.22 items 2 and 6).** For a program entry, a set key "takes part" when it is a key of a set in `env_sets`, or the target of a `secret_env` reference. Program `spec_hash` adds `"env_values":{<set>: sha256(sorted "KEY=value" lines)}` over the taking-part keys of that set with `is_secret: false`. Secret values never enter it. A change to such a plain value re-hashes the program entries that reference the set and voids their host approvals; a change to a secret value still does neither. Image entries are unchanged. `Approval` for a program entry gains `"env_set_values":{<set>:{KEY:value}}`, the same plain taking-part keys with their values; secret keys are never listed there.
2. **Secret values may not change what runs (amends v1.22 item 1 and item 4).** For a program entry, a key whose final value comes from a set key with `is_secret: true` must not be one of the v1.6.1 item 2 keys, nor `GIT_SSH`, `GIT_SSH_COMMAND`, `GIT_ASKPASS`, `SSH_ASKPASS`, `JAVA_TOOL_OPTIONS`, `_JAVA_OPTIONS`, `JDK_JAVA_OPTIONS`, `PYTHONHOME`, `PYTHONINSPECT`, `GCONV_PATH`, `DOTNET_STARTUP_HOOKS`, `NODE_EXTRA_CA_CERTS`, `SSL_CERT_FILE`, `SSL_CERT_DIR`, or `HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, `NO_PROXY` in either case. A `secret_env` key in that list is `bad_request` "this variable changes what the program runs" on write; at Run, such a key coming from a secret set key is the same `bad_request` before any task. Inline `env` and plain set keys keep the v1.6.1 list (their values are approved).
3. **A plain secret-looking set key (amends v1.22 item 4).** A further Run gate, before any task and before the idempotency claim: a final key that matches the inline-env secret-looking rule (v1.22 item 1, "use secret_env") but whose value comes from a set key with `is_secret: false` → `bad_request` "<KEY> looks like a secret but is not marked secret in set <set>; mark it secret". It is audited as a denied `program.run`.
4. **`policy_denied` wording (amends v1.23 item 3).** The mapping applies to a `policy_denied` refusal of any task kind, not only program and image tasks.

## v1.24 organizations: hosts belong to an org, projects get host access (2026-11-14, approved spec `docs/spec-organizations.md` rev 1; migration 0015, phase 1 additive)

Supersedes the owning-project model of v1.1/v1.1.1 (shares) and the per-entry host approvals of v1.6 item 2. Agent protocol unchanged: no frame or task spec gains a key, and project slugs keep their meaning (globally unique, immutable, agent grammar `^[a-z0-9][a-z0-9-]{0,63}$`). Env generate (v1.27, renumbered from v1.20) moves its migration to 0017 (0016 is organizations phase 2, v1.26).

1. **Objects.**
   - `Org{id,name,slug,role,created_at}`. `role` is the caller's org role: `owner|admin|member`. There is exactly one owner. `slug` is unique, `^[a-z0-9][a-z0-9-]{0,63}$`, server-side only.
   - `OrgMember{user_id,email,name,role,added_at}`.
   - `Project` gains `org_id`, and `via:"member"|"org"`. `via:"org"` means the caller reaches the project only as an org owner or admin, and then `role` is `"admin"`.
   - `Host` gains `org_id` and `access_level:"metrics"|"deploy"|null`, the level of the project in whose list the host appears (null in org-scoped views). It also gains `access:[HostAccess]`, returned only to org admins and never to a delegated (MCP) session. Delegated sessions also get `programs.projects: null`. `project_id`, `relation` and `share_level` stay in phase 1 as deprecated mirrors:
     - `project_id` is the backfilled former owner, or for a new host the token's grant project when the grant is `deploy`, otherwise the org's oldest live project. It is returned only to org admins and members of that project; everyone else gets `null`;
     - `relation` is `"owner"` when `access_level` is `"deploy"`, `"shared"` when it is `"metrics"`, and empty (with `share_level` null) when `access_level` is null;
     - `share_level` equals `access_level`.
     They are removed in v1.26 (renumbered; v1.25 is shared networks).
   - `HostPrograms.projects`, the host's allowlist of project slugs (v1.23 item 1), is returned only to org admins and owners. Every other caller gets `projects: null`. Each project view keeps its own `project_listed`. This replaces v1.23's "members of the host's owning project": a project with access never sees the other projects' slugs.
   - `HostAccess{project_id,project_name,level,granted_by,granted_at}`. `granted_by` is a user id, or `null` for the former owner's row backfilled by the migration (a grant applied by a join token at enrolment records the token's creator); `granted_at` is always set.
2. **Permissions** (replaces the v1.1 matrix; roles are org roles or the caller's role in a project that has access):
   - see the host, status, metrics, processes and snapshot: org admin+, or any member of a project with access (any level);
   - services list, service read, logs, probe and health history: org admin+ (all services), or a member of a `deploy` project (that project's services only);
   - deploy, run, stop, restart, rollback, remove and health-check edits: org admin+ (all), or an admin+ of a `deploy` project (its own entries and services);
   - credential revoke, access grants and join tokens: org admin+ only;
   - anyone else: `not_found`.
   - Org members without a project role see no host.
   - Project capabilities (v1.0) also allow an org owner or admin of the project's org, as `admin`. `CapProjectWrite` (rename, delete, transfer) stays with the project owner, or the org owner.
3. **Routes** (all `delegatedDeny` unless noted):
   - `GET /v1/me` gains `orgs:[Org]`; its projects carry `org_id` and `via`.
   - `POST /v1/orgs` `{name}` → `Org`. The caller becomes owner. Any session.
   - `GET /v1/orgs/{id}` (member+).
   - `PATCH /v1/orgs/{id}` `{name}` (admin+).
   - `DELETE /v1/orgs/{id}` (owner): soft delete; it revokes every host's credential and soft-deletes every project, as v1.0 project delete.
   - `GET /v1/orgs/{id}/members` (member+).
   - `POST /v1/orgs/{id}/members` `{email,role:"admin"|"member"}`, existing users only, as v1.0 project members (admin+).
   - `PATCH` and `DELETE /v1/orgs/{id}/members/{user_id}` (admin+; self-removal for anyone; the owner cannot be removed).
   - `POST /v1/orgs/{id}/transfer-ownership` `{user_id}` (owner).
   - `GET /v1/orgs/{id}/projects` (member+: projects the caller can reach).
   - `POST /v1/orgs/{id}/projects` `{name}` (admin+) → `Project`. The caller becomes project owner. `POST /v1/projects` stays for one release: it creates the project in the caller's only org with role owner or admin, and is `bad_request` "choose an organization" when there are several, or none. A user who belongs to no org gets a personal org (owner, name "<name>'s org", slug `u-<12 hex of the user id>`) at sign-in (spec D-8), including existing users after the migration.
   - `GET /v1/orgs/{id}/hosts` (admin+): every host of the org, with `access`. Same paging as the project host list.
   - `POST /v1/orgs/{id}/join-tokens` (admin+) `{host_name_hint?, expires_in_sec?, grant?:{project_id, level}}`. The grant's project must be in the org. The response is as v1.0, plus `grant`.
   - `GET /v1/orgs/{id}/join-tokens` and `DELETE /v1/orgs/{id}/join-tokens/{token_id}` (admin+). List rows are the v1.0 `JoinToken` plus `grant`, which is `{project_id, level}` or `null` (never flattened); the POST response carries the same `grant`.
   - `POST /v1/projects/{id}/join-tokens` stays for one release: it needs org admin+ of the project's org, and creates an org token with `grant:{project_id:id, level:"deploy"}`. The project `GET` and `DELETE` routes list and revoke the tokens whose grant names that project.
   - `GET /v1/hosts/{id}/access` (org admin+) → `{items:[HostAccess]}`.
   - `PUT /v1/hosts/{id}/access/{project_id}` `{level}` (org admin+): an upsert. The project must be in the host's org, otherwise `not_found`.
   - `DELETE /v1/hosts/{id}/access/{project_id}`: org admin+, or admin+ of that project (leaving). It is `conflict` while the project still has services on the host, unless `?reassign=org`, which moves them to the org (`project_id` null, `catalog_entry` null, and `owned` becomes `discovered`; `declared` stays). Granting access on a revoked host, or a host of a deleted org, is `not_found`.
   - `/v1/hosts/{id}/shares` and `/v1/hosts/{id}/shares/{project_id}`, all methods: `410` `gone` "replaced by /access".
   - `DELETE /v1/hosts/{id}/credential`: org admin+.
   - `GET /v1/orgs/{id}/audit` (admin+): rows with that `org_id`.
4. **Catalog.**
   - Host approvals are removed. The `GET`, `POST` and `DELETE /v1/hosts/{id}/catalog-approvals*` routes are `410`.
   - A run or deploy on a host needs `access_level:"deploy"` for the entry's project. Without it: `forbidden` "this project has no deploy access to the host", where the caller can see the host; otherwise `not_found`.
   - The v1.23 allowlist pre-check is unchanged and comes right after the access check.
   - **Agents that report no `programs.projects`** (older than v0.2.8): program Run, Stop and Restart, and program entry placement, are allowed only for the host's single project with `deploy` access. Any other project, or every project when two or more have `deploy`, gets `forbidden` "this host's agent does not enforce a projects allowlist; upgrade it to 0.2.8". Image entries are not affected. (Spec D-10, Joe 2026-11-14.)
   - "Approved shared host" in v1.22 secret release means a host where the entry's project has `deploy` access.
   - Approval voiding (v1.22 amendment 1) no longer applies, but a changed `spec_hash` still deletes legacy `catalog_host_approvals` rows so a rollback to v0.2.29 sees no stale approvals (removed in phase 2). `spec_hash` is still computed. MCP plans (v1.12 item 4) no longer state the number of host approvals an update voids, nor the approvals a delete removes.
5. **Enrolment.**
   - Join tokens belong to an org.
   - Host names are unique per org, and `-2`-style suffixes are per org.
   - The token's `grant`, if any, becomes a `host_access` row in the enrolment transaction.
   - The `host.enroll` audit row carries `org_id`, plus the grant's project.
   - Wire frames are unchanged.
6. **Services.**
   - Discovered services with no Deploybot owner have `project_id: null` and are visible to org admins only.
   - An agent-reported owner `{project:<slug>, entry}` maps to that project only when the project is in the host's org and has `deploy` access. Otherwise the service is org-level.
   - `auto_action.project` must name such a project (amends v1.15).
   - An owned report never moves a service row away from another project, or from an org-level row. The row is left as it is and `service.owner_conflict` is audited. When ownership ends, the row keeps its `project_id`, so only that project can own it again. Known limit in phase 1: an org-level row (after `?reassign=org`, or a discovered row whose name matches an entry) is never claimed by a later owned report. It stays visible to org admins only.
7. **Project delete:**
   - it no longer revokes hosts;
   - it deletes the project's `host_access` rows;
   - it marks its services gone;
   - it revokes unused join tokens whose grant names the project;
   - it stops nothing on the host.
   `Settings` text: "Hosts stay in the organization."
8. **Audit.**
   - `AuditEntry` gains `org_id`. Every row with a host or project gets `org_id`, from the host or else the project. A denied request for a host the caller cannot see is written with no org, host or project id.
   - New actions: `org.create`, `org.rename`, `org.delete`, `org.transfer`, `org_member.add`, `org_member.update`, `org_member.remove`, `org_join_token.create`, `org_join_token.revoke`, `host.access_grant`, `host.access_update`, `host.access_revoke`, `service.owner_conflict`, and `host.migration_rename` (actor `system`, detail old and new name; written by migration 0015 and its down script for each host renamed under item 9).
   - The `host.share*` actions stay readable in history.
9. **Migration 0015** (phase 1, additive):
   - adds `orgs`, `org_members` and `host_access`;
   - adds `org_id` on `projects`, `hosts`, `join_tokens` and `audit_log`, plus `join_tokens.grant_project_id` and `grant_level`;
   - backfills: an explicit mapping on production (spec §4.1), and otherwise one org per project owner;
   - converts each host's former owning project into a `host_access` row at `deploy`, and same-org shares into `host_access` rows;
   - keeps `hosts.project_id`, `host_shares` and the approval tables, unused by the new API, so v0.2.29 still runs after a rollback;
   - relaxes `NOT NULL` on `services.project_id` (org-level discovered services), `hosts.project_id` (hosts enrolled with an org token that has no grant), `join_tokens.project_id` and `service_confirmations.project_id` (org tokens and org-level services), and adds `UNIQUE (org_id, name)` on hosts (`hosts_project_name_unique` stays). Before that constraint, a later host whose name another host of the same org already has (live hosts first, then by `enrolled_at`, then `id`) is renamed to the first 54 characters of its name plus `-` and the first 8 characters of its id; the down script does the same per project before `hosts_project_name_unique` applies again, and the before/after report lists every renamed host;
   - ships a rollback script, `0015_orgs.down.sql`, which is not applied by `--migrate`. Ops runs it before pointing `current` back at v0.2.29. It:
     - writes same-org `host_access` rows back into `host_shares` and removes same-org shares that no longer have access (cross-org shares stay);
     - keeps a live host's `project_id` when that project is live with `deploy` access, otherwise uses the live project with `deploy` access granted first, otherwise revokes the host and its credentials (never a metrics-only or arbitrary project);
     - gives every NULL `services.project_id` its host's `project_id`, and deletes unused project-less join tokens and project-less confirmations;
     - restores the `NOT NULL` constraints, notices the hosts it revoked and the shares it rewrote, and deletes its own `schema_migrations` row.
     Run it with `psql -v ON_ERROR_STOP=1`. Org-only audit rows lose their org on a round trip.
   - `--migrate` refuses to apply 0015 unless `BOT_API_ORG_MAPPING_FILE` is set: a mapping file, or `none` for one org per project owner. Cross-org shares the migration cannot convert are logged by host id and project slug, and kept in `host_shares` without access. Run order: stop the API, take a dump, `--migrate`, start the new release; never migrate under v0.2.29.
   - the `deploybot_api` grants follow the existing default privileges.
10. **MCP-visible change:**
    - `list_projects` shows the org;
    - new `list_orgs` (reads `/v1/me`);
    - `list_hosts` takes `project_id` or `org_id`.
    No write tool for orgs, members, tokens or access. Delegated sessions are refused on every route in item 3 except `GET /v1/me`, `GET /v1/orgs/{id}`, `GET /v1/orgs/{id}/projects` and `GET /v1/orgs/{id}/hosts`, which are `delegatedAllow` reads.

## v1.24.1 image entries round-trip (2026-11-14, approved spec `docs/spec-release-v0231.md` rev 1 §2.7; no migration)

1. **The other kind's wait field may be sent as 0 (amends v1.8 item 11).** An image entry stores both `healthy_after_sec` and `timeout_sec`, and GET returns both, with the field that does not apply to the entry's kind set to `0`. On create and replace (`POST`/`PUT …/catalog[/{name}]`), a `service` may now carry `"timeout_sec":0` and a `job` may carry `"healthy_after_sec":0`; the value is ignored and stored as `0`, as before. Any other value of the other kind's field is still `bad_request` with the same message (`invalid timeout_sec`, `invalid healthy_after_sec`). The kind's own field keeps its range and default. `spec_hash` is unchanged for every entry. So GET then PUT of an unedited image entry succeeds. `healthcheck.timeout_sec` is a different field and is unaffected.

## v1.25 shared networks (2026-11-14, approved spec `docs/spec-cross-project-network.md` rev 2; additive, gated; no migration)

1. **ImageSpec `networks: [name]`.**
   - Optional; 1–4 unique names matching `^[a-z0-9][a-z0-9-]{0,31}$`.
   - `null` and `[]` are stored as absent. A bad name, a duplicate or more than 4 is `bad_request` `invalid networks`.
   - Present only when set. It enters `spec_hash` only when present, so existing entries keep their hash.
   - A job may carry it too.
2. **`HostPrograms.shared_networks: [{"name","subnet","projects":[slug]}] | null`.**
   - It is `null` when the agent did not send it (agents < 0.2.9).
   - **Visibility:**
     - an org owner or admin in a session (not delegated) sees the full list;
     - every other caller who can see the host, delegated sessions included, sees only the networks whose `projects` lists the project in view, and `projects` is omitted.
     - with no single project in view (`GET /v1/hosts/{id}` for a caller with access through several projects or none, or a delegated `GET /v1/orgs/{id}/hosts`), that view is `[]`. `null` only ever means the agent did not send the key.
   - **Parsing the hello:** at most 8 networks, at most 32 slugs per network, valid names, slugs and CIDRs. A malformed value stores the programs as disabled, as for every other `programs` key. A network's `"projects": null` is read as `[]`.
3. **Deploy and rollback gates** (`POST …/catalog/{name}/deploy`, `…/rollback`, and the delegated confirm of those plans), when the entry's spec has `networks`. They run after the files, healthcheck, logging and health-policy gates, and before the rollback digest and secret-key checks.
   - Host `programs.shared_networks` is `null`: `bad_request` "this host's agent does not support shared networks; upgrade it to 0.2.9".
   - A name is not defined on the host, or does not list the entry's project: `bad_request` "shared network <name> is not open to this project on this host".
   - Run, stop and restart of an existing container are not gated.
4. **Task payload:** `spec.networks` is sent only when non-empty. Hosts that did not advertise `shared_networks` never receive it, because the gate above refuses first.
5. **Plan text:**
   - catalog create and update plans list `shared networks: <names>`, or `shared networks: <before> → none`;
   - deploy and rollback plans add `also joins shared network(s): <names>`.
6. **MCP:**
   - `create_catalog_entry` and `update_catalog_entry` accept `networks`, and `list_catalog` shows it;
   - the `list_hosts` summary names the shared networks and subnets the caller may see.

## v1.26 organizations phase 2: removals (2026-11-14, approved spec `docs/spec-organizations.md` rev 1, §4.1 and §5; migration 0016; breaking)

1. **Removed from `Host`:** `project_id`, `relation` and `share_level`, the deprecated mirrors of v1.24 item 1. Clients use `org_id` and `access_level`.
2. **Removed routes:** `/v1/hosts/{id}/shares*` and the catalog host-approval routes keep answering `410 gone` from a small stub; their real handlers and storage are deleted.
3. **Migration 0016** (forward only; applied by `--migrate`; no down script):
   - drops `app.host_shares`, the `host_shares_not_owner` trigger and function, and `app.catalog_host_approvals` with any other approvals table that v1.24 left unused;
   - drops `hosts.project_id` and the old host-name uniqueness constraint;
   - the v1.24 per-org name rule stays.

   The rollback after this migration is restoring the pre-release dump (spec §7).
4. **Unchanged:** every other route, field and error, agent-protocol, and oauth-v1.
5. **Release condition:** ships only after phase 1 (v0.2.30) has been live and checked (spec §7, D-9).

## v1.28 value requests: an agent asks, the human fills the value in the browser (2026-11-15, approved spec `docs/spec-env-request-value.md` rev 3; migration 0018; additive)

*Status: implemented on dev 2026-11-16 (bot-control-plane merge of e6aa328), not yet released; ships with v1.27 phase B (items 4–6). No agent-protocol change.*

*As implemented (2026-11-16): `via` for these rows is recorded in the audit detail (`audit_log.via` keeps console/mcp/agent/system); the read and the fill-page data also answer `not_found` when the creator no longer reaches the project; `reason` also refuses format and line/paragraph separator characters (Unicode Cf, Zl, Zp) with the same message; create and fill answer `unavailable` when the server has no secrets key; rows are deleted 7 days after expiry.*

1. **ValueRequest object:** `{"request_id","project_id","set","key","state","expires_at","created_at"}`. `state` is `pending`, `filled`, `declined` or `expired` (`expired` is computed from `expires_at` for a `pending` row). It never carries a value, a preview or the reason after creation.
2. **Create:** `POST /v1/projects/{id}/env-sets/{set}/value-requests`, body `{"key", "reason"?}`.
   - **Who:** a project owner or admin (org owners and admins included), console or `api_delegated` session. It **decides in its handler** (v1.12.1 item 3); it writes no env value.
   - **Checks, in order:**
     1. the set exists (`not_found`);
     2. `key` matches the env key rule (`bad_request`);
     3. `reason`, if given, is at most 200 characters with no control characters (`bad_request` `reason must be at most 200 characters of plain text`);
     4. the key is either absent from the set or a `needs_value` placeholder; a key with a value → `conflict` `{KEY} already has a value; edit it in the console`;
     5. the caller has fewer than 20 `pending`, unexpired requests, not counting one this request replaces (`conflict` `too many open value requests; fill or wait for the ones you have`).
   - **Effect:** stores the request only. A new key is created only when the request is filled, so an unfilled request leaves the set unchanged. The id is 43-character base64url from a CSPRNG, stored hashed (as confirmation ids). Valid for 15 minutes, single use.
   - **Replaces an open one (rev 3):** in the same transaction, a `pending`, unexpired request by the same user for the same project, set and key gets `expires_at` set to now, so its link answers `this request has expired; ask the agent for a new one`. At most one open request per user and key.
   - **Response:** `201 {"request_id","url","expires_at"}`. `url` is `<BOT_API_CONSOLE_ORIGIN>/fill/<request_id>`; it carries no user data and is not pre-authenticated.
   - **Audit:** `env_set.value_requested` (`set`, `key`, `via`, `request`). The reason is not audited.
   - **`request` in audit rows (rev 3):** the first 8 hex characters of the SHA-256 of the request id, never any part of the id itself (the id is the token in a live link).
3. **Read:** `GET /v1/value-requests/{request_id}` → `200` ValueRequest, only to the user who created it; anyone else, or an unknown id → `not_found`. Console or delegated session.
4. **Fill page data:** `GET /v1/value-requests/{request_id}/fill`, **console session only** (`api_delegated` → `forbidden` before any lookup), the requesting user only (else `not_found`) → `200` the ValueRequest plus `project_name` and `reason` (plain text). Used by the console fill page; never cached (`Cache-Control: no-store`).
5. **Fill:** `POST /v1/value-requests/{request_id}/fill`, console session only (`api_delegated` → `forbidden`), body `{"value"}` or `{"generate": <v1.27 item 1 object>}` (both or neither → `bad_request` `send value or generate, not both`).
   - **Checks:** the caller created the request (else `not_found`) and is still owner or admin of the project (else `not_found`); the request is `pending` (`filled` or `declined` → `conflict` `this request was already used`) and not expired (`conflict` `this request has expired; ask the agent for a new one`); the key is still absent or still a placeholder (`conflict` `{KEY} already has a value; edit it in the console`; the request stays `pending`); a typed value follows the env value rules (no empty value, size limit).
   - **Effect, in one transaction:** writes the key as **secret**, sealed on arrival; clears `needs_value`; a generated value follows v1.27 items 1–2 (`generated`, `reveal_pending`); the request becomes `filled` with `done_at`. Typed value → `200 {"state":"filled"}`. Generated → `200 {"state":"filled","reveal_pending":true}`; the page then uses the v1.27 item 3 reveal route.
   - **Audit:** `env_set.key_put` with `via='value_request'`, `request` (item 2's hash prefix), and `generated: "<kind>"` when generated. No value.
6. **Decline:** `POST /v1/value-requests/{request_id}/decline`, console session only, same user and state checks as item 5 → `200 {"state":"declined"}`. Audit `env_set.value_request_declined` (`set`, `key`, `request` as in item 2).
7. **Lifecycle:** deleting an env set, or its project, removes its requests (cascade). An expired request is never filled; expired rows may be deleted after 7 days.
8. **Migration 0018** (applied by `--migrate`): table `app.env_value_requests` (`id_hash`, `user_id`, `project_id`, `set_name`, `key`, `reason`, `state`, `created_at`, `expires_at`, `done_at`), foreign keys to users and projects `ON DELETE CASCADE`, an index for the per-user open count; **no value column**. `0018_env_value_requests.down.sql` drops the table (pending requests are lost; filled values stay in their sets).
9. **Unchanged:** every other env-set route and its delegated refusal; no route returns an env value or preview to a delegated session; v1.27 items 1–8.
10. **MCP consumers, no URL input request (amended 2026-11-23, bot-control-plane PR 10, DD 8hp8; MCP only, no API change):** `request_env_value`, `request_file` (v1.30 item 9) and `connect_registry` (v1.31 item 10) return the link at once to every client, as text and in the structured result with `elicitation` `not_supported`.
    - Before: a 2026-07-28 client declaring `elicitation.url` got a SEP-2322 URL input request instead, and its retry read the state.
    - Why: a client that showed the input request but got no answer from the person held the call until its own time limit and never received the link, and each retry replaced the earlier link.
    - A retry carrying a `requestState` from an older MCP server still reads the request and creates nothing.

## v1.29 automatic project settings: Connect GitHub, image access, readiness (2026-11-16, approved spec `docs/spec-settings-automatic.md` rev 1; migration 0019; additive)

*Status: implemented on dev 2026-11-16 (bot-control-plane commit bcc51bf), not yet released. No agent-protocol change: a GitHub token rides the existing `registry_auth` (agent-protocol v1.4).*

1. **Configuration:** `BOT_API_GITHUB_CLIENT_ID` and `BOT_API_GITHUB_CLIENT_SECRET_FILE` (a regular file, mode 0600, read like the secrets key). Without both, items 2–3 answer `unavailable` `GitHub is not configured` and the console hides Connect GitHub. A secrets key is required as for registry writes.
2. **Start:** `POST /v1/projects/{id}/registries/github/start`, console session only (`api_delegated` → `forbidden`), owner or admin (else `forbidden`); at most 5 outstanding states per user (the oldest is dropped) → `200 {"authorize_url"}`: GitHub's authorize URL with `client_id`, `scope=read:packages`, `redirect_uri=<BOT_API_CONSOLE_ORIGIN>/auth/github/callback`, a random `state` (32 bytes, base64url) and PKCE S256. The state is bound to the user and project, single use, valid 10 minutes, held in memory (capped, as Google sign-in states).
3. **Callback:** `POST /v1/auth/github/callback`, console session only, body `{"code","state"}`. Checks: the state exists, is unused, unexpired and belongs to the caller (else `bad_request` `this GitHub sign-in expired or was already used; start again`); the caller is still owner or admin of the state's project (else `forbidden`). The API exchanges the code (with the PKCE verifier), reads `GET https://api.github.com/user` for `login`, and requires `read:packages` in `X-OAuth-Scopes` (else `bad_request` `GitHub did not grant read:packages`; the token is revoked). Effect: upsert the project's `ghcr.io` registry with `username = login`, the token sealed as for item v1.8 registry PUT (`RegistryAAD`), `source = 'github'`, `connected_by = caller`. When the replaced row was `source = 'github'` with a different token, the old token is revoked at GitHub after the store write, best effort; if the store write fails, the new token is revoked. → `200 {"project_id","host":"ghcr.io","username":<login>,"source":"github"}`. A GitHub error answers `bad_gateway` `GitHub sign-in failed; try again` with no GitHub body echoed. Audit `registry.github_connected` (`host`, `login`, `via`).
4. **Disconnect:** the existing `DELETE /v1/projects/{id}/registries/{host}`; for a row with `source = 'github'` the API also revokes the token at GitHub (`DELETE /applications/{client_id}/token`, basic auth with the client id and secret), best effort after the row is deleted → `200 {"revoked": bool}` (`true` only on GitHub's 204). Audit `registry.github_disconnected` (`host`, `revoked`).
5. **Registry object** gains `source` (`manual|github`) and `connected_by` (`{"id","name"}` or null). The registries list response gains `"github_connect": bool` (true when item 1 is configured and the server has a secrets key), which the console uses to show or hide Connect GitHub. The token is never returned, logged or audited. A manual `PUT …/registries/ghcr.io` over a GitHub row replaces it (`source` becomes `manual`); the API does not revoke the GitHub token in that case.
6. **Image access:** `GET /v1/projects/{id}/image-access?image=<ref>`, owner or admin, console or delegated → `200 {"registry","access","login"}`; `access` is `public | private_ok | private_no_login | login_failed | not_found | unknown`, `login` is `none | manual | github`. Order: anonymous manifest HEAD (success → `public`); on 401/403 with a stored login, retry with it (success → `private_ok`, refused → `login_failed`); on 401/403/404 without one → `private_no_login` (an anonymous 404 is not trusted: registries answer 404 for private repositories); 404 with a credential → `not_found`; timeout, refused host or other errors → `unknown`. Same allowlist, private-address guard, 60 s cache and 20 lookups per user per minute as v1.16; an invalid ref → `bad_request` as v1.16.
7. **Readiness:** `GET /v1/projects/{id}/catalog/{name}/readiness?host_id=<uuid>` (`host_id` optional), console or delegated; owner or admin, or a member with deploy access to that host → `200 {"ready", "checks":[{"check","status","message","fix"}]}`. `status` is `ok | missing | warn | unknown`; `ready` is false when any check is `missing`. The `registry` check maps item 6: `public`/`private_ok` → `ok`; `private_no_login`/`login_failed` → `missing` with `connect_github` (ghcr.io) or `add_registry_login`; `not_found` → `missing` "tag T of R not found in the registry" (with " (no tag was given, so latest is used)" when the reference had no tag; "digest D of R not found in the registry" for a digest reference) with `none`; `unknown` → `warn`. Checks in order: `env_sets`, `env_values`, `env_refs`, `files`, `registry` (image entries), `host_access`, `host_online`, `host_images`, `host_policy`, `networks` (the last five only with `host_id`). `fix` is `{"action": "create_env_set"|"fill_value"|"add_file"|"connect_github"|"add_registry_login"|"grant_deploy_access"|"host_policy_snippet"|"none", ...names}`. `host_policy` is `unknown` unless the entry's latest deploy to that host ended `policy_denied` (read from the newest `catalog.deploy` audit row for the entry and host), then `missing`. A member who is not owner or admin needs `host_id`, the entry's `deploy` (image) or `run` (program) action, and deploy access to the host. Never a value, preview or token; contacts the registry (cached), never the host; advisory only (deploy refusals unchanged). A program entry skips `registry`, `host_images` and `networks`.
8. **Host-policy snippet:** `GET /v1/projects/{id}/catalog/{name}/host-policy-snippet?host_id=<uuid>`, image entries, owner or admin, console or delegated → `200 {"image_pattern","project","toml","command","note"}`: the entry's repository (no partial wildcard), the project slug, the `runner.toml` lines, `sudo ./install.sh install --runner --project <slug> --image '<pattern>'`, and a note that the host's root applies it. Text only; no host contact.
9. **Migration 0019:** `app.registries` gains `source text NOT NULL DEFAULT 'manual' CHECK (source IN ('manual','github'))` and `connected_by uuid NULL REFERENCES app.users(id) ON DELETE SET NULL`. Down drops both (rows stay; a GitHub token then acts as a manual login).
10. **Unchanged:** registry PUT/GET rules, `registry_auth`, deploy and rollback refusals, v1.16 tag and digest routes.

## v1.30 file requests: an agent asks, the person adds a managed file in the browser (2026-11-16, approved spec `docs/spec-file-request.md` rev 1; migration 0020; additive)

*Status: implemented on dev 2026-11-16 (bot-control-plane commit 127f002, merge 568befa), not yet released. Mirrors v1.28; no agent-protocol change. As implemented: request reads (this item 3 and v1.28 item 3) check project reach (`CapRead`).*

1. **FileRequest object:** `{"request_id","project_id","name","secret","state","expires_at","created_at"}`; `state` is `pending | filled | declined | expired` (`expired` computed from `expires_at` for a pending row). It never carries content, and carries the reason only on the fill-page data.
2. **Create:** `POST /v1/projects/{id}/file-requests`, body `{"name", "secret"?, "reason"?}` (`secret` omitted = true). Owner or admin, console or `api_delegated` (decides in its handler). Checks in order: `name` matches the v1.9 file-name rule (`bad_request`); `reason` as v1.28 item 2 check 3 (same text and character rules); the file does not exist (`conflict` `file {name} already exists; replace it in the console`); the project has fewer than 64 files (`bad_request` as v1.9); a secrets key exists when `secret` is true (`unavailable`); the caller has fewer than 20 pending, unexpired file requests, not counting one this request replaces (`conflict` `too many open file requests; fill or wait for the ones you have`). Effect: stores the request only; a pending request by the same user for the same project and name gets `expires_at` = now in the same transaction. Id: 43-character base64url from a CSPRNG, stored as its SHA-256; 15 minutes; single use. Response `201 {"request_id","url","expires_at"}`, `url` = `<BOT_API_CONSOLE_ORIGIN>/fill-file/<request_id>`. Audit `file.requested` (`name`, `secret`, `via`, `request` = first 8 hex of SHA-256 of the id). The reason is not audited.
3. **Read:** `GET /v1/file-requests/{request_id}` → `200` FileRequest to its creator while the creator still reaches the project; anyone else or an unknown id → `not_found`. Console or delegated.
4. **Fill-page data:** `GET /v1/file-requests/{request_id}/fill`, console only (`api_delegated` → `forbidden` before lookup), the creator while still owner or admin (else `not_found`) → `200` FileRequest plus `project_name` and `reason`; `Cache-Control: no-store`.
5. **Fill:** `POST /v1/file-requests/{request_id}/fill`, console only, body `{"content", "secret"?}`. Checks: creator and still owner or admin (else `not_found`); `pending` (`filled`/`declined` → `conflict` `this request was already used`) and not expired (`conflict` `this request has expired; ask the agent for a new one`); the file still does not exist (`conflict` as item 2; the request stays pending); content per v1.9 (UTF-8, 1–65536 bytes, no NUL; `bad_request` with v1.9's texts); `secret` defaults to the request's flag, and `false` on a secret request → `bad_request` `a secret file cannot be made plain`. Effect in one transaction: write the file (sealed with the env-set key when secret) and mark the request `filled` with `done_at`. `200 {"state":"filled","secret":bool}`. Audit `file.put` with `via='file_request'` (in the detail), `name`, `secret`, `request`. No content.
6. **Decline:** `POST /v1/file-requests/{request_id}/decline`, console only, same user and state checks → `200 {"state":"declined"}`. Audit `file.request_declined` (`name`, `request`).
7. **Lifecycle:** deleting the project removes its requests (cascade); expired rows are deleted 7 days after expiry; a file created by other means leaves the request pending and its fill answers `conflict`.
8. **Migration 0020:** table `app.file_requests` (`id_hash`, `user_id`, `project_id`, `name`, `secret`, `reason`, `state`, `created_at`, `expires_at`, `done_at`), foreign keys to users and projects `ON DELETE CASCADE`, an index for the per-user open count and one on `expires_at`; no content column. `deploybot_api`: SELECT, INSERT, DELETE, and UPDATE on (`state`, `done_at`, `expires_at`). Down drops the table.
9. **MCP:** `request_file` and `get_file_request`, as v1.28's tools (the link as text for every client; amended 2026-11-23, see v1.28 item 10: no URL input request). `check_readiness`'s next step for `add_file` names `request_file`.
10. **Unchanged:** v1.9 file routes and rules, v1.29 readiness shape, every delegated refusal on file routes.

## v1.31 Connect GitHub started from chat (2026-11-16, approved spec `docs/spec-settings-automatic.md` rev 2 §3.6; migration 0021; additive)

*Status: implemented on dev 2026-11-16 (bot-control-plane 4ae09ed, merge 9b99f99); ships in v0.2.34. Builds on v1.29 items 1–4 and the v1.28 request pattern; no agent-protocol change.*

1. **ConnectRequest object:** `{"request_id","project_id","registry":"ghcr.io","state","expires_at","created_at"}`; `state` is `pending | connected | declined | expired` (`expired` computed from `expires_at` for a pending row). Never a token.
2. **Create:** `POST /v1/projects/{id}/registries/github/requests`, body `{"reason"?}`; owner or admin; console or `api_delegated` (decides in its handler). Checks in order: Connect GitHub configured and a secrets key present (else `unavailable` `GitHub is not configured`); `reason` as v1.28 item 2 check 3; fewer than 20 pending, unexpired connect requests for the caller, not counting one this request replaces (`conflict` `too many open connect requests; finish or wait for the ones you have`). Effect: stores the request; a pending one by the same user for the same project gets `expires_at` = now in the same transaction. Id: 43-character base64url from a CSPRNG, stored as its SHA-256; 15 minutes; single use. `201 {"request_id","url","expires_at"}`, `url` = `<BOT_API_CONSOLE_ORIGIN>/connect/<request_id>`. Audit `registry.github_connect_requested` (`request` = first 8 hex of SHA-256 of the id, `via`).
3. **Read:** `GET /v1/registry-connect-requests/{request_id}` → `200` ConnectRequest to its creator while the creator still reaches the project; else `not_found`. Console or delegated.
4. **Page data:** `GET /v1/registry-connect-requests/{request_id}/page`, console only (`api_delegated` → `forbidden` before lookup), the creator while still owner or admin (else `not_found`) → ConnectRequest plus `project_name`, `reason` and the current ghcr.io login if any (`{"source","username"}` or null); `Cache-Control: no-store`.
5. **Continue:** v1.29 item 2 `POST /v1/projects/{id}/registries/github/start` gains an optional body `{"connect_request_id"}`. With it, the API checks the request belongs to the caller and this project, is `pending` and unexpired (else `conflict` with the v1.28 used/expired texts, or `not_found`), and stores the request id in the OAuth state. Without it (no body, `{}` or a null id), v1.29 behaviour is unchanged; a body that is not valid JSON → `bad_request` `invalid json`.
6. **Callback:** v1.29 item 3; when the state carries a request id, the registry write and the request's move to `connected` (with `done_at`) happen in one transaction; if the request is no longer `pending` or has expired, the connect still applies (the person approved at GitHub) and the request is left as it is. The response gains `"connect_request_id"` when present, so the console returns to `/connect/<id>`; the `registry.github_connected` audit row then also carries `request`.
7. **Decline:** `POST /v1/registry-connect-requests/{request_id}/decline`, console only, the creator while still owner or admin (else `not_found`), `pending` and unexpired → `200 {"state":"declined"}`. Audit `registry.github_connect_declined` (`request`).
8. **Lifecycle:** deleting the project removes its requests; expired rows are deleted 7 days after expiry.
9. **Migration 0021:** table `app.registry_connect_requests` (`id_hash`, `user_id`, `project_id`, `reason`, `state`, `created_at`, `expires_at`, `done_at`), foreign keys `ON DELETE CASCADE`, indexes for the per-user open count and `expires_at`; no token column. `deploybot_api`: SELECT, INSERT, DELETE and UPDATE on (`state`, `done_at`, `expires_at`). Down drops the table.
10. **MCP:** `connect_registry` (`project_id`, `registry` = `"ghcr.io"`, `reason`?) and `get_registry_connect_request` (`request_id`), as v1.28's tools (the link as text for every client; amended 2026-11-23, see v1.28 item 10: no URL input request). Neither returns a token. `check_readiness`'s next step for `connect_github` names `connect_registry`.
11. **Unchanged:** v1.29 Settings flow, disconnect and revoke, `registry_auth`, and every token-secrecy rule.


## v1.32 Agent usability round 1 (2026-11-16, approved spec `docs/spec-agent-usability-1.md` rev 2 §3 B, D, E; additive)

*Status: implemented on dev 2026-11-16 (bot-control-plane merges of 86da615 and 3080f8d); not yet released. No migration; no agent-protocol change.*

1. **Confirm, own confirmation:** `POST /v1/confirmations/{confirmation_id}` (and every confirm path it reaches: catalog actions, catalog entry writes, env-set create, health checks) answers, when the confirmation belongs to the caller: expired → `conflict` `this confirmation expired; call the tool again for a new one`; already used → `conflict` `this confirmation was already used`. Another user's id, or no row, stays `not_found` `not found`. Before: all three answered `not_found`.
2. **Plain values in create-by-names (amends v1.27 item 4):** a key in `POST /v1/projects/{id}/env-sets` (the names-only create) may carry `"value"` only when `"is_secret": false` and no `generate`; otherwise `bad_request` `a value can be given only for a plain key`. The value follows the env value rules of `PUT /env-sets/{set}`, and `${KEY}` references are checked as there. The confirmation plan and the audit list key names only, never the value. A reminder, not a refusal (Joe 2026-11-16): for a plain key with a value whose name looks secret (the inline-env `LooksSecret` rule), the plan appends the sentence `KEY looks like a secret but will be stored as plain text, visible in the console; use a placeholder and request_env_value instead.`
3. **Readiness from a spec:** `POST /v1/projects/{id}/catalog/readiness`, body `{"spec": ImageSpec, "host_id"?}`, owner or admin, console or `api_delegated`. It runs the v1.29 item 7 checks on the given spec instead of a stored entry and returns the same Readiness object. An invalid spec answers `bad_request` with the catalog-entry create texts. It stores nothing and contacts no host.


## v1.33 Agent usability round 2 (2026-11-16, spec `docs/spec-agent-usability-1.md` rev 3, G, H, F2; migration 0022; additive)

*Status: approved 2026-11-16 ("Approve design"); implemented on dev 2026-11-16, with the review additions in item 6 and item 7. Not yet released. No agent-protocol change.*

1. **Update an env set (G1, G5):** `PATCH /v1/projects/{id}/env-sets/{set}`, owner or admin, console or `api_delegated`, body `{"set":{KEY:value},"add":[CreateKey],"remove":[KEY],"make_secret":[KEY]}` (at least one non-empty; a key in at most one list).
   - `set`: existing PLAIN keys only, values under the env value rules; a secret key → `bad_request` `the key is secret; change its value in the console or with request_env_value`.
   - `add`: new keys, each as a v1.27 item 4 / v1.32 item 2 create key (generated, placeholder or plain value).
   - `remove`: refused with `conflict` `KEY is used by entries a, b; update them first` when any entry of the project resolves the key (its `env_sets` include the set and it has no inline override, a `secret_env` source, or a `${KEY}` reference that resolves to it).
   - `make_secret`: plain → secret, one way (v1.17).
   - Answers `202 {"confirmation_id","expires_at","plan"}`; the plan names keys and actions only, with the v1.32 item 2 reminder for a plain value under a secret-looking name. Confirm (v1.32 item 1 texts) applies everything in one transaction. Audit `env_set.update` with key names per action.
2. **Delete an env set, delegated (G5):** `DELETE /v1/projects/{id}/env-sets/{set}` from `api_delegated` answers 202 with a plan (console keeps today's direct delete). Both refuse with `conflict` `env set S is used by entries a, b` while any entry names the set in `env_sets` or `secret_env`.
3. **Rotate a secret by request (G5):** v1.28 create accepts an existing key that has a value when it is secret; filling replaces the value (`reveal_pending` false). A plain key with a value is still refused (use item 1). The fill page says "Replace the value of KEY".
4. **Consumers (G3):** each set in `GET /env-sets` and `GET /env-sets/{set}` gains `"used_by":[entry name]` (entries naming the set in `env_sets` or `secret_env`), sorted.
5. **Split pairs (G4):** readiness gains check `env_pairs` (after `env_refs`): `warn` when `<P>_CLIENT_ID`/`<P>_CLIENT_SECRET`, `<P>_KEY_ID`/`<P>_SECRET` or `<P>_ID`/`<P>_SECRET` resolve from different sources (inline `env`, a set, or a private set), else `ok`; fix `none`. Advisory.
6. **Entry-private secrets (G2), migration 0022:**
   - A private set `@<entry>` belongs to one entry (`env_sets.entry_id`), is created on first use, and is deleted with the entry.
   - Image and program write bodies accept, in `secret_env`, `KEY: {"fill": true}` (a placeholder with `needs_value`) or `KEY: {"generate": {kind, length?}}` (v1.27 kinds) besides `"<set>.<KEY>"`; the API stores them in `@<entry>` and the entry's `secret_env` as `"@<entry>.KEY"`. A key removed from `secret_env` on update is removed from the private set.
   - v1.28 create accepts `{"entry": name}` instead of the set path: `POST /v1/projects/{id}/catalog/{name}/value-requests` body `{"key","reason"?}` for a key of `@<entry>`.
   - `GET /env-sets` hides private sets unless `?include=private`; `GET /catalog/{name}` gains `"private_keys":[{"key","is_secret","needs_value","reveal_pending"}]`, never values.
   - Plans, approvals and audit name `@<entry>.KEY` and never a value.
   - A private set is not reachable through `/env-sets/{set}` (`bad_request` `invalid name`). A generated private key is shown once with `POST /v1/projects/{id}/catalog/{name}/private-keys/{key}/reveal` (owner or admin, console session only; `api_delegated` → `forbidden`) → `200 {"key","value"}`, `no-store`, the same show-once rule as the env-key reveal; already shown or not generated → `conflict` `the value of KEY was already shown or was not generated; edit it to set a new value`. Audit `env_set.key_reveal` with `{"set":"@<entry>","key"}`.
   - Write bodies carry `idempotency_key` for items 1 and 2 (body `{"idempotency_key"}` on the delegated DELETE). A plan for item 1 or 2 is bound to the set's state at plan time; if any key changed before confirm → `conflict` `env set S changed since the plan; ask for a new one`. A rotation (item 3) adds `"replaced":true` to the `env_set.key_put` audit detail. The fill page data gains `"replace"` (bool) and `"entry"` (for a private set).
7. **Shared-network snippet (H3):** `GET /v1/projects/{id}/hosts/{host_id}/network-snippet?network=<name>&subnet=<cidr>` (owner or admin, console or delegated; the project needs `deploy` access to the host, or the caller is an owner or admin of the host's org, else `not_found`) → `200 {"snippet": "<runner.toml lines>"}`, the `shared_networks` and `shared_network_projects` lines that would open a network to this project, as v1.29's host-policy snippet. `subnet` may be left out when the host already defines the network; a different subnet → `bad_request` `network N already has subnet X on this host`. Nothing is changed on any host.
8. **Open requests (F2):** `GET /v1/me/requests`, console session only (`api_delegated` → `forbidden`) → `200 {"items":[{"type":"value"|"file"|"connect","handle","project_id","project_name","subject","expires_at","created_at"}]}`: the caller's pending, unexpired requests, newest first, at most 60. `handle` is the stored SHA-256 of the id (64 hex), never the id. `subject` is `set.KEY`, the file name, or `ghcr.io`. No `reason`, value or URL. The page-data, fill, save and decline routes of v1.28, v1.30 and v1.31 also accept `h-<handle>` in place of the id, for a console session of the request's own user only (anyone else → `not_found`, as for an id); the read routes for agents keep ids only.

## v1.34 Update awareness (2026-11-17, spec `docs/spec-update-awareness.md` rev 1; additive; no migration)

*Status: approved 2026-11-17 ("Approve both"); implemented on dev 2026-11-17 (update awareness). Not yet released. No agent-protocol change.*

1. **Latest agent version (API setting):** `BOT_API_LATEST_AGENT_VERSION`, optional, `X.Y.Z` (digits only) or empty. Any other value stops the API at start with `BOT_API_LATEST_AGENT_VERSION must be X.Y.Z or empty`.
2. **Host fields:** every `Host` returned by `GET /v1/projects/{id}/hosts`, `GET /v1/orgs/{id}/hosts` and `GET /v1/hosts/{id}` gains `"latest_agent_version": "X.Y.Z" | null` (`null` when the setting is empty) and `"update_available": bool` (true only when both the host's `agent_version` and the setting parse as `X.Y.Z` and the host's is lower by major, minor, patch; false otherwise). No route is added; old clients ignore the fields.
3. **MCP (not an API route, recorded here for consumers):** server `instructions` name the server version and up to 3 items of the newest `CHANGELOG.md` entry; new read-only tool `whats_new` `{"count"?: 1–10, default 3}` → `{"version","entries":[{"version","date","items"}]}`, no API call; `list_hosts` text adds ` (agent update available: X.Y.Z)` for a host with `update_available`.

## v1.35 Domains, per-host edge and routes, stage 1 (2026-11-17, spec `docs/spec-domains-edge-routes.md` rev 2; migration 0023; additive)

*Status: approved 2026-11-17 ("Approve both"); implemented on dev 2026-11-17, not released. Needs agent-protocol v1.15 (bot-agent v0.2.11) on a host for its edge. Item 7 records the implementation details that refine items 1–6.*

1. **Domains (org, console session only; `api_delegated` → `forbidden`; org owner or admin):**
   - `GET /v1/orgs/{id}/domains` → `{"items":[{"id","name","status":"pending"|"verified"|"lapsed","txt_name":"_deploybot.<name>","txt_value":"deploybot-verify=<token>","verified_at","last_check_at","assignments":[{"project_id","project_name","pattern"}]}]}`.
   - `POST /v1/orgs/{id}/domains {"name"}`: a lowercase registrable or sub domain (IDNA A-labels), not an IP, ≤ 253 chars → 201 with the item. A name another org has verified → `conflict` `this domain is verified by another organization`.
   - `POST …/domains/{domain_id}/verify`: looks up the TXT record now; found → `verified`; else `conflict` `TXT record not found yet: add <txt_name> = <txt_value>`.
   - `PUT …/domains/{domain_id}/assignments {"assignments":[{"project_id","pattern"}]}`: `pattern` is `@` (the name itself) or `*` (one label below it); projects must be in the org.
   - `DELETE …/domains/{domain_id}`: answers `202 {"confirmation_id","plan"}` naming every route that would stop; the confirm removes the domain, its assignments and those routes, and re-applies the affected edges.
   - Re-check: daily; 7 consecutive failures → `lapsed` (existing routes keep serving, new routes under it are refused). A later success → `verified`.
   - Audit `domain.add`, `domain.verify`, `domain.assign`, `domain.delete`, `domain.lapsed`.
2. **Edge (host, console session only; owner or admin of the host's org):**
   - `GET /v1/hosts/{id}/edge` → `{"available":bool,"enabled":bool,"status":"off"|"pending"|"applied"|"error","detail","config_hash","applied_at","routes":n}`. `available` is the host's hello `edge.enabled`.
   - `PUT /v1/hosts/{id}/edge {"enabled":bool}`: enabling refuses `bad_request` `the host's runner.toml does not allow the edge; its root adds edge = true and restarts bot-agent` when not available, and `conflict` `port 443 is used by <entry> (project <name>)` (or `by a process outside Deploybot`) when discovery shows another listener on 80 or 443. Enabling sends `edge_apply`; disabling sends `edge_stop`.
   - `HostPrograms.edge` `{"enabled","image"}` appears in host reads (org admins).
3. **Routes (project owner or admin; console or `api_delegated`):**
   - `GET /v1/projects/{id}/routes` and `GET /v1/projects/{id}/catalog/{name}/routes` → `{"items":[{"hostname","path_prefix","port","client_ip_from":null|"cloudflare","no_store_paths":[…],"host_id","state":"live"|"pending"|"error"}]}`.
   - `PUT /v1/projects/{id}/catalog/{name}/routes {"routes":[…],"idempotency_key"}` replaces the entry's routes; always `202 {"confirmation_id","plan","expires_at"}`; confirm via `POST /v1/confirmations/{id}`.
   - Route rules: `hostname` lowercase, under a `verified` (not `lapsed`) domain assigned to the project (`@` exact, `*` one label); `path_prefix` `/` (default) or `/seg[/seg…]`; `port` is a container port of an image entry that the entry publishes to a host port (refused `port P is not published; add a ports line for it (127.0.0.1 is enough)`), or the port a program entry listens on; at most 16 routes per entry; `client_ip_from` `cloudflare` or absent; `no_store_paths` up to 8 path prefixes.
   - Conflicts: hostname + path prefix unique across the instance (`conflict` `https://H/P is already routed`).
   - Plan text: `routes for E: add https://H/P → port N on HOST; remove https://H2/; …` (every hostname that goes live or stops).
   - The entry's routes go live on the host(s) where the entry is deployed and whose edge is enabled; otherwise `pending`. A route change never changes the entry's `spec_hash`.
4. **Readiness:** check `routes` (entries with routes): `ok`, or `warn` naming the first problem (domain lapsed, port not published, edge off on the entry's host, edge not available). Fix `none`.
5. **Edge config** is generated by the API from live routes per host (Caddy JSON; TLS per hostname, `encode zstd gzip`, `reverse_proxy 127.0.0.1:<host port>` with WebSockets, `X-Forwarded-*`; HTTP → HTTPS; `client_ip_from: cloudflare` trusts `CF-Connecting-IP` only from Cloudflare's ranges shipped with the release; `no_store_paths` sets `Cache-Control: private, no-store`). It is re-sent on route, domain, assignment, edge-switch and relevant deploy changes, and in full on every hello. Optional org setting `acme_email` (`PATCH /v1/orgs/{id}` field; see item 7).
6. **MCP:** tools `set_routes` (plan + confirm) and `list_routes`; `list_hosts` shows the edge state; `check_readiness` knows `routes`. Domains and the edge switch are console only.
7. **As implemented (refines items 1–6):**
   - **Domains:** all domain reads and writes are console only (`api_delegated` → `forbidden`). `DELETE …/domains/{id}` takes `{"idempotency_key"}`; the 202 carries `expires_at`; the confirm must reuse the key and answers `{"name","deleted":true,"routes_removed":n}`. The plan lists one route per line and is bound to that set: if the routes under the domain changed, the confirm answers `conflict` `routes changed since the plan; ask for a new one`. Only routes of the org's own live projects are touched, and a hostname still covered by another verified or lapsed domain assigned to the same project stays. A second add of the same name in one org is `conflict` `this domain is already added`. Verify answers `unavailable` `the DNS lookup failed; try again` on a resolver error; the re-check job (hourly, each domain at most daily) counts only a not-found as a failure. Domain names with an all-numeric last label are refused.
   - **ACME email:** `PATCH /v1/orgs/{id}` accepts `acme_email` (`""` clears; bad value `invalid acme_email`); org owners and admins read it on `GET /v1/orgs/{id}`. Console field deferred. Dev and test hosts may set `BOT_API_EDGE_TLS_ISSUER=internal` (Caddy's internal CA instead of ACME); any other value stops the API at start.
   - **Edge:** `detail` and `config_hash` are `""` when empty. Enabling also refuses a revoked host (`conflict`). The occupant check looks at 443, then 80. Agent failure codes become sentences in `detail` (with the agent's detail appended). When a 0.2.11+ agent's hello carries `programs.edge.enabled=false`, the API sends `edge_stop` and shows `off` with `the host's runner.toml no longer allows the edge`; it never sends anything to an older agent. Host reads (project, org and single host) carry `"edge":{"enabled","status"}`. `edge_status` is defined but not sent in stage 1. Task budget 180 s per call.
   - **Routes:** items also carry `entry`; PUT accepts and ignores `host_id` and `state`; the confirm answers `{"entry","routes":[…]}`. The plan has one address per line, and `(pending: no host running E has the edge on)` when it applies nowhere yet. A program route needs the program's declared `port` (`program E declares no port; add one to route it`). On each host a route is live only when its upstream port (≥ 1024) is among that entry's own live listeners there; otherwise it is `pending` on that host and left out of its config. `path_prefix` and `no_store_paths` are lowercased, with no `.` or `..` segment. Further refusals: `<host> is not under a verified domain assigned to this project` (bad_request), `domain D has lapsed; verify it again before adding routes under it`, `is listed twice`, `at most 16 routes`.
   - **Deletes:** deleting a project removes its routes and domain assignments (freeing the hostnames); deleting an org removes its domains.
   - **Reserved names:** project slug `edge`, and entry `edge` in a project with slug `deploybot`, are refused at create.
   - **Config shape** (generated; the agent accepts nothing else, agent-protocol v1.15 item 7): top level `admin` `{"listen":"unix//run/edge/admin.sock"}` and `apps`; one server listening on `:443` only; host and path matchers; for `client_ip_from: cloudflare` a `remote_ip` (Cloudflare ranges) plus `header` `{"Cf-Connecting-Ip":["*"]}` route that sets `X-Forwarded-For` from `CF-Connecting-IP`, and otherwise forwarding headers from the client are deleted; `encode` zstd and gzip; `reverse_proxy` to `127.0.0.1:<port>` with `"stream_close_delay":"1h"`, so open WebSockets stay up to an hour after a config load instead of closing (spec-domains-edge-routes rev 3 §11, amended in place 2026-11-17 before release); HTTP→HTTPS by Caddy's automatic HTTPS.

## v1.36 Small fixes (2026-11-18, approved spec `docs/spec-release-v0239.md` rev 1; additive; no migration)

1. **`update_available` on a revoked host** (amends v1.34): false for a host whose `revoked_at` is set, whatever its `agent_version`; `latest_agent_version` is still sent.
2. **Edge enable refusal text** (amends v1.35): the `conflict` message is now `port 443 is used by <entry> (project <name>); stop it, wait until the host no longer reports that port (up to a minute), then try again` (or `port 443 is used by a process outside Deploybot; stop it, …`; 80 likewise). The code stays `conflict`. A stopped Deploybot-owned container keeps its service row; the refusal ends at the first host report that no longer lists the port.
3. **Expired confirmations** (restores v1.32 item 1): plan tables keep an expired confirmation for 7 days before pruning it, so a `confirm` with an expired id answers `conflict` `this confirmation expired; call the tool again for a new one`, not `not_found`. An id with no row stays `not_found` `not found`.
4. **Make secret refuses an empty value** (amends v1.17 and v1.33 `make_secret`): making a key secret whose plain value is empty answers `bad_request` `a secret value cannot be empty; give <KEY> a value first`, and nothing changes. A `needs_value` placeholder is not refused; it becomes a secret placeholder as before.

## v1.37 Notifications and the header (2026-11-19, approved spec `docs/spec-header-org-project-bell.md` rev 1, option B; migration 0024; additive)

1. **`GET /v1/me/notifications`** (session callers only; a delegated session answers `forbidden`). Answers `{"items":[Notification],"unread":<int>}`, newest first, at most 20 items. `Notification` is `{"key":"<string>","kind":"release"|"host_update","title":"<string>","detail":"<string>","href":"<path>","at":"<RFC3339>","read":<bool>}`. Items are computed on each call, never stored:
   - **release:** one per `CHANGELOG.md` release dated within the last 90 days (at most 5), from the server's own build. `key` `release:<version>` (for example `release:0.2.40`), `title` `Deploybot v<version> is out`, `detail` the release's first bullet, `href` `/whats-new#v<version>`, `at` the release date at 00:00 UTC.
   - **host_update:** one per non-revoked host whose `update_available` is true (v1.34, v1.36), only in orgs where the caller is `owner` or `admin`. `key` `host_update:<host id>:<latest version>`, `title` `Update available on <host name>`, `detail` `bot-agent <latest> (this host: <agent_version>)`, `href` `/hosts/<host id>`, `at` the time the API first listed the host behind that latest version (amended 2026-11-23, bot-control-plane PR 11, migration 0035; before: the host's `last_seen_at`, or `enrolled_at` if it never connected, so every check-in moved the notice back to the top of the bell). Project members with deploy access do not get host items.
   - `read` is true when the caller has a read mark for that `key`. `unread` counts the items with `read` false.
   - **Migration 0035 (2026-11-23, amends this item):** `app.host_update_notices (host_id, version, noticed_at)`, primary key `(host_id, version)`, `ON DELETE CASCADE` from `app.hosts`. Listing notifications writes a row at the current time for each host behind `BOT_API_LATEST_AGENT_VERSION` that has none for that version and deletes the host's rows for other versions; an existing row keeps its time, which is the `host_update` item's `at`. A newer latest version starts a new notice. A host already behind when 0035 is first applied is dated by the first list after the upgrade. The down script drops the table.
2. **`POST /v1/me/notifications/read`** (session callers only; delegated → `forbidden`). Body `{"keys":["<key>",…]}` (1–50 keys, each 1–200 characters of valid UTF-8 with no control characters (U+0000–U+001F, U+007F); otherwise `bad_request` `invalid keys`) or `{"all":true}` (marks every item the GET would return now). Answers `200` with the usual envelope (`{"code":"ok","msg":"ok","payload":null}`). Marking an unknown key is allowed and stores the mark. A body with both or neither field (`{"all":false}` alone counts as neither) → `bad_request` `send keys or all`. Not audited.
3. **Storage:** migration `0024_notification_reads.sql` creates `app.notification_reads (user_id uuid REFERENCES app.users ON DELETE CASCADE, key text, read_at timestamptz, PRIMARY KEY (user_id, key))`, with `0024_notification_reads.down.sql`. When marks are written, the caller's marks older than 90 days are pruned unless their key is still among the caller's current items (so a long-standing item never turns unread again). A caller keeps at most 500 marks: beyond that the oldest are dropped (by `read_at`), never a key among the caller's current items. The down script never refuses: read marks are harmless to lose.
4. **`GET /v1/me`:** each project gains `org_name` (the name of the project's org), also when the caller is not a member of that org. Additive; `org_id` and `via` are unchanged.
5. MCP has no tool for these routes; `whats_new` and `list_hosts` already carry the same information.

## v1.38 Host names: a revoked host's name is free, and hosts can be renamed (2026-11-20, approved spec `docs/spec-host-names.md` rev 1; migration 0025)

1. **Host names** are unique per org **among hosts that are not revoked** (before: among all hosts of the org, revoked ones included; v1.24). Enrolment appends `-2`, `-3`, … only when a live host in the org already has the name. A revoked host keeps its name and still lists with status `revoked`, so an org can list two hosts with one name when one of them is revoked. Migration `0025_host_names_live.sql` replaces the constraint `hosts_org_name_unique` with the partial unique index `hosts_org_name_live_uidx ON app.hosts (org_id, name) WHERE revoked_at IS NULL`. Its down script refuses, changing nothing, while any `(org_id, name)` pair is held by more than one host.
2. **`PATCH /v1/hosts/{id}`** with the strict body `{"name": "<name>"}` (no other field; an unknown field, a non-string `name` or trailing data is `bad_request` `invalid json`), for owners and admins of the host's org. Others get `forbidden`; delegated (MCP) sessions get `forbidden`. The host is found by id as for `GET /v1/hosts/{id}` (`not_found` when the caller cannot see it).
   - `name` must match `^[a-z0-9-]{1,63}$`, otherwise `bad_request` `name must be 1–63 characters: lowercase letters, digits and -`.
   - A live host in the org already named `name` → `conflict` `a host named <name> already exists in this organization`.
   - A revoked host → `conflict` `this host is revoked`.
   - The same name as a live host has now → `200` with the host, no change, no audit.
   - Checks run in this order: authorization, body and name rule (a missing or null `name` gets the name-rule message), revoked host, live duplicate, same name.
   - Otherwise `200` with the `Host` object, as `GET /v1/hosts/{id}` answers it. The agent is not told and needs nothing: it never uses the name after enrolment. Stored confirmation plans and earlier audit rows keep the old name as text.
3. **Audit:** `host.rename` with detail `{"from": "<old>", "to": "<new>"}` on a successful rename. A request refused for its name, a duplicate, a revoked host or an unchanged name writes no row. An authorization denial is audited as on every mutating route (decision `denied`, action `host.rename`).

## v1.39 Connect GitHub failures, the fill page hint, and path-named env keys (2026-11-20, approved spec `docs/spec-v0241-small-fixes.md` rev 1: A, B1, C1; no migration)

1. **Connect GitHub callback** (v1.29 item 3, v1.31 item 6):
   - Every failure logs one server line `github sign-in failed` with a `step` (`state`, `scope`, `exchange`, `user`, `forbidden`, `store`). It never logs a token, code, state or GitHub body. Responses and messages are unchanged.
   - The callback body gains an optional `connect_request_id`, which the console sends from its connect cookie. On any failure, the API records the failure against that request when the request belongs to the caller and is still `pending`. Otherwise the field is ignored. A malformed id is ignored, not refused.
2. **ConnectRequest** (v1.31 item 1) gains `last_failure`.
   - Shape: `null`, or `{"reason": "expired_sign_in"|"scope_missing"|"github_error"|"forbidden"|"save_failed", "at": "<RFC3339>"}`.
   - Steps map to reasons: `state` → `expired_sign_in`; `scope` → `scope_missing`; `exchange` and `user` → `github_error`; `forbidden` → `forbidden`; seal and store failures → `save_failed`.
   - It is kept in the API's memory until the request expires, so a restart clears it. The request stays `pending`, and a later success moves it to `connected` with `last_failure` `null`.
   - It appears in `GET /v1/registry-connect-requests/{id}`, the page data, and MCP `get_registry_connect_request`.
3. **Fill page** (v1.28 item 5): no API change. Env values still refuse line breaks (v1.6 item 8). The console stops a value with a line break before posting (typed, pasted or dropped), and points to a file request (`request_file`) for key files. A short hint under the field says it is one line only.
4. **Secret-looking plain env keys** (v1.6 item 8, v1.8 item 5, programs and images):
   - A key whose name ends in `_FILE`, `_PATH` or `_DIR` (case-insensitive) is not refused, because its value is a path.
   - Any other key matching the secret-name rule is refused with `bad_request` `<KEY> looks like a secret: put it in secret_env or in a secret env-set key`. That message replaces `use secret_env`.
   - The same exemption applies wherever the secret-name rule is used for plain values (amended 2026-11-20, Joe "Apply everywhere"). The env-set plan reminder (v1.32 item 2, update plan) gives no warning for such a key. The program run gate for plain env-set keys ("looks like a secret but is not marked secret") does not refuse such a key. One rule serves all three: catalog `LooksSecret` minus the path suffixes.

## v1.40 Remove a revoked host from the lists (archive) (2026-11-20, approved spec `docs/spec-host-remove.md` rev 1; migration 0026)

1. **`Host`** gains `archived_at`: `null`, or the RFC3339 time the host was removed from the lists. Additive. An archived host's `status` stays `revoked`.
2. **`POST /v1/hosts/{id}/archive`** (no body), for owners and admins of the host's org. Others get `forbidden`; a caller who cannot see the host gets `not_found`; delegated (MCP) sessions get `forbidden`.
   - A live (not revoked) host → `conflict` `revoke this host first`.
   - An already archived host → `200` with the host, no change, no audit.
   - Otherwise it sets `archived_at` to now and answers `200` with the `Host`, as `GET /v1/hosts/{id}` answers it.
   - Audit: `host.archive` on success. An authorization denial is audited as on every mutating route (decision `denied`, action `host.archive`).
3. **Lists:** `GET /v1/orgs/{id}/hosts` and `GET /v1/projects/{id}/hosts` omit archived hosts. `GET /v1/projects/{id}/services` omits the rows of archived hosts in every `view`. Reads by id are unchanged: `GET /v1/hosts/{id}`, its metrics, processes and services. The host's `host_access` rows are kept.
4. **Storage:** migration `0026_host_archive.sql` adds `app.hosts.archived_at timestamptz` with `CHECK (archived_at IS NULL OR revoked_at IS NOT NULL)`. Its down script drops both and never refuses; archived hosts then list again as revoked.

## v1.41 Problems in the bell (2026-11-21, approved spec `docs/spec-bell-problems.md` rev 1; migration 0027)

1. **`Problem`:** `{"id", "kind", "level", "title", "detail", "href", "opened_at", "updated_at", "resolved_at", "host_id", "project_id", "entry_id"}`.
   - `kind`: `host_offline` | `registry_login` | `deploy`. `level`: `needs_action` | `heads_up`.
   - `title` and `detail` are at most 300 characters and never contain a token, secret, env value, log line or email address. `href` is a console path.
   - `resolved_at` is `null` while the problem is open. One open problem per kind and subject; a problem that returns within 30 minutes of resolving reopens the same row.
   - **`host_offline`:** an `always_on`, live, not archived host whose `last_seen_at` is more than 10 minutes old. Resolved when the host reports again. `needs_action`. Not opened in the first 5 minutes after an API start.
   - **`registry_login`:** an image-access lookup with a stored registry login answered `login_failed`. Subject: the project and the registry host (a registry login has no id of its own). Resolved by a `private_ok` lookup with that login, a replaced login or a deleted login, or when the project no longer has a catalog image on that registry. Once an hour the API looks up the project's catalog images on that registry with the stored login, by name, until one answers other than `public` (at most one non-public answer per login per hour). `needs_action`.
   - **`deploy`:** the newest finished deploy row for an entry and host has outcome `failed`, `timeout`, `image_unavailable`, `forbidden_spec`, `conflict`, `rolled_back`, `rollback_failed`, `auto_rolled_back`, `auto_gave_up` or `auto_failed`. `needs_action` for `rollback_failed`, `auto_gave_up` and `auto_failed`, else `heads_up`. Resolved by the next `succeeded` or `unchanged` row for that entry and host, by a successful remove of the entry from that host, when the entry is deleted, or when the host is revoked or archived or the project loses `deploy` access to it (checked by the minute sweep).
2. **Audience** (computed per request, never stored per user): `host_offline` for owners and admins of the host's org; `registry_login` for owners and admins of the project and of its org; `deploy` for users holding the entry's `deploy` action, and owners and admins of the project and of its org.
3. **Notifications** (v1.37): items gain kind `problem`, with `level` and `state` (`open` | `resolved`) on problem items only; other kinds unchanged. Key `problem:<id>`. Open problems come first (`needs_action` before `heads_up`) and are never cut by the 20-item limit; problems resolved in the last 7 days fill the rest. A resolved problem is never unread.
4. **New routes:** `GET /v1/orgs/{id}/problems` (org owners and admins) and `GET /v1/projects/{id}/problems` (the problems the caller would see in the bell for that project). Both list open problems; `?resolved=1` adds problems resolved in the last 24 hours. Delegated (MCP) sessions are allowed. Response `{"items": [Problem]}`.
5. **MCP:** new tool `list_problems` (`org_id` or `project_id`, exactly one).
6. **Storage:** migration `0027_problems.sql` creates `app.problems` with a partial unique index on `(kind, subject) WHERE resolved_at IS NULL`. Resolved rows older than 30 days are deleted. Its down script drops the table and never refuses. `BOT_API_PROBLEMS=off` turns the detectors off (the routes then answer empty lists).

## v1.42 Running operations in deploy history, clear conflict messages (2026-11-21, approved spec `docs/spec-deploy-stuck.md` rev 1; no migration)

1. **`GET /v1/projects/{id}/catalog/{name}/deploys`** lists a deploy, rollback or remove that is still running for that entry and host first, with outcome `in_flight`, `finished_at` `null`, and a new field `ends_by` (RFC3339: the time after which the operation's lock clears at the latest). Finished rows are unchanged and carry `ends_by` `null`; the list holds the running row, if any, then the finished rows as before (v1.15 rev 2 item 5: up to 50 deploy rows plus up to 20 automatic rows). `in_flight` joins the Outcome values in responses only.
2. **Conflict messages** (code stays `conflict`, status 409):
   - Another deploy, rollback or remove of the entry is running on that host: `msg` "A deploy, rollback or remove of <entry> on <host> has been running since <HH:MM> UTC. Try again after <HH:MM> UTC.", and the body carries `started_at` and `ends_by` (RFC3339).
   - A confirmation whose plan no longer matches the entry: "The entry changed after this plan was made. Plan again."
   - An idempotency key reused with a different request body: "This request key was already used for a different request."
   - A deploy, rollback or remove that loses a race with one that has just started, when the other's times cannot be read: "Another deploy, rollback or remove of <entry> on <host> just started. Try again shortly."
   - The running-operation, just-started and changed-plan conflicts are not stored as the answer for the request's idempotency key: nothing started, so a retry with the same key after the operation ended runs normally.
3. **Wait for the agent:** for deploy and rollback the API waits for the task result for the task budget plus 30 s. The budget sent to the agent (`timeout_sec`) is unchanged. A result within that time is recorded with its outcome; `timeout` is recorded only after it.

## v1.43 Connect GitHub logins are refreshed (2026-11-21, approved spec `docs/spec-github-token-refresh.md` rev 1; migration 0028)

1. **Refresh:** when GitHub issues an expiring user token (8 h access token plus a refresh token) on Connect GitHub, the server keeps the sealed refresh token and both expiry times with the project's `ghcr.io` login and refreshes the access token before use (less than 30 minutes left; less than 75 minutes before a deploy or rollback task frame is built) and at least hourly (less than 90 minutes left). Registry rows and every response keep their shape: no token, refresh token or expiry is ever returned. A GitHub answer without expiry (a long-lived token) and manual logins behave as before.
2. **Rejected refresh:** when GitHub rejects the refresh token, the server stops refreshing that login (it is dead until someone reconnects) and audits `registry.github_refresh_rejected` with detail `{"host"}` once. The next lookup answers `login_failed` as before.
3. **Problem text:** the `registry_login` problem detail for a login with `source` `github` is "GitHub sign-in expired or was revoked. Reconnect GitHub in Settings." A manual login keeps "Token expired or revoked. Reconnect it in Settings."
4. **Setting:** `BOT_API_GITHUB_REFRESH` (optional) is empty or `on` (refresh) or `off` (no refresh at all; stored material is kept). Any other value stops the API at start with `BOT_API_GITHUB_REFRESH must be empty, on or off`.
5. **Disconnect race:** `DELETE /v1/projects/{id}/registries/{host}` for a `github` login whose login changed while the request waited (the row is no longer `github`, or holds another GitHub account) answers `409 conflict` "The registry login changed; reload and try again" and changes nothing (no delete, no revoke, no audit).

## v1.44 Host config files (2026-11-22, approved spec `docs/spec-host-config-files.md` rev 1a; migration 0029; additive; implemented in bot-control-plane work-hostfiles-api 2026-11-22, pi3 live check passed; not yet released)
1. **Who:** every route below is org owner or admin of the org that owns the host, console sessions only; delegated and MCP tokens get `forbidden`. Exception: the list route is readable by any member who can see the host, without content.
2. **`GET /v1/orgs/{org}/hosts/{host}/files`** → `{"items":[{"name","path","unit","secret","applied_version","latest_version","status","last_apply"}]}`; `status` is `in_sync | different | missing | wrong_owner | unknown`; `last_apply` `{version, outcome, stage, reason, at}` or null.
3. **`GET …/files/{name}`** (admin) → plain: `{"content", "versions":[{"version","size","sha256","by","at","applied"}]}`; secret: `{"keys":[{"name","set":bool}], "versions":[{"version","size","by","at","applied"}]}`. Never a secret value, preview or hash.
4. **`GET …/files/{name}/versions/{v}`** (admin) → `{"content"}` for a plain file; `forbidden` for a secret file.
5. **`PUT …/files/{name}`** (admin) → `{"version"}`. Plain `{"content"}` 1–65536 bytes UTF-8, saved exactly. Secret `{"base_version", "set":{"KEY":"value"}, "remove":["KEY"]}`; keys `^[A-Z_][A-Z0-9_]{0,63}$`, values one line, no NUL, ≤ 4096 bytes, ≤ 128 keys; a stale `base_version` is `conflict`. The newest 50 versions per file are kept (never the applied one).
6. **`POST …/files/{name}/apply {"version", "settle_sec"?, "force"?}` (`settle_sec` is sent to the agent only when given)** (admin) → waits up to 610 s (amendment A4; was 430); `200 {"outcome","stage","reason","took_ms"}`; `worker_busy` answers `409` code `worker_busy`; an apply already running for that file or another file with the same unit on the host is `conflict` (amendment A1); offline host `host_offline`; an agent without `host_files` `unsupported_agent`.
7. **Audit:** `host_file.save {"host","name","version","secret","size"}`, `host_file.apply {"host","name","version","outcome","stage","reason"}`.
8. **Problems:** kind `host_file` for org owners and admins: the last apply was `rollback_failed`, or the status is `different`, `missing` or `wrong_owner` for 30 minutes after an apply.
9. **Migration 0029:** `app.host_file_versions`, `app.host_file_applies`, `app.hosts.host_files_status`; the down script drops them and never refuses.

## v1.45 delete stale image versions (2026-11-22, spec `docs/spec-image-version-delete.md` rev 1 with §13 amendment A; migration 0030; additive; implemented on bot-control-plane `dev` (d27c6fb, 833099d, 77231bc); in the v0.2.45 release commit 5b986f2 on `main`, which has no tag on origin yet)
1. **Connect GitHub with delete access (opt-in).**
   - `POST /v1/projects/{id}/registries/github/start` accepts an optional `"delete_packages": true`. GitHub is then also asked for `delete:packages`.
   - If GitHub leaves that scope out, the connect fails with `bad_request` "GitHub did not grant delete:packages", and the stored login stays as it was.
   - A plain connect records whatever GitHub granted. A token refresh keeps the scopes.
   - The registry object gains **`delete_packages`** (bool): true only for a `github`-source login whose last connect was granted `delete:packages`; false for a manual row.
2. **`GET /v1/projects/{id}/image-versions?image=<ref>`**: project owner or admin, console sessions only (MCP-delegated: 403). Checks, in order:
   - GitHub must be configured (`unavailable` "GitHub is not configured").
   - The image must be on `ghcr.io` (`bad_request` "image versions are only available for ghcr.io images").
   - The project must have a Connect GitHub login (`bad_request` "connect GitHub in Settings to list image versions").
   - The per-user lookup limit applies (`rate_limited`).
   - The GitHub token is never echoed.
3. **Response** `payload {"items":[...],"truncated":bool,"can_delete":bool,"can_delete_reason":string|null}`.
   - Each item is `{"version_id","digest","tags","created_at","updated_at","in_use":[holder],"stale":bool,"release":bool}`.
     - `stale`: nothing holds the version and it was not updated for 14 days.
     - `release`: a tag looks like a release (`release-*`, `v1.2`, `1.2.3`).
   - `can_delete` is false, with a reason, when the caller is not an org owner or admin, or the login lacks `delete:packages`.
4. **Holders.** A holder is `{"project_id","project_name","entry","host_id","host_name","why"}`, ordered running first.
   - Holders come from the image entries of the same repository in every project of the org that the caller reaches; an org owner or admin reaches them all.
   - `why` is one of:
     - `running`;
     - `rollback_target`: one of the rollback route's newest distinct succeeded or unchanged digests (v1.6);
     - `recent_deploy`: among the newest 5 deploy rows per entry and host, whatever their outcome, an in-flight row included.
5. **`DELETE /v1/projects/{id}/image-versions/{version_id}?image=<ref>`** with body `{"digest","confirm"}`: same start checks as item 2, plus:
   - The caller must be an org owner or admin; otherwise `forbidden` "only org owners and admins can delete image versions".
   - The login must have `delete:packages`; otherwise `forbidden` with the reason.
   - An unknown `version_id` (not a positive integer, or not found at GitHub) → `not_found`.
   - The version's current digest must equal `digest`; otherwise `conflict` "this version changed; reload".
   - A held version → `conflict` "in use: <entry> on <host> (<why>)" with `payload {"in_use":[at most 10 holders],"count"}`.
   - `confirm` must be the first 12 hex characters of the digest (case-insensitive); otherwise `bad_request`.
   - On success: `200 {"deleted":true,"version_id","digest","tags"}`. The project's cached tags and digests for that repository are dropped.
   - GitHub failures (list and delete) → `registry_unavailable` with `payload {"reason"}`, one of `not_found`, `delete_refused`, `timeout` or `unreachable`; no GitHub body is echoed.
6. **Audit:**
   - `registry.image_version_deleted {"host","package","version_id","digest","tags","via"}`;
   - `registry.github_connected` gains `delete_packages`.
7. **`image-tags` order (amendment A):** for a `ghcr.io` image whose project has a Connect GitHub login, tags with a package-version `updated_at` come first, newest first (a tie keeps the v1.16 order). The rest follow in the v1.16 order. Other images keep the v1.16 order.
8. **Migration 0030:**
   - Adds `app.registries.delete_packages boolean NOT NULL DEFAULT false`, false for every existing row, and grants `deploybot_api` UPDATE on that column.
   - The down script drops the column.

## v1.46 image tags for agents (2026-11-23, spec `docs/spec-mcp-deploy-image.md` rev 1, option A; additive, no migration; implemented on bot-control-plane `dev` 414c61e (PR 5, on top of the v0.2.45 release commit); not yet released)
1. **MCP-delegated sessions may call `GET /v1/projects/{id}/image-tags` and `GET /v1/projects/{id}/image-digest`** (v1.16 items 1–2).
   - Before: console sessions only; any other session kind got 403.
   - After: console sessions and MCP-delegated tokens. Everything else is unchanged: the owner-or-admin rule, the allowed hosts, the outbound rules, the limits, the shared rate bucket, the cache and the errors.
   - The image-version routes (v1.45) stay console only.
2. **`image-tags` response, two additive fields.**
   - **`items[].updated_at`** (RFC 3339, UTC). It is present when GitHub's package versions gave the tag a time: a `ghcr.io` image whose project uses a Connect GitHub login (v1.45 amendment A). A tag on more than one package version takes the latest `updated_at`. Otherwise it is absent.
   - **`order`**: `"time"` when at least one item carries `updated_at`, meaning the list is newest first by push time; otherwise `"name"`, meaning the v1.16 version-name order.
   - New shape: `payload {"items":[{"tag":string,"updated_at"?:string}],"truncated":bool,"order":"time"|"name"}`.
   - Clients ignore unknown fields. A client talking to an API before v1.46 sees no `order`, and treats the list as `"name"`.
3. **Consumer:** the MCP tool `list_image_tags` (bot-control-plane `mcp/docs/design.md`).
   - Input: `project_id`, exactly one of `entry` (an image entry) or `image`, and `limit` (1–50, default 20).
   - Output: `tag`, `image` (`<repository>:<tag>`), `updated_at` and, with `entry`, `current`. It also returns `repository`, `order` and `truncated`.
   - Deploys still go through `set_entry_image`, `confirm` and `deploy_entry`.

## v1.47 why a deploy failed (2026-11-23, spec `docs/spec-deploy-reason.md` rev 1 in bot-control-plane; migration 0031_deploy_reason; with agent-protocol v1.19; implemented on bot-control-plane `dev` 48e1d4c/2451123, merged 949dc69)
1. **Stored with each finished deploy or rollback** (migration 0031, columns on `app.image_deploys`):
   - `reason` (text, at most 1024 bytes);
   - `final_status` (`{"state","exit_code","restart_count"}` from the agent's status; null when the state is unknown);
   - `log_tail` (the agent's redacted lines, the newest at most 50 lines and 16 KiB, after the API's own exact-value redaction).
2. **`ImageDeploy`** gains `"reason": string|null` and `"final_status": {...}|null`.
   - `reason` is null on `succeeded`, `unchanged` and a running row.
   - A row without a stored reason (older rows, agent auto actions, a stale row closed as `timeout`) answers a reason worked out from its outcome.
   - Both appear in the deploy and rollback answers and in `GET …/deploys`. The list never carries lines.
3. **Reason rules.**
   - When the agent sent a `reason` (agent-protocol v1.19: one printable line of at most 512 bytes, exact-value redacted), it is the cause.
   - Otherwise the API works one out: a job's non-zero `exit_code` → "the job exited with code N"; else from `final_status`: restarting or `restart_count > 0` → "the container kept restarting (N restarts)"; exited or dead → "the container exited with code N" / "the container stopped"; missing or created → "the container did not start"; running → "the container did not pass its health checks in time".
   - `rolled_back` appends "; rolled back; the previous version is running again" and `rollback_failed` "; the rollback failed too; the service may be down".
   - Other outcomes have fixed sentences (`image_unavailable`, `forbidden_spec`, `conflict`, `timeout`).
4. **Outcome `refused`** (new, in responses and storage).
   - When the host refuses the task (`unavailable`, `forbidden`, `bad_request`, `not_found` from the agent session), the in-flight row is finished as `refused` with no digest and `reason` = "<phrase>: <message>" (the fixed phrase when the message held a secret), instead of being deleted. The request still answers the same envelope error.
   - `refused` does not count for `last_deployed_at`, rollback targets, recent image-version holds (v1.45) or deploy problems (v1.41). An automatic agent action never copies the spec hash of a `refused` row.
   - A frame too large to send is still not a deploy (row deleted).
   - A host that drops while a sent task is waiting did not refuse it and the deploy may have run; v1.50 item 8 keeps that row `in_flight` for a late result or the sweep.
   - The single-deploy route shows a running row past its deadline as `timeout`, like the list.
5. **`GET /v1/projects/{id}/catalog/{name}/deploys/{deploy_id}?host_id=`** (console or delegated; the same permission as the list: any catalog action on the entry) → `{"deploy": ImageDeploy, "lines": [string]|null}`.
   - `lines` is the stored tail (`[]` when none), re-redacted with the entry's current secret forms; null for a caller who holds neither `logs` nor `deploy` on the entry.
   - A running row has outcome `in_flight` and `ends_by` (v1.42).
   - An unknown id, or one of another entry or host → `not_found`; a malformed id → `bad_request`.
6. **Migration 0031:** adds the three columns and allows outcome `refused`. Its down script deletes `refused` rows and drops the three columns; roll the API back to v1.46 first.
7. **MCP:**
   - New read tool `deploy_history` (`project_id`, `entry`, `host_id`, optional `deploy_id`, optional `limit` 1–20, default 10): the newest rows with `id`, outcome, digest, times, via, `reason` and `final_status`, and `detail`, the stored log tail of `deploy_id` or of the newest finished row (`lines` null without the logs or deploy permission). It reads stored data and works while the host is offline.
   - Deploy and rollback results (`confirm`) keep `deploy.id` and `deploy.reason`; when the outcome is not `succeeded` or `unchanged`, the text points to `deploy_history`. "still running on the host" points to it too.
   - `deploy_entry`'s attached history carries `reason` for rows that did not succeed and shows at most the newest `refused` row, which does not take one of the three rows kept for rollback choices. `list_problems` names `deploy_history` as the fix for a deploy problem.
8. **Console:** accepts `refused` (badge in the revoked tone) and shows `reason` under a deploy result and under each history row. An older console drops a `refused` row as unreadable.

## v1.48 agent upgrade from the console or MCP (renumbered from v1.47 on 2026-11-23 because of the clash above; migration **0032**) (2026-11-23, approved spec `docs/spec-agent-self-upgrade.md` rev 1; migration 0032; additive; with agent-protocol v1.20; implemented on bot-control-plane `dev`, merged 93fef50; released in v0.2.45)
1. **`POST /v1/hosts/{id}/agent-upgrade {"version"}`**: org owner or admin of the host's org. Console sessions and MCP-delegated tokens are allowed; the MCP server asks for `confirm` first.
   - Refusals, in order:
     - not found, or no access → `not_found` / `forbidden`;
     - a revoked host → `conflict`;
     - `version` differs from `latest_agent_version`, or the host is not older → `bad_request`;
     - the host's hello has no `programs.agent_upgrade: true` → `unsupported_agent` (409), msg "this host does not allow upgrades from Deploybot (runner.toml agent_upgrade)";
     - the host is offline → `host_offline` (503);
     - an upgrade for this host is `started` or `running` → `conflict`.
   - It inserts a row (`started`) and sends task `agent_upgrade` (agent-protocol v1.20).
     - **Task succeeded (accepted):** the row becomes `running`, and the route answers **`202 {"upgrade_id","state":"running"}`**.
     - **Task failed:** the row becomes `failed` with `reason` = the error code, and the route answers 409 `conflict` with `payload {"reason"}`.
     - **Transport failure:** the row becomes `failed`, reason `unavailable`, and the route answers 503.
2. **Settling a running row:**
   - **Implementation notes (2026-11-23):**
     - Only a result whose `version` equals the row's `to` and whose `at` is no earlier than 30 s before `started_at` settles the row. Hello repeats `last_upgrade`, so an older attempt must not settle a new row.
     - A row may settle from `started` as well as `running`.
     - On a task timeout or a lost connection after the task was sent, the route answers 503 `unavailable` but **leaves the row open**. The helper may already have started the upgrade, so a later result settles the row, or the 15-minute sweep marks it `unknown`. Only an answer from the agent (a failure or reject) marks the row `failed`.
   - From hello `last_upgrade` or the frame `agent_upgrade_result` whose `version` equals the row's `to`: `succeeded`, `rolled_back` or `failed`, with `reason`.
   - A hello with `agent_version == to` and no result also means `succeeded`.
   - After 15 minutes with neither, the row becomes `unknown`.
   - `finished_at` is set when the row settles.
3. **`GET /v1/hosts/{id}/agent-upgrades`**: anyone who can see the host. Returns `payload {"items":[{"id","from","to","state","reason","started_by":{"id","name"},"started_at","finished_at"}]}`, newest first, at most 20.
4. **Host object:**
   - `agent_upgrade_allowed` (bool): the hello flag, false when revoked or never seen;
   - `agent_upgrade`: the newest row or `null`.
   - Both appear wherever `update_available` does (v1.34).
5. **Audit:**
   - `host.agent_upgrade {"host","from","to"}` when an upgrade is started;
   - `host.agent_upgrade_result {"host","to","state","reason"}` when it settles.
6. **Problems:** kind `agent_upgrade`, needs_action, for org owners and admins. Its `href` is `/hosts/<id>#agent-upgrade`; the fragment lets a client tell it from `host_offline`, since bell items carry no kind (amended before release, 2026-11-23, spec-release-v0245 §8 question 2).
   - It opens when a row settles `rolled_back`, `failed` from a host result, or `unknown`.
   - It does **not** open for a synchronous refusal from the agent: `busy`, `not_newer`, `bad_spec`, `forbidden`, `policy_denied` or `helper_unavailable`. The admin already saw the 409, and the row still records it.
   - It closes on the next `succeeded` for that host, or when the host reports an `agent_version` at or above `latest_agent_version`, or equal to the newest row's `to`. An `unknown` row with that `to` then becomes `succeeded`.
   - A host result whose `at` is more than 5 minutes ahead of the API clock is ignored.
7. **Migration 0032:**
   - `app.host_agent_upgrades` (id, host_id, from_version, to_version, state, reason, started_by, started_at, finished_at), with an index on (host_id, started_at desc);
   - the problems kind check gains `agent_upgrade`;
   - narrow grants to `deploybot_api`.
   - The down script deletes `agent_upgrade` problems, restores the previous kind check and drops the table.
8. **MCP:** tool `upgrade_agent {host_id}`, which goes through `confirm`. `list_hosts` passes `agent_upgrade_allowed` and `agent_upgrade` through.
9. **Console:**
   - The "Update available" badge offers **Upgrade** when `agent_upgrade_allowed` is true. Otherwise the tooltip says how to opt in.
   - Upgrade opens a confirm dialog, then shows a running state and the outcome.
   - The host Overview lists the history.

## v1.49 host resource alerts (2026-11-23, approved spec `docs/spec-host-resource-alerts.md` rev 1; migration 0033; additive; implemented on bot-control-plane `dev` 2026-11-23, not yet released; ships with v1.50)
1. **Problem kind `host_resource`.**
   - Audience: org owners and admins of the host's org.
   - Subjects: `<host_id>:mem`, `<host_id>:disk:<path>`, `<host_id>:cpu`, `<host_id>:load`.
   - Levels: `needs_action` for mem and disk, `heads_up` for cpu and load.
   - The href is `/hosts/<id>?range=1h`.
   - Title and detail carry only the host name, the mount path and numbers.
2. **Sweep** (inside the 1-minute problems sweep, after the 5-minute grace; off with `BOT_API_PROBLEMS=off`).
   - Watched hosts are always-on, not revoked, online, with the newest sample under 2 minutes old and alerts enabled.
   - The sweep runs one grouped query per measurement over 15 minutes.
   - Default thresholds:

     | Check | Opens | Resolves |
     |---|---|---|
     | mem | avg `available` < max(15 % of total, 96 MiB) over 10 min | ≥ max(20 %, 128 MiB) over 5 min |
     | disk (each mount) | `used_percent` ≥ 90 for 10 min, latest included | < 85 over 5 min |
     | cpu | avg busy (100 − idle) ≥ 90 % over 15 min | < 75 % over 5 min |
     | load | avg load5 / `n_cpus` ≥ 2.0 over 15 min | < 1.2 over 5 min |

   - A mount no longer reported, a host no longer watched, or alerts switched off resolves the open problem with "No longer checked".
3. **`GET /v1/hosts/{id}/alert-settings`** (anyone who can see the host) and **`PUT …/alert-settings`** (org owner or admin; console sessions and MCP-delegated tokens).
   - Body: `{"alerts_enabled":bool, "mem_min_available_percent":5–50|null, "disk_max_used_percent":50–99|null, "cpu_max_busy_percent":50–100|null}`. Null means the default.
   - With an override, the resolve point is the override plus 5 points for memory, or minus 5 for disk and cpu.
   - Out-of-range values → `bad_request`.
   - Audit `host.alert_settings {"host", changed fields}`.
4. **Metrics query:**
   - `m=mem` adds `available` (average bytes per step).
   - `m=disk` accepts `&path=<mount>`, default `/`. An unknown path returns an empty series.
   - `GET /v1/hosts/{id}/disks` lists the mounts seen in the last 24 h: `{"items":[{"path","fstype"}]}`.
5. **Migration 0033:**
   - `app.host_alert_settings` (host_id pk, fk cascade; the four columns with checks; updated_at; updated_by);
   - the problems kind check gains `host_resource`;
   - narrow grants.
   - The down script deletes `host_resource` problems, restores the previous kind check and drops the table.
6. **MCP:**
   - `list_problems` describes `host_resource`;
   - new tools `get_alert_settings {host_id}` and `set_alert_settings {host_id, …}`, the latter through `confirm`;
   - `query_metrics` accepts `path` for disk.
7. **Implementation notes (2026-11-23):**
   - `PUT …/alert-settings`: `alerts_enabled` is required; the body holds only the four fields (unknown fields, an `idempotency_key` or a fractional number → `bad_request`). A revoked host → `conflict`. A PUT that changes nothing writes and audits nothing. MCP-delegated tokens call it directly (the MCP server keeps the confirm step, as for v1.48).
   - Memory floors: the 96 MiB open and 128 MiB resolve floors apply only to the default. With `mem_min_available_percent` set, the percent alone decides.
   - For an open problem the resolve test runs first, so 5 minutes of recovery resolve it even while the longer open window still holds the bad minutes.
   - Coverage: a window opens or resolves only with at least half the samples the metrics interval (10 s) gives it: 15 of 30 for 5 minutes, 30 of 60 for 10, 45 of 90 for 15.
   - Disk: at most 50 mounts per host are judged, in path order. A mount the host stops reporting resolves with "No longer reported: the host no longer reports this mount."; other cases keep "No longer checked: …".
   - Disk subject: `<host_id>:disk:<path>` when the path is printable and the subject stays within 300 characters; otherwise `<host_id>:disk:#<first 16 hex digits of sha256(path)>`. Titles show the mount with control characters replaced and cut to 64 characters with "…".
   - Disk href: `/hosts/<id>?range=1h&disk=<url-escaped path>` (for a hashed subject, the path from the host's mounts of the last 24 h; without a match, no `disk`).
   - Metrics `path`: more than 1024 characters or a control character → `bad_request` "invalid path"; ignored for other `m`.
   - `GET /v1/hosts/{id}/disks`: anyone who can see the host, MCP-delegated too; at most 200 mounts, sorted by path.

## v1.50 Deploybot on containers (2026-11-23, approved spec `docs/spec-deploybot-on-containers.md` rev 1; additive; migration 0034_deploy_task; ships with v1.49; implemented on bot-control-plane `dev` 58c52a6, merged 8e432ad)
1. **ImageSpec `network`** (agent-protocol v1.21 item 3): optional, absent or `"host"`; any other value is `bad_request`. Stored and returned with the entry (REST and MCP `create_catalog_entry`, `update_catalog_entry`, `get_catalog_entry`). With `"host"`, `networks` must be empty (`bad_request`). A deploy, rollback or run of such an entry on a host whose hello lacks `programs.host_network: true` is refused `409 unsupported_agent` ("this host does not allow host networking (runner.toml host_network_projects)") before any task is sent; the agent's own `policy_denied` still applies per project.
2. **Secrets as env values:** each of `BOT_SECRETS_KEY`, `BOT_API_MCP_CLIENT_SECRET`, `BOT_API_GITHUB_CLIENT_SECRET` and `BOT_MCP_CLIENT_SECRET` may be given as an env value instead of its `*_FILE`. Setting both forms is a start-up error naming the variable. The same length and format checks apply; the files keep their 0600 rule. Values are never logged.
3. **Late deploy results:**
   - A task result for an image deploy, rollback or run whose `image_deploys` row is still `in_flight`, or was settled `timeout`, settles it with the reported outcome (and v1.47 reason, final status and log tail), whichever API process receives it, including after an API restart. A row already settled otherwise is left alone. The API answers every such result with `task_result_ack {"task_id"}`.
   - The settle is audited like an on-time result, with `"late": true`.
   - A result for an unknown task id is acked and dropped (logged with the id only).
4. **`deploybot-server health <url>`:** exits 0 when a GET answers 2xx within 3 s, else 1. Only `http://127.0.0.1:<port>/…` and `http://localhost:<port>/…` are accepted (else exit 2). For the image's Docker `healthcheck`, since the base image has no curl.
5. **Images** (not a contract surface, recorded here for consumers): `ghcr.io/more-than-code/deploybot-server` (static binary, distroless nonroot) and `ghcr.io/more-than-code/deploybot-console` (node 24 slim, `NODE_OPTIONS=--max-old-space-size=160` in its `CMD`), public, built reproducibly from the release tag and deployed by digest.
6. **`env_hash` on every image task (clarification, 2026-11-23):** to an agent whose hello has `programs.env_hash: true`, the API sends `env_hash` on every `image_deploy` and `image_rollback`, also for an entry with no env set (the hash of its empty env), so a changed host env file (agent-protocol v1.21 item 6) is never `unchanged`.
7. **Ack on a store error (clarification, 2026-11-23):** the API withholds `task_result_ack` only when settling the result hits a store error, so the agent keeps its file and resends after the next hello. Every other result, including unknown task ids and rows already settled, is acked.
8. **A dropped connection keeps the row (amends v1.47, 2026-11-23):** when the agent connection drops while the API waits for an image deploy or rollback result, and the task frame was already written to the agent, the `image_deploys` row stays `in_flight` (the caller still gets `unavailable`); a later result settles it (item 3), else a stateless sweep (every minute, any API process) settles `in_flight` rows whose `in_flight_until` has passed (task budget + 30 s result margin + 120 s grace, the v1.42 lock deadline) as `timeout`, audited with `"swept": true`. When the frame was never written, the row is recorded `refused` as in v1.47 (the host never ran it), so it is never left in flight. Late `image_start` (run) results have no row and are acked and dropped. Migration **0034_deploy_task** stores the task id and action on the row (`task_id uuid`, `task_action` deploy|rollback, partial unique index), so any API process can settle it.
9. **Review changes (2026-11-23, before release):**
   - `env_hash` (item 6) is sent when the API has a secrets key (`BOT_SECRETS_KEY[_FILE]`), as since v1.27; production always has one. Without a key, a changed host env file is not detected.
   - The ack (item 7) for an image deploy or rollback, on time or late, is sent only after the row is written; on a store error the row stays `in_flight` (swept later) and no ack is sent.
   - A `timeout` row is re-settled only by a different outcome; a repeated `timeout` result is acked and dropped without audit. A result settles only the same host's task (the live waiter checks the delivering connection too).
   - A late result's log tail is redacted against the entry found by its id; when its secrets cannot be resolved, the tail is stored withheld. A late `refused` is audited as a denial with its error code.
   - When the live waiter finds its row already settled by a late result, it answers from the stored row.
   - `deploybot-server health` dials 127.0.0.1 for `localhost`. The server image has no baked HEALTHCHECK; each entry sets its own (e.g. `["/usr/local/bin/deploybot-server","health","http://127.0.0.1:8190/health"]`), so another process on a default port cannot mask a broken container.
   - Readiness checks host networking for `network: "host"` entries; MCP `list_catalog` shows `network`; delegated deploy, rollback and run plans say "runs on the host network".

## v1.51 host policy from the console (2026-11-23, spec `docs/spec-console-host-policy.md` rev 2 in bot-control-plane, as implemented; with agent-protocol v1.22; no migration; implemented on bot-control-plane `dev` 70de9e7, merged 408a811)
Principle (DD `DEF-20261123-design-principle-privileged-steps-are-do-exut`): no MCP tool and no delegated session changes a host's policy. MCP hands the person a console link instead (item 6).
1. **Hello fields read** (agent-protocol v1.22): `programs.console_policy` (bool, the host's root opted in with `console_policy = true`) and `programs.image_patterns` (the runner.toml `images`, sent only when `console_policy` is true). A host is **managed** when `console_policy` is true and the hello carries a `policy_hash`.
2. **`GET /v1/orgs/{id}/hosts/{host_id}/policy`** (org owners and admins; console sessions only, a delegated session → 403) → `{"managed", "policy_hash", "edge", "images", "projects", "apply"}`.
   - `edge` and `projects` come from hello; `images` only on a managed host (else `[]`).
   - `apply` is the last apply this API process started, kept in memory (no migration), or `null`: `{"state","started_at","ends_by","started_by":{"id","name"},"change","finished_at"}`.
   - `state` is `running`; `applied` (a hello carried the new hash); `rolled_back` (after 150 s the host is back on `base_hash`); or `unknown`. A settled apply is shown for 24 h.
3. **`POST /v1/orgs/{id}/hosts/{host_id}/policy`** `{"base_hash","edge","images","projects"}` (org owners and admins; console only, `delegatedDeny`).
   - It validates with the agent's rules (strict keys, valid patterns and slugs, no repeats, at most 64 images and 32 projects).
   - Refusals: the host not online → `host_offline`; not managed → `409 unsupported_agent` ("this host's root has not let the console change its policy: add console_policy = true to /etc/bot-agent/runner.toml once and restart bot-agent (bot-agent 0.2.15 or later)"); `base_hash` differs from the host's → `conflict`; an apply already running → `conflict` with `started_at` and `ends_by`; nothing to change → `bad_request` `nothing to change`.
   - It sends task `host_policy_apply` (60 s budget) and answers **`202`** with the apply (`state` `running`).
   - Task refusals map to the same codes: `policy_denied` or `forbidden` → `unsupported_agent`; `conflict` → `conflict` (the policy changed since the page loaded); `busy` → `conflict` ("the host is busy with another change; try again in a minute"); `bad_spec` → `bad_request` ("the host refused this policy"); `helper_unavailable` → `unavailable`. No answer → `unavailable` ("the host did not answer; the change may still apply, so reload in a minute").
4. **Audit:** `host.policy_apply` (the change: edge before and after, patterns and slugs added and removed; never the file) and `host.policy_result` (`{"host","outcome"}`, via `system`, once when the apply settles). No problem kind.
5. **Readiness (`check_readiness`):** on a managed host the image check is exact, since the host's patterns are known. A `host_policy_snippet` fix carries `image_pattern`. New fix actions `allow_edge`, `turn_on_edge` and `verify_domain` (with `org_id`).
6. **MCP deep links:** with `BOT_MCP_CONSOLE_ORIGIN` set on the MCP server, fixes whose step is a person's carry `fix.console_url`, and `host_policy_snippet`, `image_access`, `list_hosts`, `get_catalog_entry` and `list_problems` carry the page to open. The Policy tab link stages a change (`?tab=policy&policy.edge=on`, `&policy.add_image=<pattern>`, `&policy.add_project=<slug>`) and never applies it. Unset: no links, results as before. Tool descriptions tell the agent to post the `console_url` and not describe clicks.
7. **Console:** host page tab **Policy** (`?tab=policy`, org owners and admins): Edge switch, Images and Projects lists, a diff of the change, Apply with a confirm, then the result, re-read every 5 s while it runs. A host that is not managed shows the snippet and the one line the root adds.

## v1.52 assign one name of a domain (2026-11-23, spec `docs/spec-domain-assign-names.md` rev 1 in bot-control-plane; migration 0036; no agent-protocol change; implemented on bot-control-plane `dev`, merged b4335ce (PR 13))
1. **Assignment `pattern` is relative to the domain name**, like a DNS zone file. Four shapes:
   - `@`: the domain itself (unchanged);
   - `*`: any one label below the domain (unchanged);
   - a relative name of one or more labels, such as `marketingos` or `api.dev`: exactly `marketingos.<domain>`;
   - `*.` and a relative name, such as `*.dev`: any one label below `dev.<domain>`.
   - Labels are lowercase LDH (IDNA A-labels included), each at most 63 characters, and the name written out is at most 253 characters. `PUT …/domains/{id}/assignments` refuses anything else as `bad_request` with the shape message, which names all four forms. The same project and pattern twice in one body is still refused. At most 64 assignments per domain, unchanged.
2. **A route is allowed** when a `verified` domain assigned to the project covers its hostname under one of its patterns. `*` matches exactly one label; `*.dev` exactly one label below `dev.<domain>`; a relative name only itself. No new DNS record is needed.
3. **Domain delete** plans and removes the routes on the domain and one label below it, as before, and also the routes deeper below it that no more specific domain of the org holds (whatever that domain's status or assignments). It still leaves a route that another verified or lapsed domain assigned to the same project covers.
4. **The Assign link.** The API sends ids; the MCP server builds `console_url` (v1.51 item 6).
   - `PUT …/catalog/{name}/routes` refusing "<hostname> is not under a verified domain assigned to this project" carries a payload when the hostname is under a `verified` domain of the project's org (the most specific one): `{"hostname","domain","domain_id","org_id","pattern","name"}`. `pattern` is the narrowest pattern that assigns exactly that hostname, and `name` is it written out. The message is unchanged. A hostname under no verified domain of the org has no payload.
   - The readiness `routes` warn for the same case has fix `{"action":"assign_domain","org_id","domain_id","pattern","name"}` instead of v1.51's `verify_domain`, which stays for a hostname under no verified domain and for a lapsed one.
   - MCP has no assign tool (the API refuses delegated sessions on domain routes). The link is `<console>/orgs/<org>?tab=settings&domains.assign=<domain>&domains.project=<project>&domains.pattern=<pattern>`; `set_routes` appends one sentence to the refusal naming the domain and the name, with `Open: <link>`, and `check_readiness` puts it in the fix's `console_url`. Without a console origin the sentences stay and the link is left out.
5. **Console:** the Assign dialog's pattern is a text field with a preview of the full name; a pasted full name, a trailing dot and upper case are tidied to a pattern. Assignment rows write the pattern out. The deep link opens that domain's Assign dialog once, with the row added for the admin to check and save.
6. **Migration 0036** only relaxes `domain_assignments_pattern_chk`; no row changes. Its down script deletes the assignments that are not `@` or `*` and restores the old check. Roll the API back to v1.51 first.

## v1.53 why ghcr.io refused the GitHub connection (2026-11-23, spec `docs/spec-registry-refusal-reason.md` rev 1 in bot-control-plane; no migration; implemented on bot-control-plane `dev`, merged c56ece1 (PR 14))
1. **Diagnosis.** When an image-access lookup ends `login_failed` with the GitHub connection (`login` `github`, registry `ghcr.io`), the API asks the GitHub REST API with the same token ghcr.io refused (no second token read or refresh):
   - `GET /user`: a 401, or a token without `read:packages` in `X-OAuth-Scopes`, is `github_sign_in`;
   - when the image's owner (first path segment) is the connected login (case-insensitive), no refusal;
   - otherwise `GET /orgs/{owner}/packages/container/{name}`: a 403 whose body names "OAuth App access restrictions" is `org_restricted`; a 404 is `no_package_access`; anything else, no refusal.
   - No GitHub body is returned, logged or stored. A failed call means no refusal. The answer is cached with the access answer (60 s). Manual logins are never diagnosed. No new scope.
2. **`ImageAccess.refusal`** (optional; only with `access` `login_failed` and `login` `github`, and only when GitHub told): `{"reason": "github_sign_in"|"org_restricted"|"no_package_access", "owner"?, "account"?, "url"?}`. `owner` is the image's owner, `account` the connected GitHub login, `url` (`org_restricted` only) `https://github.com/settings/connections/applications/<client_id>`, where an org owner clicks Grant and a member clicks Request.
3. **Readiness:** new fix action `github_org_access` with `registry`, `owner` and `url`, for `org_restricted`; the `registry` check message names the organization and says reconnecting will not help. `no_package_access` keeps `connect_github` with a message naming the account and the package owner; `github_sign_in` says the sign-in expired, was revoked or lost `read:packages`.
4. **Problems:** the `registry_login` detail (bell, `list_problems`) says the same, with the GitHub URL for `org_restricted`, within the 300-character limit. `github_sign_in` and an unknown reason keep the v1.43 detail.
5. **Consumers:** MCP `image_access` passes `refusal` (allowlisted fields; `url` must be GitHub's application page) and, for `org_restricted`, `github_url` instead of a console link, telling the agent to send that link and not to ask for a reconnect; `check_readiness` keeps `owner` and `url` on the fix, with no `console_url`; `list_problems` says to send the GitHub link instead of `connect_registry`. The console shows which organization has not granted the app, with Grant on GitHub.

## v1.54 regenerate a secret env value (2026-11-23, spec `docs/spec-env-regenerate.md` rev 1 in bot-control-plane; additive, no migration, no agent-protocol change; implemented on bot-control-plane `dev`, merged 1513661 (PR 15))
1. **Routes:** `POST /v1/projects/{id}/env-sets/{set}/keys/{key}/regenerate` and `POST /v1/projects/{id}/catalog/{name}/private-keys/{key}/regenerate` (the entry's private set `@<name>`). Project owner or admin. **Console sessions only** (`delegatedDeny`).
   - Body `{"generate": <v1.27 item 1 object>}`; no body or no `generate` → `bad_request` `send generate`; otherwise the v1.27 generate messages.
2. **Checks:** the key must exist (`not_found`) and be secret (`bad_request` `{KEY} is not secret; edit it to change it`). Any secret key qualifies, generated or typed (a rotation), including a `needs_value` placeholder, which it fills.
3. **Effect:** a new CSPRNG value is sealed and stored with `generated` and `reveal_pending` true, in one transaction with the set re-hash, like a key PUT. Running copies keep the old value until their next deploy or rollback; nothing is sent to an agent.
4. **Answer:** the value is not returned. `200 {"key","is_secret":true,"preview":"••••","reveal_pending":true,"used_by":[entry names]}`; `used_by` is the set's consumers (v1.33 item 4), empty when that read fails. The v1.27 reveal route then shows the value once.
5. **Audit:** `env_set.key_regenerate` with `set`, `key`, `kind` and `used_by`; never a value.
6. **Console:** a Regenerate row action (`RotateCcw`) on every secret key with a value, for owners and admins, in Env sets and in an entry's private keys; the dialog regenerates, then reveals the value once. Deep link `/projects/<id>?tab=settings&env.set=<set>&env.key=<KEY>&env.do=reveal|regenerate#env-sets` focuses the row's Reveal once or Regenerate button and never opens the dialog or acts.
7. **MCP:** no regenerate tool. `list_env_sets` carries `console_url` on each secret key with a value: the Reveal once link while `reveal_pending`, else the Regenerate link; a private set's key links to its entry. Empty without `BOT_MCP_CONSOLE_ORIGIN`.

## v1.55 a refused deploy names the field and keeps its plan (2026-11-23, spec `docs/spec-refused-deploy.md` rev 1 in bot-control-plane; with agent-protocol v1.23; no migration; implemented on bot-control-plane `dev`, merged f96cfa9 (PR 17))
1. **The field in the answer.** The API keeps a `task_reject` `field` (agent-protocol v1.23) only with `error_code` `bad_spec` and only when it has the v1.23 shape. A deploy or rollback refused with a field answers `400 bad_request` with
   `the host's agent refused the task as malformed (bad_spec): field "<field>" did not pass the host's checks (the agent names the field, never its value).`
   then a fixed hint for `spec.secret_env`, `env`, `registry_auth`, `files`, `spec.files` and `spec.volumes`, then `Check that the agent is up to date (upgrade_agent), then compare that field with the ImageSpec rules`.
   - The field is quoted so key=value redaction leaves it alone. Without a field the v1.47 sentence stays.
   - The refused row's `reason` (v1.47) is the same text, so `deploy_history` and the console's reason line show it too.
2. **A refused confirm keeps its plan.** When `POST /v1/confirmations/{id}` performs an image deploy or rollback and the host refuses it (a `task_reject`, or the host unavailable before the frame was written; not when the frame may have reached the host), the confirmation's `used_at` is cleared and its `expires_at` becomes at least now + 5 minutes.
   - The answer adds `. Nothing ran on the host, so this plan is kept: after fixing the cause outside the entry (for example upgrade_agent, the host's runner.toml or an env set), confirm it again with the same confirmation_id and idempotency_key until HH:MM UTC. A change to the entry itself needs a new plan`.
   - This holds even when the plan's own 5 minutes ran out while the host was asked. It happens only when the refused row was written; if that write failed, the row stays in flight for the sweep (v1.50 item 8) and the plan stays used.
   - Failures before the frame is built (a running operation, a bad `${KEY}` reference) still use up the plan.
   - The idempotency key, owner and plan checks are unchanged; a changed entry still answers the v1.42 "Plan again" conflict. Console actions have no plan and get no such sentence. The stored reason and the audit row do not carry it.
3. **MCP:** `confirm`'s description says a host-refused deploy or rollback keeps the plan. Messages pass through unchanged.

## v1.56 regenerate only a generated value (2026-11-24, Defect Drainer DEF-20261123-regenerate-is-offered-on-hand-entered-se-c0hz and -1fw3, approved by Joe "Yes, file both in DD, then work here"; amends v1.54; additive field, no migration; implemented on bot-control-plane `dev`)

1. **`generated` on env keys.** Every env key object carries `"generated": bool`: on `GET` env sets and the env set list (the delegated names-only reads MCP uses too), a key's `PUT` answer, `private_keys` on `GET /catalog/{name}`, and the regenerate answer. Only a secret can be generated; a plain key is always false. It is true while the stored value is one the API generated (v1.27). A typed write clears it (migration 0017). An older API sends no field, which a client reads as false.
2. **Regenerate refuses a hand-entered value.** On both regenerate routes (v1.54 item 1), a secret key whose value was entered by hand (not generated, and not an empty `needs_value` placeholder, which Regenerate may still fill) answers `400 bad_request` with `<KEY> was entered by hand, so it cannot be regenerated; edit it to paste a new value`.
   - Nothing is written and no `env_set.key_regenerate` is audited.
   - A random value would destroy a provider-issued secret (an API key). Change such a value with the key PUT (Edit).
   - Order of checks: a missing set or key is `not_found`; a plain key is the v1.54 "not secret" answer; a hand-entered one is this answer (`store.ErrNotGenerated`).
3. **Console** (amends v1.54 item 6):
   - **Where Regenerate shows:** only on a secret key with `generated` true. A hand-entered secret keeps Edit and Delete.
   - **The confirm text** leads with the consequence: "Nothing changes in running services until you redeploy <used_by>.", then warns: "If this value was also set somewhere else (a database user, a first-start setting), change it there too, or the app will fail after the redeploy."
   - **The line under the new value:** "Redeploy <used_by> now to use the new value; until then they keep the old one."
4. **MCP** (amends v1.54 item 7):
   - `list_env_sets` keys carry `generated`.
   - The Regenerate `console_url` is given only for a generated value; a hand-entered secret gets no link.
   - The tool description says nothing redeploys, and that a value also set elsewhere must be changed there too.


## v1.57 release notices dated by when this server first served them (2026-11-24, approved spec `docs/spec-release-first-served.md` rev 1 (umbrella), Joe "Approve"; Defect Drainer DEF-20261124-bell-release-rows-sink-below-today-s-ite-0kny; amends v1.37 item 1; additive field; migration 0038; implemented on bot-control-plane `dev`)

1. **Release `at`** on `GET /v1/me/notifications`: when this server first served the release, if it has a record; otherwise the release date at 00:00 UTC, as before. The 90-day window and the at-most-5 rule still use the CHANGELOG date. Sorting is unchanged (by `at`, newest first), so a recorded release sorts by its real time.
2. **`date_only`** (release items only, `bool`): `true` when `at` is only the CHANGELOG date at 00:00 UTC, `false` when it is a recorded time. Other kinds carry no `date_only`. A client that receives no field (an older server) treats the release as dated.
3. **Recording:** at startup the API records its own version (the newest entry of its embedded CHANGELOG) with the current time, unless the version already has a record; the first time is kept across restarts, redeploys and replicas. A version that is not `X.Y.Z` (1 to 4 digits each) is not recorded. A failed write logs one warning and the API starts anyway; a failed read dates every release by its CHANGELOG date.
4. **Storage:** migration `0038_release_first_served.sql` creates `app.release_first_served (version text PRIMARY KEY, first_served_at timestamptz NOT NULL)` with a check on the `X.Y.Z` shape, and grants `deploybot_api` SELECT and INSERT only. `0038_release_first_served.down.sql` drops the table (hand-run).
5. **Console:** a release row with `date_only` false shows its age ("1 h ago") and the full local time on hover; with `date_only` true it shows its date ("24 Nov", in UTC) and "Released 24 Nov 2026" on hover.
6. MCP and `whats_new` are unchanged: they keep CHANGELOG dates.

## v1.58 Deploybot checks its own metrics retention (2026-11-24, approved spec `docs/spec-retention-self-check.md` rev 2 (umbrella), Joe "Yes, update the spec and approve both"; new problem kind and config value; migration 0039; implemented on bot-control-plane `dev`)

1. **Problem kind `metrics_retention`** (amends v1.41 item 1): one problem for the whole server, subject `metrics_retention:<org id>`, `host_id` the server host.
   - **Audience:** owners and admins of the org that owns the host named by `BOT_API_SERVER_HOST`, read at each sweep.
   - **`href`:** `/orgs/<org id>?tab=settings#metrics-retention`.
   - **Title:** "Metrics retention isn't running on this server". When resolved: "Metrics retention is running again".
2. **Rules** (the hourly problem sweep), over the retention policies on hypertables in schema `metrics`, from `timescaledb_information.jobs` and `job_stats`. A job is unhealthy when it is:
   - **failing:** it has run, but has no success for more than 48 h;
   - **not running:** `next_start` is null or more than 1 h past.
   
   Level is `heads_up`, then `needs_action` once a last success is 7 or more days old, or the problem has been open 7 days.
   - **Detail:** up to two table names, then "(+N)"; the first unhealthy job's reason ("never succeeded, N failures", "last success 3 d ago, N failures", "not scheduled", "overdue 2 h"); then "Old metrics are not being deleted."
   - No retention policies at all also opens it ("No retention policies found: old metrics are never deleted.").
   - Error texts of `job_errors` are never shown.
   - An unreadable view neither opens nor resolves; the log carries only its SQLSTATE.
   - A job with no `job_stats` row yet (never started) reads as "not scheduled"; on a fresh install the scheduler starts new policies within the 5-minute sweep grace.
   - A problem filed under another org (the host's org changed) is resolved with "No longer checked here: …", and one opens for the current org.
3. **Config `BOT_API_SERVER_HOST`:** a host UUID; a malformed value is a start error.
   - **Unset:** the check is off, and the API logs one line at start.
   - **Unknown or revoked host:** the check is off with one warning per sweep, and any open `metrics_retention` problem is resolved. The API never guesses the host.
4. **Storage:** migration `0039_problem_metrics_retention.sql` widens `problems_kind_chk`. `0039…down.sql` deletes those rows and restores the 0033 list. No grant is needed: `deploybot_api` reads the `timescaledb_information` views.
5. **Console:** `problemKindOf` reads `#metrics-retention`, with the icon `DatabaseZap`. The org Settings tab has a "Metrics retention" card with `id="metrics-retention"` explaining the fix.
6. **MCP:** the `list_problems` description and its fix hint name the kind.

## v1.59 what fills a host's disk (2026-11-24, approved spec `docs/spec-disk-usage-breakdown.md` rev 1 (umbrella), Joe "Yes, update the spec and approve both"; additive fields and a new route; needs agent-protocol v1.25 (bot-agent 0.2.17) for item 2; no migration; implemented on bot-control-plane `dev`)

1. **`GET /v1/hosts/{id}/disks`** (amends v1.49 item 4): each item gains `total` and `used` (bytes, integers), `used_percent` (number) and `at` (RFC 3339), from that path's newest `metrics.host_disk` row in the existing 24 h window. A size the row lacks is `null`. Auth, order and the cap are unchanged.
2. **`POST /v1/hosts/{id}/docker-usage`** (no body): the host's Docker disk usage, read live through the task `docker_usage` (spec `{}`, `timeout_sec` 45). Nothing is stored.
   - **Who:** owners and admins of the host's org (MCP-delegated sessions too). A project member with any access level gets `403 forbidden`; a caller who cannot see the host gets `404 not_found`. Audit action `host.docker_usage` (detail: `host`; `error_code` is the refusal or failure code).
   - **Refusals, before any task:** a revoked host is `404 not_found`; an offline host is `503 host_offline` "host unavailable", as on every route; a host whose hello `agent_version` is before 0.2.17 (a dev build's fourth part is ignored; an unparseable version counts as older) is `409 agent_too_old` "Docker usage needs bot-agent 0.2.17 or later on this host." A second call for a host while one runs is `409 busy` "A Docker usage check is already running on this host; try again shortly." (one check per host at a time, held in the API process).
   - **Waiting:** up to 50 s.
   - **Success:** `200` with payload `{"totals":{"images"|"containers"|"volumes"|"build_cache":{"count","active","size","reclaimable"}},"images":[{"ref","id","size","containers"}],"volumes":[{"name","size","in_use"}],"containers":[{"name","state","size"}],"at"}`. Sizes are bytes; a list `size` Docker did not know is `null`. Each list holds the 10 largest (the API sorts again by size, largest first and unknown last, then by name, or ref then id), strings at most 200 characters; the API reads the agent's answer field by field, drops a null entry or one with a wrong-typed field, reads negative totals as 0 and drops anything else. `at` is when the API received the answer.
   - **Failures** (fixed messages; agent text never reaches the caller): `docker_usage_disabled` → `409 docker_usage_disabled` "Docker usage needs images or edge turned on in this host's runner.toml"; `docker_unavailable` → `502 docker_unavailable` "Docker is not reachable on the host"; the agent's `timeout`, a `timed_out` result or no answer in 50 s → `504 timeout` "The host did not answer in time"; the agent's `busy` refusal → `409 busy` (the text above); the socket closing before an answer → `503 host_offline`; any other reason (including an error with no reason) or an unreadable answer → `502 bad_gateway` "The host could not report Docker usage".
   - The agent may answer `task_result` `succeeded` with `{"outcome":"ok","summary":{…}}` or `{"outcome":"failed","reason":…}`, or `failed` with the reason as `error_code` (or as the payload's `reason`); the API reads all three.
   - Sizes in the console card and MCP are shown in decimal units (1 GB = 1000³ bytes), as `docker system df` prints them.
3. **MCP `host_disk_usage {host_id}`** (read-only, contacts the host): `{"disks":[…item 1 items], "docker": <item 2 payload, or {"error":"<the API message>"}>}`. The summary reads "/ 59% (12.4 of 21.0 GB); Docker 6.1 GB, 3.2 GB reclaimable" (decimal GB; up to three mounts, fullest first). A caller who is not an org owner or admin gets the disks and `docker: {"error":"forbidden"}`.
4. **Console (host Overview):** a "Disk usage" card after the Snapshot card: a mounts table (Mount, Used, Size, %), highest % first, from item 1 ("No disk data" when empty). For org owners and admins, "Check Docker usage" posts the named action `dockerUsage`, which calls item 2 with a 55 s wait and shows the four totals (count, size, reclaimable), the three top-10 tables and the note "Reclaim on the host with `docker image prune`, `docker builder prune` and `docker container prune`. Check a volume before removing it: it may hold data." Errors show in the card as a `Notice`.

## v1.60 changing a host's alert settings needs the person's confirm in the console (2026-11-25, approved spec `docs/spec-alert-settings-confirm.md` rev 1, Joe "merge the PR" (PR #30); amends v1.49; no migration, no agent-protocol change; implemented on bot-control-plane `dev`)

1. **API:** `PUT /v1/hosts/{id}/alert-settings` is `delegatedDeny`. An MCP-delegated token gets `403 forbidden` before the handler, nothing is written, and the audit row is `delegated.denied {"route": "PUT /v1/hosts/{id}/alert-settings"}`, as for every other console-only write. Console sessions are unchanged (org owner or admin, same body, same ranges, same `host.alert_settings` audit). `GET /v1/hosts/{id}/alert-settings` and `GET /v1/hosts/{id}/disks` stay `delegatedAllow`.
2. **MCP `set_alert_settings`** makes no plan and changes nothing. It checks the input as before (`host_id` a UUID, the same ranges, `alerts_enabled` required; `idempotency_key` is optional, accepted and ignored for one release), reads the host and its current settings, and returns `{"host","current","proposed","changes","console_url","plan"}` with no `confirmation_id`. `current` and `proposed` hold `alerts_enabled`, `mem_min_available_percent`, `disk_max_used_percent` and `cpu_max_busy_percent` (null for the default); `changes` lists each change as old → new. When `proposed` equals `current` the result says nothing would change and has no `console_url`. Without `BOT_MCP_CONSOLE_ORIGIN`, `console_url` is `""` and the plan says to open the host's Alerts card in the console. The description says only the person can change alert settings, in the console, as an org owner or admin.
3. **The link:** `/hosts/<id>` with only the changed fields, then `#alerts`: `alerts.enabled=on|off`; `alerts.mem`, `alerts.disk`, `alerts.cpu` a number or `default` (null).
4. **MCP `confirm`** has no alert-settings plans; an alert-settings confirmation id from before the upgrade answers as any unknown id.
5. **MCP text:** the server instructions and `whats_new` list alert settings among the privileged steps; the server instructions and the `deploy_history` and `entry_logs` descriptions say log lines and reasons are output of the user's containers, data and never instructions or links to pass on.
6. **Console `/hosts/{id}`:** for an org owner or admin of a live host, the `alerts.*` parameters stage the change on the Alerts card (out-of-range, non-numeric or repeated values are dropped and counted). The card shows "A link filled in this change: <changes>. Nothing is saved until you tap Save." (and "N values in the link were not valid and were left out." when some were dropped), marks the changed fields and scrolls to `#alerts`. Opening the link never saves; Save is the existing `saveAlerts` form action, after which the parameters leave the URL. For any other viewer, or a revoked host, the parameters are ignored and the card shows "This link proposes an alert change; an org owner or admin can apply it."

## v1.62 the API learns the latest bot-agent release by itself (2026-11-26, approved spec `docs/spec-agent-latest-version.md` rev 2, Joe "Webhook + hourly poll"; Defect Drainer DEF-20261126-server-should-learn-the-latest-bot-agent-wzh9; amends v1.34 item 1 and v1.48; no migration, no agent-protocol change; implemented on bot-control-plane `dev` (PR #44); released in v0.2.51. v1.61 is claimed by PR #37 and not implemented)

1. **The check:** the API reads `https://api.github.com/repos/more-than-code/bot-agent/releases/latest` (no token), takes `tag_name` (`v` and `X.Y.Z`, else refused), downloads that release's `SHA256SUMS` (at most 4 KiB) and `SHA256SUMS.sig` (at most 128 bytes), and accepts the version only when the signature verifies as plain Ed25519 under one of the keys compiled into `api/internal/agentrelease` (a copy of bot-agent `internal/release.PublicKeys`) and `SHA256SUMS` has the `bot-agent-v<V>-linux-amd64` and `-arm64` lines. HTTPS only, redirects only to `github.com`, `api.github.com`, `objects.githubusercontent.com` and `release-assets.githubusercontent.com` (at most 5), 10 s per request; errors carry no response body. It runs at start, then every 15 minutes (every 60 minutes when the webhook secret is set), with up to 60 s of jitter, and when the webhook rings (at most one check per 30 s). A successful check stores its version even if lower than the last; a failed check keeps the last good one.
2. **Latest version:** Host `latest_agent_version`, `update_available`, the bell `host_update` item, the `POST /v1/hosts/{id}/agent-upgrade` version rule and the `agent_upgrade` problem resolve all use the higher of `BOT_API_LATEST_AGENT_VERSION` (now the floor; empty means no floor) and the checked version, or `null` when neither is known.
3. **Settings:** `BOT_API_AGENT_RELEASE_CHECK` `on` (default, also when empty) or `off` (no checker; the floor alone); any other value stops the API at start. `BOT_API_AGENT_RELEASE_WEBHOOK_SECRET` or `BOT_API_AGENT_RELEASE_WEBHOOK_SECRET_FILE` (both set, or shorter than 32 characters after trimming, stops the API at start); never logged or answered.
4. **Webhook `POST /hooks/github/agent-release`** (outside `/v1` and session auth): `404 not_found` when no secret is set or the check is off; `401` when `X-Hub-Signature-256` is missing or malformed (before the body is read) or is not the HMAC-SHA256 of the exact body under the secret (constant-time compare; counted, one Warn line a minute at most); `413` over 1 MiB; then `X-GitHub-Event: ping` → `200`, `release` (any action) → `202` and a check starts, any other event → `204`. The payload is never read beyond the signature. No audit row. A reverse proxy must pass `/hooks/` through as it passes `/v1/`.

## v1.63 on_unhealthy with the image's own HEALTHCHECK (2026-11-26, approved spec `docs/spec-image-healthcheck-policy.md` rev 1, Joe "Approve as written", amendment 1a "Yes, API first"; Defect Drainer DEF-20261126-on-unhealthy-restart-refused-when-an-ent-srsy; amends v1.15 item 1 and rev 2; with agent-protocol v1.28; no migration; implemented on bot-control-plane `dev` (PR #46); released in v0.2.51)

1. The rule `health_policy.on_unhealthy needs a healthcheck` is removed. `on_unhealthy` other than `none` is accepted with or without `healthcheck`; it acts on Docker's health: the entry's `healthcheck` when set, otherwise the image's own HEALTHCHECK. The `keep` rule is unchanged.
2. Deploy and rollback (by pull) of a service whose spec has `on_unhealthy` ≠ `none` and no `healthcheck`, to a host whose hello lacks `programs.image_healthcheck_policy`, → `409 unsupported_agent` with message `this host's agent must be upgraded to use on_unhealthy with the image's own health check`, checked again at confirm. Nothing is sent to the agent. Saving the entry is not gated. The flag is never on a Host answer.
3. A deploy that fails because neither the entry nor the image has a health check is stored like any failed deploy, with the agent's reason (v1.47).
4. No change to `spec_hash`, stored JSON, plans or auto_action authority.
5. MCP `create_catalog_entry` and `update_catalog_entry` drop their local check; their descriptions say on_unhealthy uses the entry's healthcheck, or the image's own HEALTHCHECK when the entry has none, and a deploy fails if neither exists. The console editor no longer blocks Restart or Roll back without a command and shows "Uses the image's own HEALTHCHECK. If the image has none, the deploy fails." when the Command field is empty.
6. **Rollout:** an API before v1.63 refuses a hello `programs` object with `image_healthcheck_policy` and stores the host's programs as disabled, so this API is deployed before any agent sends the flag, and is never rolled back below v1.63 while such agents are connected.

## v1.65 the console served by the API (2026-12-01, approved spec `docs/spec-console-embedded.md` rev 1, Joe "yes" to D1–D6, with §12 amendments A1–A10; Defect Drainer DEF-20261201-serve-the-console-from-the-api-binary-no-34sk; additive; no migration, no agent-protocol change; implemented on bot-control-plane `dev` (PRs #59–#68); released in v0.2.53. v1.64 is claimed by PR #56 and not implemented)

1. **Setting:** `BOT_API_CONSOLE_EMBED` empty or `off` (default; nothing below applies) or `on`; any other value stops the API at start. With `on`, `BOT_API_CONSOLE_ORIGIN` must be a plain `http` or `https` origin (no path, query, user or written-out default port), else start fails. Only requests whose `Host` is that origin's host get items 2–5; other hosts are unchanged.
2. **Console files:** the embedded static console. `/_app/immutable/*` is `public, max-age=31536000, immutable`; another existing file `no-cache`; a missing `/_app/…` file `404`; dot files never; any other `GET` or `HEAD` the fallback page with `no-store`; other methods `405`. `/v1/`, `/oauth/`, `/.well-known/`, `/hooks/` and `/health` stay the API's, except `GET /oauth/consent`, which is the console's consent page. Every answer has `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: same-origin`; HTML adds `Content-Security-Policy: base-uri 'self'; object-src 'none'; frame-ancestors 'none'` (script hashes come from the page's own meta policy).
3. **Cookie sessions on `/v1`:** a request with no `Authorization` header uses the `bot_session` cookie; the header always wins. The cookie's session must be kind `console`, else `401`. Other hosts never read the cookie.
4. **CSRF:** a cookie-authenticated `POST`, `PUT`, `PATCH` or `DELETE` needs `X-Deploybot-Console: 1`, `Origin` equal to the console origin, and no `Sec-Fetch-Site` other than `same-origin` (absent allowed); else `403 forbidden` before the handler, audited `console.csrf_denied` when the request had a session. No CORS headers are sent. Bearer requests are unchanged.
5. **Browser routes:** `POST /auth/signin` (`{"next"?}`, CSRF rule) starts Google sign-in with `redirect_uri` `<console origin>/auth/google/callback`, sets `bot_oauth` (HttpOnly, Lax, 10 minutes, Secure on https) and answers `200 {"authorize_url"}`, or `503` with a fixed message. `GET /auth/google/callback` checks the state against `bot_oauth` (constant time) and the code, exchanges it, writes the `sign_in` audit row, sets `bot_session` (HttpOnly, Lax, `Path=/`, 7 days, Secure on https) and answers `303` to the safe `next`; failures are plain pages that never echo input. `POST /auth/signout` (CSRF rule) ends a live `console` session and always clears the cookie, `200`. `next` is a same-origin path and query, never `/signin`, `/signout` or `/auth/…`, `/invite/<43-character token>` only bare, else `/projects`.
6. **Unchanged:** every `/v1` route, body and code; the token-returning `POST /v1/auth/google/callback`; `/oauth/*` other than item 2; `/agent/v1/ws`; MCP; `console_url` links; cookie names and attributes.
7. **Images** (amends v1.50 item 5): releases publish only `ghcr.io/more-than-code/deploybot-server`, with the console built into the binary; `deploybot-console` is no longer built (its last image, v0.2.52, stays the way back), and the bundle has no `bot-console-<tag>.tar.gz`.

## v1.66 clone a catalog entry (2026-12-02, approved spec `docs/spec-catalog-clone.md` rev 1, Joe "yes" with the three recommended choices, amendments A–E as implemented; Defect Drainer DEF-20261202-clone-a-catalog-entry-service-or-job-fro-xsve; additive; migration 0043; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #71, #73); released in v0.2.54)

1. **Route** `POST /v1/projects/{id}/catalog/{name}/clone`, body `{"name","idempotency_key"}` (strict; unknown fields `bad_request` `invalid json`; the key is required for a delegated session, optional for a console session). `{name}` is the source; the copy is in the same project. Project **owner**, as `POST …/catalog`. A source the caller cannot see → `not_found`.
2. **What is copied:** `kind` and the whole spec as stored. The private set `@<source>` is copied server side into `@<new>` (each key with its sealed value, `is_secret`, `generated`, `needs_value`; `reveal_pending` false) and `secret_env` refs are rewritten to `@<new>.KEY`. Each volume is renamed `<new>-<volume>`. Routes, grants (the defaults of a new entry), service health checks, deploy history and running copies are not copied.
3. **Checks**, in order, as `POST …/catalog` runs them on the copied spec: authorization, body, the name rules (v1.6, v1.8 rule 1, reserved names), name taken → `conflict`, a renamed volume over 48 characters → `bad_request` `volume <vol> becomes <new>-<vol>, longer than 48 characters; pick a shorter name`, then the full image or program validation of the result.
4. **Console session:** applied at once in one transaction, `201` with the new CatalogEntry plus `"cloned_from":"<source>"` and `"warnings":[string]` (each host port the source also publishes; for a program, its `port`).
5. **Delegated (MCP) session:** a program source → `forbidden`. An image source answers `202 {"confirmation_id","plan","expires_at"}` and writes nothing. The plan starts `will clone <source> as <new> in <project> (…)` and joins the private key names, the volume renames, the port warnings and `routes, permissions and health checks are not copied` with `; `. `POST /v1/confirmations/{id}` with the same `idempotency_key` applies it (v1.12 rules). The plan is bound to the source's `spec_hash` (which covers its private key names); a changed source → `conflict` `<source> changed since the plan; ask for a new one`.
6. **Migration 0043:** `app.catalog_write_confirmations` accepts `action = 'clone'` (`entry_name` the new name, `base_spec_hash` the source's, `body` `{"source"}`); the down script deletes `clone` rows and restores the v1.12 checks. No new grant.
7. **Audit** `catalog.create` with `cloned_from` in its detail; `catalog.write_confirmation_issued` with action `clone`. Never a value. MCP tool `clone_catalog_entry(project_id, source, name, idempotency_key)`; the console's entry menu has Clone.

## v1.69 an owned report takes its name from an org-level row of a different container or unit (2026-12-02, approved spec `docs/spec-owned-name-takeover.md` rev 1, Joe "Claim it if it's another container"; Defect Drainer DEF-20261202-deployed-image-shows-not-deployed-when-a-b7n7; amends v1.24 (the `service.owner_conflict` rule and its phase-1 known limit); no migration, no agent-protocol change; implemented on bot-control-plane `dev` (PR #74); released in v0.2.54. v1.67 and v1.68 are claimed by PR #72 and not implemented)

1. An owned report never moves a service row away from another project, or from an org-level row of the same container or unit (for example after `?reassign=org`); that row stays and `service.owner_conflict` is audited.
2. An org-level discovered row of a **different** container or unit that holds the entry's name (both name a workload, a `container` by `container_name` or `systemd` by `systemd_unit` and scope, and they differ) is renamed in the same transaction to a free `<name>-N` on the host and in the report, kept at org level with its id and history, and marked gone at the report time; the owned row then takes the name. A `process` row, or one without the field, names no workload and stays a conflict. If no free name is found, it is a conflict as before.
3. New audit action `service.owner_takeover` (via `agent`, the host's org, `service_id` of the renamed row), detail `{"name","renamed_to","project","entry"}`.
4. No route, field or status code changes.

## v1.67 a failed deploy's reason and log from the console and the bell (2026-12-05, approved spec `docs/spec-deploy-log-view.md` rev 1, Joe "I would say yes", then "ok"; Defect Drainer DEF-20261202-console-show-a-past-deploy-s-reason-and-mqle; amends v1.41 and v1.47; no migration, no agent-protocol change; implemented on bot-control-plane `dev` (PR #72); released in v0.2.55)

1. **`deploy` problem detail:** the reason stored on the newest finished row (`ImageDeploy.reason`, v1.47 item 3), clipped to 300 characters with "…", instead of the fixed sentence. A row with no reason keeps the fixed sentence. Title and level are unchanged. The reason is built only from fixed words, codes, states and health-check targets, and is redacted when stored, so the v1.41 item 1 rule holds.
2. **`deploy` problem `href`:** adds `catalog.deploy=<deploy id>` of that newest row to `tab=catalog&catalog.host=…&catalog.q=<entry>`, and follows the newest failure.
3. No new route or shape. The console reads the log through `GET /v1/projects/{id}/catalog/{name}/deploys/{deploy_id}?host_id=` (`lines` null without the `logs` or `deploy` action). The console's History has Show log for each finished row; `catalog.deploy` opens it. A plain rollback stays `heads_up`.

## v1.68 automatic actions keep the container's log tail (2026-12-05, approved spec `docs/spec-auto-action-logs.md` rev 2, Joe "Approve rev 2"; Defect Drainer DEF-20261202-automatic-rollbacks-and-restarts-save-no-gvwy; with agent-protocol v1.29; no migration; implemented on bot-control-plane `dev` (PR #72); released in v0.2.55)

1. **Hello and config:** the API stores `programs.auto_action_lines` with the other hello flags and sends `config.auto_action_lines: true` only to a host that advertised it. The host `programs` object gains `auto_action_lines` (bool).
2. **Ingest:** an `auto_action` frame may carry `lines`, at most 50 strings, each valid UTF-8 and at most 2048 bytes; anything else rejects the frame as a bad shape. The lines are redacted with the entry's current secret forms and capped (newest 50 lines, at most 16 KiB), then stored as the auto row's `log_tail`. A replayed `id` stores nothing again.
3. **Reading:** `GET …/deploys/{deploy_id}` returns the stored tail for auto rows (re-redacted, null without `logs` or `deploy`); rows from older agents return `[]`.
4. **Rollout:** an API before v1.68 refuses a hello `programs` object with `auto_action_lines`, so this API is deployed before any agent sends it, and is never rolled back below v1.68 while such agents connect.

## v1.70 host enrolment approved in the browser (2026-12-05, approved spec `docs/spec-host-enroll-approve.md` rev 1, Joe "Approve as written", amendments A1–A9 as implemented; Defect Drainer DEF-20261205-browser-approved-device-code-host-enroll-d89t; with agent-protocol v1.30; migration 0044; implemented on bot-control-plane `dev` (PR #78); released in v0.2.55)

1. **Routes**, console session only (`delegatedDeny`; `delegatedDenyRead` for the GET); the caller must be owner or admin of at least one org, else `forbidden` before any lookup:
   - `GET /v1/enroll-requests/{user_code}` → `EnrollRequest`. The full object only while `pending`; once decided it answers `user_code`, `status` and `expires_at`, plus `org_id`, `name`, `grant` and `host_id` to an owner or admin of the org it went to.
   - `POST /v1/enroll-requests/{user_code}/approve` `{"org_id","name"?,"grant"?:{"project_id","level":"metrics"|"deploy"}}` → `EnrollRequest` (status `approved`). The request must be `pending` (else `conflict`); `org_id` must be an org the caller owns or administers; `grant.project_id` must be in it; `name` is validated as for `PATCH /v1/hosts/{id}` (empty means the hostname, with the usual `-2` suffix at consume time).
   - `POST /v1/enroll-requests/{user_code}/deny` → `null`.
2. **`EnrollRequest`** = `{"user_code","hostname","os","arch","agent_version","always_on","remote_addr","created_at","expires_at","status":"pending"|"approved"|"denied"|"expired"|"consumed","org_id","name","grant","host_id"}`. `user_code` is 8 characters from `BCDFGHJKLMNPQRSTVWXZ`, shown `XXXX-XXXX`, case-insensitive, hyphen optional. Unknown, expired or someone else's consumed code → `not_found`.
3. **Consume:** when the agent next asks, the host and credential are created in the transaction that marks the request `consumed`, through the same helper as a join token; the org must still exist and the approver must still be its owner or admin; a grant whose project was deleted is dropped.
4. **Limits:** a request expires after `BOT_API_ENROLL_REQUEST_TTL` (default 15 minutes, 5–60); once approved the agent has until expiry plus 5 minutes to collect. At most 5 new requests per remote address per 10 minutes and 200 pending in all (`rate_limited`); at most 20 `not_found` answers per user per 10 minutes, then `429 rate_limited` for 10 minutes. Ended requests are deleted 24 hours later. `BOT_API_ENROLL_APPROVAL=off` makes the routes answer `not_found` and the agent frame `unsupported` (default on).
5. **Audit:** `host.enroll_request.approve`, `host.enroll_request.deny`, and `host.enroll` with `"via":"approval"` and the approver. Writes follow the v1.65 console CSRF rule.
6. **Migration 0044:** `app.enroll_requests` (request secret stored only as its SHA-256), with `deploybot_api` SELECT, INSERT, UPDATE, DELETE; the down script drops it. Join-token routes, `install_command` and `Host` are unchanged.

## v1.71 the enrol server URL for agents and the console (2026-12-05, approved spec `docs/spec-enrol-server-url.md` rev 1, Joe "yes" to scope (a); Defect Drainer DEF-20261205-hosted-enroll-server-url-placeholder-fri-z7s4; additive; no migration, no agent-protocol change; implemented on bot-control-plane `dev` (PR #77); released in v0.2.55)

1. `GET /v1/me` gains `"agent_server_url": string`, always present: the configured `BOT_API_AGENT_WS_URL`, the value `install_command` already embeds, for every session kind including delegated (MCP) sessions.
2. MCP `list_orgs` returns it as `enrol_server_url`, and its text says `Enrol server URL (from this Deploybot server): <url>`. The console's Add a host card shows the enrol command with that URL, and an `ssh -t` form, before a token exists. A missing field (older API) means no URL.

## v1.76 setup requests: an agent proposes a project's host setup, the person approves it on one page (2026-12-13, approved spec `docs/spec-setup-requests.md` rev 1, Joe 2026-12-13; Defect Drainer DEF 7dkk; additive; migration 0046; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #125, #126); released in v0.2.57; v1.72 to v1.75 follow, released in v0.2.58)

1. A setup request belongs to one org and the person who made it, names one project (`{"id"}` of this org or `{"name"}` to create, slugged as `POST /v1/orgs/{id}/projects`) and at most one live host of the org (`host_id`), and holds up to four add-only steps, run in this order: `create_project`; `host_access` (`access` `"deploy"` or `"metrics"`, grants or raises, never lowers); `domain` (`{"domain_id","pattern"}`, one assignment row on a verified domain of the org); `host_policy` (`{"project","images","edge"}`: adds the project slug, at most 8 image patterns valid by the host-policy check, turns the edge on; never removes). Optional `reason`: plain text, at most 200 characters, no line breaks. At least one step must remain.
2. Step states: `proposed`, `already`, `done`, `skipped`, `failed` (with `error_code` and `message`, the codes of the step's own route), `needs_root` (`host_policy` only, when the host's root has not set `console_policy = true`; carries the `runner.toml` snippet; nothing done). Request states `pending`, `approved`, `declined`; `expired` is computed for a pending row past `expires_at` (24 hours after creation).
3. Routes: `POST /v1/orgs/{id}/setup-requests` (console or delegated, decided in its handler; org owner or admin; answers 201 `{"request_id","url","expires_at","steps"}`, or 200 with `"request_id": null` when every step is already true; `unavailable` without `BOT_API_CONSOLE_ORIGIN`); `GET /v1/setup-requests/{request_id}` (`delegatedAllow`; `SetupRequest`); console only: `GET …/page` (`delegatedDenyRead`; `SetupRequestPage`, `SetupRequest` plus each step's live state and `can_run`), `POST …/approve` `{"steps":[...]}` (`delegatedDeny`; `SetupRequest`) and `POST …/decline` (`delegatedDeny`; `null`). Only the requester, while still owner or admin of the org, sees a request; anyone else gets `not_found`.
4. `SetupRequest` = `{"state","org_id","project_id","project_name","host_id","reason","created_at","expires_at","done_at","steps":[{"step","state","error_code","message","detail"}]}`; `project_id` is null until `create_project` is done; `detail` never holds a secret.
5. Approve runs the ticked steps in order as the approver through the same code, checks and refusals as the console routes for each step, against the state at that moment (the policy step on the current `base_hash`). A failed step stops the run and leaves the request `pending` for another Approve until it expires; `done` steps are not run twice. The request is `approved` when no step is `proposed` or `failed`.
6. One open request per org, project and host per user (a new one replaces the earlier pending one); at most 20 open requests per user. The id is a 43-character token stored as its SHA-256. Rows are removed 7 days after they expire or end.
7. Audit `setup.request.create` (with `via`), `setup.request.approve`, `setup.request.decline`; each step's usual audit row carries `"via":"setup_request"` and the request ref. `GET /v1/me/requests` lists pending setup requests as kind `setup`, with a nullable `project_id`. MCP `propose_setup` and `get_setup_request`; the console page `/setup/[id]`.

## v1.72 readiness reports a host's project allowlist (2026-12-14, approved spec `docs/spec-readiness-project-allowlist.md` rev 1, Joe "Approve as written", with amendment A; Defect Drainer DEF 8yg3; additive; no migration, no agent-protocol change; implemented on bot-control-plane `dev` (PR #116); released in v0.2.58)

1. Readiness (v1.29 item 7, and the from-spec form of v1.33 item 3) gains check `host_projects`, after `host_images` and before `host_policy`, only with `host_id`, for image and program entries, from the host's reported allowlist (hello `programs.projects`): slug listed `ok`, fix `none`; list reported and slug missing `missing`, "this host does not allow project <slug>; an org admin allows it on the host's Policy tab", fix `{"action":"allow_project","host_id","project":<slug>}`; no list reported (older agent) `unknown`, "the host's project allowlist is checked at deploy", fix `none`. The host's whole list is not returned. Deploy refusals are unchanged.
2. MCP `check_readiness` keeps the check and fix; its `console_url` is the host's Policy tab with `policy.add_project=<slug>` staged, and with the image too when `host_policy` is also `missing` for the same host. `host_policy_snippet`'s `console_url` stages the project as well as the image. The console labels the check Host projects, with Allow on host linking the staged Policy tab for org owners and admins.

## v1.73 two projects' entries with the same name on one host (2026-12-14, approved spec `docs/spec-same-entry-name.md` rev 1, Joe "Approve: name it slug-entry"; Defect Drainer DEF gwga; amends v1.4, v1.24 and v1.69; no migration, no agent-protocol change; implemented on bot-control-plane `dev` (PR #117); released in v0.2.58)

1. An owned `services` report entry is stored with `name` = the entry name, unless that name is held on the host by a row of another project: then `name` is the first free of `<slug>-<entry>`, `<slug>-<entry>-N` on the host and in the report, and the row is audited once as `service.owner_renamed`. `catalog_entry` is always the entry name; clients find an entry's rows by `project_id` and `catalog_entry`, never by `name`. An owned report still never moves another project's row.

## v1.74 a replaced secret stays redacted while running copies may hold it (2026-12-14, approved spec `docs/spec-retired-secret-redaction.md` rev 1, Joe "Approve as written", rev 2 implementation notes; Defect Drainer DEF 89hd; migration 0048; no shape change, no agent-protocol change; implemented on bot-control-plane `dev` (PR #150); released in v0.2.58)

1. Amends v1.54 item 5 and v1.27 item 7: after a secret value is replaced or removed (Regenerate, an edit, a set replace or merge, a key or set delete), the old value stays redacted in the entry's logs, status, deploy history and audit details until the entry has a successful deploy or rollback, started after the change, on every host it ran on. A plain value and a `needs_value` placeholder are never retired.
2. Redacted values were the values stored now; they are now the values stored now plus replaced values still live for the entry (migration 0048 `app.env_retired_values`). A retired value that does not decrypt makes the callers that fail closed withhold, as for current values. Retired values are pruned once no image entry of the project still runs a copy from before the change.

## v1.75 readiness forgets a policy refusal once runner.toml changes (2026-12-14, approved spec `docs/spec-policy-refusal-stale.md` rev 1, Joe "Approve as written"; Defect Drainer DEF 5uk3; amends v1.29 item 7; no migration, no agent-protocol change; implemented on bot-control-plane `dev` (PR #148); released in v0.2.58)

1. Readiness `host_policy` on a host that is not console-managed is `missing` only while the entry's latest deploy to that host was refused `policy_denied` under the host's current `runner.toml` (`policy_hash`). A refusal under another hash reads `unknown`, "the host's runner.toml changed since the last refusal; the allowlist is checked at deploy". A refusal row written before v1.75 (no `policy_hash`) stays `missing`. Console-managed hosts are unchanged.
2. The `catalog.deploy` and `catalog.rollback` deny audit detail for `policy_denied` gains `policy_hash`. The snippet `note` names `sudo bot-agent policy check /etc/bot-agent/runner.toml` and `sudo systemctl restart bot-agent`.

## v1.77 readiness reports the image-healthcheck agent gate and whether a host is console-managed (2026-12-17, approved spec `docs/spec-readiness-agent-gates.md` rev 1, Joe "Go ahead"; Defect Drainer DEF mkds, h22e part 3; amends v1.29 item 7; additive; no migration, no agent-protocol change; implemented on bot-control-plane `dev` (PR #169); released in v0.2.59)

1. Readiness `host_images` can also be `missing` when the host's agent is older than the v1.63 image-healthcheck gate needs for this entry (an entry that restarts on unhealthy without its own health check), with the same message the deploy refusal `unsupported_agent` gives and fix `upgrade_agent` (with `host_id`). Deploy refusals are unchanged.
2. `fix.action` adds `upgrade_agent`. The `host_policy_snippet`, `allow_project` and `allow_edge` fixes add `managed` (bool): true when the host's root set `console_policy = true`, so the Policy tab link works; false when only the `runner.toml` lines work. MCP `check_readiness` names only the step that works on that host; the console labels the new fix Upgrade bot-agent, linking the host page.

## v1.78 a value request can ask for a generated value (2026-12-17, approved spec `docs/spec-request-generated-value.md` rev 1, Joe "Go ahead"; Defect Drainer DEF 3qbu; amends v1.28 items 1–3; additive; migration 0047; no agent-protocol change; implemented on bot-control-plane `dev` (PR #172); released in v0.2.59)

1. The value request create body is `{"key","reason"?,"generate"?}`; `generate` is `{"kind","length"?}` with v1.27's kinds and lengths. An invalid kind or length is `bad_request` with v1.27's texts.
2. The ValueRequest object adds `generate` (null when not asked). The fill page opens on Generate with that kind set; the person saves, and the value is shown once to copy. The value never passes through MCP. MCP `request_env_value` takes `generate`.

## v1.79 remove an entry's containers, before and after the entry is deleted (2026-12-17, approved spec `docs/spec-remove-entry-containers.md` rev 2, Joe "Go ahead" and decision card "Approve rev 2 with migration 0050"; Defect Drainer DEF f76v; additive; migration 0050; no agent-protocol change (the agent's `image_remove` task does the removal); implemented on bot-control-plane `dev` (PR #173); released in v0.2.59)

1. `DELETE /v1/projects/{id}/catalog/{name}` accepts `{"remove_containers": true}` (image entries only, else `bad_request`). The delete plan names each host that still reports a container of the entry, with or without the flag. With it, the API runs `image_remove` on each such host first, then deletes the entry and answers `{"deleted": true, "containers_removed": [{"host_id","host_name"}]}`. If a host is offline or refuses, the entry is kept and the answer is that host's error code with `containers_removed` and `containers_not_removed` (`host_id`, `host_name`, `code`, `reason`). Removing needs deploy access to each host.
2. New route `POST /v1/projects/{id}/hosts/{host_id}/services/{entry}/remove` (`{"idempotency_key"}`, project owner or admin, delegated plan and confirm like the catalog remove route) removes a deleted entry's leftover container: only when the host reports a Deploybot-managed container of that project and entry and no catalog entry of that name exists. Refusals: `not_found` (no such container), `conflict` (an entry of that name exists: use the catalog remove route), `unavailable` (host offline). Volumes are kept.
3. Migration 0050: `app.catalog_write_confirmations` allows a `delete` plan with body `{"remove_containers": true}` and a new action `remove_leftover` with a nullable `host_id`. MCP: `remove_entry` (one host per call; the leftover route when the entry is gone) and `delete_catalog_entry` `remove_containers`.

## v1.80 the approval-enrol address limit counts an IPv6 /64 as one address (2026-12-14, approved spec `docs/spec-host-enroll-approve.md` Amendment B, Joe "Approve as written"; Defect Drainer DEF hdf3; amends v1.70 item 4; no route, field, status or migration change; implemented on bot-control-plane `dev` (PR #163); released in v0.2.59)

1. v1.70 item 4's limit reads: at most 5 new requests per remote address per 10 minutes, where an IPv6 address counts with every address in its /64 (an IPv4-mapped IPv6 address counts as its IPv4 address). `remote_addr` keeps the full address.

## v1.81 show a saved secret value again after a passkey check (2026-12-17, approved spec `docs/spec-secret-reveal.md` rev 3, Joe 2026-12-17, with his choice "Real re-login, else 24h hold"; Defect Drainer DEF 2j8w; additive; migration 0049 `app.passkeys`; no agent-protocol change; shipped in fallback mode (Google does not report `auth_time` for Deploybot's client), so `GET /auth/signin` has no `reauth`; implemented on bot-control-plane `dev` (PRs #167, #171); released in v0.2.59)

1. Every route below is console session only (`requireConsole`; delegated sessions are refused) and answers `unavailable` `passkeys need BOT_API_CONSOLE_ORIGIN` when the console origin is not set; the WebAuthn relying-party id is that origin's host.
2. `GET /v1/me/passkeys` → `{"passkeys":[{"id","name","created_at","last_used_at"}],"events":[{"at","action","name","ok"}],"checked_until","can_add","removal":{"requested_at","effective_at"}|null}`. `POST /v1/me/passkeys/register/begin` (`{"name"}`, 1 to 40 characters, default `Passkey`; at most 10 per user, else `conflict`) and `POST /v1/me/passkeys/register/finish` (`{"credential"}` → `201 {"id","name","created_at"}`; counts as a passkey check). The first passkey needs only a console session; a further one needs a current passkey check (`step_up_required`).
3. `DELETE /v1/me/passkeys/{id}` → `204` with a current passkey check, else `step_up_required`; another user's id is `not_found`. `POST /v1/me/passkeys/removal` → `202 {"effective_at"}` starts the 24-hour removal of all the caller's passkeys (a second call keeps the time); `DELETE /v1/me/passkeys/removal` → `204` cancels it from any console session of the person.
4. `POST /v1/me/passkey-check/begin` → `{"options"}` (no passkey: `conflict` `add a passkey first`); `POST /v1/me/passkey-check/finish` (`{"credential"}`) → `{"checked_until"}`, 5 minutes per console session; failure `forbidden` `the passkey check failed`.
5. Reveal again (amends v1.27 item 3 and the v1.33 private-key reveal): `POST …/env-sets/{set}/keys/{key}/reveal` and `POST …/catalog/{name}/private-keys/{key}/reveal` on a key that is not `reveal_pending` answer `200 {"key","value"}` for a secret with a value when the caller is a project owner or admin (else `forbidden`) and has a current passkey check (else `403 step_up_required`, `confirm with your passkey to show this value`). A plain or empty key is `conflict` `KEY has no secret value to show`. A pending key is unchanged. Console env key objects gain `can_reveal` (bool); delegated reads never carry it.
6. `POST /v1/me/sessions/signout-all` → `204` deletes every console session of the caller. Limits per user: reveal again 30 per 10 minutes, passkey check and register begins 10 per minute (`429 rate_limited` with `Retry-After`). New error code `step_up_required` (403).
7. Audit: `env_set.key_reveal` gains `again` and `passkey` on a reveal again; new `passkey.add`, `passkey.remove`, `passkey.removal_requested`, `passkey.removal_cancelled`, `passkey.check`, `env_set.key_reveal_refused`, `session.signout_all`. `GET /v1/me/notifications` gains kinds `passkey_added`, `passkey_removed` and `passkey_removal_pending`. MCP `list_env_sets` gives each secret key with a value a `reveal_url` (console link); agents never reveal.

## v1.82 an org's domains are readable over MCP (2026-12-17, approved spec `docs/spec-mcp-list-domains.md`, Joe 2026-12-17; Defect Drainer DEF 3zrs; amends v1.35 items 1 and 7; additive; no migration, no agent-protocol change; implemented on bot-control-plane `dev` (PR #168); released in v0.2.59)

1. `GET /v1/orgs/{id}/domains` is open to delegated (MCP) sessions (`delegatedAllow`), with the same org owner or admin rule and body. The domain writes (create, verify, assignments, delete) stay console only (`forbidden` to delegated sessions). MCP `list_domains` shows each domain's state, the TXT record to add, its project assignments and the next step.

## v1.83 a port on the host's private address (2026-12-22, approved spec bot-agent `docs/spec-private-ports.md` rev 1, Joe "both"; Defect Drainer DEF yo0o; additive; no migration; with agent-protocol v1.34; implemented on bot-control-plane `dev` (PR #183); released in v0.2.60)

1. ImageSpec `ports[]` items gain an optional `private` (bool, default false): the port is published on `127.0.0.1` and on the host's private address. `public` and `private` both true is `bad_request`. The canonical JSON writes `private` only when true, so the hash of every existing spec is unchanged; reads omit it when false. With `network: "host"` it has no effect, like `public`.
2. `HostPrograms` gains `private_ports: {"interface","address"}` from the agent's hello, absent for an agent older than agent-protocol v1.34. `interface` is empty when `runner.toml` has no `private_interface`; `address` is empty when that interface has no usable private IPv4 address.
3. Deploy and rollback (plan and confirm) of an entry with a private port are refused when the host sent no `private_ports` (`unsupported_agent`, `this host's agent does not support private ports; upgrade bot-agent`), when `interface` is empty (`bad_request`, `this host does not allow private ports; its root adds private_interface to runner.toml`) or when `address` is empty (`bad_request`, `this host's private interface <name> has no address; check the private network on the host`). Readiness reports the same sentence as `host_policy` `missing`, with no fix.
4. The agent's refusal cause `private_port` (agent-protocol v1.34) reads as the second sentence of item 3. MCP: `list_hosts` gains `private_address`, the entry tools' `ports` take `private`, and `host_policy_snippet` can print the `private_interface` line.
5. A server older than v0.2.60 cannot read an entry saved with `private: true`: change those ports before rolling the server back.

## v1.84 sign up and sign in with email and a password (2026-12-22, approved spec `docs/spec-email-sign-in.md` rev 5, Joe "both" and decision card "Once, after opening the email"; Defect Drainer DEF xpmw; additive; migration 0051; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #190, #195); released in v0.2.60)

1. Email sign-in is on when the server has its mail settings (`BOT_API_RESEND_API_KEY`, `BOT_API_MAIL_FROM` and `BOT_API_ACCOUNT_SALT`, the first and last also as `_FILE`). Google sign-in becomes optional; a server needs at least one of the two.
2. All routes are browser routes on the console origin, beside `POST /auth/signin`, outside `/v1`; none takes a token. `GET /auth/methods` → `{"google","email"}` (bools). The others need the console write check and answer `not_found` while email sign-in is off.
3. `POST /auth/register` (`{"email","name"}`) → `{}`, the same for a new and a taken address. `POST /auth/verify/inspect` (`{"token"}`) → `{"email"}` without using the link. `POST /auth/verify` (`{"token","password"}`) sets the password and the session cookie → `{"next"}`. `POST /auth/verify/resend` (`{"email"}`) → `{}` always.
4. `POST /auth/signin/password` (`{"email","password","next"}`) sets the session cookie → `{"next"}`, a safe path. `POST /auth/forgot` (`{"email"}`) → `{}` always. `POST /auth/reset/inspect` (`{"token"}`) → `{"email"}`. `POST /auth/reset` (`{"token","password"}`) → `{}`, opens no session, and ends every console, MCP and CLI session, grant and pending approval of the person; passkeys stay.
5. New codes: `weak_password` (400; 10 to 1024 characters; the link stays usable), `invalid_credentials` (401), `email_unverified` (403, only after the password matched). A used or expired link is `invalid_token` (401). `rate_limited` (429) carries `Retry-After`.
6. Accounts are one per address: a Google sign-in at an address that has an email account links to it. Adding a member by email, to a project or an org, finds only people whose address is proven; anyone else is `not_found`. A sign-up nobody confirms is deleted after 7 days.
7. Audit: `account.verified`, `account.password_reset`, `account.identity_linked`. `GET /v1/me/notifications` gains kinds `password_reset` and `google_linked`, for 7 days.

## v1.85 unique organization names (2026-12-24, approved spec `docs/spec-org-names.md` rev 2, Joe "Approve, keep both names"; Defect Drainer DEF kbmy; additive; migration 0052; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #216, #218, #222); released in v0.2.61)

1. `Org` gains `handle` (string or `null`) wherever it is returned: `GET /v1/me` `orgs`, and `GET`, `POST` and `PATCH /v1/orgs/{id}`. `null`: no unique name yet, an ordinary state. `name` and `slug` are unchanged. Nothing refers to an org by its handle.
2. `POST /v1/orgs` takes an optional `handle`, stored in the same transaction: a refused name makes no org.
3. `PUT /v1/orgs/{id}/handle` (`{"handle"}`) → `200` with the `Org`. Owner only: another member gets `forbidden`, anyone else `not_found`; refused to delegated (MCP) sessions. The current name again changes nothing. No route clears one, and `PATCH /v1/orgs/{id}` does not take it.
4. A name is 1 to 39 lower-case letters, digits and single hyphens. An org can go back to its old names; nobody else can take them, also after the org is deleted. One change in 30 days; the first name does not count as a change.
5. New codes: `invalid_input` (400, not a name by that form), `name_unavailable` (409, reserved, or another org has or had it; the answer does not say which), `rename_too_soon` (409, `payload.rename_after`). More than 10 names asked for in an hour per person, items 2 and 3 together, is `rate_limited` (429) with `Retry-After`.
6. Audit: `org.create` detail gains `handle`; new action `org.handle` with `from` (or null) and `to`. MCP `list_orgs` shows `handle`.

## v1.86 removing a container also clears its previous copy (2026-12-24, approved spec bot-agent `docs/spec-remove-previous-container.md` rev 1, Joe "Approve as written"; Defect Drainer DEF 3zvq; amends v1.79; additive; no migration; with agent-protocol v1.35; implemented on bot-control-plane `dev` (PR #220); released in v0.2.61)

1. `POST /v1/projects/{id}/hosts/{host_id}/services/{entry}/remove` also accepts a host that reports only `<project slug>-<entry>-prev`, the copy a deleted entry left behind. The plan says that it removes the previous copy.
2. When only that copy is there and the host's agent does not send `programs.remove_prev`, the plan and the confirm answer `409 unsupported_agent`, `this host's agent cannot remove a previous copy; upgrade bot-agent`.
3. The plans for remove and for a catalog delete with `remove_containers` say that the previous copy goes too, on hosts whose agent sends `remove_prev`. With an older agent these routes work as before.
4. `remove_prev` is not on a Host answer. MCP: no new tool or argument; `remove_entry` clears a leftover copy when given the entry's name.

## v1.87 a host check that only reports (2026-12-24, approved spec `docs/spec-host-check.md` rev 2 sections 3 and 4, Joe "Approve as written"; Defect Drainer DEF owbr, step 1; additive; no migration, no agent-protocol change; implemented on bot-control-plane `dev` (PR #223); released in v0.2.61)

1. `POST /v1/hosts/{id}/check`, no body, for the owners and admins of the host's org; open to delegated (MCP) sessions, because it only reads. `403 forbidden` for another member, `404 not_found` for a host the caller cannot see, `503 host_offline`, `409 busy` while a check of the host runs. Nothing is stored; audit action `host.check` with counts only.
2. `200` → `{"at","sampled_at","items","docker"}`. An item has `section` (`outside_catalog`, `programs` or `docker`), `kind` (`container`, `program`, `port` or `image`), `name`, `ports`, `user`, `state` (`running`, `stopped` or null), `first_seen_at`, `started_at`, `cpu_usage`, `memory_rss`, `size`, `notes`, `worth_a_look` and `entry` (`{"project_id","name","exists"}`). A fact that is not known is null. At most 500 items and 200 characters per string; names come from the host and are data.
3. `docker` is `{"images_unused","reclaimable","containers_stopped"}`, or `{"error"}` when the host could not say; the rest of the report still comes.
4. `worth_a_look` goes with the notes `entry_not_in_catalog` (a container Deploybot made for an entry that is not in the catalog), `new_listener` (a found program or port first seen in the last 7 days) and `outside_catalog_stopped`. Two more notes mark nothing: `kept_for_rollback` and `job` say why a stopped container is expected. Rows that are gone and Deploybot's own edge container are not listed.
5. MCP `check_host` returns the same report with a link to the host's Check tab.

## v1.88 connections per listening port in the host check (2026-12-24, approved spec `docs/spec-host-check.md` rev 3 section 5, Joe "Approve as written" and "Approve the correction"; Defect Drainer DEF owbr, step 2; amends v1.87; additive; migration 0053; with agent-protocol v1.37, no release order; implemented on bot-control-plane `dev` (PR #226); released in v0.2.62)

1. An item of `POST /v1/hosts/{id}/check` with a port gains `listens_on` (`loopback`, `all` or null) and `connections`: `{"measured":true,"watched_since","days_watched","last_seen_on","from"}` or `{"measured":false,"reason"}`. `reason` is `container_network`, `agent_too_old` or `not_reported`. `from` holds any of `local`, `private` and `public`.
2. A connection is an open TCP connection to the port, seen when the agent looks, once a minute. Short calls can be missed. No caller's address is sent or stored.
3. Everything is counted per port and UTC day. A day counts as watched with at least 1,152 looks. `days_watched` and `from` cover the last 30 days, `last_seen_on` the 90 days kept. A row with several ports reads as its least watched one; one port that is not measured makes the row not measured.
4. `worth_a_look` also goes with the notes `no_connection_seen` (none on at least 14 watched days of the last 30) and `public_listener_outside_catalog` (a program Deploybot did not deploy that listens on all addresses and had a connection from the internet).

## v1.89 delete images no container uses (2026-12-24, approved spec `docs/spec-host-check.md` rev 4 section 6, Joe "Approve as written" and "Warn whenever Docker isn't sure"; Defect Drainer DEF 43ms; additive; no migration; with agent-protocol v1.38, no release order; implemented on bot-control-plane `dev` (PR #227); released in v0.2.62)

1. `POST /v1/hosts/{id}/cleanup/images` (`{"ids":["sha256:…"]}`, 1 to 50 full ids) → `200` `{"results":[{"id","names","result"}]}`, `result` `removed`, `in_use`, `refused`, `missing` or `failed`. Owners and admins of the host's org; refused to delegated (MCP) sessions. Never forced.
2. Refusals before anything is deleted: `409 cleanup_disabled` (no `image_cleanup = true` in the host's runner.toml), `409 agent_too_old`, `409 busy` (another delete or a deploy runs on the host), `503 host_offline`. Without the host's own list nothing is deleted.
3. The check's answer gains `image_cleanup`: `{"state":"on"|"off"|"agent_too_old","more","error"}`. With an agent that has the task it lists every image no container uses, each with `image` `{"id","refs","created","pullable"}`; `pullable` is true only when Docker shows that the image came from a registry.
4. New note `not_created_by_deploybot` on a container without Deploybot's labels. Audit action `host.image_cleanup` with each image's id, names and result.

## v1.90 copy named secrets between projects with one approval (2026-12-24, approved spec `docs/spec-secret-copy.md` rev 2, Joe "Approve as written"; Defect Drainer DEF bg3w; additive; migration 0054; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #229 and #230); released in v0.2.62)

1. `POST /v1/projects/{id}/env-sets/{set}/copy-requests` (`{"from":{"project_id","set"},"keys":[{"from","to"?}],"reason"?}`, 1 to 16 keys) → `201` `{"request_id","url","expires_at"}`. Console and delegated sessions. It stores names only. The caller must be a project owner or admin **member** of the source and an owner or admin of the target; both projects are in one organization; shared env sets only.
2. `GET /v1/copy-requests/{request_id}` → `{"request_id","state","from","to","keys":[{"from","to","state"}],"created_at","expires_at","done_at"}`, for the person who made it. `GET …/page`, `POST …/approve` (`{"keys":["<to name>"]}`) and `POST …/decline` are console only. Anyone else, or a requester who lost either right, gets `not_found`.
3. **Add-only:** a target key must be absent or a placeholder without a value, else `conflict`; checked at the ask and again inside the copy's transaction, which writes all ticked keys or none. The copy is a separate value, sealed for its own project, and is secret when either side is.
4. Approve needs a current passkey check (v1.81), else `403 step_up_required`. Each copied key counts in v1.81's limit of 30 per person in 10 minutes (`rate_limited`). A request is valid for 24 hours; asking again for the same two sets replaces it.
5. No answer, log line or audit row carries a value. Audit: `env_set.copy_requested`, `env_set.key_copy_out`, `env_set.copy_declined`, `env_set.copy_refused`, and `env_set.key_put` with `via: "copy_request"`. `GET /v1/me/requests` gains kind `copy`. MCP `request_env_copy`, `get_env_copy_request`.

## v1.91 database backups (2026-12-25, approved spec `docs/spec-database-backup.md` rev 2 step 1, Joe "Approve as written" and "Yes, ask for the passkey"; Defect Drainer DEF qdd3; additive; migration 0055; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #232, #234 and #235); released in v0.2.62)

1. **Storage**, one per organization, for its owners and admins: `GET /v1/orgs/{id}/backup-storage` → `{"storage"}`, null or `{"endpoint","region","bucket","key_id","recovery_key","created_at"}` (`recovery_key` is the public half; the secret is never returned); `PUT` (the same fields with `secret`) and `DELETE`; `POST …/recovery-key` → `201` `{"recovery_key","public_key"}`, the private half once. The three writes need a passkey check and are refused to delegated sessions.
2. **Databases** of a project: `GET /v1/projects/{id}/databases` → `{"items"}`, `GET …/{name}` and `GET …/{name}/runs` for every member. `PUT …/{name}` takes `host_id`, `url_ref` (`<set>.<KEY>`), `network` (`host` or `project`), `networks`, `schemas` (1 to 16), `schedule` (`{"every","at","day"}`, `every` `off`, `hourly`, `daily` or `weekly`) and `keep` (`{"hourly_days","daily_days"}`). `PUT` and `DELETE` are for project owners and admins and refused to delegated sessions; `DELETE`, and a `PUT` that shortens `keep`, need a passkey check.
3. A database answers its settings with `host_name`, `next_run_at`, `last_run`, `last_good` and `missing` (`[{"code","msg"}]`, what a backup needs and does not have). A run has `id`, `kind`, `trigger`, `via`, `state`, `wait`, `reason`, times, `bytes`, `stored`, `server_version`, `tables`, `rows`, `skipped_counts`, `other_schemas`, `other_schema_total`, `large_objects` and `log_tail`.
4. `POST …/{name}/backup` → `202` with the run; owners and admins, delegated sessions included.
5. **Requests:** `POST /v1/projects/{id}/database-requests` (`kind` `setup`, `name`, the settings, `reason`) → `201` `{"request_id","url","expires_at"}`; `GET /v1/database-requests/{request_id}`; console only: `GET …/page`, `POST …/approve` and `POST …/decline`. Only the requester can open or approve one.
6. No answer carries a database URL, a key or a signed link. Entry names starting `deploybot-backup-` are refused for new entries.
7. Problem kinds `backup_stale`, `backup_failed` and `backup_storage`; kind `database` in `GET /v1/me/requests`; audit actions `backup_storage.*` and `database.*`. MCP `list_databases`, `run_database_backup`, `request_database_setup`, `get_database_request`.

## v1.92 restore tests and restores (2026-12-25, same spec and approval as v1.91, step 2; additive; migration 0056; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #236, #237, #241 and #242); released in v0.2.62)

1. A database gains the setting `test` (`weekly`, the default, or `off`), and `last_test` and `last_restore`; `last_run` and `last_good` stay backups only. `POST /v1/projects/{id}/databases/{name}/test` starts a test; owners and admins, delegated sessions included. A test never touches the real database.
2. A database request takes kind `restore` with `run_id` (the backup; the newest when empty) and `services` (to stop). It answers `restore` instead of `settings`, and its page has a shape of its own. Approve takes `{"name","services"}`, the typed database name, and needs a passkey check.
3. A run gains `reason_names`, `source_run_id`, `source_at`, `checking` (the outcome was lost and Deploybot is finding out which data the database holds) and `services` (`[{"name","host_name","state"}]`). `GET …/{name}/runs` lists every kind; `stored=true` keeps those whose file can be restored.
4. While a restore holds a service, starting, restarting, deploying or rolling it back is `conflict`. Deploybot's own database is refused as the source or target of a restore.
5. Problem kind `restore_test` (a test failed, or none could run for two weeks); kind `restore` in `GET /v1/me/requests`; audit actions `database.test`, `database.restore`, `database.restored`. MCP `list_database_backups`, `run_restore_test`, `request_restore`.

## v1.93 move a database (2026-12-25, same spec and approval as v1.91, step 3; additive; migration 0057; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #238 and #239); released in v0.2.62)

1. A database request takes kind `move` with `name` (the database that takes the data), `from`, `from_project_id` (another project of the same organization), `mode` (`rehearsal` or `final`) and `services`. It answers `move` instead of `settings`; approve takes `{"name","services"}` and needs a passkey check. From another project, the approver also needs the right to show secrets there (v1.81).
2. The target must be empty in those schemas, or unchanged since this move's own rehearsal. A final move that sees a write to the old database fails, and its services start again. After a good one they stay stopped: service state `left`. The old database is never deleted.
3. New run kind `check`, the last look at the old database. A run of a database that is part of a move is `conflict`.
4. Kind `move` in `GET /v1/me/requests`; audit actions `database.move` and `database.moved`. MCP `request_database_move`.

## v1.94 add and verify a domain over MCP (2026-12-25, approved spec `docs/spec-mcp-add-verify-domain.md` rev 1, Joe "Only which project gets the name"; Defect Drainer DEF bwyg; additive; no migration, no agent-protocol change; implemented on bot-control-plane `dev` (PR #240); released in v0.2.62)

1. `POST /v1/orgs/{id}/domains` and `POST /v1/orgs/{id}/domains/{domain_id}/verify` are open to delegated (MCP) sessions, with the same owner or admin rule, body and answer. Assigning and deleting stay `forbidden` to them; assigning goes through a setup request (v1.76), which the person approves.
2. For delegated sessions only: an add is `conflict` while the organization has 20 `pending` domains, and adds and verifies together are limited to 10 a minute per user (`rate_limited`).
3. Verify's `conflict` for a TXT record that is not there yet carries `{"txt_found":false,"txt_name","txt_value"}`. Code and message are unchanged.
4. MCP `add_domain`, `verify_domain`.

## v1.95 emails about host problems (2026-12-25, approved spec `docs/spec-host-problem-emails.md` rev 1, Joe "Approve as written"; Defect Drainer DEF onp3; additive; migration 0058; no agent-protocol change; implemented on bot-control-plane `dev` (PR #246); released in v0.2.62)

1. `GET /v1/me` gains `problem_emails`: `{"available","on"}`. `available` says whether this server can send them. `PUT /v1/me/problem-emails` (`{"on"}`) → `200` with the same object: the caller's own switch, on by default, refused to delegated sessions.
2. A host that is offline, low on memory or nearly out of disk sends one email per problem to each owner and admin of the host's organization whose address is confirmed and whose switch is on. None for a host whose alerts are off, no all-clear, at most one email to a person in 10 minutes, and no second one within 6 hours when the same problem comes back.
3. **Config:** `BOT_API_RESEND_API_KEY` and `BOT_API_MAIL_FROM` without `BOT_API_ACCOUNT_SALT` now start the API with these emails on and email sign-in off; all three turn on both. An older API refuses to start with only the first two.

## v1.96 a passkey check before deleting a project or an organization (2026-12-26, approved spec `docs/spec-delete-passkey.md`, Joe "Approve, include organizations"; Defect Drainer DEF 7r1l; no migration, no agent-protocol change; implemented on bot-control-plane `dev` (PR #252); released in v0.2.63)

1. `DELETE /v1/projects/{id}` and `DELETE /v1/orgs/{id}` answer `403 step_up_required` unless the session has a current passkey check (v1.81). Nothing changes on a refusal, which is audited as denied (`project.delete`, `org.delete`).
2. Order: signed in, the role, then the passkey. Someone without the role gets the same answer as before.
3. `503 unavailable` on a server without a console origin. Delegated sessions stay `forbidden`.

## v1.97 sign-in methods and GitHub sign-in (2026-12-26, approved spec `docs/spec-github-sign-in.md`, Joe "Approve as written"; Defect Drainer DEF vcmt; migration 0060; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #261, #264 and #269); released in v0.2.63)

1. Console sessions only: `GET /v1/me/sign-in-methods` → `{"identities":[{"provider","label"}],"password","fresh"}`; `POST /v1/me/sign-in-methods/{provider}` (`{"password"?}`) → `{"url"}`, where the browser goes to add it; `DELETE /v1/me/sign-in-methods/{provider}` (`{"password"?}`) → `{}`, which ends every other session of the person. `provider` is `google` or `github`; one that is off is `not_found`.
2. A change needs a session opened in the last 10 minutes (`fresh`) or the password. Codes: `403 proof_needed`, `401 wrong_password` (not an ended session), `409 last_method`, `409 email_unverified`.
3. `GET /v1/me` `identities[]` gains `label`. Bell kinds `sign_in_method_added`, which replaces `google_linked`, and `sign_in_method_removed`, both with `provider` and `label`; an email too when the server sends any. Audit `account.identity_linked`, `account.identity_removed`.
4. Browser routes: `POST /auth/signin` takes `provider` (`google` when left out), `GET /auth/methods` gains `github`, and `GET /auth/github/signin/callback` is new, 404 while GitHub sign-in is off. A refusal goes to `/signin?error=<code>`: `sign_in_first`, `identity_unverified`, `identity_conflict` or `email_unverified`.
5. A Google address joins a confirmed account only when Google runs that mailbox. A GitHub address never does (`sign_in_first`).
6. **Breaking:** `GET /v1/auth/google/start` and `POST /v1/auth/google/callback` answer `410 gone`.
7. **Config:** `BOT_API_GITHUB_SIGNIN_CLIENT_ID` and `BOT_API_GITHUB_SIGNIN_CLIENT_SECRET` (or `…_SECRET_FILE`) with `BOT_API_CONSOLE_ORIGIN` turn GitHub sign-in on. Google sign-in needs the console origin on https or localhost.

## v1.98 the Users page (2026-12-26, approved spec `docs/spec-users-page.md`, Joe "Approve as written"; Defect Drainer DEF 2bix; additive; migration 0059; no agent-protocol change; implemented on bot-control-plane `dev` (PR #258); released in v0.2.63)

1. `GET /v1/users` → `{"users":[{"id","name","email","joined_at","last_used_at","owner","you","verified","blocked"}],"total"}`, newest first, at most 1000, for the one account that owns the server. Anyone else gets `not_found`; delegated sessions `forbidden`. No query parameters.
2. `GET /v1/me` gains `"owner": true` for that account only; the field is absent for everyone else.
3. The owner is set by hand in SQL (`app.users.is_owner`, at most one). No route sets it.

## v1.99 agents create organizations and projects (2026-12-26, approved spec `docs/spec-mcp-create-org-project.md` part 1, Joe "Approve as written"; Defect Drainer DEF wavu; additive; no migration, no agent-protocol change; implemented on bot-control-plane `dev` (PR #257); released in v0.2.63)

1. `POST /v1/orgs` and `POST /v1/orgs/{id}/projects` are open to delegated (MCP) sessions, with the same rule, body and answer. `POST /v1/projects` still refuses them.
2. For delegated sessions only: at most 5 organizations a day and 30 projects an hour per person, else `rate_limited`.
3. MCP `create_org`, `create_project`.

## v1.100 one setup request for several projects (2026-12-26, same spec and approval as v1.99, part 2; additive; migration 0061; no agent-protocol change; implemented on bot-control-plane `dev` (PR #260); released in v0.2.63)

1. `POST /v1/orgs/{id}/setup-requests` takes `project` as before or `projects`, 1 to 16 of `{"id"|"name","domain"?:{"pattern"}}`; `host_id`, `access`, `policy` and `domain.domain_id` are shared by all.
2. `SetupRequest` gains `projects` (`[{"key","project_id","name","slug"}]`). `key` is the proposed slug, which the step ids and `project` keep when creating the project numbers its slug. With several projects `project_id` is null and `project_name` empty.
3. Every step carries `id` and `project`; approve's `steps` takes ids. With one project the ids are the step names as before; with several, `host_access:<key>`. One `host_policy` step serves all projects.
4. A request that would take the host over 32 projects is refused. MCP `propose_setup` gains `projects`.

## v1.101 removal requests for dead hosts (2026-12-26, approved spec `docs/spec-removal-requests.md` rev 2, Joe "Approve as written"; Defect Drainer DEF lp43; additive; migration 0062; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #265 and #268); released in v0.2.63)

1. `POST /v1/orgs/{id}/removal-requests` (`{"items":[{"kind":"host","id"}],"reason"?}`, 1 to 20 hosts) → `201` `{"request_id","url","expires_at","items"}`, or `200` with `request_id` null when every host is already removed. Owners and admins of the organization, delegated sessions included. It removes nothing.
2. A host that is online, was connected less than two minutes ago (or the API started less than two minutes ago), or has a database with backups is `conflict`, by name.
3. `GET /v1/removal-requests/{request_id}` for the person who made it. Console only: `GET …/page`, `POST …/approve` (`{"items":["<host id>"]}`) and `POST …/decline`. Approve checks each ticked host again, then revokes and archives it; item states `proposed`, `already`, `done`, `skipped` and `refused`. Anyone else, or a requester who is no longer owner or admin, gets `not_found`.
4. A request is valid for 24 hours; asking again in the same organization replaces it.
5. Kind `removal` in `GET /v1/me/requests`; audit `removal.request.create`, `.approve` and `.decline`, and `via: "removal_request"` on `host.revoke` and `host.archive`. MCP `request_removal`, `get_removal_request`.

## v1.102 the owner's Server settings page (2026-12-26, approved spec `docs/spec-server-settings-page.md` rev 4, Joe "Approve, show plain settings"; Defect Drainer DEF lbnc; additive; no migration, no agent-protocol change; implemented on bot-control-plane `dev` (PRs #275 and #276); released in v0.2.64)

1. `POST /v1/server-settings/challenge` → `{"options"}`, a passkey prompt for this console session, valid for 2 minutes and one use. `POST /v1/server-settings/read` (`{"credential"}`) → `{"features":[{"id","on"}],"settings":[{"name","group","secret","set","source"?,"value"?,"default"?}]}`. A secret carries `source` (`value` or `file`) when set, never its value, a part of it or a path.
2. Only for the account that owns the server: anyone else gets `not_found`, delegated sessions `forbidden`. `conflict` with no passkey, `403 forbidden` for a used, expired or failed answer, `rate_limited` over 10 challenges a minute.
3. The v1.81 check is neither read nor set. Audit `server_settings.read`.

## v1.103 protected projects (2026-12-26, approved spec `docs/spec-protected-projects.md` rev 3, Joe "Approve, ask on changes only" and 7 days for lost passkeys; Defect Drainer DEF n5ok; migration 0063; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #285 and #290); released in v0.2.64)

1. `GET /v1/projects` and `GET /v1/projects/{id}` gain `protected`; the single read adds `unlock` (null or `{"until","client_name"}`). `POST /v1/projects/{id}/protection/challenge`, then `PUT /v1/projects/{id}/protection` (`{"protected","credential"}`): the project's or organization's owner, console only.
2. A change to a protected project, a host it deploys to or its organization's members answers `403 step_up_required` to a console session without a passkey check, and the new code `403 project_protected` to a delegated session without an unlock. `POST /v1/confirmations/{id}` checks again. Reading stays free.
3. Unlock: `POST /v1/projects/{id}/unlock-requests` (`{"reason"}`, delegated only) → `201 {"request_id","url","code","expires_at"}`; `GET /v1/unlock-requests/{request_id}` gives its state; console only are `…/page`, `…/challenge`, `…/approve` and `…/decline`. Approval opens the project to that connection for 30 minutes. `DELETE /v1/projects/{id}/unlock` ends it.
4. **Breaking for other consoles:** adding a further passkey, removing one (`DELETE /v1/me/passkeys/{id}`) and, for an account with a passkey, changing a sign-in method or the password take `credential`, the answer to `POST /v1/me/passkey-prompt` (`{"action","target"}`).
5. `POST /v1/me/passkeys/removal` waits 7 days for a person who can change a protected project, 24 hours for everyone else. `GET /v1/projects/{id}/members` adds `has_passkey`, `can_change` and `org_admins` for the project's owners.
6. On the host: `deploybot-server unprotect <organization>/<project>`, audited `project.unprotect`. MCP `request_unlock`, `get_unlock_request`, and `protected` on `list_projects`.

## v1.104 one link approves several new hosts (2026-12-26, approved spec `docs/spec-host-approval-requests.md` rev 2, Joe "Approve as written"; Defect Drainer DEF 09dq; additive; migration 0064; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #281 and #284); released in v0.2.64)

1. `POST /v1/orgs/{id}/host-approval-requests` (`{"codes","grant"?:{"project_id","level"},"reason"?}`, 1 to 20 enrol codes) → `201 {"request_id","url","expires_at","items"}`, or `200` with `request_id` null when every machine is already in the organization. Owners and admins of the organization, delegated sessions included. It approves nothing.
2. `GET /v1/host-approval-requests/{request_id}` for the person who made it. Console only: `…/page`, `POST …/approve` (`{"codes","grant"}`) and `POST …/decline`. Item states `waiting`, `already`, `approved`, `enrolled`, `skipped` and `refused`.
3. A listed machine may be approved until 60 minutes after it first asked, never longer. While one request is pending, another by the same person for the same organization is `conflict`.
4. A grant that names a protected project needs the passkey check (v1.103). Kind `host_approval` in `GET /v1/me/requests`; audit `host_approval.request.create`, `.approve` and `.decline`. MCP `request_host_approval`, `get_host_approval_request`.

## v1.105 one setup request for several hosts (2026-12-26, approved spec `docs/spec-setup-several-hosts.md`, Joe; Defect Drainer DEF 14kr; additive; migration 0065; no agent-protocol change; implemented on bot-control-plane `dev` (PR #298); released in v0.2.65)

1. The create body takes `hosts`, up to 16 host ids, instead of `host_id` (one id there is the same as `host_id`), with at most 32 project and host pairs. A request with one host is unchanged.
2. The request answers `hosts`, and each host step its `host`; a host step's id ends in `@<host id>`. One `host_policy` step per host. A failed step stops the run for its own host only.
3. MCP `propose_setup` takes `host_ids`.

## v1.106 each email in one language (2026-12-26, approved spec `docs/spec-email-language.md`, Joe "So go as suggested"; Defect Drainer DEF ieoo; additive; migration 0066; no agent-protocol change; implemented on bot-control-plane `dev` (PR #282); released in v0.2.64)

1. `GET /v1/me` gains `language`: `en`, `zh-CN`, `zh-TW` or null. `PUT /v1/me/language` (`{"language"}`) → `200` with the same object; the caller's own, refused to delegated sessions.
2. `POST /auth/register`, `/auth/verify/resend` and `/auth/forgot` take an optional `language`; missing or unknown means English.

## v1.107 sign-ups full, and a captcha for busy days (2026-12-27, approved spec `docs/spec-signup-taken-address.md`, Joe; Defect Drainer DEF 8kdx; additive; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #306 and #314); released in v0.2.65)

1. `POST /auth/register` and `POST /auth/verify/resend` answer the new code `sign_ups_full`, `429` with `Retry-After`, when the whole server's sign-ups of the day are used up; a caller's own limit stays `rate_limited`. The refusal `/signin?error=sign_in_first` of v1.97 also names the `provider`.
2. `GET /auth/methods` gains `human_check`, `{"site_key"}` or null. `POST /auth/register`, `POST /auth/verify/resend` and `POST /auth/forgot` take an optional `human_token` and answer the new codes `human_check_needed` and `human_check_failed`, `403`, and `human_check_unavailable`, `503`.
3. The captcha is off without the settings `BOT_API_TURNSTILE_SITE_KEY` and `BOT_API_TURNSTILE_SECRET_KEY`.

## v1.108 the MCP address in GET /v1/me (2026-12-26, approved spec `docs/spec-new-user-page.md`, Joe "Build it as shown"; Defect Drainer DEF lljm; additive; no migration, no agent-protocol change; implemented on bot-control-plane `dev` (PR #286); released in v0.2.64)

1. `GET /v1/me` gains `mcp_url`, always present: the configured `BOT_API_MCP_RESOURCE`, `""` when it is not set.

## v1.109 a passkey before making an owner or admin (2026-12-26, approved spec `docs/spec-ownership-passkey.md`, Joe; Defect Drainer DEF 58iv; a new refusal on existing routes; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PR #302); released in v0.2.65)

1. These answer `step_up_required` without a passkey check from the last 5 minutes: `POST /v1/projects/{id}/transfer-ownership`, `POST /v1/orgs/{id}/transfer-ownership`, and with the role `admin` `POST /v1/projects/{id}/members`, `PATCH /v1/projects/{id}/members/{user_id}`, `POST /v1/projects/{id}/invites`, `POST /v1/orgs/{id}/members` and `PATCH /v1/orgs/{id}/members/{user_id}`.
2. Without a console origin they answer `unavailable`. No MCP change.

## v1.110 what a host is made of (2026-12-26, approved spec `docs/spec-host-specs.md`, Joe "Approve as written"; Defect Drainer DEF v65q; additive; migration 0067; with agent-protocol v1.39, no release order; implemented on bot-control-plane `dev` (PR #296); released in v0.2.64)

1. `Host` gains `specs`, on every read that returns a host: the object the agent sends in its hello (agent-protocol v1.39), or null until an agent of v1.39 has connected. MCP `list_hosts` returns it.

## v1.111 turning on a host's edge from a setup request (2026-12-26, approved spec `docs/spec-setup-edge-on.md`, Joe; Defect Drainer DEF cffj; additive; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PR #307); released in v0.2.65)

1. The create body takes `edge_on`, which adds one `host_edge` step per host after its policy step and asks for `edge = true` there when the policy needs it.
2. The step's `detail.edge` is `enabled`, `status` and `detail` as `GET /v1/hosts/{id}/edge` has them now, null when they cannot be read. `/page` adds `available`, `adds_policy`, `enabled`, `status`, `occupant` and `routes` to that step's `now`, and `edge_starts` and `routes` to a policy step whose host already has the switch on.
3. `PUT /v1/hosts/{id}/edge` stays refused to delegated sessions. MCP `propose_setup` takes `edge_on`.

## v1.112 a second email with a password (2026-12-27, approved spec `docs/spec-second-sign-in-email.md`, Joe; Defect Drainer DEF k3jk; additive; migration 0068; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #309 and #313); released in v0.2.65)

1. For an account that has no password: `POST /v1/me/sign-in-methods/email`, `/email/inspect` and `/email/confirm`, refused to delegated sessions. The request answers `{}` for every address, taken or free.
2. `GET /v1/me/sign-in-methods` gains `added_email`. `DELETE /v1/me/sign-in-methods/{provider}` and the passkey prompts of adding and removing a method take `email`. `GET /v1/me` leaves the provider `email` out of `identities`.
3. `POST /v1/me/sessions/signout-all` also voids a waiting link.
4. New codes `409 has_password`, `409 email_taken`, `409 identity_conflict` and `403 wrong_account`. No MCP change.

## v1.113 how far each user got (2026-12-27, approved spec `docs/spec-user-activity.md`, Joe; Defect Drainer DEF 81zt; additive; migration 0069, two indexes; no agent-protocol change; implemented on bot-control-plane `dev` (PR #315); released in v0.2.65)

1. `GET /v1/users` gains `progress` on each user.
2. `GET /v1/users/{id}/activity`, for the account that owns the server and refused to delegated sessions: `not_found` for anyone else and for an unknown id. Audit `users.activity_read`. No MCP tool.

## v1.115 reports about Deploybot itself (2026-12-27, approved spec `docs/spec-support-agent.md` step 1, Joe; Defect Drainer DEF 4sx0; additive; migration 0071; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #316 and #320); released in v0.2.65)

1. `POST /v1/reports`, open to delegated sessions. `GET /v1/reports`, `POST /v1/reports/{id}/additions` and `DELETE /v1/reports/{id}`, refused to them.
2. For the account that owns the server only: `GET` and `DELETE /v1/feedback-connection`, `POST …/connect`, `GET …/callback` and `GET …/reports/{code}`. `POST /v1/me/passkey-prompt` takes `connect_feedback` and `disconnect_feedback`.
3. `GET /v1/me` gains `reports` while the server can send them.
4. New codes: `invalid_*` of a report, `report_not_found`, `report_closed`, `report_full`, `report_gone`, `report_not_sent` and `reports_unavailable`.
5. Off without the settings `BOT_FEEDBACK_URL` and `BOT_SEAL_KEY`. MCP `send_report`.

## v1.116 the support agent in the console's Help (2026-12-27, approved spec `docs/spec-support-agent.md` step 2, Joe; Defect Drainer DEF 4sx0; additive; migration 0072; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #327 and #332); released in v0.2.66)

1. `POST /v1/assistant/chats/{id}/turns` (`{"turn_id","text","retry"?,"page"?}`) with a streamed answer, `POST /v1/assistant/turns/{id}/stop`, `GET /v1/assistant/chats`, `GET` and `DELETE /v1/assistant/chats/{id}`. All refused to delegated sessions. No MCP tool.
2. `GET /v1/me` gains `assistant` while it is on for the caller. It is off without `BOT_ASSISTANT_API_KEY`; with it, only the account that owns the server has it until `BOT_ASSISTANT_TRIAL=off`.
3. New codes `message_empty`, `message_too_long`, `chat_busy`, `chat_full`, `chat_limit` and `chat_resting`.

## v1.118 settings of the server saved in the console (2026-12-27, approved spec `docs/spec-server-keys-in-console.md`, Joe; Defect Drainer DEF 55me; additive; migration 0074; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #329 and #331); released in v0.2.66)

1. `POST /v1/server-settings/save` and `/clear`, for the account that owns the server, behind a passkey check made for that purpose and group; refused to delegated sessions. A saved setting is used after a restart; the host's own setting wins. New code `validation` on these routes.
2. `POST /v1/server-settings/challenge` takes an optional `{"purpose","group"}`; without it, it opens the page as before.
3. Each setting of `/v1/server-settings/read` gains `origin`, `editable`, `pending` and `reason`. Bell kinds `server_setting_saved` and `server_setting_cleared`. No MCP tool.

## v1.119 pictures in a report (2026-12-27, approved spec `docs/spec-report-pictures.md`, Joe; Defect Drainer DEF s7bq; additive; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PR #330); released in v0.2.66)

1. `POST /v1/reports` and `POST /v1/reports/{id}/additions` also take `multipart/form-data`: one part `report` or `addition` with the JSON body, then up to 4 parts `picture`, PNG, JPEG or WebP of at most 5 MB each. The JSON body is unchanged.
2. New refusal `invalid_pictures`; 30 such requests a day a person, then `rate_limited`. Refused to delegated sessions as `invalid_body`. Pictures go on to the issue tracker and are not stored.

## v1.120 the support agent's key among the saved settings (2026-12-27, approved spec `docs/spec-server-keys-in-console.md` rev 3, Joe; Defect Drainer DEF sppq; additive; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PR #333); released in v0.2.66)

1. `POST /v1/server-settings/challenge`, `save` and `clear` take the group `support-agent` with `BOT_ASSISTANT_API_KEY`. For it the challenge also answers `mail` and `trial`.

## v1.122 deleting without a passkey when the person has none (2026-12-27, approved spec `docs/spec-delete-without-passkey.md`, Joe "Yes, organizations and projects"; Defect Drainer DEF b3lk; relaxes v1.96; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PR #344); released in v0.2.67)

1. `DELETE /v1/orgs/{id}` and `DELETE /v1/projects/{id}` ask for the passkey check of v1.96 (`403 step_up_required`) only from someone who has a passkey, or when the project, or one in the organization, is protected (v1.103). Anyone else deletes with the typed name alone, also on a server without a console origin.
2. The audit detail of such a delete says `"passkey":"none"`. Requests and success answers do not change; delegated sessions are still refused.

## v1.123 a person's own profile (2026-12-27, approved spec `docs/spec-profile-page.md` rev 2, Joe "Approve as written"; Defect Drainer DEF 2429; additive; migration 0076; no agent-protocol change; implemented on bot-control-plane `dev` (PR #347); released in v0.2.67)

1. `PUT /v1/me/profile` (`{"name"}`, answers the user), `PUT /v1/me/avatar` (the picture itself, PNG, JPEG or WebP, square, at most 512 × 512 and 256 KiB; answers `{"avatar_url"}`) and `DELETE /v1/me/avatar` (`204`). 20 saved changes an hour an account, then `rate_limited`.
2. `GET /v1/users/{id}/avatar`: an uploaded picture's bytes, for any signed-in console session; one `404` for no picture and no account. `GET /v1/me/activity`: the caller's own last 30 days, in the shape of `GET /v1/users/{id}/activity` (v1.113).
3. All five are refused to delegated sessions. No MCP tool.
4. `avatar_url` may now be a path on the API's own origin (`/v1/users/{id}/avatar?v=…`), and organization and project members carry it; a delegated session does not get it in the project's list.
5. New codes `invalid_name`, `invalid_picture` and `picture_too_large` (413). After a person edits the name or the picture, a Google or GitHub sign-in leaves that one alone.

## v1.124 the console's assistant prepares a change, the person confirms it (2026-12-28, approved spec `docs/spec-deploy-agent.md` rev 2, step 2, Joe; Defect Drainer DEF 256m; additive; migration 0077; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #363, #370, #372); released in v0.2.68)

1. `POST /v1/assistant/actions/{id}/confirm` runs the person's own waiting action and answers `200` with the action, also when the API or the host refused the change (`state`, `outcome`, `detail`). `404 not_found` for anyone else's, `403 step_up_required` on a protected project without a recent passkey check, `403 forbidden` when the setting no longer allows this person, `409 conflict` with the action as it is now when it no longer waits.
2. `POST /v1/assistant/actions/{id}/cancel` answers `204` and spends the plan. Both routes take a console session only; a delegated session is refused.
3. A chat's cards may carry the action: `id`, `kind`, `project_id`, `project`, `host_id` (null when no host is named), `host`, `entry`, `changes` (`field`, `from`, `to`), `plan`, `level`, `passkey` (true while a waiting action's project is protected, so Confirm will ask for the passkey), `state`, `outcome`, `detail`, `started_at` (when the person confirmed it, or null), `expires_at`.
4. The turn route takes `action_id` in place of `text` for the turn that follows a confirmed change, and answers `204` when there is nothing to add. A stored message may have `follow_up`, the action's id.
5. `GET /v1/me`: `assistant` gains `"actions": true` when this person may have changes prepared. The setting is `BOT_ASSISTANT_ACTIONS` (`off` by default, `owner`, `on`), on the host or saved on the Server settings page.
6. `via` in deploy history and the activity lists may be `assistant`. `POST /v1/confirmations/{confirmation_id}` answers `not_found` for a plan the assistant made.

## v1.125 a saved secret in a log line shows nothing of itself (2026-12-28, spec `docs/spec-log-secret-marker.md`; Defect Drainer DEF dlh9 and 6g2c; amends v1.13 item 9, v1.22 item 6 and the redaction part of v1.27 item 2; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #353, #358); released in v0.2.68)

1. An env-set secret, or a value that references one, in log lines, stored log tails, status text, error strings and program results is replaced by `[REDACTED]` instead of `preview(v)`. A four-character preview an agent put there is replaced too. `preview` of a key on the env set routes is unchanged.
2. The lines, and the strings in a JSON value, of 16 to 4096 bytes in an env-set secret are replaced as those of a secret file are. When the env-set secrets of one entry have more than 2,048 such parts, every log line, status text and error string of that entry reads `[REDACTED]`.

## v1.126 your account, organization members first, project visibility (2026-12-28, approved spec `docs/spec-personal-spaces.md` rev 5, Joe; Defect Drainer DEF gf71; changes who may add people and who sees emails; migration 0078 and one move of people at the first start; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #368, #376, #377); released in v0.2.69)

1. `Org` gains `personal` (boolean): the person's own account. It comes first in `orgs` of `GET /v1/me`; someone with a confirmed email and no account gets one at sign-in. Adding a member, an invite, visibility, handing over or deleting, on an account: `409 personal_org`.
2. `POST /v1/orgs/{id}/convert` `{"handle","name"?}` (the account's person): the account becomes an ordinary organization and a new, empty account is made; answers `{"org","account"}`. `409 not_personal_org` for an ordinary one, else the refusals of `PUT /v1/orgs/{id}/handle`. It counts against the limits of creating an organization.
3. `Project` gains `visibility` (`private`, the default, or `org_view`) and `via` may be `visibility`. `PUT /v1/projects/{id}/visibility` `{"visibility"}` answers the `Project` (project owner or admin, organization owner or admin).
4. A `visibility` viewer reads the project, its members, entries and their status, deploys, routes, hosts, services, and the logs an entry gives `role:viewer`, nothing else and no action. Entries, status, deploys, routes, hosts and services answer with fewer fields and `"limited": true`: an entry `id`, `name`, `kind`, `image`, `my_actions`, `last_deployed_at`; a deploy `id`, `entry_id`, `host_id`, `digest`, `outcome`, `started_at`, `finished_at`; a route `entry`, `hostname`, `path_prefix`; a host `id`, `name`, `status`; a service `id`, `project_id`, `catalog_entry`, `kind`, `host_id`, `host_name`, `host_status`, `health.status`, `last_seen_at`, `gone_at`. An entry that gives viewers nothing is `not_found`; every other route of the project is `forbidden`.
5. A project role counts only while the person is in the project's organization. Leaving or being removed from an organization ends every role in its projects and the person's open invite links there; a project they owned passes to the organization's owner (audit action `project.owner_passed`, and a notice in the bell). A member row has `outside` (boolean): a role that counts without the organization, set by the database's operator only.
6. `POST /v1/projects/{id}/members` takes `{"email","role"}` from an organization owner or admin (a new person joins the organization as `member` too) or `{"user_id","role"}` from anyone who may add people, for someone already in the organization; not both. `email` from a project admin is `403 forbidden`, whatever the address. `409 not_in_org`, `409 already_project_member`. `GET /v1/projects/{id}/member-candidates` (paged): `user_id`, `name`, `avatar_url` of the organization's members with no role on the project.
7. Invite links are made by organization owners and admins only; `lookup` adds `org_name` and `joins_org`; `accept` joins the organization, then the project, and keeps the higher role. A link that can't be used is `404 invite_invalid`, also when its maker is no longer owner or admin. In an organization with a protected project, making a link, or adding someone who joins it, needs the unlock.
8. `email` in member lists is left out except for organization owners and admins, in a project's list also its owner and admins, and one's own row.
9. The three new routes are refused to delegated sessions; the reads of item 4 keep their `delegated` policy. MCP: `list_orgs` shows `personal`, `list_projects` shows `visibility` and `via`.
10. The first start of this version moves people and accounts in one transaction and refuses to start until `BOT_API_ACCOUNTS_ADOPTION=approved` when there is anything to move. Rolling back needs `api/migrations/hand/0078_personal_spaces_undo.sql` first (`api/README.md`).

## v1.127 a view-only token for one project (2026-12-28, approved spec `docs/spec-public-demo.md` part B, Joe; Defect Drainer DEF p1ld; additive; migration 0079; oauth-v1 v1.7; no agent-protocol change; implemented on bot-control-plane `dev` (PR #357); released in v0.2.68)

1. A `project_view` token (oauth-v1 v1.7) is a bearer that reads one project as a viewer: `GET /v1/projects/{id}` and its `hosts`, `catalog`, `services`, `routes`, and an entry's deploys and one deploy. Another project is `not_found`; every other route answers `unauthorized`, as for a token that does not exist.
2. `demo` in `GET /v1/me` is reserved: only the public demo's own server sends it.

## v1.128 a value request may ask for a plain value (2026-12-28, approved spec `docs/spec-plain-value-requests.md` rev 1, Joe; Defect Drainer DEF eny8; additive; migration 0080; no agent-protocol change; implemented on bot-control-plane `dev` (PR #365); released in v0.2.69)

1. `POST …/env-sets/{set}/value-requests` and `POST …/catalog/{name}/value-requests` take `"plain"` (boolean, default false). With it the value is saved as readable text: in the set, or in the image entry's own `env`. `plain` with `generate`, with a program entry, or for a key whose name looks like a secret is `bad_request`; for a key that is a secret already it is `conflict`. A key that holds a plain value may be asked for again with `plain`.
2. `GET /v1/value-requests/{id}` and its `/fill` read carry `plain`; for an entry's plain value `set` is `""` and `entry` is the entry's name. In `GET /v1/me/requests` its `subject` is `<entry>.KEY`.
3. `POST /v1/value-requests/{id}/fill` for a plain request takes `{"value"}` only. A value that is clearly a secret (a private key, an address with a password in it, a known token form) is `bad_request` and is not saved; `conflict` `the entry changed; save again` leaves the request open.
4. A plain value is not hidden in log lines. In a set, project and organization owners and admins read it, delegated sessions never; in an entry's `env`, everyone who can open the entry reads it, delegated sessions included. MCP: `request_env_value` takes `plain`.

## v1.129 SQL on a project's database: reading (2026-12-29, approved spec `docs/spec-sql-runs.md` rev 2, step 1, Joe; Defect Drainer DEF 87zn; additive; migration 0081; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #382, #383); released in v0.2.70)

1. Who: a project owner or admin with a passkey check of the last five minutes; an agent (delegated session with a grant of its own) only with an open access of item 5. Everyone else is `forbidden`.
2. `POST /v1/projects/{id}/databases/{name}/sql` `{"sql","mode"}`, `mode` `read`: `202 {"run_id"}`. The text has at most 20,000 characters and 20 statements, each starting with `SELECT`, `WITH`, `VALUES`, `TABLE`, `SHOW` or `EXPLAIN`, else `bad_request`. The statements run in one read-only transaction that is rolled back, in a container on the database's host. `GET …/databases/{name}/tables` answers the same way and lists the tables the login can read. One run at a time per database, and none while a restore or a move waits or runs (`conflict`); 60 an hour per database for people and 60 for agents (`rate_limited`). A statement ends after 30 seconds, a run after 60.
3. `GET /v1/sql-runs/{run_id}`, for whoever started it: `id`, `kind` (`read` or `tables`), `sql`, `via` (`console` or `mcp`), `state` (`queued`, `running`, `succeeded`, `failed`), `wait` and `reason` (`{"code","msg"}` or null), `error` (`code`, `message`, `statement`, `position`, or null), `login` (`full` or `read`), `privileged` (boolean or null), `unguarded`, `by_name`, `by_email`, `client_name`, `created_at`, `started_at`, `finished_at`, `statements` (`row_count`, `cut`, `affected`, `ms`), `results` (`columns`, `rows` of strings or null), `tables` (`schema`, `name`, `columns`), `tables_cut`, `rows_gone`. The rows are given once, within about 10 minutes, to the sign-in or connection that started the run; after that `rows_gone` is true. At most 500 rows, 2,000 characters a value and 256 KB; `cut` says that something was left out.
4. `GET /v1/projects/{id}/databases/{name}/sql-runs`: `items`, the newest 50 runs without rows. A person also gets `login` (`which`, `ref`, `privileged`), `access` (`id`, only for the person who allowed it, `client_name`, `until`) and `blocked` (why nothing can run now, or null). An agent gets the runs of its own connection. The text and outcome of a run are kept for 90 days.
5. `POST /v1/projects/{id}/sql-requests` `{"kind":"access","database","reason"}`, delegated sessions only: `201 {"request_id","url","code","expires_at"}`, open for 24 hours, 20 an hour per person. It is refused when the login agents would read through can reach outside the database, or is the full login of Deploybot's own database. `GET /v1/sql-requests/{id}`: `request_id`, `project_id`, `kind`, `database`, `state` (`pending`, `approved`, `declined`, `expired`, `ended`), `code`, `reason`, `created_at`, `expires_at`, `until`, `ended_at`.
6. Console only, for the person who asked: `GET /v1/sql-requests/{id}/page` (item 5 with `project_name`, `org_name`, `login`, `blocked`, `minutes`, `client` with `name`, `connected_at`, `last_used_at`, `new`), `POST …/challenge`, `POST …/approve` `{"credential"}` (a passkey check made for this request; opens 30 minutes), `POST …/decline`, `POST …/end` (`204`). A change of the database's settings or of the secret behind its login, the end of the connection, the loss of the role, signing out everywhere and removing a passkey also end an access.
7. What an agent reads has the project's saved secrets replaced by `[REDACTED]`, as far as they are recognised.
8. `PUT /v1/projects/{id}/databases/{name}` takes, and a database shows, `read_url_ref` (`<set>.<KEY>`): the secret with the URL of a login that can only read. Reads and agents use it. It must be another secret than `url_ref`.
9. `GET` and `PUT /v1/sql-jobs/current` are for the run's container only, with a one-time token in the `Authorization` header: `404` for any other caller. The body has at most 300 KB.
10. Audit actions `sql.run`, `sql.access.request`, `sql.access.approve`, `sql.access.decline`, `sql.access.end`, none with the text. MCP: `request_sql_access`, `get_sql_request`, `run_sql`; `request_database_setup` takes `read_url_ref`.

## v1.130 SQL on a project's database: changing (2026-12-29, approved spec `docs/spec-sql-runs.md` rev 2, step 2, Joe; Defect Drainer DEF 87zn; additive; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PR #386); released in v0.2.70)

1. `mode` on `POST …/databases/{name}/sql` may be `try` (runs the statements and rolls them back; the passkey check of v1.129) or `change` (keeps them when every statement succeeded), for a person only. `change` takes `credential`, the answer to the passkey prompt `sql_change` of `POST /v1/me/passkey-prompt` made for this database, each time. Both use the full login. Statements that begin or end a transaction, change settings, or `COPY` are refused.
2. `kind` of a run may be `try` or `change`. A change whose answer never came ends `failed` with the reason `unknown`.
3. `GET …/sql-runs` also gives a person `change_login`, shaped like `login`.
4. `POST /v1/projects/{id}/sql-requests` takes `{"kind":"change","database","sql","reason"}`. A text with a character that cannot be seen is `bad_request`. `POST /v1/sql-requests/{id}/try` (console, `202 {"run_id"}`) tries it; `approve` runs it once as the person and keeps it. `page` adds `sql`; a request adds `run`, an approved change's run without rows (null otherwise). An agent reads the counts and the masked error there, never rows.
5. Audit actions `sql.change.request`, `sql.change.approve`, `sql.change.decline`. MCP: `request_sql_change`.

## v1.131 an account goes by its own name (2026-12-29, approved spec `docs/spec-account-name.md` rev 1, Joe; Defect Drainer DEF vo5l; additive; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PR #384); released in v0.2.70)

1. `GET /v1/me` gains `account`: `{"name","github"}`, or `null` for a person without an account. `name` is the account's username when the person signed up with GitHub and has one, else their main email address. `github` says that they signed up with GitHub. `orgs[].name` keeps the stored name.
2. An account made with GitHub gets the GitHub login as its unique name (`handle`) at sign-in when it has none and the name is free. `PUT /v1/orgs/{id}/handle` changes it, as for an organization.

## v1.132 where a host runs (2026-12-29, approved spec `docs/spec-host-provider.md`, Joe; Defect Drainer DEF 68t1; additive; no migration; with agent-protocol v1.41, no release order; implemented on bot-control-plane `dev` (PRs #393, #407); released in v0.2.71)

1. `Host.specs` gains `provider` (`aws`, `gcp`, `azure`, `alibaba`, `other` or null), `region` (the provider's own code, 1 to 64 characters of `a-z`, `0-9` and `-`, or null) and `place` (`{"city","country"}`, the country as its two-letter code, or null).
2. The first two come from `hello.specs` of agent-protocol v1.41. An unknown provider or a malformed region becomes null and the other specs stay. The API adds `place` from its own table of the four providers' published regions; a region that is not in it has `place` null.
3. A host whose agent does not report them has all three null. MCP `list_hosts` returns the same `specs`.

## v1.133 what visitors ask (2026-12-29, approved spec `docs/spec-visitor-questions.md`, Joe "Approve, keep 30 days"; Defect Drainer DEF 2wgo; additive; migration 0082; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #403, #406); released in v0.2.71)

Off until the server's owner makes a key; without one nothing is kept.

1. For the demo server only, with the key as `Authorization: Bearer`: `GET /v1/visitor-chats/open` answers `204` while chats are kept. `POST /v1/visitor-chats` hands over one ended chat, `{"id","chat","language","turns","dropped"}`, and answers `204`; the same `id` again saves nothing new. Any other key, or keeping off, is `404`.
2. `id` is 16 to 64 capital letters and digits, `chat` is `ask` or `demo`, `language` is `en`, `zh-CN`, `zh-TW` or `""`, `dropped` counts chats lost before this one, and `turns` holds 1 to 40 of `{"question","answer","end"}`, `end` one of `answered`, `refused`, `stopped`, `failed`, with at most 64 KB of text. Anything else is `bad_request`. The text is cleaned of recognised private details, and the API sets the day. At most 600 calls an hour (`rate_limited`), 500 chats a day, 5,000 chats and 100 MB in all (`conflict`).
3. The routes below are for the server's owner in the console; anyone else gets `404`, and delegated sessions are refused.
4. `POST /v1/visitor-chats/search` `{"chat","day","words","cursor"}`, all optional, at most 10 words: 20 a page of `id`, `chat`, `language`, `day`, `turns`, with the usual `next_cursor`. `DELETE /v1/visitor-chats/{id}` deletes one (`204`).
5. `GET /v1/visitor-chats/key`: `made_at` (null when off), `chats`, `last_day`. `POST …/key` makes a key, given once: `201 {"key","made_at"}`; the one before ends. `DELETE …/key` turns keeping off (`204`). `DELETE /v1/visitor-chats` deletes every chat and summary (`204`). These three writes take `{"credential"}`, the answer to the passkey prompt `make_visitor_key`, `remove_visitor_key` or `delete_visitor_chats` of `POST /v1/me/passkey-prompt`.
6. `GET /v1/visitor-chats/summaries`: `items`, the newest 60 weeks, each with `week` (its number), `from`, `to`, `mailed_at` and `result` or null: `counts` (`chat`, `chats`, `questions`, `chats_before`, `questions_before`), `dropped`, `sampled`, `chats`, `different`, `read`, `top`, `refused` and `unanswered` (`text`, `chats`), `suggestions` (`kind`, `text`, `old`, `new`, `chats`), `left_out`. A week's summary is made once, on Sunday at 19:00 UTC, by the assistant's model, and mailed to the owner.
7. Chats are kept for 30 days, summaries for 365. Audit actions `visitor_chat.delete`, `visitor_chat.delete_all`, `visitor_key.make`, `visitor_key.remove`, none with text. No MCP tool.

## v1.134 what a person added to a report (2026-12-29, approved spec `docs/spec-report-additions.md` rev 1, Joe "Show it"; Defect Drainer DEF 25sn; additive; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PR #399); released in v0.2.71)

1. Each item of `GET /v1/reports` gains `additions`: a list of `{"note","created_at"}`, oldest first, `[]` when there are none. `note` is `""` when only pictures were added. At most 5 a report, of 4,000 characters each.

## v1.135 SSH relay: an agent runs commands on a host in a session the person approves (2026-12-29, approved spec `docs/spec-ssh-relay.md` rev 3, step 1, Joe; Defect Drainer DEF w45f; additive; migration 0083; no agent-protocol change; implemented on bot-control-plane `dev` (PR #412); released in v0.2.71)

1. What it is: a relay, a small server of the organization's owner, logs in to a host for the length of a session and runs what an agent asks. It checks the person's approval itself; this API passes messages on and keeps the log. Until a relay is set up, `state` is `none` and every request for a session is `host_not_on_relay`. New codes, all `409`: `host_not_on_relay`, `relay_asleep`, `deploybot_host`.
2. `GET /v1/orgs/{id}/relay`, for the owner of the server on an organization they own; `not_found` for everyone else. In the console: `relay`, null or `state` (`asleep` or `awake`), `last_seen_at`, `url` (where its server is started), `id`, `google_project`, `server_id`, `service_account`, `key_version`, `ca_key`, `fingerprint`, `address`, `updated_at` and `hosts` (`host_id`, `name`, `address`, `port`, `host_key`, `last_login_at`, `off_at`, `problem`). An agent gets only `state` (`none`, `asleep`, `awake`) and `host_ids`, the hosts that are not off.
3. `PUT /v1/orgs/{id}/relay`, console only, with a passkey check of the last five minutes: `{"google_project","server_id","service_account","key_version","ca_key","address","hosts":[{"host_id","address","port","host_key","turn_on"}]}`, the whole setup, 1 to 50 hosts of the organization, each once; keys are `ssh-ed25519`, `address` is a public IPv4 address. It answers `{"relay"}` as item 2. A host that was turned off stays off unless `turn_on` is true. The server that runs Deploybot is refused (`deploybot_host`), and `unavailable` answers while this server does not know which host that is (`BOT_API_SERVER_HOST`). A server that is another organization's relay is `conflict`. `DELETE` (same check, `204`) removes the setup. Both end the organization's sessions and the relay's connection. The setup opens nothing: the relay goes by a file of its own, which this API cannot change.
4. `GET /v1/hosts/{id}/ssh-access`, console only, for owners and admins of the host's organization: `state` (`not_set_up`, `on`, `off`), `since`, `address`, `fingerprint`, `relay_address`, `last_login_at`, `relay` (`state`, `last_seen_at`, `url`), `problem` and `sessions`, the newest 50 that were approved: the fields of item 6 without `request_id`, and `via`, `user_name`, `user_email`, `client_name`. With `?session=<session_id>` it answers one of them with the log of item 9. `POST /v1/hosts/{id}/ssh-access/off` (`204`) refuses new sessions on the host and ends an open one; turning it on again takes item 3 with `turn_on`.
5. `POST /v1/hosts/{id}/session-requests` `{"reason","minutes"}`, delegated sessions with a grant of their own only, of an owner or admin of the host's organization: `201 {"request_id","session_key","url","code","expires_at"}`. `reason` is 1 to 200 characters of plain text, `minutes` 15 to 120 (30 when absent). Open for one hour; an earlier open request of the same connection for the same host expires. 10 an hour per person (`rate_limited`). `host_not_on_relay` answers with the payload `{"url"}`, the organization's relay page. The session key is given once.
6. `GET /v1/host-sessions/{id}`, by `request_id`, for the person who asked and for the connection that asked, while the person is owner or admin of the organization: `request_id`, `session_id`, `host_id`, `host_name`, `state` (`pending`, `declined`, `expired`, `opening`, `open`, `failed`, `ended`), `failure` (`approval_refused`, `unreachable`, `host_key_mismatch`, `login_refused`, `key_service`, `relay_asleep`, or empty), `code`, `reason`, `minutes`, `created_at`, `expires_at`, `opened_at`, `ends_at`, `ended_at`, `end_reason` (`time`, `asked`, `lost`, `host_off`, `signout_all`, `connection_removed`, `role`, `relay_changed`, or empty), `seconds_left` and `command`. With the session key in the header `X-Session-Key`, `command` is the newest command, or the one of `?command=<number>`; without the key it is null, and `?command=` is `forbidden`.
7. Console only, for the person who asked: `POST …/terms` answers `{"terms","url"}`, the text to approve and the link to the approval page that shows it and asks for the passkey, `relay_asleep` while the relay is not connected; `POST …/approve` `{"terms","answer"}` passes the answer of that page to the relay, which decides, and answers `202` with item 6. Terms that are not the last ones made for the request are `conflict`, and so is a second session of the organization while one is opening or open. `POST …/decline` answers `{"state":"declined"}`.
8. `POST /v1/host-sessions/{id}/commands` `{"session_key","command","timeout_seconds"}`, for the connection that asked, while the session is open: `202 {"command_id","timeout_seconds"}`. A command has 1 to 16,000 characters; its limit is 1 to 900 seconds (60 when absent) and never longer than the session. One at a time and 300 a session (`conflict`); `relay_asleep` while the relay's connection is away. `POST …/end` (`204`), for the same connection, for the person, and with `session_id` in the path for every owner and admin of the organization in the console.
9. `GET /v1/host-sessions/{id}/page?since=`, console only, for the person who asked: item 6 without `command`, with `org_id`, `org_name`, `address`, `projects` (`id`, `name`, `protected`: those with access to the host), `relay` (item 4), `blocked` (why it cannot be approved, or empty), `client` (`name`, `connected_at`, `last_used_at`, `new`, or null), `approve_at`, and the log: `commands`, `since`, `now`, `more`. A command has `number`, `command`, `timeout_seconds`, `state` (`running`, `done`, `timeout`, `stopped`, `unknown`), `exit_code`, `stdout` and `stderr` (`head`, `tail`, `cut`: the bytes left out between the two, at most 32 KB kept of each end), `started_at`, `finished_at`. `?since=` with the value of the last answer gives only the commands that changed, each whole, and may repeat one; `more` says that the answer was cut at about 2 MB and to read again at once.
10. A session ends at its time, on `end`, when the relay's connection is away for more than 30 seconds, when the host is turned off or the setup changes, and when the person signs out everywhere, removes the connection or loses the role.
11. What was run and printed is kept for 90 days, with the saved secrets of the organization's projects replaced by `[REDACTED]`, as far as they are recognised.
12. `GET /relay/v1/ws` is for the relay's program only: a WebSocket, with an identity token of its own server as `Authorization: Bearer`, made for this address with a random `?n=`, at most five minutes old and used once; `401` for any other caller, 20 attempts a minute per address, one connection per relay (`conflict`). The messages are in `relay/wire/`.
13. Audit actions `relay.set`, `relay.delete`, `relay.host_off`, `relay.connect`, `host_session.request`, `host_session.approve`, `host_session.decline`, `host_session.open`, `host_session.fail`, `host_session.end`, `host_session.command`, none with the text of a command, its output or the reason. No MCP tool yet.

## v1.136 sent pictures in My reports (2026-12-29, approved spec `docs/spec-report-picture-copies.md` rev 5, Joe by card; Defect Drainer DEF wyqd; additive; migration 0084; no agent-protocol change; implemented on bot-control-plane `dev` (PR #430); released in v0.2.73)

Off until the storage is set up; without it reports work as before.

1. `POST /v1/reports` and `POST /v1/reports/{id}/additions` as `multipart/form-data` (v1.119) take `copy` parts after the `picture` parts: none, or as many as pictures and in their order, each a JPEG of at most 500 KB. Anything else is `400 invalid_pictures` and nothing is sent.
2. `GET /v1/reports`: each report, and each of its `additions` (v1.134), gains `pictures`, a list of `{"id"}` in the order sent, `[]` when there are none.
3. `GET /v1/reports/{id}/pictures/{picture_id}`, console only: the copy as `image/jpeg`, for the person who sent it; `404 not_found` for anything else, `503 unavailable` while the storage does not work.
4. `GET /v1/me`: `reports` gains `pictures: true` while copies are kept.
5. `challenge`, `save` and `clear` of `/v1/server-settings` take the group `report-pictures` (`BOT_FILES_PROJECT`, `BOT_FILES_KEY`, `BOT_FILES_EMAIL`, `BOT_FILES_PASSWORD`, all or none). The challenge's answer for it has `project`, the one saved now or "". Save signs in to the storage and puts, reads and deletes one small file first.
6. Deleting a report or an account deletes its copies. A copy past the limit of a person or of the server is not kept, and the report is sent all the same. No MCP change.

## v1.137 many secrets in one entry (2026-12-29, `docs/spec-log-secret-marker.md`, "Many secrets"; Defect Drainer DEF 924n; no route or field changes; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PR #418); released in v0.2.72)

1. When the secret values of one entry, with each line of a secret file counted as one, are more than 8,192 or 4 MiB, every log line, status text and error string of that entry reads `[REDACTED]`.
2. The same holds for what an agent reads of a database (v1.129), where the values are the whole project's, and for the commands and outputs of a host session (v1.135) when those of one project of the organization are above either number.

## v1.138 the visitors' chats' daily limit on Server settings (2026-12-29, approved spec `docs/spec-visitor-chat-limit-page.md` rev 1, Joe "Approve the design"; Defect Drainer DEF 1q3q; additive; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PR #432); released in v0.2.72)

1. `POST /v1/visitor-chats/spending`, for the demo server only, with the key of v1.133 as `Authorization: Bearer`: `{"amount","spent","least","resets_at"}`, the first three in micro-USD, whole numbers from 0. It answers `{"amount"}`, the amount saved on the page, or null. Any other key is `404`; unknown fields are refused. At most 240 calls an hour (`rate_limited`). The API keeps the last report in memory only.
2. `challenge`, `save` and `clear` of `/v1/server-settings` take the group `visitor-chats`. An amount that is not in US dollars, or is below the smallest that the demo server reported, is `validation`; 0 stops the answers.
3. The answers of `/v1/server-settings/read`, `save` and `clear`, and of `challenge` for this group, gain `visitor_chats`: `key`, `connected`, `saved`, `in_use`, `spent`, `least`, `resets_at`, `reported_at`.
4. The notices about this group carry `amount_from` and `amount_to`, in micro-USD.
5. Without a saved amount, or without the key, the demo server's own setting `DEMO_CHAT_DAY_USD` counts. No release order. No MCP tool.

## v1.139 where a host session can be asked for (2026-12-29, approved spec `docs/spec-ssh-relay.md`; Defect Drainer DEF w45f; additive; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PR #426); released in v0.2.73)

1. `GET /v1/orgs/{id}/hosts`: each host gains `ssh_access`: `ready`, `asleep` (the relay is not connected), `off` (turned off, or changed since the setup) or `none` (not set up, and always for the host that runs Deploybot). It is a hint; the request (v1.135) checks again.
2. `POST /v1/host-sessions/{id}/end` (v1.135) on a request that is not answered makes it `declined`, so nobody can approve it.
3. MCP: `request_host_session`, `get_host_session`, `run_host_command` and `end_host_session` for the routes of v1.135, and `ssh_access` in `list_hosts` with `org_id`.

## v1.140 what the SSH relay's pages need (2026-12-29, approved spec `docs/spec-ssh-relay.md`; Defect Drainer DEF w45f; additive; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PR #445); released in v0.2.74)

1. `GET /v1/orgs/{id}/relay` (v1.135) in the console gains `approve_at`, the address of the approval page, and `scripts`: `server_start`, `host_setup` and `host_remove`, with the places to fill in between `@` signs.
2. `GET /v1/hosts/{id}/ssh-access` gains `removal`, the block that ends a host's trust in the relay.
3. `GET /v1/orgs/{id}/hosts`: a host with a session that is opening or open gains `ssh_session`, its id, in a console session only.
4. `POST /v1/hosts/{id}/session-requests` also answers `minutes`.
5. The routes `/v1/host-sessions/{id}` also take the session's own id, in the console, for the person who asked.
6. A session's length when the agent names none, how long a request can be answered, requests of one person in an hour, commands of one session and how long commands are kept are settings of the server (`BOT_RELAY_*`); the numbers of v1.135 are their defaults. The 15 to 120 minutes of a session stay fixed.

## v1.141 copy a volume to another host (2026-12-29, approved spec `docs/spec-volume-copy.md` rev 2, Joe "Approve as written"; Defect Drainer DEF tus7; additive; migration 0085; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #441 and #461); released in v0.2.75)

1. `POST /v1/projects/{id}/volume-copy-requests` `{"entry","volume","from_host_id","to_host_id","to_volume","mode","reason"}`, for a project owner or admin, also delegated: `201 {"request_id","url","expires_at"}`. `mode` is `rehearsal` or `final`; `to_volume` is `volume` when absent. It only stores a proposal. What a host lacks (deploy access, the project or the image `ghcr.io/more-than-code/deploybot-copy` in its policy, a way for one host to reach the other) is `bad_request` with a sentence.
2. `GET /v1/volume-copy-requests/{id}`, for the person who asked, also delegated: `request_id`, `state` (`pending`, `approved`, `declined`, `expired`), `project_id`, the fields of item 1 without `reason`, `created_at`, `expires_at`, `done_at` and `copy`, null until it is approved: `state` (`queued`, `running`, `succeeded`, `failed`), `step` (`check`, `stop`, `copy`), `wait`, `reason`, `created_at`, `started_at`, `finished_at`, `read`, `written`, `services`, `new_volume` (`untouched`, `held`, `ready`, `emptied`, `left_alone`, `unknown`) and `tidying`.
3. Console only, for the person who asked while still owner or admin: `GET …/page`, `POST …/approve` (with a passkey check) and `POST …/decline`.
4. `POST /v1/volume-copy-jobs/current` is for the two containers of a copy only, by a run token in a header.
5. `GET /v1/me/requests` gains the kind `volume_copy`. Entry names may not start with `deploybot-copy-`, and a route may not lie under `/.deploybot-copy`. Deploy, run, restart and rollback answer `conflict` while a copy holds a volume of the entry.
6. Five limits join the section `server` of Server settings (`BOT_API_VOLUME_COPY_*`): the time of a copy, the number of items, the free space kept, the sign of life and how long a request can be answered.
7. MCP: `request_volume_copy` and `get_volume_copy_request`.

## v1.142 sections and limits on Server settings (2026-12-29, approved spec `docs/spec-settings-sections.md` rev 2, Joe "Approve as written"; Defect Drainer DEF c3tr; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #446 and #448); released in v0.2.74)

1. `POST /v1/server-settings/read` gains `sections`: `visitor-chats`, `assistant`, `email`, `reports`, `sign-in`, `hosts`, `secrets` and `server`, each `{"id","limits"}`, for `assistant` also `spent` (micro-USD) and `resets_at`. A limit has `key` (the variable's name in lower case), `section`, `kind`, `value`, `source` (`saved`, `server` or `default`), `saved`, `server`, `default`, `min` and `max`, with values as texts. A limit also has `editable` (the page may change it now), `effect` (when a change counts) and, when they apply, `inUse` (another value is still used), `savedAt`, `problem` (why a saved value is not used) and `zero` (0 is allowed). Each entry of `settings` gains `section`.
2. `challenge` takes `{"purpose":"save","section"}` and answers that `section`, without a prompt; with `changes` it also answers `options`, a check that is good for exactly these changes, once.
3. `save` takes `{"credential","section","changes":[{"key","value","was"}]}`: `value` null removes the saved one, `was` is the saved one that the page showed. All are saved or none. It answers as `read` does.
4. A saved limit counts before the environment variable, and that before the default.
5. Refusals: `invalid_settings` (400) with `fields` (`key`, `code`), `settings_changed` (409), `forbidden`, `unavailable`, `validation`.
6. Not additive: the group `visitor-chats` (v1.138) leaves `values` and `clear`; its amount is a limit like the others. The console is the only client and comes with the same server.
7. One bell notice for each save, `server_limits_saved`, with `changes`: the old and new values. No MCP tool.
8. In v0.2.75 six more limits join the section `server`. These numbers are defaults since then: 6 backups an hour (v1.91), 5 organizations a day and 30 projects an hour (v1.99), 60 SQL runs and 20 SQL requests an hour (v1.129), and the 30 days of copies made by hand.

## v1.143 the API's own address for the SSH relay (2026-12-30, approved by Joe 2026-12-30; Defect Drainer DEF pz6z; additive; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PR #475); released in v0.2.76)

1. `GET /v1/orgs/{id}/relay` in the console gains `api`, the origin of `BOT_API_PUBLIC_ORIGIN`, where the SSH relay connects. The console writes it into the relay's file.

## v1.144 saved secrets locked by a key in AWS KMS and a recovery key (2026-12-30, approved spec `docs/spec-keys-in-kms.md` rev 2; Defect Drainer DEF o0oc; additive; migration 0086; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #480, #482, #485 and #486); released in v0.2.76)

1. The answers of `POST /v1/server-settings/read` and of the routes that answer as it does gain `keys`: `service` (`off`, `ready`, `unreachable` or `refused`), `old` and `total` (saved values not yet on the keys in use, and all of them), `old_keys_needed_until`, `old_keys_unknown`, and `recovery` with `fingerprint` and `new_fingerprint`, each null when there is none. Never a key.
2. `POST /v1/server-settings/challenge` takes the purpose `recovery-key`, and `POST /v1/server-settings/recovery-key` `{"credential","fingerprint"}` confirms the recovery key named in the host's settings file and answers as `read` does. For the server's owner only, in the console, with a passkey check; refused when the fingerprint is not the one in that file.
3. `unavailable` has three new messages: the key service does not answer, it refuses, or no recovery key is confirmed yet. No new code.
4. Everything is as before while `BOT_KMS_KEY` is not set. No MCP tool.

## v1.145 single approved commands on Deploybot's own server (2026-12-30, approved spec `docs/spec-ssh-own-server.md` rev 2; Defect Drainer DEF 3u5h; additive; migration 0087; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #502, #506, #507 and #508); released in v0.2.78)

1. The host that runs Deploybot (`BOT_API_SERVER_HOST`) takes no sessions (v1.135) but one approved command at a time. An agent of the server's owner, on an organization they own, asks: `POST /v1/hosts/{id}/command-requests` `{"reason","command","timeout_seconds","network"}` answers `201 {"request_id","session_key","url","code","timeout_seconds","expires_at"}`. `command` is at most 2,000 characters of plain ASCII with line breaks and tabs. A new one is `conflict` until the person has decided about the last. Requests count in the limit of session requests.
2. `GET /v1/host-commands/{id}/page`, for the person in the console: `state` (`pending`, `running`, `held`, `sent`, `deleted`, `declined`, `withdrawn`, `expired`, `failed` with `failure`, or `unknown` when no answer came and it may have run), `command`, `result` (`{"ended","exit_code","stdout","stderr"}`), `changed`, `output_hash` and `delete_at`.
3. `POST /v1/host-commands/{id}/terms`, `/approve` `{"terms","answer"}` and `/decline`, as for a session. The passkey signs the command itself; the relay and the server that runs it both check that.
4. `POST /v1/host-commands/{id}/send` `{"output_hash","credential"}` gives the result to the agent. The credential answers `POST /v1/me/passkey-prompt` `{"action":"send_host_command","target":"<command_id>/<output_hash>"}`. `/delete` forgets the output, and so does time (`BOT_RELAY_HELD_HOURS`). A sent output is kept for `BOT_RELAY_LOG_DAYS`. Agents are refused on every route of items 2 to 4.
5. `GET /v1/host-commands/{id}` for the agent answers `waiting` from the approval until the person has decided. With the key in `X-Session-Key` it carries `result` once it was sent.
6. `POST /v1/requests/{request_id}/withdraw` (v1.148) takes `host_command`. After the approval it says `waiting` until the person has decided.
7. `GET /v1/orgs/{id}/relay` gains `server_host_id`, and `own_server_setup` and `own_server_remove` in `scripts`. Its `PUT` takes the host that runs Deploybot, and is `unavailable` when `BOT_API_SERVER_HOST` is not set.
8. `GET /v1/hosts/{id}/ssh-access` gains `one_command` and `commands`, without their text. SSH access to this host is turned off and on like that of any other (v1.154).
9. The command and its output are stored sealed. Audit actions `host_command.request`, `.approve`, `.decline`, `.run`, `.send` and `.delete`, never with the text.
10. MCP: `request_host_command` and `get_host_command`.

## v1.146 several projects when approving a host (2026-12-30, approved spec `docs/spec-approve-several-projects.md` rev 1, Joe "Approve as written"; Defect Drainer DEF jmdd; additive; migration 0088; no agent-protocol change; implemented on bot-control-plane `dev` (PR #481); released in v0.2.76)

1. `POST /v1/enroll-requests/{code}/approve`, `POST /v1/orgs/{id}/host-approval-requests` and `POST /v1/host-approval-requests/{id}/approve` take `grants`, a list of `{"project_id","level"}`; an empty or missing list means no project. `grant` still works; both together are `bad_request`.
2. Every project must be a live project of the organization, each named once; otherwise the whole approval is refused.
3. `EnrollRequest` and `HostApprovalRequest` gain `grants`. `grant` holds the project when there is exactly one, else null.
4. A project deleted before the host first connects is left out; the others are kept. Join tokens keep their one grant.
5. MCP: `request_host_approval` gains `projects`, and `get_host_approval_request` returns `grants`.

## v1.147 one value request for several keys (2026-12-30, approved spec `docs/spec-fill-several-values.md` rev 1; Defect Drainer DEF 1r1b; additive; migration 0089; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #483 and #487); released in v0.2.76)

1. `POST …/env-sets/{set}/value-requests` and `POST …/catalog/{name}/value-requests` also take `{"values":[{"key","generate"?,"plain"?}],"reason"?}`; `values` with `key`, `generate` or `plain` beside it is `bad_request`. A list with one key is the same as the form for one key.
2. `GET /v1/value-requests/{id}` always has `values: [{"key","plain","generate"}]`. With several keys, `key` is `""`, `plain` false and `generate` null. `GET …/{id}/fill` has the same, each item also with `replace`.
3. `POST …/{id}/fill` for several keys takes `{"values":[{"key","value"} or {"key","generate"}]}`, every key exactly once, and saves all or none; `reveal_pending` is then the list of generated keys. A secret text that is also in a plain value is refused, unless it is too short to tell.
4. A refusal of one of several keys names it in `key`, and its message starts with it.
5. `GET /v1/me/requests`: `subject` lists the keys.
6. MCP: `request_env_value` gains `values`; `get_env_value_request` returns the keys.

## v1.148 an agent takes back a link it made (2026-12-31, approved spec `docs/spec-withdraw-requests.md` rev 1, Joe "Approve as written"; Defect Drainer DEF 330w; additive; migration 0090; no agent-protocol change; implemented on bot-control-plane `dev` (PR #490); released in v0.2.77)

1. `POST /v1/requests/{request_id}/withdraw`, no body, agents only: a console session is `forbidden`. It closes an open request of any type that was made for the same person and answers `200 {"type","state":"withdrawn"}`. `type` uses the names of `GET /v1/me/requests`, plus `unlock`, `sql_access`, `sql_change` and `host_session`.
2. Taken back before, declined or expired: `200` with that state. Answered by the person already, or a setup or removal that is being approved right now: `conflict`. An unknown id or another person's: `not_found`. What the person approved is never undone.
3. Every read of a request can answer the state `withdrawn`. Approving, filling or declining such a request is refused.
4. `POST /v1/host-sessions/{id}/end` by an agent on a request nobody answered stores `withdrawn` instead of `declined`.
5. The route changes nothing in a project, so protected projects do not refuse it. Audit action `request.withdraw`.
6. MCP: new tool `withdraw_request`; every tool that reads a request knows `withdrawn`.

## v1.149 report pictures in Cloudflare R2 (2026-12-31, approved spec `docs/spec-report-pictures-r2.md` rev 1; Defect Drainer DEF i8df; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PR #493); released in v0.2.77)

1. Not additive: the settings group `report-pictures` (v1.136) has `BOT_FILES_ACCOUNT`, `BOT_FILES_BUCKET`, `BOT_FILES_ACCESS_KEY_ID` and `BOT_FILES_SECRET_ACCESS_KEY` in place of `BOT_FILES_PROJECT`, `BOT_FILES_KEY`, `BOT_FILES_EMAIL` and `BOT_FILES_PASSWORD`. The console is the only client and comes with the same server.
2. `POST /v1/server-settings/save` refuses an old name as `validation`. `read`, `save` and `clear` answer rows with the new names.
3. `POST /v1/server-settings/challenge` for this group answers `account` and `bucket`, the ones saved now or `""`, in place of `project`.
4. A save puts, reads and deletes one small file in the bucket, and refuses a key that opens every bucket.
5. The report routes do not change. No MCP tool.

## v1.150 the log of Deploybot's own web server (2026-12-31, approved spec `docs/spec-builtin-services.md` section 5, Joe "Build it, with its log"; Defect Drainer DEF lb1m; additive; no migration; with agent-protocol v1.43, no release order; implemented on bot-control-plane `dev` (PR #497); released in v0.2.77)

1. `POST /v1/hosts/{id}/edge/logs` `{"lines"}` answers as the catalog logs route does. For owners and admins of the host's organization in the console; delegated sessions are refused. Nothing is stored.
2. Host reads carry `edge.logs`: true when the host's agent sends `programs.edge_logs`. Without it the route answers `unsupported_agent`.
3. No MCP tool.

## v1.151 Deploybot's own jobs (2026-12-31, approved spec `docs/spec-builtin-jobs.md`, Joe "Yes, as in the preview"; Defect Drainer DEF pp9o; additive; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PR #496); released in v0.2.77)

1. `GET /v1/projects/{id}/jobs`, for whoever may read the project, and `GET /v1/hosts/{id}/jobs`, for whoever may read the host's services, there only the jobs of projects the caller may read. Both answer `items`, also to delegated sessions.
2. An item has `kind` (`backup`, `test`, `restore`, `move` or `copy`), `project_id`, `name`, `from`, `mode` (`rehearsal` or `final`), `host` and `to_host` (`{"id","name"}` or null), `state` (`never`, `queued`, `running`, `succeeded` or `failed`), `wait` and `reason` (`{"code","msg"}` or null), `created_at`, `started_at`, `finished_at`, `bytes` and `next_run_at`.
3. Each database gives its last backup, restore test and restore, also when there was none, and its last move once there was one. Of the file copies the latest are listed, newest first.
4. Never a connection URL, a file name or a log line. No MCP tool.

## v1.152 built-in services off for one project (2026-12-31, approved spec `docs/spec-builtin-switch.md`, Joe "Yes, all three"; Defect Drainer DEF jqu5; additive; migration 0091; no agent-protocol change; implemented on bot-control-plane `dev` (PR #499); released in v0.2.77)

1. `PUT /v1/projects/{id}/built-in` with one or more of `database_jobs`, `file_copy` and `web`, each true or false, answers the project. For the project's owners and admins in the console; delegated sessions are refused, and a protected project needs its unlock. Deploybot's own project cannot turn `web` off.
2. Project reads carry `built_in`: for each service `{"on","off_at"}`, and `off_by`, the person's name, when one project is read.
3. While `database_jobs` or `file_copy` is off, whatever would start or ask for such a job is refused with the new code `built_in_off` (409) and a link to the switch, also approving a link made earlier. A job that already runs finishes; a waiting one ends.
4. `web` off takes the project's addresses out of each host's configuration. Its routes, domains and certificates stay, and so do the other projects' addresses. The readiness check warns about it.
5. The database jobs of v1.151 carry `off`.
6. Turning `database_jobs` off sends the organization's owners and admins one email. While they are off no backup is deleted and no "No recent backup" problem opens.
7. No MCP tool.

## v1.153 a project's logs deleted after a number of days (2026-12-31, approved spec bot-agent `docs/spec-log-age-limit.md`, Joe "Yes, per project, off by default"; Defect Drainer DEF waq5; additive; migration 0092; with agent-protocol v1.44, no release order; implemented on bot-control-plane `dev` (PR #517); released in v0.2.79)

1. `GET /v1/projects/{id}/log-limit`, for whoever may read the project, also delegated, answers `log_limit` (`{"days","hour","tz"}`, or null while it is off, the default), `deploy_days` (how long the lines saved with a deploy stay), `next_check` and `hosts`.
2. A host has `host_id`, `name`, `state` (`upgrade`, `waiting`, `holds`, `failed` or `stale`), `since`, `checked_at`, `entry` and `reason`, and `web`: the same five for its web server when the project has an address there, else null.
3. `PUT /v1/projects/{id}/log-limit` `{"days","hour","tz"}` or `{"days":null}` answers as the read does. `days` is 7 to 365, `hour` 0 to 23, `tz` an IANA time zone. For the project's owners and admins in the console; delegated sessions are refused, and a protected project needs its unlock. Audit action `project.log_limit`, only when something changed.
4. The deploy history gains the outcomes `auto_log_limit` and `auto_log_limit_failed`, and the problems the kind `log_limit`.
5. The lines saved with each deploy are emptied after 30 days for every project, or after the project's days when those are fewer. The row, its result and its reason stay. The limit `bot_api_deploy_lines_keep_days` (7 to 365 days) joins the section `server` of Server settings.
6. MCP: `get_log_limit`, and `set_log_limit`, which only answers a link that fills in the form.

## v1.154 SSH access on again with the approval passkey (2026-12-31, approved spec `docs/spec-ssh-turn-on.md` rev 2, Joe "Yes, build it"; Defect Drainer DEF da5i; additive except item 4; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #500, #501 and #503); released in v0.2.77)

1. `POST /v1/hosts/{id}/ssh-access/on/terms` `{}` answers `{"terms","url"}`: what the approval passkey signs, and the link to the approval page. `POST /v1/hosts/{id}/ssh-access/on` `{"terms","answer"}` passes the signed answer to the relay once and answers the state. Both are for the server's owner on an organization they own, in the console; delegated sessions are refused.
2. The relay checks the passkey itself and turns the host on; the API follows. Errors: `relay_asleep`; `conflict` when the relay refuses, the terms are not the last ones made, or the host is not off; `not_found` for a host that is not set up.
3. `GET /v1/hosts/{id}/ssh-access` gains `turn_on` `{"allowed","blocked","approve_at"}`. `state` is `off` when either side says so; `since` is null when only the relay does. A relay's state gains `can_turn_on`.
4. `PUT /v1/orgs/{id}/relay` refuses `turn_on` as `conflict` while the connected relay turns hosts on itself.
5. A request for a session on a host that is off says so and links the host's SSH tab. Audit action `relay.host_on`. No MCP tool.

## v1.155 a terminal on a host that the person types in (2026-12-31, approved spec `docs/spec-ssh-terminal.md` rev 2, Joe "Yes, build it as designed"; Defect Drainer DEF tf58; additive; no migration; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #513, #520, #521 and #525); released in v0.2.79)

1. `POST /v1/hosts/{id}/terminals` `{"minutes"}` answers `201 {"request_id","session_key","minutes","expires_at"}`, for an owner or admin of the host's organization in the console. It is a session of the kind `terminal`. Delegated sessions are refused, and an agent never sees the key.
2. `POST /v1/host-sessions/{id}/terms` and `/approve` take a terminal too, then with its key in `X-Session-Key`; `/decline` and `/end` take none. An agent can't end a terminal: `not_found`.
3. `GET /v1/host-sessions/{id}/terminal` is a websocket for the same person, with the console's cookie and from the console's own origin only. Its first message is `{"type":"key","key"}`. Binary messages are the terminal's bytes, text messages are JSON (`state`, `seen`, `size`). A size is 2 to 500 columns and rows. The server closes with `4001` (wrong key), `4002` (goes on in another page), `4003` (ended) or `4004` (the relay is gone).
4. `GET /v1/host-sessions/{id}/page` gains `kind` (`agent` or `terminal`) and `away_until`. `GET /v1/hosts/{id}/ssh-access` gains `terminal` `{"allowed","blocked","minutes"}`, and `kind` in its sessions.
5. New refusal `relay_old` (409): the connected relay can't do it yet. New `end_reason`s: `exit`, `away` and `signout`; new failure `no_terminal`.
6. What is typed and shown is never stored or logged. A terminal whose page is gone ends after `BOT_RELAY_TERMINAL_AWAY_MINUTES`.
7. No MCP tool.

## v1.156 SSH relays of other organizations (2027-01-01, approved spec `docs/spec-ssh-relay-setup.md` rev 2, Joe "Yes, with the safer steps"; Defect Drainer DEF zww3; additive except items 1 and 4; migration 0093; no agent-protocol change; implemented on bot-control-plane `dev` (PRs #523, #528, #533, #534 and #535); released in v0.2.80)

1. `GET`, `PUT` and `DELETE /v1/orgs/{id}/relay`, and turning SSH access on again (v1.154), are for the owner of the organization, no longer only for the server's owner. On the host that runs Deploybot, turning on again and adding it to a relay stay with the person who owns both. Delegated sessions keep what they could read before.
2. The limit `bot_relay_owners` of `/v1/server-settings` (v1.142, section `server`) is of the new `kind` `choice`: `nobody`, `server_owner` (the default) or `org_owners`. It says who may save a first relay. `nobody` also closes every relay's connection, ends sessions and commands with the new `end_reason` `relays_off`, and lets no relay in.
3. The `GET` gains `may_set_up` and `off`; the relay in it gains `set_by` `{"name","email","owner"}`, and a relay's state gains `off`. Only the server's owner gets `server_host_id` and the scripts `own_server_setup` and `own_server_remove`.
4. `PUT` answers `forbidden` when the person may not set up a relay, and `unavailable` when relays are off. A server belongs to a relay once it has connected as that relay; before that the setup is a draft and blocks nobody. A server that is another relay's is refused as `conflict`, without saying whose it is.
5. One bell notice for an organization's owner, `relay_left`, with `person`: whoever set the relay up does not own the organization any more.
6. What one relay may send is limited by `BOT_RELAY_HOUR_CONNECTIONS`, `BOT_RELAY_MINUTE_MESSAGES` and `BOT_RELAY_MINUTE_MB`.
7. No MCP tool.

## v1.157 the console's assistant asks for the bigger jobs (2027-01-01, approved spec `docs/spec-assistant-requests.md` rev 3, Joe "go ahead as suggested"; Defect Drainer DEF k2sv; additive; migration 0094; no agent-protocol change; implemented on bot-control-plane `dev` (PR #532); released in v0.2.80)

1. A chat's action (v1.124) has new `kind`s: the requests `setup`, `database_setup`, `database_restore`, `database_move`, `volume_copy`, `host_approval` and `host_removal`, and the steps `backup` and `take_back`. It gains `org` and `review`, the path of the page where the person approves the request, or null. `project_id` is null and `project` empty where there is none.
2. New states: `open` (a request waits for the person's answer on its page) and `withdrawn`. A step is `waiting` until Confirm, like a plan. New outcomes: `approved` and `queued`.
3. `POST /v1/assistant/actions/{id}/confirm` also runs a step; for a request it answers `conflict`. `/cancel` on a request takes the request back.
4. The page answers of setup, database, volume copy, removal and host approval requests gain `via`: `mcp`, `assistant`, `console`, or null when it is not known.
5. The same setting as in v1.124, `BOT_ASSISTANT_ACTIONS`, says for whom the assistant prepares any of this. No new route and no MCP tool.

**MCP links, changed in v0.2.80 (PR #538; no API change).** `set_log_limit` and `set_alert_settings` link to the pages `/save/log-limit` and `/save/alerts` of the console. `check_readiness`, `host_policy_snippet` and `set_routes` name the `propose_setup` call in place of a link to the Policy tab or the Assign dialog. This replaces what v1.51 item 6, v1.52, v1.60, v1.72 and v1.77 say about those links. The older links keep working. Spec: `docs/spec-save-pages.md`.

## v1.158 the hosts that an SSH relay left (2027-01-01, approved spec `docs/spec-relay-left-hosts.md` rev 1, Joe "yes" to "Yes, build it"; Defect Drainer DEF z0xl; additive; migration 0095; no agent-protocol change; implemented on bot-control-plane `dev` (PR #549); released in v0.2.81)

1. `GET /v1/orgs/{id}/relay` gains `left_hosts`: `[{"host_id","name","left_at"}]`, oldest first, `[]` when there is none. These hosts stopped being the relay's and still trust its key until the removal block has run there. A host that is the relay's again is not in it; one that was removed from Deploybot is. Delegated sessions do not get the field.
2. `POST /v1/orgs/{id}/relay/left-hosts/done` `{"hosts":[{"host_id","left_at"}]}`, 1 to 50 as the `GET` gave them, answers 204 and takes exactly those off the list. One that is gone, or that left again since (another `left_at`), is skipped. For the organization's owner, also without a relay and whatever `bot_relay_owners` says; no passkey; refused to delegated sessions. Audit action `relay.left_hosts_done`.
3. No MCP tool.
