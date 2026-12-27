# A setup link can turn on a host's edge (api-v1 v1.111, no migration)

Rev 1, 2026-12-26. **Approved by Joe, 2026-12-26 23:03Z ("Approve as written" on the decision card), so D1 to D5 stand as recommended.** The build is a separate thread. Defect Drainer `DEF-20261226-approval-link-for-turning-on-a-host-s-ed-cffj` (requirement). Tier 3: an api-v1 change, an MCP tool's arguments and a user-visible flow. bot-control-plane only; bot-agent, the agent protocol and `runner.toml` do not change. Builds on `docs/spec-setup-requests.md` (v1.76), `docs/spec-mcp-create-org-project.md` (v1.100), `docs/spec-setup-several-hosts.md` (v1.105) and the approved page design `docs/spec-approval-effects.md`.

Direction from Joe, 2026-12-26, after one setup link gave 12 demo projects their access and web addresses and he was then sent a link to a switch on the host's page: "can you just give me the link approval instead of I navigate between tabs?" and "for now I turn on it, but next you will have that kind of approval link approval screen for me."

## Problem

A project's web addresses stay pending until the edge runs on the host. Two things are needed for that, and a setup link covers only the first:

| Step | Today |
|---|---|
| Allow the edge in the host's policy (`edge = true` in `runner.toml`) | In the setup link: `propose_setup` with `edge` (the `host_policy` step). |
| Turn the edge on (`PUT /v1/hosts/{id}/edge`) | Console only. The best an agent can give is a link to the host's Policy tab, where the person finds "Turn on edge". |

`docs/spec-setup-requests.md` D6 left the second step out on purpose and said it "can become a fifth step later if it keeps coming up". It came up.

## Goal

`propose_setup` can ask to turn the edge on. It is one more row on the same approval page, approved by the same tap as access, policy and domains. No tool turns the edge on, and the route that does stays refused to agents: the agent only writes the proposal.

## What changes

**A fifth step kind, `host_edge`.** It runs last: `create_project`, `host_access`, `domain`, `host_policy`, `host_edge`. Like every setup step it only adds: it turns the edge on and never off.

**Asking for it.** `POST /v1/orgs/{id}/setup-requests` takes one more key, `"edge_on": true`, which needs `host_id`. Asking for `edge_on` also asks for `policy.edge` (D3), because the edge cannot start on a host whose policy does not allow it. In a request for several hosts (v1.105) there is one `host_edge` step per host, with the id `host_edge@<host id>`, and a step that fails stops only its own host.

**States.** The states of v1.76, read for this step:

| State | Meaning |
|---|---|
| `already` | The edge's switch is on. Nothing was done. |
| `done` | This approval turned the switch on. The edge then starts by itself (below). |
| `failed` | The route refused, with its own code and sentence: the host's policy does not allow the edge and this request does not add it (`bad_request`); another program uses port 80 or 443 (`conflict`, naming it); the host is revoked (`conflict`). The request stays pending and Approve can be tapped again, as for any failed step. |
| `skipped` | The person unticked it. |

**Running it.** Approve calls the same internal code as `PUT /v1/hosts/{id}/edge` with `{"enabled": true}`, as the person, with that route's role check, guard of protected projects, port check, audit row (`host.edge.enable`, with `"via":"setup_request"` and the request ref) and background sync. Nothing proposed is trusted because it was stored.

**When the same approval also adds `edge = true` to the policy (D2).** The host takes a few seconds to write the file, restart its runner and report the new policy. The edge step does not wait for that and does not ask for a second tap:

- If this approval's own `host_policy` step for that host just ended `done` and added the edge line, the edge step turns the switch on although the host has not reported the line yet. This is the one case where the "policy allows the edge" check is skipped; the port check still runs.
- The edge is then `pending` with the sentence "waiting for the host to load its new policy" (a new sentence, used while a policy change runs on the host, in place of "its root adds edge = true…", which would be wrong here).
- When the host reconnects with the new policy, the existing sync starts the edge (`EdgeHook` on hello; no new machinery).
- If the host kept its old policy (the policy change was rolled back), the edge stays `pending` with the existing sentence that the host's `runner.toml` does not allow it. The host's Edge section shows this, and the switch can be turned off there. The switch being on while the policy says no starts nothing: the agent's root helper refuses the edge without the line, as today.
- On a host whose root has not let the console change its policy, the policy step is `needs_root` (the snippet, now with `edge = true`) and the edge step is `failed` with the route's sentence. After the root adds the lines, Approve runs it.

