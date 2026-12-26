# Agents ask to remove dead hosts; the person approves on one page (api-v1 v1.101, migration 0062)

Rev 2, 2026-12-26. **Approved by Joe on 2026-12-26** (decision card: "Approve as written", so D1 to D5 as recommended). Rev 2 answers the security read of rev 1 and changes no decision: "connected" stays true for two minutes after an API restart, `expires_at` joins the column grants, and the locking is written down. Defect Drainer `DEF-20261226-mcp-let-agents-ask-to-remove-dead-hosts-lp43` (requirement). Tier 3: new api-v1 routes, a migration, two MCP tools and a new user-visible flow. bot-control-plane only; bot-agent and the agent protocol do not change.

Direction from Joe, 2026-12-26, after the coordinator said it could not remove seven dead test hosts: the limit itself is right, "it's about deletion, about rights. So you give me a link [to an approve] screen, then I can just click on a button instead of I do the housekeeping myself."

## Problem

After the Linux install tests of 2026-12-26, seven hosts whose machines no longer exist were left in the organization (`deploybot-alma`, `-alma-2`, `-alma-3`, `deploybot-suse`, `-suse-2`, `deploybot-ubuntu`, `deploybot-debian`). Taking a host off the lists is two console steps for each one: **Revoke credential** (`DELETE /v1/hosts/{id}/credential`), then **Remove** (`POST /v1/hosts/{id}/archive`, v1.40). Both are refused to MCP sessions, and no tool even links to them. So the agent, which knew exactly which hosts were dead, could only describe fourteen clicks to Joe.

The refusal is right: removing a host cannot be undone from the console, and an agent may be wrong or misled about which host is dead. What is missing is the hand-over.

## Goal

The agent makes **one removal request** that names the hosts. The API answers with one link. Joe opens it on his phone, sees each host with the facts that show it is dead, can untick any of them, and taps **Approve** once. The API then revokes and removes the ticked hosts as Joe, in his console session, with the checks and audit rows of the two existing routes. The agent reads the outcome with a second tool.

This is the setup request (`docs/spec-setup-requests.md`, v1.76) turned around. Setup requests stay add-only; that promise is why removals get their own request, page and table.

The privileged-steps rule does not change: no MCP tool and no delegated session revokes or removes a host. The agent only writes down a proposal.

## The flow

```
agent (MCP)                        API                                  Joe's phone (console)
-----------                        ---                                  ---------------------
request_removal{org, hosts,
  reason} ───────────────────────▶ checks the caller and each host,
                                   stores the request (id hashed)
  ◀── request_id, url, expires_at, items
posts the link in chat
                                                                        opens /remove/<id>
                                   GET …/page: each host as it   ◀───── page lists the hosts:
                                   is right now                          "deploybot-alma · offline · last seen 3 hours ago"
                                                                         …
                                   POST …/approve {items} ◀──────────── Approve (one tap)
                                   revokes and removes each ticked
                                   host, as Joe; records each result
get_removal_request ──▶
  ◀── state, each host's result
```

## Removal request

A request belongs to one organization and the person whose session made it.

| Field | Rule |
|---|---|
| `items` | 1 to 20 items, each `{"kind": "host", "id"}`. `host` is the only kind in v1.101 (D5). No host twice. |
| `reason` | Optional note from the agent, plain text, at most 200 characters, no line breaks (the v1.31 rule). |

A host can be proposed only when all of these hold. The same checks run again at Approve:

1. It belongs to this organization and is not already removed (`archived_at` is null).
2. **No agent is connected for it now** (status `offline`, `asleep` or `revoked`), D1. An online host is refused: `conflict`, "<host> is online; remove it on its own page". The API knows connections only in its own memory, so right after it restarts every host reads as not connected until its agent dials in again. To keep that gap closed, a host that is not revoked also counts as connected while less than 2 minutes have passed since the later of its `last_seen_at` and the API's start: `conflict`, "<host> was connected a moment ago; try again in two minutes". This is not a minimum time offline (D1); it only makes "connected right now" true after a restart.
3. **No database with backups lives on it** (`app.project_databases.host_id`). Such a host is refused: `conflict`, "<host> has database backups; remove it on its own page". Revoking it would stop those backups, and that deserves the person's own look, not a tick in a list.

Refusing the whole request on one bad host, with the host named, keeps the agent's picture honest: it asks again without that host.

What Approve does for one ticked host, in one step: revoke its credential if it is not revoked yet, then set `archived_at`. It calls the same internal code as the two routes, as the approver, with their authorization (`CapHostAdmin`). Nothing is sent to the machine and nothing on it changes.

Item states:

