# Agents propose a project's host setup; the person approves it on one page (api-v1 v1.76, migration 0046)

Rev 1, 2026-12-13. Approved by Joe 2026-12-13 (decision card: "Approve as written", so D4 to D7 as recommended; D1 to D3 by their own cards). Defect Drainer `DEF-20261213-let-agents-propose-host-access-host-poli-7dkk` (requirement). Tier 3: new api-v1 routes, a migration, two MCP tools and a new user-visible flow. bot-control-plane only; bot-agent and the agent protocol do not change.

## Problem

Putting a new project on a host takes four privileged steps, and each is the person's, by the privileged-steps rule (`docs/spec-console-host-policy.md` §1):

1. create the project in the org;
2. give the project Deploy access to the host;
3. add the project and its image to the host's Policy allowlist (`runner.toml` `projects` and `images`);
4. assign a domain name to the project.

While deploying Tutored Ops to bot-ops-vm on 2026-12-13, Joe did all of them by hand on four console pages, typing values the agent already knew (the project name, the host, `ghcr.io/binartist/ttd-ops`, the domain name).

What exists today does not cover it:

| Step | Today over MCP |
|---|---|
| Create the project | Nothing. No tool and no link; and every other link needs the project to exist first. |
| Host access | `check_readiness` links to the host's Access card. Nothing is filled in. |
| Host policy | `host_policy_snippet` and `check_readiness` link to the Policy tab with image patterns staged (`policy.add_image`). The project slug is not staged. |
| Domain | `check_readiness` links to the Assign dialog with one row staged. |

The links arrive one at a time, each only after the step before it is done and `check_readiness` is asked again, and the agent cannot read whether the person did the step except by asking readiness again.

## Goal

The agent makes **one setup request** that lists every step it needs. The API answers with one link. Joe opens it on his phone, sees each step in plain words with what it changes, can untick a step, and taps **Approve** once. The API then does the steps as Joe, in his console session, with the same checks and audit rows as the existing console routes. The agent reads the outcome of each step with a second tool.

This is the `connect_registry` / `get_registry_connect_request` shape (api-v1 v1.31), applied to setup.

The privileged-steps rule does not change: no MCP tool and no delegated session performs any of these steps. The agent only writes down a proposal; nothing happens until the person's own console session posts Approve.

## The flow

```
agent (MCP)                         API                                   Joe's phone (console)
-----------                         ---                                   ---------------------
propose_setup{org, project name,
  host, access, images, domain} ──▶ checks the caller and the shapes,
                                    drops steps already true,
                                    stores the request (id hashed)
  ◀── request_id, url, expires_at, steps
posts the link in chat
                                                                          opens /setup/<id>
                                    GET …/page: each step against  ◀───── page lists the steps:
                                    the state right now                    "Create project Tutored Ops in more-than-code"
                                                                           "Give it Deploy access to bot-ops-vm"
                                                                           "Allow on bot-ops-vm: project tutored-ops,
                                                                            image ghcr.io/binartist/ttd-ops"
                                                                           "Assign ops.tutored.app to it"
                                    POST …/approve {steps} ◀───────────── Approve (one tap)
                                    runs the ticked steps in order,
                                    as Joe; records each result
get_setup_request ──▶
  ◀── state, each step's result, project_id
```

## Setup request

A request belongs to one org and the person whose session made it. It names one project and at most one host.

| Field | Rule |
|---|---|
| `project` | Either `{"id"}`, a project of this org, or `{"name"}`, a project to create. A name is cleaned and slugged as `POST /v1/orgs/{id}/projects` does; the reserved slug and a slug the org already has are refused at creation. |
| `host_id` | Optional. A live host of this org. Needed by `access` and `policy`. |
| `access` | Optional: `"deploy"` or `"metrics"`. Grants, or raises Metrics to Deploy. Never lowers and never removes. |
| `policy` | Optional: `{"project": true, "images": [...], "edge": true}`, each key optional. Adds the project's slug to the host's `projects`, adds image patterns (at most 8, each valid by `hostpolicy.Check`), turns `edge` on. Never removes a project or a pattern and never turns the edge off. |
| `domain` | Optional: `{"domain_id", "pattern"}`. Adds one assignment row for this project on a verified domain of this org (`store.ValidPattern`). Never removes or changes other rows. |
| `reason` | Optional note from the agent, plain text, at most 200 characters, no line breaks (the v1.31 rule). |

