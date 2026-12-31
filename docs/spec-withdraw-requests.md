# An agent takes back a link it made (api-v1 v1.148, migration 0090)

Rev 1, 2026-12-30. **Approved by Joe on 2026-12-30** (decision card: "Approve as written", so D1 to D3 as recommended). Defect Drainer `DEF-20261230-let-an-agent-withdraw-an-approval-link-i-330w` (requirement). Tier 3: an API contract, a migration, a new MCP tool and what approval pages say. bot-control-plane only; bot-agent, the agent protocol and Product Kit do not change.

Joe, 2026-12-30, about a link to copy an app's files that was no longer needed: "Can you invalidate that approve link?", and then: "I think this is a gap we have to close. From the agent tool, you can invalidate a link which is given by mistake or some reason."

![A link while it is open, after the agent took it back, and when Approve is pressed too late](images/withdraw-requests.png)

The picture is a drawing with made-up names, not the built page.

## Today

An agent can make a link but not take it back. The link stays open until the person declines it or it runs out, which for some kinds takes a day. Every decline route is for the person's console session only. One kind has a way already: `end_host_session` takes back a request for a host session that nobody has answered.

## What changes

One new tool, `withdraw_request`, takes back any link by its `request_id`. It works at once, without a plan or a confirmation.

| Kind | Made by |
|---|---|
| Secret and plain values | `request_env_value` |
| File | `request_file` |
| Copy of env values | `request_env_copy` |
| Registry login | `connect_registry` |
| Setup | `propose_setup` |
| Database backups, restore, move | `request_database_setup`, `request_restore`, `request_database_move` |
| Copy of an app's files | `request_volume_copy` |
| Host removal | `request_removal` |
| Several new hosts | `request_host_approval` |
| Unlock | `request_unlock` |
| Reading a database, changing a database | `request_sql_access`, `request_sql_change` |
| Host session | `request_host_session` |

Not covered: `request_backup_storage`, which only gives the address of a settings page and makes no request, so there is nothing to take back (corrected while building). Also not covered, because no agent tool makes them: the link the installer prints on a host, and the sign-in links of an AI app or the CLI.

## Rules

1. **Only an open link.** What the person has approved, filled in or connected is never undone or stopped by this. The answer then says that it was answered already and names the tool that reads its state.
2. **The person's links only.** An agent can take back a link that was made for the same signed-in person, also one made by another of their AI apps, if it knows the link. Anybody else gets `not_found`, as for reading it. The person's role is not asked for again: someone who has lost a role can still have an open link closed.
3. **Approve and take back at the same moment.** One of the two wins, never both: both lock the request's row. An approval of a setup or a removal runs in several steps; while it runs, taking back is refused with "being approved right now", as declining is today.
4. **Asking twice is fine.** A link that is already taken back, declined or expired answers with that state and no error, since it is closed, which is what the agent wanted.
5. **Its own word.** The state is `withdrawn`, not `declined`, so that neither the person nor an agent reads later that the person said no.
6. **Only agents withdraw.** A console session is refused; the person has Decline.
7. **Recorded.** One audit action, `request.withdraw`, with the kind, the short reference that other request rows carry, the project or the organization, and the AI app. In the person's activity it counts as something the agent did, not as an answer by the person.

## The page

- A link that was taken back says: "Your AI agent took this link back. Nothing was changed, and there is nothing to approve here. You can close this tab." The same words and the same notice on every kind of page; no buttons and no fields.
- If the page was already open, Approve, Save or Decline is refused with "Your AI agent took this link back before you answered. Nothing was changed.", and the buttons go away, as they do for an expired link.
- A setup of which an earlier Approve did some steps before another failed says instead that the steps already done stay, and still lists them (added while building: "Nothing was changed" would be wrong there).
- It leaves the list of open requests at once.
- **Registry login:** if the person has already gone on to GitHub and finishes there, the login they gave is saved, as after a decline today. The request stays `withdrawn`.
- English, Simplified and Traditional Chinese. A kind of page without a text for `withdrawn` fails the type check.

## API

`POST /v1/requests/{request_id}/withdraw`, no body. Agents only: the route lets an agent's session in (`delegatedAllow`), and the handler refuses every other one.

