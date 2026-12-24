# Copy named secrets from one project to another with one approval (api-v1 v1.90, migration 0054)

Rev 2, 2026-12-24 (rev 1 the same day; rev 2 answers the security review on PR 228, findings 1 to 9, all corrections that keep D1 to D6). **Approved by Joe on 2026-12-24** (decision card in the project thread: "Approve as written", so D1 to D6 as recommended). Defect Drainer `DEF-20261224-reusing-a-secret-from-another-project-ne-bg3w` (requirement, P2; related `l81v`, `6rqh`). Tier 3: new api-v1 routes, a migration, two MCP tools, a new console page and a new way for a secret value to move. bot-control-plane only; bot-agent and the agent protocol do not change.

Direction: the Skill Forge project reports Joe's words of 2026-12-24 22:24Z on the two ways the item offers: "Yes, that's a better solution. Just one approve link. For that process. I don't like to copy paste around." That is the other project's record of a voice call; this repository has no message from Joe about it. It chooses the direction (one approval link that copies), not the details, so this spec asked for his approval of them (section "Decisions for Joe"), which he gave on the card.

## Problem

While moving SKF Cloud on 2026-12-24, Joe chose to reuse Defect Drainer's backup storage key for Skill Forge. The agent could give him two links to paste a value into (`request_env_value`), and nothing for the other half. He had to open the console, find the Defect Drainer project, its env set `dd-secrets`, tap Show value on two keys with a passkey check each, copy each value, and paste it into a link that had meanwhile run out twice (a paste link lasts 15 minutes).

What exists today:

| Need | Today |
|---|---|
| Put a new value into a project | `request_env_value` gives a one-time link to `/fill/<id>` (v1.28, v1.78). The person types, pastes or generates. |
| Read a saved value | The console's Show value, for a project owner or admin after a passkey check (v1.81). Agents never read values. |
| A link to that button | `list_env_sets` gives each secret key with a value a `reveal_url` (v1.81 item 7). In production it is empty until the MCP's console origin is set on us1 (DD `l81v`, an Ops step that is written and waiting). So the item's first wish needs no new design, only that step. |
| Move a value between projects | Nothing. Show, copy, paste: the value crosses the person's screen and clipboard, twice per key. |

## Goal

The agent names the keys, where they are and where they should go. The API answers with **one link**. Joe opens it on his phone, sees which keys go from which project to which, confirms with his passkey and taps **Approve**. The server then copies the values inside itself. No value is shown, typed, pasted, or sent to any browser or agent.

This is the shape of `request_env_value` and `propose_setup`: the agent writes down a proposal and nothing happens until the person's own console session approves it.

## The flow

```
agent (MCP)                          API                                  Joe's phone (console)
-----------                          ---                                  ---------------------
request_env_copy{from project+set,
  to project+set, keys} ───────────▶ checks the caller on both projects
                                     and the key names, stores the
                                     request (names only, id hashed)
  ◀── request_id, url, expires_at
posts the link in chat
                                                                          opens /copy/<id>
                                     GET …/page: each key against  ◀───── "Copy 2 secrets from Defect Drainer
                                     the state right now                   (dd-secrets) to Skill Forge (skf-secrets)"
                                                                           ☑ BACKUP_S3_KEY_ID
                                                                           ☑ BACKUP_S3_SECRET
                                     POST …/approve {keys}        ◀─────── passkey check, then Approve
                                     opens each source value, seals it
                                     for the target, writes the target
                                     keys in one transaction
get_env_copy_request ──▶
  ◀── state, each key's result (names only)
```

## Copy request

A request belongs to the person whose session made it. It names one source env set and one target env set in two different projects of **the same organization** (D3).

| Field | Rule |
|---|---|
| target | The project and env set in the route. The set must exist (an agent makes one with `create_env_set`). |
| `from` | `{"project_id","set"}`: a different project of the same organization, and an existing shared env set in it. The set name follows the shared set rule; a private set name (`@<entry>`) is `bad_request`. |
| `keys` | 1 to 16 rows `{"from","to"?}`. `from` is a key of the source set that has a value: not a `needs_value` placeholder and not empty. `to` is the name it gets in the target (default: the same name); env key rule; each `to` at most once. |
| `reason` | Optional note from the agent, plain text, at most 200 characters, no line breaks (the v1.28 rule). |

