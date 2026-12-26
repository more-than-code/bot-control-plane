# One setup link for several hosts (api-v1 v1.105, migration 0065)

Rev 1, 2026-12-26. **Waiting for Joe's approval; no code before it.** Defect Drainer `DEF-20261226-one-setup-link-for-several-hosts-that-ha-14kr` (requirement). Tier 3: an api-v1 change, a migration on an older table, an MCP tool's arguments and a user-visible page. bot-control-plane only; bot-agent and the agent protocol do not change.

Direction from Joe, 2026-12-26, with four setup links open in four tabs: "can you give me the link? The one link for all of them. Not one by one for the tabs."

## Problem

A setup request (`docs/spec-setup-requests.md`, v1.76) names at most one host. Since v1.100 it can name up to 16 projects (`docs/spec-mcp-create-org-project.md`, part 2), so "many projects on one host" is one link. The other direction is still one link per host.

On 2026-12-26 four ARM64 test machines had joined the organization without a project. To let the project "ARM64 test" deploy to them, the agent called `propose_setup` four times, and Joe got four links, each with the one step "Give it Deploy access to <host>".

The approved host approval request (`docs/spec-host-approval-requests.md`, v1.104) does not cover this. It is for machines that have not joined yet, and gives them their project access as they are approved. Once that is built, new machines will seldom arrive without a project. Hosts that are already in the organization still need this: a second project on a fleet, or a policy line on every host.

## Goal

One setup request names several hosts. The person opens one link, sees every host and every line, and taps Approve once. Nothing else about setup requests changes: the agent only proposes, every step only adds, only the person whose agent asked can approve, the link lives 24 hours.

## Setup request

`POST /v1/orgs/{id}/setup-requests` takes either `host_id` (as today) or `hosts`:

```json
{
  "project": {"id": "…"},
  "hosts": ["…", "…", "…", "…"],
  "access": "deploy",
  "policy": {"project": true, "images": ["docker.io/library/nginx"]}
}
```

- **1 to 16 hosts** (D1), each a live host of this organization, no host twice. `host_id` and `hosts` together are refused. A list of one host is stored and answered exactly like `host_id`.
- `access` and `policy` are shared by every host, as they are shared by every project since v1.100. The `domain` step does not depend on a host and is unchanged.
- **Several projects and several hosts together:** allowed while projects × hosts is at most 32 (D2), so the page lists at most 32 access rows. Over that: `bad_request`, "at most 32 project and host pairs in one request".
- **Steps and order:** every `create_project`, every `host_access` (one per project and host), every `domain`, then one `host_policy` **per host**, each a single apply with every project's slug, the image patterns and the edge, as today. Each host's limit of 32 projects is checked when the request is made and again at Approve.
- **Step ids.** A request with one host keeps today's ids, so today's requests and callers do not change. With several hosts, a host step's id ends in `@<host id>`: `host_access@<host id>`, `host_access:<project key>@<host id>` with several projects, and `host_policy@<host id>`. Each host step also carries `host`, the host's id. Approve's `steps` takes ids, as today.
- **One host does not hold back the others (D3).** Today a failed step stops the run, because the steps of one request build on each other. That stays true inside one host: a failed `host_access` on a host leaves that host's later steps `proposed`. But the run goes on with the next host. So one offline machine, whose policy cannot change now, does not keep three healthy ones waiting. The request stays `pending` while any ticked step is `proposed` or `failed`, and Approve can be tapped again for what is left, until the link expires. Steps already `done` are not run twice.
- **`needs_root`** is per host, as today: a host whose root has not set `console_policy = true` shows its snippet, and the other hosts go on.
- **One open request per subject**, where the subject is now the organization, the set of hosts and the set of project slugs.

`SetupRequest` gains `hosts: [{"host_id","name"}]`, the names as they were when the request was made. For a request with one host, `host_id` stays as today; with several it is null. `SetupRequestPage` gives, per host, what it gives for the one host today: name, status, current access level, current policy with the lines the step would add, and `can_run` with the reason when not.

No route is added and no route's delegated policy changes: create and read stay open to delegated sessions; the page, Approve and Decline stay console only.

## Database (migration 0065)

`app.setup_requests` gains `hosts jsonb not null default '[]'`, with a check that it is an array, the way 0061 added `projects`. The `host_id` column stays and is filled for one-host requests. `deploybot_api` gets the column in its INSERT and column-level UPDATE grants; `TestSetupRequestsAsAPIRole` covers it; memstore parity. The down file removes rows with more than one host, then the column. Because it changes an older table, it joins the down-and-forget test helpers.

A host that is removed while a request with several hosts is pending is not cascaded (the list is not a foreign key): its steps are refused at Approve with `not_found`, and the other hosts go on.

## Console

`/setup/[id]` for several hosts, phone first. It keeps the pieces of the approved approval design (`docs/spec-approval-effects.md`): the level, what it touches and the four rows are worked out from the steps as that spec says, with the highest level among them.