| Case | Answer |
|---|---|
| Open, now taken back; or taken back before | 200 `{"type":"volume_copy","state":"withdrawn"}` |
| Declined or expired | 200 with `"state":"declined"` or `"expired"` |
| Approved, filled, connected, or a session that has started | `conflict`, the message says it was answered already |
| A setup or removal that is being approved | `conflict` |
| Unknown id, or another person's | `not_found` |
| Console session | `forbidden` |

`type` uses the names of `GET /v1/me/requests`, plus `unlock`, `sql_access`, `sql_change` and `host_session`. Only the id is accepted, not the handle from that list. The route changes nothing in a project, so it is exempt from the guard of protected projects, like declining.

Every read of a request can now return `withdrawn`. `POST /v1/host-sessions/{id}/end` by an agent on an unanswered request stores `withdrawn` instead of `declined`; an organization admin who ends one in the console still declines it.

**How.** One store method, `WithdrawRequest`, goes over a fixed list of the request tables, locks the row with that id, checks the person and the state, and writes `withdrawn`. A test compares the list with every table that has request states, so a new kind of link cannot be forgotten.

## Database (migration 0090)

The state check of each request table accepts `withdrawn`: `env_value_requests`, `file_requests`, `registry_connect_requests`, `setup_requests`, `env_copy_requests`, `database_requests`, `volume_copy_requests`, `removal_requests`, `host_approval_requests`, `unlock_requests`, `sql_requests`, `host_sessions`. No new column and no new grant: the API may already write the state. Queries that leave `declined` host sessions out of a host's history leave `withdrawn` out too. The down file turns `withdrawn` into `declined` first.

## MCP

- `withdraw_request(request_id)`, title "Take back a link". The description says when to use it (a link given by mistake, or no longer needed), that it never undoes an approval, and that the id is also the last part of the link.
- Every tool that makes a link says in its answer that `withdraw_request` takes it back. Every tool that reads one knows `withdrawn` and does not call it a refusal by the person.
- `how_to` gets a path for it. `end_host_session` keeps working for an unanswered request.
- A changelog line, and the tool's row in `mcp/docs/design.md`.

## Security

| Risk | Answer |
|---|---|
| An agent closes a link that the person still wants | Nothing is lost but the link; the page says who closed it, and the agent can make a new one. |
| Someone tries ids | An id has 256 random bits, and every miss answers `not_found`. |
| Taking back is used to stop a running change | It only acts on an open request; a started change has its own ways to end. |

Taking back can only remove a chance to approve. It gives an agent no new right.

## Contract diff

- **Before:** request states `pending`, the done state, `declined`, `expired`. No route for an agent to close a request, except a host session.
- **After (v1.148):** the route above, and `withdrawn` as one more state in every read and page read of a request.
- **Unchanged:** who may ask, approve and decline; how long links live; asking again still replaces the older link where it does today.

## Alternatives not chosen

- **Reuse `declined`.** No migration, but the page and the agent would say the person refused.
- **A withdraw route for each kind.** Thirteen routes and tools for one action; the agent would have to pick the right one.
- **A note from the agent on the page saying why.** One more field in twelve tables; the agent already says it in the chat. Can be added when someone misses it.
- **Taking back all open links at once.** No need seen yet.

## Rollout and rollback

One server release with migration 0090, migrated first; the API, the console and the MCP server are in it. No agent release. Rollback: the older server, then the down migration. Until the down migration has run, the older pages show a link that was taken back as an error, and it still cannot be approved.

## Tests

- API, for every kind: open, taken back twice, declined, expired, answered; another person; a console session; a view-only token; a setup and a removal while they are being approved; the audit row; gone from the open requests; approving after it changes nothing.
- Store, both stores: approve and withdraw at the same time end in exactly one of the two; the new code as `deploybot_api`; the list of tables is complete; migration up, down with a `withdrawn` row, up.
- MCP: arguments, every answer above, `withdrawn` in every read tool, `how_to`.
- Console: `withdrawn` on every page, a page that was open, three languages, phone width, light and dark, next to the notice of a declined link.
- Gates: `go`, `db`, `console`.

## Decisions for Joe

- **D1. Show it as taken back by the agent, not as declined?** Recommended: **yes**.
- **D2. May one of your AI apps take back a link that another of your AI apps made?** Recommended: **yes**; the links are yours.
- **D3. At once, without asking you first?** Recommended: **yes**; it only removes a chance to approve.