Rules that keep it small and safe:

- **Add-only.** A target key must be absent or a placeholder without a value (`needs_value`, secret or plain). This is the copy's own rule and is stricter than a value request, which since v1.33 item 3 may replace a saved secret. A copy never replaces a saved value, secret or plain, so approving a wrong request can add a key and can never destroy one. The rule is checked when asking, on the page, and again inside the copy transaction under the target set's lock. To refresh a copy later, remove the target key and ask for a new link.
- **Shared env sets only**, on both sides. An entry's private keys (`@<entry>`) are out of this version; a private key that needs another project's value takes it from a shared set through `secret_env`.
- **A copy is a separate value** (D4). The target gets its own row, sealed for its own project. Changing, regenerating or deleting the original later does not change the copy, and the other way round.
- **Visibility never gets weaker**: the copy is secret when the source key is secret or the target key is a secret placeholder; it is plain only when the source is plain and the target is absent or a plain placeholder. `generated` and `reveal_pending` are not copied (the copy is a typed value: it has no Regenerate button, because regenerating it alone would break the pairing with the original).
- A value is copied as its literal text. A `${KEY}` reference inside it (v1.27 item 7) is not resolved; it resolves in the target's entries as it would for a pasted value.

Request state: `pending`, `approved`, `declined`; `expired` is computed from `expires_at`. Each key row has a state: `proposed`, `copied`, `skipped` (the person unticked it).

## Who may ask and who may approve (D1, D2)

One person, the same at both ends. The request can be opened and approved only by the person whose session or agent made it, and at both moments (asking and approving) that person must hold:

| On | Right | Why |
|---|---|---|
| the **source** project | the reveal right of v1.81 (`CapSecretReveal`): a project member with role owner or admin. An organization owner or admin with no role in the project does not hold it. | Copying a value out lets the target project's owners and admins use it and show it. That is a reveal by another road, so it needs the same right. |
| the **target** project | owner or admin of the project, organization owners and admins included (`CapMembers`) | The right that already fills a value request and edits an env set. |
| themselves | a current **passkey check** on the approving console session (v1.81: 5 minutes, per session), at Approve only | The same guard as Show value, no weaker and no stronger. Without it the copy would be a way around that guard: a stolen session cookie or an unattended browser could move a secret into another project and read it there. It shares Show value's limit: in the fallback mode of v1.81 a person who has no passkey yet can add the first one with only a console session. |

Nobody else can approve, not even another owner of both projects: they ask their own agent for their own link (the `connect_registry` and setup request rule).

## API (v1.90)

| Method | Path | Session | Who | Body | Payload |
|---|---|---|---|---|---|
| POST | `/v1/projects/{id}/env-sets/{set}/copy-requests` | console or delegated (`delegatedHandler`) | the table above, without the passkey | `{"from","keys","reason"?}` | `201 {"request_id","url","expires_at"}` |
| GET | `/v1/copy-requests/{request_id}` | console or delegated (`delegatedAllow`) | the person who made it | — | `CopyRequest` |
| GET | `/v1/copy-requests/{request_id}/page` | console only (`delegatedDenyRead`) | the person who made it, still holding both rights | — | `CopyRequestPage` |
| POST | `/v1/copy-requests/{request_id}/approve` | console only (`delegatedDeny`) | same, plus the passkey check | `{"keys":["<to name>", ...]}` | `CopyRequest` |
| POST | `/v1/copy-requests/{request_id}/decline` | console only (`delegatedDeny`) | same (no passkey) | — | `{"state":"declined"}` |

`CopyRequest` = `{"request_id","state","from":{"project_id","set"},"to":{"project_id","set"},"keys":[{"from","to","state"}],"created_at","expires_at","done_at"}`. It never carries a value, a preview, a length, a hash of a value, or the reason after creation.

`CopyRequestPage` is `CopyRequest` plus both project names, the organization name, `reason`, the target set's `used_by` (entry names), and per key `is_secret`, `can_copy` and, when false, `why` (`source_missing`: the source key is gone or has no value now; `target_has_value`). No value and no preview on either side.

Rules:

