# Choose several projects when approving a server (api-v1 v1.146, migration 0088)

Rev 1, 2026-12-30. **Approved by Joe on 2026-12-30** (decision card: "Approve as written", so D1 to D3 as recommended). Defect Drainer `DEF-20261230-approving-a-server-lets-you-choose-only-jmdd` (requirement). Tier 3: an api-v1 change, a migration on two older tables, an MCP tool's arguments and a page people see. bot-control-plane only; bot-agent, the agent protocol and Product Kit do not change.

Joe, 2026-12-30, after approving a new server: "I would like to assign it to multiple projects, but from that page, I can just select one."

![The project list, a level per project, and the page after the server has joined](images/approve-several-projects.png)

The picture is a drawing with made-up names, not the built page.

## Today

| Place | Projects |
|---|---|
| `/enroll`, the page behind one server's `approve:` link | none or one |
| `/enroll/<id>`, the page for several servers (`request_host_approval`, v1.104) | none or one, for all of them |
| The approval in the API, and the row that waits for the server to connect | one `grant` with a project and a level |
| A setup link (`propose_setup`, v1.76, v1.100, v1.105) | up to 16, but only for servers that have **already joined** |

**Can the setup link be reused?** Not on this page. A setup request names hosts by their id, and a server has none until it has been approved and has connected. It also has to be made by an agent, and would be a second approval. It stays the way to add projects to a server that has joined. What this change reuses is its idea of one approval with several rows, and the same check for protected projects.

The database is no obstacle after joining: `app.host_access` already holds one row for each project of a host. Only the approval in between holds one.

## The page

Both pages change in the same way:

- **"Project access (optional)" takes several projects.** It is the same list box as today, with a check beside each chosen project; it stays open while the person ticks. Closed, it says "No project", the project's name, or "3 projects". Nothing is chosen in advance on `/enroll`; on `/enroll/<id>` what the agent proposed is chosen, and can be changed.
- **One row for each chosen project** under the box, with its name and its access level, Deploy or Metrics. Deploy is the default, as today.
- **"Changes in Deploybot" and "who it is for" name every chosen project** and what it may do, before the person approves. Names are shown in full, never "and 2 more".
- Choosing another organization on `/enroll` clears the projects, as today.
- **After the server has joined,** the page of one server compares the projects that got Deploy with the ones the server's own rules (`runner.toml`) list. If some are missing it names them and links to the host's Policy tab. Today nothing on this page says so, and the first deploy is refused. With several projects it will happen more often, because the install command names one. `/enroll/<id>` shows the same line under each server.
- English, Simplified and Traditional Chinese.

The list box is the kit's `Select` in its multiple mode, so no new part is needed.

## API

- `POST /v1/enroll-requests/{code}/approve`, `POST /v1/orgs/{id}/host-approval-requests` and `POST /v1/host-approval-requests/{id}/approve` take `grants`, a list of `{"project_id","level"}`. An empty or missing list means no project.
- The old `grant` still works. Both together: `bad_request`.
- Every project must be a live project of the organization, each named once; otherwise the whole approval is refused and nothing changes. There is no separate limit on how many: the organization's own projects are the limit.
- `EnrollRequest` and `HostApprovalRequest` gain `grants`. `grant` stays and holds the project when there is exactly one, else null.
- A project deleted between the approval and the server's first connection is left out, and the others are kept, as today for one.
- Join tokens keep their one grant.

No route is added, and no route's rules for agents change: approving stays in the console only.

**Audit.** The approval's row lists every project and level. When the server joins, each project gets a `host.access_grant` row, so its own history shows it. With one project the rows stay as they are.

## Database (migration 0088)

`app.enroll_requests` and `app.host_approval_requests` gain `grants jsonb not null default '[]'` with a check that it is a list, as 0061 did for a setup request's projects. The API writes `grants`, and also the old two columns when there is exactly one project. It reads the old columns when `grants` is empty, so an approval given just before the update still counts. `deploybot_api` gets the column's INSERT and UPDATE grants. The migration joins the down-and-forget helpers.

## MCP

`request_host_approval` gains `projects`, a list of `{"project_id","level"}`, beside today's `project_id` and `level`, which stay for one project; both forms together are refused. `get_host_approval_request` returns `grants`. The description says to name all projects the person wants in one request, and `how_to` points to it.

## Security

| Risk | Answer |
|---|---|
| A person gives more projects access than they meant | Nothing is ticked in advance on `/enroll`; every chosen project is a row with its level, and is named in what the approval changes. |
| An agent proposes a project the person did not ask for | As today, the page marks what the agent proposed, and the person can untick it. Only projects of that organization are accepted. |
| A protected project among several | The passkey is asked once, before anything is saved, if any chosen project is protected, and the question names that project. |
| Part of the approval is saved | One transaction: all projects or none. |

What Deploy access on a server allows does not change. The server's own rules still decide what may run on it.

## Contract diff

- **Before:** an approval carries `grant`, none or one.
- **After (v1.146):** `grants` in the three request bodies and the two answers; `projects` in `request_host_approval`.
- **Unchanged:** every call that sends `grant` or nothing, with its answer apart from the added field; routes, roles, expiry, the agent protocol.

## Alternatives not chosen

- **Approve first, then add projects on the same page.** No API change, but two steps, and a person who closes the page is left where Joe was.
- **One level for all chosen projects.** One field less, but a project that should only see metrics would need another visit.

## Rollout and rollback

One server release with migration 0088; the console and the MCP server are in it. No agent release. Rollback: the older server first, then the down migration. An approval for several projects that is still waiting for its server at that moment then joins without projects; those already joined keep their access.

## Tests

- API: none, one and several projects; `grant` and `grants` together; a project twice, deleted, or of another organization refuses all; a protected project among others asks for the passkey and saves nothing before it; the old body gives the old answer plus `grants`; the audit rows. The server then joins with every access row, and without a project deleted meanwhile.
- Store: both stores; the new columns as `deploybot_api`; a row from before the migration; migration up, down, up.
- MCP: both forms, both together refused, result shape.
- Console: choosing, unticking and changing the level on both pages; changing the organization; the line about the server's own rules; long and equal project names; phone width, keyboard, light and dark, three languages, next to the fields already there.
- Gates: `go`, `db`, `console`.

## Decisions for Joe

- **D1. A level for each project?** Recommended: **yes**, Deploy by default.
- **D2. Say after joining which projects the server's own rules don't list yet?** Recommended: **yes**.
- **D3. Also on the page for several servers, and in the agent's request?** Recommended: **yes**; the same projects then go to every ticked server.