At least one step must remain. Every step is **add-only**: a request can widen what a project may do and can never take anything away, so the worst a wrong approval does is grant too much to the named project, which the page shows in full.

Steps, in the fixed order they run: `create_project`, `host_access`, `domain`, `host_policy`. Policy runs last because it is the slow one (the host rewrites `runner.toml` and restarts its runner) and the only one that needs the host online.

Each step has a state:

| State | Meaning |
|---|---|
| `proposed` | Waiting for the person. |
| `already` | Already true when the request was made or when it was approved; nothing was done. |
| `done` | Done by this approval. |
| `skipped` | The person unticked it. |
| `failed` | Tried and refused; carries `error_code` and `message` (the same codes the step's own route answers: `host_offline`, `unsupported_agent`, `conflict`, `not_found`, ...). |
| `needs_root` | `host_policy` only: the host's root has not set `console_policy = true`, so the console cannot change the policy. The step carries the `runner.toml` snippet, as `host_policy_snippet` returns it. Nothing was done. |

Request state: `pending`, `approved`, `declined`; `expired` is computed from `expires_at` for a pending row, as for the other requests.

- Approve runs the ticked steps in order. A step that fails stops the run: the steps after it stay `proposed`, the request stays `pending`, and the person can tap Approve again (for example once the host is back online) until it expires. Steps already `done` are not run twice.
- The request becomes `approved` when no step is `proposed` or `failed` any more.
- A `host_policy` step is `done` when the host accepts the change (`POST …/policy` answered ok). Whether the host kept it shows on the host's Policy tab and in `check_readiness`, as for a change made on that tab.

## API (v1.76)

| Method | Path | Session | Who | Body | Payload |
|---|---|---|---|---|---|
| POST | `/v1/orgs/{id}/setup-requests` | console or delegated (`delegatedHandler`) | owner or admin of the org | the fields above | `{"request_id","url","expires_at","steps"}`, 201 |
| GET | `/v1/setup-requests/{request_id}` | console or delegated (`delegatedAllow`) | the person who made it | — | `SetupRequest` |
| GET | `/v1/setup-requests/{request_id}/page` | console only (`delegatedDenyRead`) | the person who made it, still owner or admin of the org | — | `SetupRequestPage` |
| POST | `/v1/setup-requests/{request_id}/approve` | console only (`delegatedDeny`) | same | `{"steps": ["host_access", ...]}` | `SetupRequest` |
| POST | `/v1/setup-requests/{request_id}/decline` | console only (`delegatedDeny`) | same | — | `null` |

`SetupRequest` = `{"state","org_id","project_id","project_name","host_id","reason","created_at","expires_at","done_at","steps":[{"step","state","error_code","message","detail"}]}`. `project_id` is null until `create_project` is done. `detail` repeats what the step asked for (level, patterns, domain pattern) and, for `needs_root`, the snippet. It never holds a secret; none of these steps has one.

`SetupRequestPage` is `SetupRequest` plus, per step, the state right now: the host's name and status, the current access level, the current policy with the lines this step would add, the domain's name and current rows, and whether the step can run now (`can_run`, with the reason when not).

Rules:

- **Create** checks the caller (org owner or admin; anyone else gets `forbidden`), the shapes, that the host and domain belong to this org and the project (when given by id) too. Steps already true are returned as `already`; when every step is `already`, nothing is stored and the answer is 200 with `"request_id": null`. Needs `BOT_API_CONSOLE_ORIGIN`, else `unavailable` (a link could not be built).
- **One open request per subject.** Asking again for the same org, project (id or slug) and host replaces the caller's earlier pending request, whose link stops working (the `connect_registry` rule). At most 20 open setup requests per user (`store.MaxOpenRequests`).
- **Request id**: a 43-character token, stored as its SHA-256 (`secret.NewToken`), as for the other requests. An unknown id, someone else's request, or a requester who is no longer owner or admin of the org all get `not_found`.
- **Approve** re-checks everything against the state at that moment, as the approver: it calls the same internal code as `POST /v1/orgs/{id}/projects`, `PUT /v1/hosts/{id}/access/{project_id}`, `PUT /v1/orgs/{id}/domains/{domain_id}/assignments` and `POST /v1/orgs/{id}/hosts/{host_id}/policy`, with their authorization, validation and refusals. The policy step reads the host's current policy, adds the proposed lines to it and applies with the current `base_hash`; the domain step reads the current rows and adds one. Nothing proposed is trusted because it was stored.
- **CSRF**: approve and decline are ordinary console `/v1` writes under the v1.65 rule. Opening the link only reads.
- **Audit**: `setup.request.create` (org, request ref, steps, `via` console or delegated), `setup.request.approve` (steps run and their results), `setup.request.decline`. Each step also writes its usual row (`project.create`, `host.access.grant` or `.update`, `domain.assign`, `host.policy.apply`) with `"via":"setup_request"` and the request ref, so the org's audit list reads the same whichever way the change was made.
- **`GET /v1/me/requests`** (the console's Requests page) also lists the caller's pending setup requests, kind `setup`.
- **Expiry**: 24 hours after creation (D2). Rows are removed 7 days after they expire or end (`store.RequestKeep`).

## Database (migration 0046)

`app.setup_requests`: `id_hash bytea primary key` (32 bytes), `user_id uuid` (cascade), `org_id uuid` (cascade), `project_id uuid null` (set null on delete), `project_name text`, `project_slug text`, `host_id uuid null` (cascade), `reason text` (at most 200), `state text` (`pending`, `approved`, `declined`), `steps jsonb` (the proposal and each step's result), `created_at`, `expires_at`, `done_at` (set exactly when the row leaves `pending`). Indexes: the per-user open count `(user_id, expires_at) where state = 'pending'`, and the cleanup `(expires_at)`.

Explicit `deploybot_api` grants (SELECT, INSERT, UPDATE, DELETE), a `TestSetupRequestsAsAPIRole` test that runs the store code as that role, memstore parity, and a down file that drops the table. No older table changes.

## Console

New page `/setup/[id]` beside `/connect/[id]`, built for a phone first (one column, 44 px controls, the Approve button in reach of the thumb):

- A heading "Set up Tutored Ops on bot-ops-vm", the org, and, when there is one, the agent's note under the label "Note from the agent" as plain text.
- One row per step with a checkbox (ticked), a plain sentence and the exact values: the project name and the slug it will get; the access level; every policy line that will be added, each image pattern in full in a monospace line, with a warning line when a pattern has a wildcard or names no owner (`ghcr.io/*`); the domain name.
- A step that cannot run now says why in one line and is unticked and disabled: host offline, agent too old, policy changing right now. A `needs_root` step shows the snippet with a copy button and "The host's root adds these lines once", as the Policy tab does today.
- **Approve** and **Decline**. After Approve the rows show their result in place; a failed step shows its message and Approve stays for another try. When everything is done: "Done." with links to the project and the host.
- Expired, declined or unknown links show one plain sentence: ask the agent for a new link.
- The Requests page lists pending setup requests.

No new shared component is expected: the page uses the existing card, checkbox row, alert and button primitives (the product-kit ones stay frozen).

## MCP

Two tools, following `deploybot-mcp-tool`:

- **`propose_setup`** `{org_id, project_id | project_name, host_id?, access?, images?, allow_project?, edge?, domain_id?, domain_pattern?, reason?}` → `POST /v1/orgs/{id}/setup-requests`. Result: the link alone on the first line (the `connect_registry` rule), then `request_id`, `expires_at` and the steps with their states. The description says: it changes nothing; the person approves in the console; needs org owner or admin; show the link; check with `get_setup_request`; the note is shown to the person as plain text.
- **`get_setup_request`** `{request_id}` → `GET /v1/setup-requests/{request_id}`. Result: state, `project_id` once created, each step's state and message, and the snippet for `needs_root`. Reads stored data; contacts no host.

Also:

- `check_readiness` and `host_policy_snippet` keep their `console_url` fixes and add one sentence: several missing setup steps can go into one `propose_setup`.
- The MCP server instructions gain: "To set up a new project on a host (create it, host access, host policy, domain), call propose_setup once and post its link."
- The rule in `AGENTS.md` and the `deploybot-mcp-tool` skill ("do not add an MCP tool for org, membership, join-token or host-access writes") gains the exception in words: a tool may *propose* these through a setup request; it still never performs them, and the API still refuses delegated sessions on the routes that do.
- `mcp/docs/design.md` rows, `CHANGELOG.md`: "Agents can propose a new project's setup (the project, host access, host policy and a domain) in one link; you review it and tap Approve."

## Security

| Threat | Answer |
|---|---|
| A prompt-injected agent proposes something harmful | It can only propose. Every value is shown in full on the page before anything happens; steps are add-only, for one project and one host; image patterns are checked by the same rule as the Policy tab and wide ones carry a warning; the person can untick any step. |
| The proposal is changed or goes stale between asking and approving | The stored proposal cannot be edited. The page and Approve both read the live state; the policy step applies on the current `base_hash` and the host refuses a change based on an older file. |
| Someone else uses the link | Only the requester's signed-in console session can open it, and only while they are still owner or admin of the org; everyone else gets `not_found`. The id is 256 bits and stored hashed. |
| A link that approves by itself, or CSRF | The GET only reads. Approve is a POST under the v1.65 console CSRF rule and is refused to delegated sessions, so an agent cannot approve its own request. |
| The server widening a host on its own | Unchanged: the policy step works only on hosts whose root set `console_policy = true`; other hosts get the snippet (`needs_root`). The helper's checks in bot-agent are untouched. |
| The note misleads the person | It is plain text, 200 characters, no links rendered, under "Note from the agent"; the sentences that describe the steps are written by the console from the stored values, never by the agent. |
| Flooding | 20 open requests per user; one per subject; expiry and the 7-day cleanup. |

## Contract diff

- **Before:** these four steps exist only as console routes, refused to delegated sessions; MCP offers deep links for three of them and nothing for creating a project.
- **After (v1.76):** the five routes above, `SetupRequest`, `SetupRequestPage`, audit actions `setup.request.create`, `.approve`, `.decline`, the `via: setup_request` detail on the four step rows, kind `setup` in `GET /v1/me/requests`. MCP tools `propose_setup` and `get_setup_request`.
- **Unchanged:** every existing route, its delegated policy and its answers; the existing deep links; agent-protocol; `runner.toml`.

## Rollout and rollback

One server release with migration 0046 (migrate, then API; the console ships in the API). No agent release and no order to keep. Rollback: roll the API back, then the down migration; only pending requests are lost, and everything an approved request did stays, since each step is an ordinary change.

## Tests

- API: route entries in `delegated_routes_test.go` (create and read allowed to delegated; page, approve and decline refused); authz (not an org admin, another org's host, project or domain, someone else's request, requester demoted before approving); shapes (bad pattern, too many images, no step left, reserved or taken slug); steps already true become `already`; replacing an earlier request; approve runs in order, stops at a failure, can be retried, never repeats a done step; unticked steps are `skipped`; policy step: offline, not managed (`needs_root`), `conflict` on a changed file, add-only merge; domain step keeps other rows; audit rows for the request and for each step; expiry; CSRF on approve.
- Store: both stores (parity), `TestSetupRequestsAsAPIRole`, migration up, down, up.
- MCP: args validation, the API path called, the link first, result shape, description checks.
- Console: the page's states at phone width (pending, a step that cannot run, `needs_root`, failed and retry, done, expired), `pnpm check`, `pnpm test`, and the phone measuring script.

## Decisions for Joe

- **D1. One page or one link per step?** Decided 2026-12-13: **one page, one Approve** (decision card).
- **D2. How long is the link valid?** Decided 2026-12-13: **24 hours** (decision card). It holds no secret, only the requester can open it, and Approve re-checks the live state. A constant of its own (`store.SetupRequestTTL`); the other requests keep 15 minutes.
- **D3. Who may approve?** Decided 2026-12-13: **only the person whose agent asked**, who must be an owner or admin of the org (decision card; the `connect_registry` rule). Letting any owner or admin approve, with a bell notice, can be added later.
- **D4. Can the page change the values?** Recommended: **no, only untick a step**. If a value is wrong, decline and tell the agent; an edit box would bring back the typing this removes, and the Policy and Access pages are still there.
- **D5. A new domain?** Recommended: **out of scope**. The request can assign a name on a domain the org has already verified; adding and verifying a domain needs DNS records and stays on the Domains page.
- **D6. Turning the edge on for the host (`PUT /v1/hosts/{id}/edge`)?** Recommended: **not in this rev**. The request can allow the edge in the host's policy (`policy.edge`); starting the edge is a once-per-host step with its own page. It can become a fifth step later if it keeps coming up.
- **D7. Hosts without `console_policy = true`.** Recommended: the request still works for the other steps and shows the snippet for the policy step (`needs_root`); no change to the root opt-in.