1. **Create, checks in order:** the target set exists and the caller reaches the target project (`not_found`), holds `CapMembers` there (`forbidden`); the source project is reachable (`not_found`), is not the target (`bad_request` `choose another project to copy from`), is in the same organization (`bad_request` `both projects must be in the same organization`), and the caller holds the reveal right there (`forbidden` `you must be an owner or admin member of <project> to copy its secrets`); the source set exists (`not_found`); the `keys` shape; every `from` exists with a value (`bad_request` naming the keys); every `to` is absent or a placeholder (`conflict` `KEY already has a value; edit it in the console`); `reason`; the open limit. It writes no env value. Needs the secrets key and `BOT_API_CONSOLE_ORIGIN`, else `unavailable`.
2. **One open request per pair of sets.** Asking again for the same source set and target set replaces the caller's earlier pending request, whose link stops working. At most 20 open copy requests per user (`store.MaxOpenRequests`).
3. **Request id:** a 43-character token stored as its SHA-256 (`secret.NewToken`). The console-only routes (page, approve, decline) also take the request's handle (`h-<hash>`, v1.33 item 8) for the requester, as the other request types do, so the Requests page can link to it; the delegated read takes the id only. An unknown id, someone else's request, or a requester who lost either right all get `not_found`. `url` is `<console origin>/copy/<request_id>`; it carries no user data and is not pre-authenticated.
4. **Valid for 24 hours** (D5), then `expired`. Rows are removed 7 days after they expire or end (`store.RequestKeep`). Deleting either env set removes the request (cascade). Deleting a project is a soft delete (`deleted_at`) and removes nothing: the read, the page, approve and decline answer `not_found` when either project is deleted, and the copy transaction checks it again.
5. **Approve** re-checks everything of item 1 against the state at that moment, as the approver, and then the passkey check: none current → `403 step_up_required` `confirm with your passkey to copy these values` (the console runs the check and sends Approve again). `keys` lists the ticked target names; it must be a non-empty subset of the request's `to` names (`bad_request`). Then, in **one transaction**: lock the two env set rows in one fixed order (by project id, then set name, so two requests in opposite directions cannot deadlock), then the request row (sets before the request, the order a set delete takes); read, inside the transaction, that neither project is deleted and that both are still in one organization; for each ticked key read the source row, open it with the source's associated data, seal it with a fresh nonce under the target's associated data and the current key version, and write the target key with a statement of the copy's own: an insert for an absent key, or an update that matches only a `needs_value` row (clearing `needs_value`). It never uses the upsert a filled value request uses, which replaces. If any ticked key cannot be copied (source gone or without a value, target got a value meanwhile) nothing is written, the answer is `conflict` naming those keys, and the request stays `pending`. On success the request becomes `approved` with `done_at`; ticked keys are `copied`, the others `skipped`. An approved request cannot run again.
6. **Limits:** each copied key counts as one reveal in v1.81's budget (30 per person per 10 minutes); the keys of one approve are taken all or none, before the transaction: when fewer units are left than keys ticked, the answer is `429 rate_limited` with `Retry-After`, no unit is used, nothing is copied, and `env_set.copy_refused` is written with reason `rate`.
7. **CSRF:** approve and decline are ordinary console `/v1` writes under the v1.65 rule. Opening the link only reads.
8. **Effect on deploys:** the same as adding the keys by hand. Nothing redeploys; an entry that uses the target set gets the values at its next deploy, and `spec_hash` changes where a key name is new to the set (v1.8).
9. **`GET /v1/me/requests`** also lists the caller's pending copy requests, kind `copy`.
10. **Audit**, names only, never a value, a preview or the reason. `request` is the first 8 hex characters of the SHA-256 of the request id (the v1.28 rule).

| Action | Written in | Detail |
|---|---|---|
| `env_set.copy_requested` | both projects | source and target project slug and set, the key names, `via` (console or delegated), `request` |
| `env_set.key_copy_out` | source project, one row per key | `set`, `key`, target project slug, set and key, `passkey` (which passkey, as `env_set.key_reveal`), `request` |
| `env_set.key_put` (existing action) | target project, one row per key | `set`, `key`, `via: "copy_request"`, `from` (source project slug, set, key), `request` |
| `env_set.copy_declined` | both projects | `request` |
| `env_set.copy_refused` | source project | a refused approve, with `reason`: `passkey` (no current check), `role` (a lost right) or `rate` (the limit); `request` |

