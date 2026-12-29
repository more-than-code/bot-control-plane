# Agents create an organization and projects (api-v1 v1.99, v1.100, migration 0061)

Rev 1, 2026-12-26. **Approved by Joe on 2026-12-26** (decision card in the project thread, "Approve as written": "Agents create organizations and projects directly, with limits; one setup link covers up to 16 projects. Build starts, part 1 first."), so D1 to D4 as recommended. Defect Drainer `DEF-20261226-mcp-let-agents-create-an-organization-an-wavu` (requirement, P2; related `7dkk` setup requests, `bwyg` domains over MCP, `0fy2` public demo). Tier 3: it opens two api-v1 routes to agent (delegated) sessions, changes the setup request contract and a table, and changes who does a step that was the person's. bot-control-plane only: no agent-protocol change and no bot-agent PR.

## Problem

On 2026-12-26 the public demo needed one new organization, Deploybot Demo, and 12 projects, `demo-s01` to `demo-s12`. Joe asked the agent to create them. It could not:

| Step | Today over MCP |
|---|---|
| Create an organization | Nothing. `POST /v1/orgs` refuses delegated sessions and there is no tool. The agent sends the person to the console to type the name. |
| Create a project | Only inside `propose_setup`, which names one project: 12 projects are 12 links and 12 taps on Approve. |
| Host access, host policy and a domain name for those projects | `propose_setup` again, one project per link: 12 more approvals, and 12 policy changes on one host, each of which restarts its runner. |

Joe, 2026-12-26: "this should be a gap we just identified. And MCP should allow to create organization and projects."

## Proposal

Two parts, one pull request each.

**Part 1 (v1.99): the agent creates the organization and the projects itself.** Two new MCP tools, `create_org` and `create_project`, call the existing routes, which now accept a delegated session. No link and no approval, because a new organization and a new project are empty: they own no host, hold no secret and can run nothing. This is the rule `add_domain` already follows since v1.94: the agent does the step that grants nothing, and the person approves the step that grants something.