**What the answers show (D4).** In `SetupRequest` (read by `get_setup_request` and the page) the `host_edge` step's `detail` carries the edge's state read at that moment: `{"edge": {"enabled", "status", "detail"}}`, with `status` one of `off`, `pending`, `applied`, `error` and `detail` the API's own sentence (for example "port 443 is in use on the host"). So after the approval the agent can tell "on and serving" from "on, waiting" from "on, failed" without another tool. The requester is an owner or admin of the organization, who can already read this on the host's page.

**What the page reads.** `SetupRequestPage` gives the step, per host:

- `available` (the host's policy allows the edge now), `adds_policy` (this request's ticked policy step adds the line), `enabled`, `status`;
- `occupant`: the sentence naming what uses port 80 or 443 now, or empty;
- `routes`: the web addresses that would go live on this host right now, each with hostname, path, project and entry, for every project on the host, not only the request's;
- `can_run` with the reason when not: the host is revoked; a port is taken; the policy does not allow the edge and no ticked step adds it.

## The page

The row and its facts follow `docs/spec-approval-effects.md`. Added to its table of levels and touches:

| Step | Touches | Level |
|---|---|---|
| Setup: turn on the host's edge | Host files, Programs | Medium |

Medium, because it starts a program on a machine and opens it to the internet; it stops nothing and replaces nothing, and can be undone with the switch.

- **Row:** "Turn on the edge on host “{host}”", with the tag "Host".
- **Changes in Deploybot:** "The edge's switch for this host: on."
- **Writes on the host:** "The edge's own files (its settings and certificates)."
- **Installs or starts:** "Downloads and starts the Deploybot edge, a Caddy web server in the container `deploybot-edge`. It listens on ports 80 and 443 for the whole internet and gets certificates for the addresses below." The build checks each of these sentences against bot-agent before it ships, as the approval design asks.
- **Lasts:** "Until someone turns it off on the host's page."
- **After that:** "These addresses go live on {host}" with the list from `routes` (address, project, entry), or "No address is ready yet". Then: "Addresses added later for any project on this host go live without another approval." A list that cannot be read says "Could not be read".
- **A port is taken:** the row is unticked and disabled and shows the sentence, for example "port 443 is used by a process outside Deploybot". A host with its own web server (DD 8w3h) lands here; Deploybot never stops or changes that server.
- **Unticking the policy row** that adds the edge line also unticks this row, when the host does not allow the edge yet.
- **After Approve:** the row shows its result and, while the edge is `pending`, the sentence and a "Check again" button that only reads. No second approval.
- **Title, button, story strip:** built from the ticked steps by the approval design's one function, so a request with only this step reads "Turn on the edge on host “us1”" on the title and "Turn on the edge" on the button.

Texts in English, Simplified and Traditional Chinese. No new shared component; the kit pieces stay frozen.

## MCP

- **`propose_setup`** gains `edge_on` (boolean): "Turn the host's edge on, so the project's routes go live. Also allows the edge in the host's policy when it is not allowed yet. Needs host_id." The `edge` argument keeps its meaning (allow only) and its description drops "Does not turn the edge on" for "Allows only; pass edge_on to turn it on too".
- **`get_setup_request`** shows the step's `edge` state from `detail`, and its description says a `done` step with `pending` means the host has not started the edge yet, with the reason.
- **`check_readiness`:** the fixes `allow_edge` and `turn_on_edge` keep their `console_url` and add one sentence: both can go into one `propose_setup` with `edge_on`.
- **`set_routes`** description: "turning the edge on takes the person's approval through propose_setup with edge_on" in place of the console-only wording.
- `mcp/docs/design.md` rows, the MCP server instructions' setup sentence, `AGENTS.md` and the `deploybot-mcp-tool` skill (the proposal exception names the edge), and a `CHANGELOG.md` bullet: "One approval link can now also turn on a host's edge, so a new project's web addresses go live with the same tap."

## Contract diff (v1.111)

- **Before:** a setup request's steps are `create_project`, `host_access`, `domain`, `host_policy`. The edge switch is console only.
- **After:** the create body accepts `edge_on`; step kind `host_edge` with the `detail.edge` object; `SetupRequestPage` carries the fields above for it; the `host.edge.enable` audit row can carry `via: setup_request`. `docs/contract-status.md` gets its sentence.
- **Unchanged:** `GET` and `PUT /v1/hosts/{id}/edge` and their refusal of agents; every other route; requests already stored (they have no such step); agent-protocol; `runner.toml`. No migration: `steps` is JSON and has no list of kinds in the database.

## Security