So the owners of the source project can read, on its Audit tab, which values left, to where, by whom and when; the owners of the target can read where each new value came from.

## How the value moves, and where it never goes

- Secret values are AES-256-GCM sealed with the server's secrets key, and the associated data is `project_id|set|key`. A stored secret is therefore bound to its place: its row cannot be copied to another project as it is, and the database alone cannot do the copy. Only the API, holding the key, can open the source value and seal it again for the target.
- The plain value exists only in the API's memory for the length of the Approve call. It is not written to a log line, an audit detail, an error message, a metric or the request row, and no answer of any route above carries it.
- The request row holds names only. There is no value column (as for value requests).
- The browser never receives the value: the page data and the Approve answer hold names and states. So nothing reaches the clipboard, the screen, browser history or a screenshot.
- MCP and delegated sessions can create and read a request and nothing more. Page data, Approve and Decline refuse them, so an agent can neither approve its own request nor learn anything but key names it could already list.

## Database (migration 0054)

`app.env_copy_requests`: `id_hash bytea primary key` (32 bytes), `user_id uuid` (cascade), `from_project_id uuid`, `from_set text`, `to_project_id uuid`, `to_set text` (both pairs foreign keys to `app.env_sets (project_id, name)`, cascade), `keys jsonb` (the rows `from`, `to`, `state`), `reason text` (at most 200), `state text` (`pending`, `approved`, `declined`), `created_at`, `expires_at`, `done_at` (set exactly when the row leaves `pending`). Checks: `from_project_id <> to_project_id`; the state and `done_at` pair. Indexes: the per-user open count `(user_id, expires_at) where state = 'pending'`, the cleanup `(expires_at)`, and one per set pair for the cascades.

No value column, and **no change to `app.env_values` or any older table**. The copy writes target rows with its own statements (rule 5), not the value request's upsert; the existing grants on `app.env_values` already cover an insert, and the update sets columns a fill already sets (the code pull request checks each column grant with the role test).

Explicit `deploybot_api` grants: SELECT, INSERT, DELETE, and UPDATE on `keys`, `state`, `done_at`, `expires_at` only. A `TestCopyRequestsAsAPIRole` test runs the store code as that role, including the copy transaction (it reads and writes `app.env_values`). Memstore parity. The down file drops the table. The table joins the integration truncate list and the rollback helper that drops tables referencing projects and env sets.

## Console

New page `/copy/[id]`, a stand-alone approve page like `/fill/[id]` and `/setup/[id]` (`docs/spec-approve-pages.md`), built for a phone first.

- The kit's three lines (`ApprovalWho`): *Approving for* **{target project}** · Project in {organization}; *Who it affects* "The services in {target project} that use env set {set}. Its owners and admins will be able to use these values and show them."; *You approve as* {role}, with "Signed in as" and the email.
- A heading "Copy {n} values from {source project} to {target project}", then one line each for the source (`project` · env set `set`) and the target.
- One row per key with a checkbox (ticked): the source name, and "saved as {to}" when the name differs. A row that cannot be copied now is unticked and disabled and says why in one line: "No longer has a value in {source project}" or "{KEY} already has a value in {target project}".
- When there is one, the agent's note under "Note from the agent", as plain text.
- One sentence above the buttons: "The values are copied inside Deploybot. They are not shown, and the copies do not change when the originals change."
- **Approve** and **Decline**. Approve first runs the passkey check when none is current (the Show value flow); a person with no passkey gets the existing "Add a passkey" link. After Approve: "Copied {n} values." with a link to the target project's env set.
- Expired, declined, used or unknown links show one plain sentence: ask the agent for a new link. The links under the card (Back to projects, Sign out and use another account) are the approve pages' own.
- The Requests page lists pending copy requests.
- Text in English, Simplified and Traditional Chinese in the same pull request (`t()`, `console/docs/i18n-terms.md`).

Product Kit parts used, all already adopted and frozen here: `approval` (`ApprovalWho`), `card`, `checkbox`, `button`, `notice`, and on the server `token` (through `api/internal/secret`) and `ratelimit`. No new shared component and no kit change is needed, so no Product Kit item is filed. The passkey check is Deploybot's own code (`api/internal/passkey`, spec-secret-reveal D11), reused as it is.

## MCP