- Heading "Set up ARM64 test on 4 hosts" (with several projects too: "Set up 3 projects on 4 hosts"), the organization, the agent's note.
- One group per kind with a count, as since v1.100: "Give Deploy access to 4 hosts", then one policy group per host listing every line it adds. Each row names its host with its status (online, offline, asleep) and keeps its checkbox and its exact values; a group has one checkbox for all its rows. Nothing is folded.
- A row that cannot run now is unticked and disabled and says why, as today: host offline, agent too old, policy changing right now, host removed.
- One Approve, one Decline. Results show in place per row. When some rows are left, Approve stays with "Try the remaining 1 again".
- New texts in English, Simplified and Traditional Chinese (`t()`, `console/docs/i18n-terms.md`).

No new shared component and no kit change is expected beyond what `docs/spec-approval-effects.md` already brings.

## MCP

`propose_setup` gains `host_ids`: a list of host ids (at most 16), instead of `host_id`. `get_setup_request` returns the `hosts` list and each host step's `host`. The description of `propose_setup` gains: "for the same access or policy on several hosts, pass host_ids and post the one link". `mcp/docs/design.md`, `docs/contract-status.md`, both design docs, and `CHANGELOG.md`: "One setup link can cover several hosts: you approve once."

## Security

The setup request's own answers hold (`docs/spec-setup-requests.md`): the agent only proposes, every value is on the page, steps only add, Approve is the requester's own console session under the CSRF rule, and the policy step works only where the host's root allowed it.

| Threat | Answer |
|---|---|
| A longer page is approved without reading, and one request now reaches many machines | The count is in the heading and in each group; every host and every policy line is shown in full; 16 hosts and 32 pairs are the caps; the level shown is the highest among the steps. |
| A misled agent adds a host that should not get the project | Every host is a row with its name and status and can be unticked. Only hosts of this organization can be named, and only by its owner or admin. |
| A wide image pattern lands on many hosts at once | The wildcard warning of the Policy tab is shown in every host's policy group. |
| Protected projects (v1.103) | Unchanged rule: when any ticked step touches a protected project or a guarded host, Approve asks for the passkey. With several hosts one guarded host is enough to ask. The check runs on the steps sent with Approve. |
| State changes between asking and approving | Approve reads the live state per step, as today; a removed host's steps are refused and the others go on. |

## Contract diff

- **Before (v1.100):** a setup request names at most one host (`host_id`); a failed step stops the run.
- **After (v1.105):** `hosts` in the setup request body and in `SetupRequest`; `host` on each host step; ids ending in `@<host id>` when there are several hosts; one `host_policy` step per host; a failed step stops the run for its host only; the cap of 32 project and host pairs. `propose_setup` argument `host_ids`.
- **Unchanged:** every route and its delegated policy; requests with one host, in body, answer, ids and behaviour; the step kinds; expiry; agent-protocol; `runner.toml`; host approval requests (v1.104).

## Alternatives not chosen

- **A link that opens several setup requests on one page.** No API change, but four Approve buttons and four passkey prompts stay, and the agent still makes four requests.
- **Access only, no policy, with several hosts.** Smaller, but the next case (the same image line on every host) would need a link per host again.
- **Stop the whole run at the first failure**, as today. One sleeping host would block the rest of a fleet.

## Rollout and rollback

One server release with migration 0065 (migrate, then API; the console ships in the API). No agent release. Rollback: roll the API back, then the down migration, which drops pending requests with several hosts; access already granted stays.

Build: one pull request into `dev` in a default-model thread (API, store, migration, MCP tool and the page together, since the page cannot show a several-host request without the API). It touches the same files as the approval design's setup page work (`docs/spec-approval-effects.md`, PR 1), so it starts after that is in `dev`.

## Tests

- API: `host_id` and `hosts` together refused; 17 hosts, a host twice, another organization's host, a removed host refused; 33 pairs refused; step order and ids; one policy apply per host; a host's 32-project limit; a failed step stops its host and not the others, and a second Approve runs what is left; unticked ids are `skipped`; `needs_root` on one host only; a host removed before Approve; a one-host request reads exactly as before (golden answer); the subject rule with a host set. Store: both stores, `TestSetupRequestsAsAPIRole`, migration up, down, up, the down-and-forget helpers.
- MCP: `host_id` and `host_ids` together refused, the body sent, the result shape, description checks.
- Console: the page at phone width with four hosts (pending, one offline host, results with one left, a `needs_root` host), with several projects and hosts, in the three languages; `pnpm check`, `pnpm test`, the phone measuring script.
- Gates: the ones the path map selects (`go`, `db`, `console`).

## Decisions for Joe

- **D1. How many hosts in one request?** Recommended: **16**, the number of projects a request may already hold.
- **D2. Several projects and several hosts in one request?** Recommended: **yes, up to 32 pairs**, so the page stays readable. The smaller option allows several hosts only with one project.
- **D3. One host fails: do the others wait?** Recommended: **no**. Each host runs on its own; what is left can be approved again on the same link.
