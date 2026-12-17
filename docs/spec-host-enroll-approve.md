# Enrol a host by approving it in the browser (api-v1 v1.70, agent-protocol v1.30, migration 0044)

Rev 1, 2026-12-05. Approved by Joe 2026-12-05 (decision card: "Approve as written", so D1–D4 as recommended). Defect Drainer `DEF-20261205-browser-approved-device-code-host-enroll-d89t` (requirement). Tier 3: a new api-v1 route set, new agent-protocol frames, a migration, the installer and a new user-visible flow. Code lands as one PR per repo: bot-control-plane (migration, API, console, docs) and bot-agent (agent, `install.sh`, `docs/install.md`), each naming the other.

Related: the hosted server URL prefill (DEF `…z7s4`, spec `docs/spec-enrol-server-url.md`, api-v1 v1.71) adds `agent_server_url` to `GET /v1/me`. This flow uses that same value as the `--server` URL; nothing here changes `install_command` or the join-token routes.

## Problem

Enrolling a host today needs a join token typed at a terminal prompt:

1. An org admin creates a join token in the console (`POST /v1/orgs/{id}/join-tokens`).
2. Someone with a TTY on the host runs `sudo install.sh enroll --server URL` and pastes the token at the hidden prompt.

The token is a bearer secret. `docs/install.md` therefore forbids AI agents from handling it or running `enroll`: an agent's shell is headless and logged, so the token would land in the agent's context and transcript. When Joe enrolled pi0 from a chat session on 2026-12-05, the agent had to stop and send him to a separate terminal to edit the command and paste the token. In the same session `sudo tailscale up` finished in seconds with one browser approval link.

Joe's computerless requirement makes this worse: from a phone there is often no terminal at all.

## Goal

An agent (or a person) runs one command on the host with no secret in it. The host prints a short approval link. A signed-in org owner or admin opens it, on a phone or a computer, checks the host, picks its org and optional project access, and taps Approve. The host is enrolled within seconds. No secret ever passes through the agent, the terminal output or the browser.

Join tokens stay for automation, hosts without a browser nearby and existing scripts (decision D1).

## The flow

```
agent shell on the host                  API                          Joe's phone (console)
-----------------------                  ---                          ---------------------
sudo install.sh enroll --server URL --approve
  bot-agent init --approve
    writes /etc/bot-agent/env:
      BOT_AGENT_SERVER_URL, BOT_AGENT_ENROLL_REQUEST (random, 0600, never printed)
  starts bot-agent
    ws: enroll_request{request_secret, hostname, os, arch, ...} ──▶ stores request (hash only),
                                                                    user_code BCDF-GHJK, 15 min
    ◀── enroll_pending{user_code, verification_uri_complete, expires_at}
    writes /var/lib/bot-agent/enroll-pending.json, logs the link
  prints:  Approve this host: https://console.deploybot.dev/enroll?code=BCDF-GHJK
           (expires 10:47 UTC). Then exits: "summary: waiting for approval"
                                                                                    opens the link
                                                         GET /v1/enroll-requests/BCDF-GHJK ◀── page shows hostname,
                                                                                    OS/arch, agent version, IP, age
                                                         POST …/approve {org, grant?} ◀── Approve (one tap)
    (socket still open, or next reconnect)
    ◀── enrolled{host_id, credential_id, credential}   host + credential created in one tx
    rewrites env (drops BOT_AGENT_ENROLL_REQUEST, adds the credential), reconnects with Bearer, hello
```

### Host side (bot-agent)