| Threat | Answer |
|---|---|
| A misled agent gets the edge turned on | It can only propose. The page shows the level, that ports 80 and 443 open to the internet, and every address that goes live, including other projects' on that host. The person can untick the row. The route stays `delegatedDeny`. |
| The edge starts on a host that did not allow it | The API still never sends the edge to a host whose reported policy lacks the line, and the root helper refuses it. The skipped check only lets the switch be set ahead of the host's report, and only when the same approval, by the same person, just added the line. |
| A switch left on after a rolled-back policy starts the edge months later | It can start only once `runner.toml` has `edge = true`, which the root or an admin on the Policy tab adds, both of whom can also turn the switch. The pending state shows on the host's page meanwhile. |
| A protected project's host | `setupChangeAllowed` counts `host_edge` as a host change, so a guarded host asks for the passkey before any step runs, as v1.103 and v1.105 say. |
| Another web server on the host | The port check refuses and names it; nothing on the host is touched. |
| More data to the agent | Only the edge's state and the API's own sentence, to a requester who is an owner or admin. The page's route list is console only. |

## Tests

- API: `edge_on` without `host_id` refused; it adds `policy.edge`; the step is `already` when the switch is on; order after `host_policy`; done on an allowed host and the sync kicked; done ahead of the host's report only when this approval's policy step added the line, with the waiting sentence, then applied after a hello with the new policy; refused when the line is missing and no ticked step adds it; a taken port; `needs_root` then retry; protected host asks for the unlock; audit row with `via`; `detail.edge` in both reads; the page's fields, with another project's route in `routes`; several hosts once v1.105 is built.
- A test ties the level and touches table to the list of step kinds (the approval design's rule), so `host_edge` cannot ship without its row.
- MCP: argument checks, the body sent, the result and the description wording.
- Console: the row's states at phone width (can run, port taken, waiting, applied, failed and retry), three languages, the phone measuring script.
- Gates: those the path map selects (`go`, `db`, `console`; `CHANGELOG.md` is in group `all`).

## Rollout and rollback

One server release; no agent release, no migration, no order to keep. Rollback: the previous server image. A pending request that holds a `host_edge` step then fails closed on the older page (`parseSetupRequest`); the agent asks again. An edge turned on by an approval stays on, as if turned on by hand.

## Build

One default-model thread, one pull request (API, MCP, page), after the approval design's setup page (PR 288) and the several-hosts build are in dev, since all three change `/setup/[id]` and the setup code.

## Alternatives not chosen

- **A link kind of its own** ("edge request") with its own page and tools: one more link and tab, which is what Joe asked to end.
- **Wait inside Approve** until the host reports the new policy: holds the request for up to a minute and fails on a slow host.
- **A second tap** on the same page once the host has loaded its policy: simple, but the person has to come back to the page.
- **Fold it into the policy step** ("allow and start"): the page could no longer show, or let the person untick, the start by itself.

## As built

Choices made while building (2026-12-27); none changes D1 to D5:

- **A policy allowed in the same Approve.** The switch goes on ahead of the host's report only when the policy step that adds the line has just run in the same Approve call. A stored `done` on a later try does not count: then the host's own report does, so a policy change the host rolled back is refused with its reason.
- **The waiting sentence** ("waiting for the host to load its new policy") is worked out at each read from the running policy change. When that change does not hold, the edge stays `pending` with the host page's sentence for an edge that is not allowed.
- **`detail.edge` is null** when the host is gone or its edge cannot be read. The Approve that has already run still answers.
- **A switch that is on already.** Its step is `already`. The policy step that adds the line then says that the edge starts, with the same level, touches and address list as the edge's own row.
- **Several hosts** (`docs/spec-setup-several-hosts.md`): one edge step per host, last, each with its own address list. An offline host keeps its policy step and its edge step on the link for another try.
- **Lines only the host's root can add.** The edge step is sent with them and stays on the link. The title and the button do not count it, because this Approve cannot start it.
- **The order of the reasons** a row cannot run: the host was removed, a port is taken, the policy.
- **The address list** is read again after Approve. More than 3 fold into one line with the count, and how many belong to other projects. A list of more than 1000 reads "Could not be read" rather than showing a part.
- **MCP:** a `done` edge step says in `get_setup_request` whether the host serves, waits or failed, with the reason.

## Decisions for Joe

- **D1. One more step in the setup link, not a link of its own.** Recommended: yes.
- **D2. One tap also when the link adds the policy line.** The switch is set at once and the edge starts by itself when the host has loaded its new policy, usually within a minute. Recommended: yes. The other choice is a second tap on the same page.
- **D3. `edge_on` also asks for the policy line.** Recommended: yes, so an agent cannot ask for a step that can never run.
- **D4. The link's result shows the edge's state** (on and serving, waiting, or failed with the reason) to the agent that asked. Recommended: yes.
- **D5. Level Medium**, touching Host files and Programs, with the list of addresses that go live. Recommended: as written.

Decided (Joe, 2026-12-26 23:03Z): "Approve as written". D1 to D5 as recommended, with one tap also when the link adds the policy line.