Two tools, following `deploybot-mcp-tool`:

- **`request_env_copy`** `{project_id, set, from_project_id, from_set, keys: [{from, to?}], reason?}` → the create route. Result: the link alone on the first line (the `request_env_value` rule), then `request_id` and `expires_at`. The description says: it copies nothing and returns no value; the person approves in the console with a passkey; both projects must be in one organization and the person must be an owner or admin member of the source project; target keys must be new or placeholders; the copy does not follow later changes of the original; post the link; check with `get_env_copy_request`; prefer it to `request_env_value` plus `reveal_url` when the value already exists in another project.
- **`get_env_copy_request`** `{request_id}` → the read route. State and each key's state. Reads stored data; contacts no host.

Also: `list_env_sets` and `request_env_value` descriptions gain one sentence pointing to `request_env_copy`; the MCP server instructions gain "To reuse a secret another project already holds, call request_env_copy and post its link; never ask the person to copy and paste it." if it fits their 1500-character limit, which is full today; otherwise the two tool descriptions and the `list_env_sets` sentence carry it alone; `mcp/docs/design.md` rows; `AGENTS.md` and the `deploybot-mcp-tool` skill name the copy request beside the setup request as a proposal an agent may make; `docs/contract-status.md` gains the v1.90 sentence; `CHANGELOG.md`: "An agent can ask to copy named secrets from one of your projects to another: you open one link, confirm with your passkey and approve. The values are never shown or pasted."

## Security