1. `bot-agent init --server URL --approve [--env-file PATH]` (run as root by `install.sh`, like today's `init`). It refuses an env file that already has a credential, exactly as `WriteInitial` does. It writes `BOT_AGENT_SERVER_URL` and `BOT_AGENT_ENROLL_REQUEST`, a fresh 32-byte random value as 43-character base64url, and nothing else. The value is never printed or logged (`conn.Safe` redacts it like the join token and the credential). `--approve` and `--join-token-stdin` are mutually exclusive.
2. `install.sh enroll --server URL --approve [--runner] [--insecure-dev]`:
   - does what `enroll` does today up to `init`, but calls `init --approve` and reads nothing from stdin;
   - starts the agent (and the runner socket with `--runner`), then waits up to 30 s for `/var/lib/bot-agent/enroll-pending.json`;
   - prints exactly two lines and exits 0:
     `approve: https://console.deploybot.dev/enroll?code=BCDF-GHJK` and
     `summary: waiting for approval (expires 2026-12-05T10:47:00Z); check with: sudo install.sh check`;
   - if the server answers `unsupported` (an older server), it stops the agent, restores the env file and fails with `this server does not support approval enrol; use a join token`.
   It does **not** block until approval (decision D3): an agent's shell call returns at once, and Joe can approve minutes later from his phone. `--wait` is not added.
3. `install.sh check` prints, while a request is pending, `enroll pending <verification_uri_complete> expires <RFC3339>`; after approval it prints `enrolled …` as today; after a denial or expiry it prints `enroll denied` or `enroll expired` and tells the person to run `enroll` again.
4. The agent, finding `BOT_AGENT_ENROLL_REQUEST` and no credential, sends `enroll_request` as the first frame instead of `enroll`. On `enroll_pending` it writes `enroll-pending.json` (mode 0644, owner `bot-agent`; it holds only the user code, the link and the expiry, none of which is a secret) and logs `bot-agent: waiting for approval at <link>` once per user code. It keeps the socket open; when the server closes a pending socket normally it reconnects with the same secret after `interval` seconds (default 5, the usual backoff caps it). On `enrolled` it persists the credential through `PersistEnrolled`, which also removes `BOT_AGENT_ENROLL_REQUEST`, deletes `enroll-pending.json`, and reconnects with Bearer. On `access_denied` or `expired_token` it writes that state into `enroll-pending.json`, logs one line and stops retrying until restarted, like `forbidden` today.
5. Host policy is untouched. `runner.toml`, `--runner`, `console_policy` and every root-side flag stay local to the host and are set before or after enrolment exactly as today; approval never sends or changes host policy (answers the requirement's third open question).

### Agent protocol (v1.30)

On an unauthenticated connection the first frame may now also be:

```json
{"v":1,"type":"enroll_request","request_secret":"<43 base64url>","hostname":"pi0","agent_version":"0.2.22",
 "os":"linux","arch":"arm64","always_on":true}
```

Server answers, on that socket:

- `{"v":1,"type":"enroll_pending","user_code":"BCDF-GHJK","verification_uri":"https://console.deploybot.dev/enroll","verification_uri_complete":"https://console.deploybot.dev/enroll?code=BCDF-GHJK","expires_at":"<RFC3339>","interval":5}`. The first frame for an unknown secret creates the request; a later one with the same secret returns the same user code (idempotent, so reconnects and API restarts are harmless). The server then checks the request every 2 s while the socket is open and closes it normally (1000) after 60 s; the agent reconnects.
- `enrolled`, exactly as today's enrolment answer, once the request is approved. Host and credential are created in the same transaction that marks the request `consumed`; the socket then closes 1000 and the agent reconnects with Bearer.
- `{"v":1,"type":"error","error_code":"access_denied"|"expired_token","message":"…"}` then close, for a denied or expired request; `unauthenticated` for a secret of a consumed request or a malformed frame; `rate_limited` (close, agent backs off 60 s) when the limits below are hit; `unsupported` when `BOT_API_ENROLL_APPROVAL=off`.

`hostname`, `os`, `arch`, `agent_version` and `always_on` follow the `enroll` frame's rules. The fields of a later `enroll_request` for an existing request are ignored: the request keeps what it was created with, so the approver sees what was there first.

An older server answers `enroll_request` with today's `unauthenticated` close (it accepts only `enroll`); the agent reports that as `unsupported` to `install.sh` when the server never sent `enroll_pending` (see Rollout).

### API (v1.70)

Console session only. All three routes are refused to delegated (MCP) sessions: approving a host is host access, a privileged step that stays with the person (`delegatedDeny`, and `delegatedDenyRead` for the GET).

| Method | Path | Role | Body | Payload |
|---|---|---|---|---|
| GET | `/v1/enroll-requests/{user_code}` | owner or admin of at least one org | — | `EnrollRequest` |
| POST | `/v1/enroll-requests/{user_code}/approve` | owner or admin of `org_id` | `{"org_id", "name"?, "grant"?: {"project_id", "level": "metrics"\|"deploy"}}` | `EnrollRequest` (status `approved`) |
| POST | `/v1/enroll-requests/{user_code}/deny` | owner or admin of at least one org | — | `null` |

`EnrollRequest` = `{"user_code","hostname","os","arch","agent_version","always_on","remote_addr","created_at","expires_at","status":"pending"|"approved"|"denied"|"expired"|"consumed","org_id","name","grant","host_id"}`. `org_id`, `name`, `grant` are null until approved; `host_id` is set once consumed. `remote_addr` is the address the API saw the agent connect from (after `BOT_API_TRUSTED_PROXY`, as for other source-address rules), so the approver can tell their own host from someone else's.

- `user_code` is the same format as the CLI device flow: 8 characters from `BCDFGHJKLMNPQRSTVWXZ`, shown `XXXX-XXXX`, case-insensitive, hyphen optional. Unknown, expired or someone's `consumed` code → `not_found`; a caller who is no org's owner or admin → `forbidden` before the lookup.
- `approve`: the request must be `pending` (else `conflict`, message names the status). `org_id` must be an org where the caller is owner or admin. `grant.project_id` must be in that org (as for org join tokens). `name` is optional, validated like `PATCH /v1/hosts/{id}`; empty means the agent's hostname, with the usual `-2`, `-3` suffix among the org's live hosts, applied at consume time. The org choice, name and grant are stored on the request; the host itself is created when the agent next asks (normally within 2 s).
- `deny` sets `denied`; the agent is told on its open socket or next reconnect.
- CSRF: these are ordinary console `/v1` writes, so the v1.65 rule applies (session cookie plus `X-Deploybot-Console: 1`, same `Origin`, `Sec-Fetch-Site` not cross-site; audit `console.csrf_denied`). The link itself only opens a page; nothing happens without the POST from the Approve button.
- Audit: `host.enroll_request.approve` (org, request id, user code, hostname, remote address, grant), `host.enroll_request.deny`, and the existing `host.enroll` row on consume with `"via":"approval"` and the approver's user id. Refusals of `approve` are audited like other privileged refusals.
- `GET /v1/orgs/{id}/hosts`, the host page and MCP `list_hosts` show the new host as for any enrolment; `Host` does not change.

### Limits and expiry

- A request expires 15 minutes after creation (`BOT_API_ENROLL_REQUEST_TTL`, 5–60 min). Approval must happen before expiry; once approved, the agent has until expiry plus 5 minutes to collect its credential, else the request becomes `expired` and nothing is created.
- New requests: at most 5 per remote address per 10 minutes and at most 200 pending in all; over that, `rate_limited`. A reconnect with a known secret is not a new request.
- Lookups and approvals: at most 20 `not_found` answers per user per 10 minutes, then `rate_limited` (429) for 10 minutes, so codes cannot be guessed through the console (20^8 ≈ 2.6 × 10^10 codes).
- The minute sweep deletes requests 24 hours after they expired, were denied or were consumed.
- `BOT_API_ENROLL_APPROVAL=off` turns the flow off: the routes answer `not_found` and `enroll_request` gets `unsupported`. Default on.

### Database (migration 0044)

`app.enroll_requests`: `id uuid pk`, `secret_hash bytea unique` (SHA-256 of the request secret; the secret itself is never stored), `user_code text unique`, `hostname`, `os`, `arch`, `agent_version`, `always_on bool`, `remote_addr inet`, `created_at`, `expires_at`, `status text check (…)`, `decided_by uuid null`, `decided_at`, `org_id uuid null references app.orgs`, `name text null`, `grant_project_id uuid null`, `grant_level text null`, `host_id uuid null references app.hosts`. Index on `(status, expires_at)` for the sweep and on `remote_addr, created_at` for the rate limit. `deploybot_api` gets SELECT, INSERT, UPDATE, DELETE. Down file drops the table and forgets 0044. Consume reuses the host-plus-credential insert of `ConsumeJoinToken` (factored into one helper so both paths stay identical, including the grant and the name rule).

### Console

New page `/enroll` (beside `/device`), built for a phone first:

- A code box, filled from `?code=`. After lookup it shows the host: hostname, OS and architecture, agent version, the IP it connected from, and how long ago it asked, under the line "Approve only a host you are setting up right now."
- **Org** (only orgs where the caller is owner or admin; preselected when there is one), **Name** (prefilled with the hostname), **Project access** (none, or a project of that org with Metrics or Deploy; decision D2 for the default).
- One primary button **Approve host**, and **Deny**. Success shows "Approved. pi0 will appear in a few seconds" with a link to the host page, which it opens once the host exists.
- Expired, denied or unknown codes show one plain sentence and how to start again (`sudo install.sh enroll --server … --approve`).
- The org's Hosts page **Add a host** card gains the approval command as its first option (server URL from `agent_server_url`, v1.71), with "Use a join token instead" below it.

### MCP, docs and site

- No new MCP tool and no approval over MCP. The host prints the link; the agent passes it to the person in chat. The MCP server instructions and `docs/install.md` (and the short agent runbook from DEF `…fc8w`) say: run `sudo install.sh enroll --server <agent_server_url> --approve`, give the person the `approve:` link, then `sudo install.sh check` until it says enrolled. The rule that agents never handle a join token stays.
- `CHANGELOG.md`: "Enrol a host without a join token: run install.sh enroll --approve on the host and approve it from the link, on your phone or computer."
- deploybot-site `static/llms.txt` and the site's install text change only after the release that ships it.

## Security

| Threat | Answer |
|---|---|
| Secret in the agent's context or logs | None exists on the host's output. The only secret is the request secret, made by `init` as root into the 0600 env file and sent only to the server over TLS. The printed code and link are not credentials: they do nothing without an org admin's signed-in session and a deliberate Approve. |
| Someone tricks an admin into approving the attacker's host (phishing a code, the main risk of any device flow) | The page shows hostname, OS/arch, agent version, the connecting IP and age, warns to approve only a host you are setting up now, needs an explicit org choice and a tap, and the request lives 15 minutes. Project access is chosen on the page, not taken from the host. A wrongly approved host can be revoked and archived as today. |
| Code guessing | 8 letters from 20 (≈ 2.6 × 10^10), only owners and admins can look up, 20 misses per user per 10 minutes, 15-minute life. |
| CSRF or a link that approves by itself | Approval is a POST under the v1.65 console CSRF rule; the GET only reads. Delegated (MCP) sessions are refused. |
| Flooding pending requests | Per-address and global caps, 15-minute expiry, sweep. |
| Replay of a request secret | Stored hashed, single use: consumed in the same transaction that creates the host; afterwards it gets `unauthenticated`. |
| Root-side policy | Never sent or changed by approval; stays in root-owned `runner.toml`. |

## Contract diff

- **api-v1 before:** a host enrols only with a join token (`POST /v1/orgs/{id}/join-tokens`, the `enroll` frame). **After (v1.70):** also through an approved enrol request: the three `/v1/enroll-requests/{user_code}` routes above, `EnrollRequest`, audit `host.enroll_request.approve`, `host.enroll_request.deny`, `host.enroll` `via: approval`, `BOT_API_ENROLL_APPROVAL`, `BOT_API_ENROLL_REQUEST_TTL`. Join-token routes, `install_command`, `Host` and every existing answer are unchanged.
- **agent-protocol before:** the first unauthenticated frame is `enroll` (or `hello` with Bearer). **After (v1.30):** it may also be `enroll_request`; new server frames `enroll_pending`; new `error_code` values `access_denied`, `expired_token`, `rate_limited`, `unsupported` on that path. `enroll`, `enrolled` and `hello` are unchanged.
- **Installer before:** `enroll --server URL [--runner] [--insecure-dev]`, token from stdin. **After:** also `--approve`; `check` prints the pending, denied and expired states. Exit codes unchanged (0 when the request is pending).

## Rollout and rollback

1. Server release with migration 0044 (migrate, then API; the console ships inside the API). Old agents are unaffected.
2. bot-agent release with `init --approve` and `install.sh enroll --approve`. Against an older server the installer fails cleanly and restores the env file, so the person falls back to a join token.
3. Docs, MCP instructions, runbook and site after both releases.

Rollback: `BOT_API_ENROLL_APPROVAL=off` stops the flow at once without a deploy of code. Hosts already enrolled this way are ordinary hosts with ordinary credentials, so rolling the server back (down migration) loses only pending requests.

## Tests

- Agent: `init --approve` writes the two keys, refuses an env with a credential, never prints the secret; the session sends `enroll_request`, handles `enroll_pending` (state file, one log line), reconnects with the same secret, persists `enrolled` and removes the request key, stops on `access_denied`/`expired_token`; `conn.Safe` redacts the secret. `go test -race` on `./internal/agent/run/...`.
- Installer tests: `enroll --approve` prints the link and exits 0, never reads stdin, restores the env file on `unsupported`; `check` states; `--approve` with a token on stdin is refused.
- API: route policy entries in `delegated_routes_test.go`; authz (non-admin, other org's project, wrong status); idempotent `enroll_request`; consume creates host, credential, grant and name exactly like a join token (shared helper, parity test on both stores); expiry and the 5-minute collect window; rate limits; CSRF on approve; audit rows; `TestEnrollRequestsAsAPIRole` as `deploybot_api`; migration up, down, up.
- Console: `/enroll` states (lookup, approve, deny, expired, not found, no admin org), phone width; `pnpm check`, `pnpm test`.
- End to end: the fake server in bot-agent and an API test that runs the frames through the real hub.

## Decisions for Joe

- **D1. Keep join tokens alongside approval?** Recommended: yes. They still serve scripts, image builds and hosts with nobody to approve; approval is the default the console and docs show first.
- **D2. Default project access on the approval page.** Recommended: no project preselected; when a project is picked, the level defaults to **Deploy**, the same as a project join token, so Joe's usual case is one pick and one tap. Alternative: default **Metrics**, safer against a phished approval but one more tap each time.
- **D3. Should `install.sh enroll --approve` wait for the approval?** Recommended: no, print the link and return at once (agent shells time out; Joe may approve later from his phone), with `install.sh check` to follow. Alternative: block up to 15 minutes like `tailscale up`.
- **D4. Notify org admins of a waiting request (bell or email)?** Recommended: no. A request belongs to no org until approved, so a notice would go to every admin of every org, which helps a phisher; the link printed on the host is the notice.

## Amendments as implemented

Recorded while building (2026-12-05); none changes what Joe approved.

- **A1. The server does not hold a pending socket.** It answers `enroll_pending` and closes normally (1000) at once; the agent reconnects every `interval` seconds (5). Holding sockets open for 60 s with 2 s checks would keep up to 200 idle connections and a ticker each, for no gain: approval reaches the agent within one interval either way.
- **A2. `remote_addr` is stored as `text`**, the address string the API already derives for its source-address rules, not `inet`. The rate limit compares it for equality only.
- **A3. A decided request shows less.** `GET` answers the full `EnrollRequest` only while `pending`. Once approved, denied, expired or consumed it answers `user_code`, `status` and `expires_at`, plus `org_id`, `name`, `grant` and `host_id` to an owner or admin of the org it went to. Someone else holding the code learns only that it is used.
- **A4. Every caller must own or administer an org**, for `GET` and `deny` as well as `approve` (the table above already says so); a member of no such org gets `forbidden` before any lookup and the lookup is not counted.
- **A5. Consume re-checks the approval.** At collect time the org must still exist and the approver must still be its owner or admin; a grant whose project has been deleted is dropped. Join tokens go through the same helper (`enrolHost`).
- **A6. The sweep is hourly**, with the other housekeeping, deleting rows 24 hours after they ended; expiry itself is computed from `expires_at`, so the sweep's period does not matter for correctness.
- **A7. Add a host card.** The approval command, with the server URL from v1.71 `agent_server_url` filled in, sits under the steps as "No token needed with bot-agent v0.2.22 or later", with its own copy button; the join-token steps stay as they are. Leading with it can follow once the v0.2.22 agent is released, since older bundles refuse `--approve`.
- **A8. No MCP server-instructions change.** Enrolment guidance for agents lives in bot-agent `docs/enrol-agent.md` (DEF fc8w), which gains the `--approve` path in the paired bot-agent PR.
- **A9. `CHANGELOG.md`** has no unreleased section (its parser accepts only versioned headings), so the bullet above is added by the release that ships this.

## Amendment B (2026-12-14, DD hdf3, api-v1 v1.80): an IPv6 /64 counts as one address

Approved by Joe 2026-12-14 ("Approve as written"). It changes the v1.70 limit in api-v1 item 4.

Problem: the per-address limit compares `remote_addr` for equality (A2). One holder of an IPv6 /64 has 2^64 addresses, so it can open 5 requests from each of 40 addresses, fill the 200-pending cap and block approval enrol for everyone for up to 15 minutes.

Change: the per-address count groups addresses by `store.EnrollRateGroup`: an IPv4 address itself (also written as IPv4-mapped IPv6), an IPv6 address by its /64, and any other text as given. `remote_addr` keeps the full address, so the approval page and the audit are unchanged. The count runs in Go over the rows created in the 10-minute window (few, since new requests stop at 200 pending), in both stores. No migration.

Contract diff, api-v1 v1.70 item 4: before "At most 5 new requests per remote address per 10 minutes"; after "At most 5 new requests per remote address per 10 minutes, where an IPv6 address counts with every address in its /64". No route, field, status or error code changes.

Not changed: the 200-pending cap, the expiry, the `not_found` limit. A holder of many /64s (a /48) can still fill the global cap; a per-/48 limit is left out until real use shows the need.

Tests: `TestEnrollRateGroup` (store); `TestParityEnrollRequests` (memstore and postgres) counts two addresses of one /64 together and a third /64 apart, and checks the stored address is the full one.