| State | Meaning |
|---|---|
| `proposed` | Waiting for the person. |
| `already` | Already removed when the request was approved; nothing was done. |
| `done` | Revoked and removed by this approval. |
| `skipped` | The person unticked it. |
| `refused` | Not removed; carries `error_code` and `message`: the host came back online, gained a database, or is gone with its organization. |

Request state: `pending`, `approved`, `declined`; `expired` is computed from `expires_at`. One Approve ends the request: every item gets a final state and the request becomes `approved`, even when some items were refused. There is no second try on the same link, because a refusal here means the host is not dead after all; the agent can ask again.

Hosts are handled one by one, each in its own transaction: the host row is locked `FOR UPDATE`, then the database check, the revoke and `archived_at` happen in that transaction, so a database whose insert came first is seen. (One whose insert waits for this lock is still added to the removed host, as with the host page's own Revoke.) One refused host does not hold back the others. Approve and Decline hold one in-process run guard per request, as setup requests do, so two taps cannot run together.

## API (v1.101)

| Method | Path | Session | Who | Body | Payload |
|---|---|---|---|---|---|
| POST | `/v1/orgs/{id}/removal-requests` | console or delegated (`delegatedHandler`) | owner or admin of the org | the fields above | `{"request_id","url","expires_at","items"}`, 201 |
| GET | `/v1/removal-requests/{request_id}` | console or delegated (`delegatedAllow`) | the person who made it | — | `RemovalRequest` |
| GET | `/v1/removal-requests/{request_id}/page` | console only (`delegatedDenyRead`) | the person who made it, still owner or admin of the org | — | `RemovalRequestPage` |
| POST | `/v1/removal-requests/{request_id}/approve` | console only (`delegatedDeny`) | same | `{"items": ["<host id>", ...]}` | `RemovalRequest` |
| POST | `/v1/removal-requests/{request_id}/decline` | console only (`delegatedDeny`) | same | — | `null` |

`RemovalRequest` = `{"state","org_id","reason","created_at","expires_at","done_at","items":[{"kind","id","name","state","error_code","message"}]}`. `name` is the host's name when the request was made.

`RemovalRequestPage` is `RemovalRequest` plus, per host, what is true right now: `status`, `last_seen_at`, `enrolled_at`, `agent_version`, `always_on`, `projects` (name and access level of each project with access), `services` (the names of catalog entries the host last reported as deployed, at most 20, and the total), and `can_run` with the reason when not.

Rules:

- **Create** checks the caller (org owner or admin, else `forbidden`), the shapes and the three host rules. Hosts already removed are returned as `already`; when every host is `already`, nothing is stored and the answer is 200 with `"request_id": null`. Needs `BOT_API_CONSOLE_ORIGIN`, else `unavailable`.
- **One open request per organization and user.** Asking again replaces the caller's earlier pending request for that organization, whose link stops working. At most 20 open removal requests per user (`store.MaxOpenRequests`).
- **Request id:** a 43-character token stored as its SHA-256 (`secret.NewToken`). An unknown id, someone else's request, or a requester who is no longer owner or admin all get `not_found`.
- **Approve** takes the ticked host ids, which must all be items of the request (else `bad_request`), and re-checks each host against the state at that moment. Items not named are `skipped`. Nothing is trusted because it was stored.
- **No passkey** (D2). The two routes ask for none today, and rules 2 and 3 keep live hosts and hosts with backups off the page.
- **CSRF:** approve and decline are ordinary console `/v1` writes under the v1.65 rule. Opening the link only reads.
- **Audit:** `removal.request.create` (org, request ref, host names, `via` console or delegated), `removal.request.approve` (each host and its result), `removal.request.decline`. Each removed host also writes its usual rows, `host.revoke` and `host.archive`, with `"via":"removal_request"` and the request ref.
- **`GET /v1/me/requests`** lists the caller's pending removal requests, kind `removal`.
- **Expiry:** 24 hours after creation (D4), as for setup requests. Rows are removed 7 days after they expire or end (`store.RequestKeep`).

The check that a host is offline and the revoke are not one atomic step with the agent's connection. An agent that connects in that instant is disconnected by the revoke, exactly as with the Revoke button today.

## Database (migration 0062)

`app.removal_requests`: `id_hash bytea primary key` (32 bytes), `user_id uuid` (cascade), `org_id uuid` (cascade), `reason text` (at most 200), `state text` (`pending`, `approved`, `declined`), `items jsonb` (kind, id, name and each result), `created_at`, `expires_at`, `done_at` (set exactly when the row leaves `pending`). Indexes: the per-user open count `(user_id, expires_at) where state = 'pending'`, and the cleanup `(expires_at)`.

Explicit `deploybot_api` grants (SELECT, INSERT, DELETE, and UPDATE on `state`, `items`, `done_at` and `expires_at` only; replacing an earlier pending request sets its `expires_at`, as in 0046), a `TestRemovalRequestsAsAPIRole` test that runs the store code as that role, memstore parity, the integration truncate list and the 0015 rollback helper, and a down file that drops the table. No older table changes.

## Console

New page `/remove/[id]`, a stand-alone approve page like `/setup/[id]` and `/copy/[id]` (`docs/spec-approve-pages.md`), built for a phone first.

- The kit's three lines (`ApprovalWho`): *Approving for* **{organization}**; *Who it affects* "Every project that uses these hosts."; *You approve as* {role}, with "Signed in as" and the email.
- A heading "Remove 7 hosts from {organization}".
- One row per host with a checkbox: the name, the status and "last seen 3 hours ago" with the date, the agent version, then one line "Used by: demo-s01 (deploy), …" or "No project uses it", and, when the host last reported deployments, "Last reported: api, web and 3 more".
- **A sleeping host starts unticked** (`always_on` false, such as a CI runner that is switched off to save cost), with the line "This host is set to sleep, so being offline is normal for it." The person can tick it.
- A host that cannot be removed now is unticked and disabled and says why in one line: "Online again", "Has database backups", "Already removed".
- When there is one, the agent's note under "Note from the agent", as plain text.
- One paragraph above the buttons, which answers what happens to containers: "Deploybot forgets these hosts: their agents can no longer connect, and they leave every list. Nothing on the machines changes. If a machine still runs, its containers keep running until you stop them there, and it has to be enrolled again to come back. History and audit records stay. This cannot be undone here."
- **Remove {n} hosts** (the destructive button style) and **Decline**. The button's number follows the ticks and it is disabled at zero. After Approve the rows show their result in place: "Removed", "Not removed: online again".
- Expired, declined, used or unknown links show one plain sentence: ask the agent for a new link.
- The Requests page lists pending removal requests.
- Text in English, Simplified and Traditional Chinese in the same pull request (`t()`, `console/docs/i18n-terms.md`).

Product Kit parts used, all already adopted and frozen here: `approval` (`ApprovalWho`), `card`, `checkbox`, `button`, `notice`, and on the server `token`. No new shared component and no kit change is expected, so no Product Kit item is filed.

## MCP

Two tools, following `deploybot-mcp-tool`:

- **`request_removal`** `{org_id, host_ids, reason?}` → `POST /v1/orgs/{id}/removal-requests`. Result: the link alone on the first line (the `connect_registry` rule), then `request_id`, `expires_at` and the items with their states. The description says: it changes nothing; the person approves in the console; needs org owner or admin; only hosts that are offline and hold no database backups; show the link; check with `get_removal_request`; the note is shown to the person as plain text.
- **`get_removal_request`** `{request_id}` → `GET /v1/removal-requests/{request_id}`. Result: the state and each host's state and message. Reads stored data; contacts no host.

Also:

- `list_hosts` adds one sentence to its description: hosts that are gone for good can be proposed for removal with `request_removal`.
- The MCP server instructions are at their 1500-rune cap; the existing sentence on links gains "request_removal for dead hosts" only if it fits, else the tool descriptions carry it.
- The rule in `AGENTS.md` and the `deploybot-mcp-tool` skill gains the exception in words: a tool may *ask* to remove hosts through a removal request; it never revokes or removes one.
- `mcp/docs/design.md` rows, `docs/contract-status.md`, both design docs, and `CHANGELOG.md`: "An agent can ask to remove hosts that are gone for good: you get one link that lists them, and remove them with one tap. MCP: `request_removal`."

## Do other deletions fit the same page?

Every delete the API refuses to MCP sessions today, and where it should go. The request stores `items` with a `kind`, so each "later" row is one new kind: a line on the page, a check and a call to the existing route's code, with no new table or tool.

| Deletion | Fits this page? |
|---|---|
| Revoke and remove a host | **Yes: this spec.** |
| Remove a project's access to a host | Later kind. Low risk, and a setup request can grant it again. |
| Revoke a join token or an invite link | Later kind. Low risk. |
| Delete old image versions | Later kind. The delete at GitHub cannot be undone, so each version is listed. |
| Delete one secret key from an env set | Later kind. The value is lost for good; names only on the page. |
| Delete a domain | Later kind, with the routes it removes listed (the v1.35 plan). |
| Remove a member from a project or an organization | Later kind, if it comes up. It takes away a person's rights, so the page names the person and what they lose. |
| Delete a project or an organization | Not on this page. They ask for a typed name and a passkey (v1.96); a link that opens that dialog is the right hand-over. |
| Remove a database from backups, or the backup storage | Not here. They belong with the database requests (v1.91) and their passkey check. |
| Passkeys, sessions, connected apps | Never. They guard the account itself. |

Catalog entries, env sets, registry logins and files are not in the table: an agent already deletes those itself, after a confirm.

## Security

| Threat | Answer |
|---|---|
| A misled agent proposes a live host | It can only propose. An online host and a host with database backups cannot be proposed or approved; a sleeping host starts unticked; the page shows status, last seen, the projects that use it and what it last ran, so a wrong host stands out. |
| The state changes between asking and approving | Approve re-checks every host. A host that came back is refused and the rest go on. |
| Someone else uses the link | Only the requester's signed-in console session can open it, while they are still owner or admin; everyone else gets `not_found`. The id is 256 bits and stored hashed. |
| A link that removes by itself, or CSRF | The GET only reads. Approve is a POST under the console CSRF rule and is refused to delegated sessions, so an agent cannot approve its own request. |
| A stolen console session | Gains nothing new: it can already revoke and remove any host directly, without a passkey. |
| The note misleads the person | Plain text, 200 characters, no links rendered, under "Note from the agent"; every other sentence is written by the console from stored and live values. |
| Flooding | 20 hosts per request, one open request per organization and user, 20 per user, expiry and the 7-day cleanup. |

## Contract diff

- **Before:** revoking and removing a host exist only as console routes, refused to delegated sessions; MCP offers nothing.
- **After (v1.101):** the five routes above, `RemovalRequest`, `RemovalRequestPage`, audit actions `removal.request.create`, `.approve`, `.decline`, the `via: removal_request` detail on `host.revoke` and `host.archive`, kind `removal` in `GET /v1/me/requests`. MCP tools `request_removal` and `get_removal_request`.
- **Unchanged:** `DELETE /v1/hosts/{id}/credential`, `POST /v1/hosts/{id}/archive`, their delegated policy and answers; setup requests; agent-protocol; `runner.toml`.

## Alternatives not chosen

- **A removal step in setup requests.** One table less, but it breaks the add-only promise that makes a setup link safe to approve quickly.
- **Let the agent remove offline hosts itself after a confirm**, as it deletes catalog entries. The agent's own belief that a host is dead is the thing to check, and a host cannot be brought back.
- **Links to each host's Revoke dialog.** Still fourteen taps for seven hosts.

## Rollout and rollback

One server release with migration 0062 (migrate, then API; the console ships in the API). No agent release and no order to keep. Rollback: roll the API back, then the down migration; only pending requests are lost, and hosts already removed stay removed.

Build: two pull requests into `dev`, in default-model threads: the API, store, migration and MCP tools, then the page.

## Tests

- API: route entries in `delegated_routes_test.go` (create and read allowed to delegated; page, approve and decline refused); authz (not an org admin, another org's host, someone else's request, requester demoted before approving); shapes (no host, 21 hosts, a host twice, an unknown kind); an online host, a host seen less than 2 minutes ago, any unrevoked host in the 2 minutes after the API starts, and a host with a database are refused by name; already removed hosts become `already`; replacing an earlier request; Approve removes the ticked hosts, skips the others, refuses one that came back online and still removes the rest; a revoked host is only removed; a second Approve changes nothing; audit rows for the request and for each host; expiry; CSRF on approve.
- Store: both stores (parity), `TestRemovalRequestsAsAPIRole`, migration up, down, up.
- MCP: args validation, the API path called, the link first, result shape, description checks.
- Console: the page's states at phone width (pending, a sleeping host, a host that cannot be removed, the results, expired), in the three languages, `pnpm check`, `pnpm test`, and the phone measuring script.
- Gates: the ones the path map selects (`go`, `db`, `console`).

## Decisions for Joe

- **D1. Which hosts can an agent propose?** Recommended: **only hosts with no agent connected right now**, checked again at Approve, with no minimum time offline. The seven test hosts had been offline for minutes to hours, so a "24 hours offline" rule would not have helped. The page shows when each was last seen, and a sleeping host starts unticked. An online host is removed on its own page.
- **D2. Does Approve ask for a passkey?** Recommended: **no**. Revoking and removing a host on its own page asks for none, and this page only takes hosts that are offline and hold no database backups, so it is never the easier way to do harm. One tap is what was asked for. If revoking a host ever gets a passkey check, this page gets it too.
- **D3. How many hosts in one request?** Recommended: **20**, all in one organization.
- **D4. Who approves, and for how long?** Recommended: **only the person whose agent asked**, an owner or admin of the organization, **for 24 hours**: the setup request rules (v1.76 D2 and D3).
- **D5. Which deletions in the first version?** Recommended: **hosts only**. The request is built so that the "later" rows of the table above are each a small addition; they are added when one comes up in real use.