**Part 2 (v1.100, migration 0061): one setup request covers several projects.** `propose_setup` takes up to 16 projects, so the steps that do grant something (host access, the host's allowlist, domain names) for all of them are one page and one Approve, and the host's policy changes once.

For the demo this is: `create_org`, 12 `create_project` calls, then one link that Joe approves once.

What stays the person's, in the console only: renaming or deleting an organization or a project, members and invitations, join tokens, transferring ownership, changing an organization's unique name, and every approval. The API keeps refusing delegated sessions on those routes.

## Part 1: create_org and create_project (api-v1 v1.99)

### API

| Method | Path | Before | After |
|---|---|---|---|
| POST | `/v1/orgs` | `delegatedDeny` | `delegatedHandler`: a delegated session may create an organization, within the limit below |
| POST | `/v1/orgs/{id}/projects` | `delegatedDeny` | `delegatedHandler`: a delegated session may create a project, when the person is owner or admin of the organization, within the limit below |

Bodies, answers, validation and refusals do not change: `{"name","handle"?}` for an organization (the unique name goes through the same `handle` check and its own limit, v1.85), `{"name"}` for a project (a reserved slug is refused and a slug the organization already has gets a number, `demo-s01-2`, as today; rev 1 said it was refused). The person becomes the organization's owner, or the project's owner, exactly as when they press the button in the console.

New for a delegated session only (a console session is not limited, as today):

- **Limits per person**, counted by the kit's `ratelimit` like `domainAgentRule`: 5 organizations in 24 hours, 30 projects in an hour (since 2026-12-29 the defaults of `BOT_API_AGENT_ORGS_DAY` and `BOT_API_AGENT_PROJECTS_HOUR`). Over the limit the answer is `rate_limited` with `Retry-After`. The windows are fixed (a UTC day, a clock hour) and counted in the API's memory, so twice the number fits around a window's edge and a restart starts the count again (noted in the review of PR 257).
- **Audit**: `org.create` and `project.create` rows carry `via` `mcp` (`viaKind`, as every delegated write does; corrected in the Part 1 build, rev 1 said `delegated`), so the organization's audit list shows that an agent made it.

`POST /v1/projects` (the older route that picks the person's only organization) stays `delegatedDeny`; the tool always names the organization.

### MCP

- **`create_org`** `{name, handle?}` → `POST /v1/orgs`. Result: the organization's id, name and unique name, and `console_url`, its page. Before creating, the tool reads the person's organizations (`/v1/me`): when they already own one with the same unique name, or with the same name when no unique name is given, it returns that one with `already: true`, so a retry does not make a second one. Description: creates an empty organization owned by the signed-in person; ask the person for the name; hosts, members and deleting are the person's in the console.
- **`create_project`** `{org_id, name}` → `POST /v1/orgs/{id}/projects`. Result: the project's id, name, slug, `org_id`. It reads the organization's projects first and returns the one with that slug with `already: true`, because the API would number the slug of a repeat instead of refusing it (corrected in the Part 1 build; rev 1 said "on `conflict`"). Description: creates an empty project; needs organization owner or admin; next step `propose_setup` for host access, the host's allowlist and a domain.
- Both are marked `destructiveHint` (`mutatingAnnotations`), like the other tools that change data. Neither uses a plan and `confirm`: there is nothing to review that the call itself does not say.
- `propose_setup` keeps `project_name` (create inside the request); its description names `create_project` as the direct way.
- Server instructions gain one sentence: "To start a new product, call create_org, create_project for each project, then propose_setup once for host access, host policy and domains."
- `list_orgs`'s text and `mcp/docs/design.md` ("Organizations ... Read-only") are corrected. `AGENTS.md` and the `deploybot-mcp-tool` skill: the rule "do not add an MCP tool for org ... writes" gains the exception "creating an organization and creating a project (v1.99)".

### Security

| Threat | Answer |
|---|---|
| A prompt-injected agent creates things the person did not ask for | What it can make is empty: no host, no access, no secret, nothing running. The limits cap it at 5 organizations a day and 30 projects an hour. Each one shows in the console with an audit row saying an agent made it, and the person deletes it there. |
| A new project picks up access by its name | Host access is granted to a project's id by an organization owner or admin, never by slug. A new project whose slug is still in some host's `runner.toml` has no access to that host until the person grants it. |
| Taking unique organization names | The unique name goes through `handle.Check` and its existing per-person limit; names are first come, first served for people too, and a verified owner of the name wins later (DD `kbmy`). |
| Reaching an organization the person does not run | `create_project` passes through `orgGate` with `orgNeedAdmin`, as the console does. A member or a stranger gets `forbidden` or `not_found`. |
| A stolen low-privilege token (the demo account's) | It could create empty organizations and, in organizations where it is admin (none), projects, within the limits. It gains no reach to any host or project. Accepted. |
| Flooding | The two limits above, per person, in addition to the kit's request limits. |

## Part 2: several projects in one setup request (api-v1 v1.100, migration 0061)

### Setup request

`POST /v1/orgs/{id}/setup-requests` takes either `project` (as today) or `projects`:

```json
{
  "projects": [
    {"id": "…", "domain": {"pattern": "s01"}},
    {"name": "Demo S02", "domain": {"pattern": "s02"}}
  ],
  "host_id": "…", "access": "deploy",
  "policy": {"project": true, "images": ["ghcr.io/more-than-code/deploybot-demo-app@sha256:…"], "edge": true},
  "domain": {"domain_id": "…"}
}
```

- 1 to 16 projects, each by `id` (a project of this organization) or by `name` (to create), no slug twice. `host_id`, `access`, `policy` and `domain.domain_id` are shared by all of them; the domain pattern is per project.
- Steps run in this order: every `create_project`, every `host_access`, every `domain`, then **one** `host_policy` that adds every project's slug, the image patterns and the edge in a single apply. The host's limit of 32 projects is checked when the request is made and again at Approve.
- Each step carries an `id` and the `project` slug it is for. In a request with one project the id is the step's name (`host_access`), so today's requests and callers do not change. With several it is `host_access:demo-s01`; the policy step is always `host_policy`. Approve's `steps` takes ids. Slugs are unique across organizations, so creating a project can number its slug, even to the one another project of the request would get. The ids and `project` therefore keep the proposed slug, the project's `key`, for the life of the request, and the other project is created with a number in its turn (from the review of the part 2 pull request).
- The other rules are unchanged: every step only adds; a failed step stops the run and Approve can be pressed again; steps already true are `already`; 24 hours; only the person whose agent asked, still owner or admin, can open and approve it; one open request per subject, where the subject is now the organization, the host and the set of project slugs.

`SetupRequest` gains `projects: [{"key","project_id","name","slug"}]`: `key` is the slug that was proposed, `slug` the one the project has or would get. For a request with one project, `project_id` and `project_name` stay as today; with several they are null and empty.

### Database (migration 0061)

`app.setup_requests` gains `projects jsonb not null default '[]'`. The single-project columns stay and are filled for one-project requests. `deploybot_api` gets the column in its INSERT and column-level UPDATE grants; `TestSetupRequestsAsAPIRole` covers it; memstore parity. The down file removes rows with more than one project, then the column. Because it changes an older table, it joins the down-and-forget test helpers.

### Console

`/setup/[id]` for several projects, phone first:

- Heading "Set up 12 projects on demo-vm", the organization, the agent's note.
- One group per kind with a count: "Create 12 projects", "Give Deploy access to demo-vm", "Assign names on demo.deploybot.dev", then the single policy step listing every line it adds. Each row keeps its checkbox and its exact values; a group has one checkbox that ticks or unticks all its rows.
- One Approve, one Decline. Results show in place per row.
- New texts in English, Simplified and Traditional Chinese.

### MCP

`propose_setup` gains `projects`: a list of `{project_id | project_name, domain_pattern?}` (at most 16), instead of `project_id`, `project_name` and `domain_pattern`. `get_setup_request` returns each step's `id` and `project`, and the `projects` list with the ids of the ones created.

### Security

The setup request's own answers hold (spec-setup-requests.md): the agent only proposes, every value is on the page, Approve is the person's console session. One new point: a longer page is easier to approve without reading. So the page states the count in the heading and in each group, shows every project name and every policy line in full without folding, and keeps the wildcard warning on image patterns. 16 is the cap.

## Addition: a filled-in form when the agent is over its limit

Approved by Joe on 2026-12-26 (decision card in the build thread, "Yes, pre-filled link"), after their note that where an agent is limited it should hand over a screen to approve with the organization filled in, not the legwork. It is built with part 2 and changes no API route and no table.

- `create_org` answered `rate_limited` returns the link `/projects?org.new=<name>&org.handle=<unique name>`, the name in base64url so that signing in on the way cannot cut it. The console opens New organization with both names filled in and says that a link did it; the person can change them and taps Create, as their own console session. The link creates nothing.
- The agent then calls `create_org` again with the same arguments and gets the new organization with `already: true`.
- `create_project` answered `rate_limited` names `propose_setup`, which already creates projects with one Approve.
- Not an owner or admin of the organization: no link, because that person could not approve it either.

## Contract diff

- **Before:** `POST /v1/orgs` and `POST /v1/orgs/{id}/projects` refuse delegated sessions. A setup request names one project; steps are named by kind. MCP has no tool that creates an organization, and creates a project only through an approved setup request.
- **After v1.99:** both routes accept a delegated session with the limits above; `rate_limited` is a new answer for a delegated caller; audit detail `via`. MCP tools `create_org`, `create_project`.
- **After v1.100:** `projects` in the setup request body and in `SetupRequest`; `id` and `project` on each step; Approve takes step ids (for one project, the same strings as today). `propose_setup` argument `projects`.
- **Unchanged:** every other organization and project route and its delegated policy; console behaviour for a signed-in person; one-project setup requests; agent-protocol; `runner.toml`.

`docs/contract-status.md` gets one sentence per version. `CHANGELOG.md`: "An agent can create an organization and projects for you. MCP: `create_org`, `create_project`" and "One setup link can cover several projects: you approve once."

## Rollout and rollback

Part 1 is one server release with no migration; rolling the API back closes the routes again and keeps what was created. Part 2 is one server release with migration 0061 (migrate, then API); rollback is the API, then the down migration straight after, because until then the older API reads a pending request for several projects as one project named "A, B, C". The down migration drops only requests for several projects. No agent release and no order to keep. After the release, deploybot-site `static/llms.txt` names the two tools.

## Tests

- Part 1, API: `delegated_routes_test.go` entries for both routes; a delegated create of an organization and of a project succeeds and writes the audit row with `via`; not an owner or admin is `forbidden`; the sixth organization in a day and the 31st project in an hour are `rate_limited`, and a console session is not limited; `POST /v1/projects` still refuses delegated. MCP: argument checks, the path called, `already` on a repeat for both tools, result shape, description and title checks, tool count.
- Part 2, API: `project` and `projects` together refused; 17 projects, a slug twice, another organization's project refused; step order and ids; one policy apply for all projects; more than 32 projects on the host refused; a failed step stops and can be retried; unticked ids are `skipped`; a one-project request reads exactly as before. Store: both stores, the API role test, migration up, down, up. MCP: `projects` mapping and result. Console: the page with 12 projects at phone width, `pnpm check`, `pnpm test`, the phone measuring script.

## Decisions for Joe

- **D1. Does the agent create them itself, or through a link you approve?** Recommended: **itself**, as written. An empty organization or project grants nothing, Defect Drainer and Skill Forge already work this way (`create_org`, `create_project`), and `add_domain` set the same rule here. The other choice, a link with one Approve for the organization too, needs a setup request that exists before its organization does, and you would still tap once for something that cannot do harm.
- **D2. Limits for agents.** Recommended: **5 organizations a day and 30 projects an hour per person**, for agent sessions only.
- **D3. May the agent choose the organization's unique name?** Recommended: **yes**, through the same check as the console; the tool's description tells the agent to ask you for it. You can change it in the console.
- **D4. Part 2, one approval for several projects.** Recommended: **yes, up to 16**, as a second pull request after Part 1. Without it the demo's 12 projects are 12 approval links for access and names.