| Threat | Answer |
|---|---|
| A prompt-injected agent asks to copy a secret into a project where someone else can read it | It can only ask. The page names both projects, the set and every key, and says who gains the values. Only the requester can approve, with the reveal right on the source and a passkey check. Both projects are in one organization (D3). |
| A stolen session cookie or an unattended signed-in browser | Approve needs the passkey check: the same guard as Show value, including its limit (in v1.81's fallback mode, a person with no passkey yet can add a first one from the session alone, which is audited and shown in the bell). Creating or reading a request shows key names only, which that session can already list. |
| An agent approves its own request, or CSRF | Page data, Approve and Decline refuse delegated sessions; Approve is a console POST under the CSRF rule; opening the link only reads. |
| Someone else uses the link | Only the requester's console session opens it; everyone else gets `not_found`. The id is 256 bits and stored hashed. |
| The value leaks on the way | It is never in a response, a page, a log, an audit row or the request row; it lives in API memory for one call (section above). |
| A person without the reveal right uses copy to get around it | The source right is the reveal right itself, checked when asking and again when approving. A demoted requester gets `not_found`. |
| The source's owners do not notice a value left | `env_set.key_copy_out` rows on the source project's Audit tab name the key, the target, the person and the passkey. No value can leave the organization this way. |
| The request goes stale between asking and approving | The stored request cannot be edited. The page and Approve read the live state; a key that changed is refused and nothing is written. |
| Overwriting or destroying a secret through a wrong approval | Impossible: add-only, checked again under the lock, and written by statements that cannot replace a saved value. A secret placeholder never becomes plain. |
| Guessing which keys exist in a project the caller cannot read | Create answers `not_found` or `forbidden` before it looks at any set or key of the source. |
| Flooding | 20 open requests per user, one per pair of sets, the shared reveal limit, expiry and the 7-day cleanup. |

What it does not change: a project owner or admin can already run a container that prints its env, so, as with Show value, the copy does not widen what that role can reach. It makes the move direct, audited, and free of screens and clipboards.

## Contract diff

- **Before:** a secret value enters a project only by a console edit or a filled value request, and leaves only by Show value (v1.81) or inside a deploy task. No route reads one project's value to write another's.
- **After (v1.90):** the five routes above; `CopyRequest`, `CopyRequestPage`; audit actions `env_set.copy_requested`, `env_set.key_copy_out`, `env_set.copy_declined`, `env_set.copy_refused`, and `via: "copy_request"` with `from` on `env_set.key_put`; kind `copy` in `GET /v1/me/requests`; `step_up_required` on one more route. MCP tools `request_env_copy` and `get_env_copy_request`.
- **Unchanged:** every existing env set, value request and reveal route, its delegated policy and its answers; how values are sealed; what a deploy sends to a host; agent-protocol; no route returns a value to a delegated session.

## Alternatives considered

- **Only a direct link to Show value** (the item's first way). Already exists as `reveal_url`; it still puts the value on the screen and the clipboard twice per key. Joe chose the copy.
- **A linked secret**: the target refers to the source and always gets its current value. It would follow rotations, but every deploy of the target would read another project's secret, so the source's owners would need a standing grant they can see and revoke, removal of a source key would break another project's deploys, and `spec_hash`, readiness and redaction would all need to know about it. Much larger, and a standing cross-project right is riskier than a one-time copy. Left out; can be proposed later if rotation across projects becomes a habit.
- **An organization-level shared env set** that several projects name. The same standing-grant questions, plus a new place to manage secrets. Left out.

## Rollout and rollback

One server release with migration 0054 (migrate, then API; the console ships in the API). No agent release and no order to keep. `reveal_url` and the copy link both need the MCP's console origin on us1 (DD `l81v`'s Ops step). Rollback: roll the API back, then the down migration; only pending requests are lost, and values already copied stay, since each is an ordinary key of the target set.

## Tests

- API: route entries in `delegated_routes_test.go` (create and read allowed to delegated; page, approve and decline refused). Authz: no reach on either project; viewer on the target; organization admin without a project role on the source (refused); another organization's project; the same project twice; someone else's request; requester demoted on either side before approving. Shapes: no keys, more than 16, a bad or repeated `to`, a source key without a value (a placeholder, and an empty plain value), a target key that is a saved secret and one that is a saved plain value (both refused, at create and at approve), a placeholder target (accepted), a plain source into a secret placeholder (the copy is secret), a private set name on each side (refused). Approve: without a passkey check (`step_up_required`, nothing written, `env_set.copy_refused`); with one; unticked keys `skipped`; a key that changed meanwhile refuses the whole copy and leaves the request pending; an approved request cannot run again; a deleted project on each side (read, page and approve answer `not_found`); a project moved to another organization before approving; two requests in opposite directions approved at once (no deadlock); the page, approve and decline by handle, and the delegated read refusing a handle; a rate-limited approve uses no unit and writes its refusal; expiry; the replaced request's link; the rate limit; CSRF. The copied value opens under the target's associated data and deploys with the source's text; the source row is unchanged; no response body, audit detail or captured log line of the whole flow contains the value (a marker value is searched for).
- Store: both stores (parity), `TestCopyRequestsAsAPIRole`, cascade from a deleted set and project on each side, migration up, down, up.
- MCP: args validation, the API path called, the link first, result shape, description checks, no value in any result.
- Console: the page's states at phone width in three languages (pending, a key that cannot be copied, passkey needed, no passkey yet, copied, expired, wrong account), `pnpm check`, `pnpm test`, the kit guard and the phone measuring script.

Build order once approved (an Opus thread, two pull requests): API, store, migration and MCP tools; then the console page.

## Decisions for Joe

**Decided (Joe, 2026-12-24, decision card "Approve as written"): D1 to D6 as recommended below.** D1 to D3 are the security choices.

- **D1. Who may approve?** Recommended: **only the person whose agent asked**, and only if they are an owner or admin *member* of the project the secret comes from (the same people who may tap Show value) and an owner or admin of the project it goes to.
- **D2. Passkey at Approve?** Recommended: **yes**, one Face ID or fingerprint tap: the same guard as Show value, with the same limit for a person who has no passkey yet. Without it, the copy would be a way around Show value's passkey.
- **D3. Across organizations?** Recommended: **no, same organization only** for now. Defect Drainer and Skill Forge are both in More Than Code, so the case that started this works. An organization's secrets then cannot leave it through this link. Allowing it later is a small change: a warning line on the page and the organization named in the audit rows.
- **D4. Does the copy follow the original?** Recommended: **no, it is a separate value**. If the original is changed or regenerated, the copy keeps the old value until it is copied again. Following would need a standing right for one project to read another's secrets (see "Alternatives considered").
- **D5. How long is the link valid?** Recommended: **24 hours**, like a setup link. It holds no secret, only the requester can open it, and Approve needs the passkey. The 15-minute paste links ran out twice on 2026-12-24.
- **D6. Can a copy replace a value already saved?** Recommended: **no, add-only**. Nothing can be lost by a wrong tap. To refresh a copy, remove the old key first.
