# Agents add and verify a domain; the person approves who may use it (api-v1 v1.94)

Rev 1, 2026-12-25. **Approved by Joe on 2026-12-25** (decision card in the project thread, "Only which project gets the name": "The agent adds and verifies the domain itself; you open one link and tap Approve to assign it. Approves the spec as written."), so D1 to D4 as recommended. Defect Drainer `DEF-20261225-let-agents-verify-and-assign-a-domain-th-bwyg` (requirement, P2; related `dcae`, `3zrs`, `7dkk`). Tier 3: it opens two api-v1 routes to agent (delegated) sessions and changes who does a step that was the person's. bot-control-plane only: no migration, no console change, no agent-protocol change, no bot-agent PR.

## Problem

Putting `ops-mcp.tutored.app` live on 2026-12-25 took one DNS record and three console steps. The agent could write the DNS record itself. Joe had to open the console to add the domain, press Verify, and save the assignment.

| Step | Today over MCP |
|---|---|
| Add the domain (this makes the TXT value) | Console only |
| Write the TXT record | The agent, when it has a DNS tool |
| Verify | Console only |
| Assign a name to the project | `propose_setup` with `domain_id` and `domain_pattern`: one link, one Approve (v1.76). It already works for an existing project with no host. |
| Route it | `set_routes`, then `confirm` |

Joe, 2026-12-25 (voice, as the Tutored Ops project recorded it on the item): "maybe one next step is the approve page, approve screen. For me. So I don't need to click the button myself."

The assign half of that page exists. The agent did not get to it, because the domain has to be verified first and because `set_routes` and `check_readiness` answer "assigning a domain is console only" with a link to the Assign dialog, never naming `propose_setup`.

## Proposal

The agent adds and verifies the domain itself. The person approves one thing: which project may use which name.

```
agent (MCP)                                        person (phone)
add_domain ops-mcp.tutored.app   -> TXT record
writes the TXT record (its DNS tool, or asks)
verify_domain                    -> verified
propose_setup (project, domain_id, "@") -> link
                                                   opens the link: "Assign ops-mcp.tutored.app"
                                                   taps Approve
set_routes, confirm              -> live
```

Why the line sits there:

- **Adding grants nothing.** A `pending` domain is a row with a public TXT value. No route can use it, and other organizations can still add and verify the same name.
- **Verifying proves something the DNS already says.** It succeeds only when the zone's owner published this organization's value. A verified domain with no assignment still allows no route. Verifying again is what the daily check does by itself.
- **Assigning is the grant.** It decides which project may receive traffic for a name, and from then on `set_routes` needs only the agent's own `confirm`. So this is the step to show a person.

## Answers to the item's open questions

| Question | Recommendation |
|---|---|
| Should adding a domain be supported too? | **Yes, directly.** Without it verifying alone saves nothing: the TXT value exists only once the domain is added. |
| Which role? | **Owner or admin of the organization, as in the console.** A domain belongs to the organization, so a project admin is not enough. The agent acts as its user, so it can never do more than that person. |
| Is `confirm` enough for assigning? | **No, keep the person's approval** through `propose_setup`. The agent calls `confirm` itself, so it guards against mistakes and not against an agent misled by a web page or a log line. |

## Contract diff (api-v1 v1.94, additive)

| Route | Before | After |
|---|---|---|
| `POST /v1/orgs/{id}/domains` | delegated session: `forbidden` | allowed (`delegatedAllow`), same owner or admin rule, body and answer |
| `POST /v1/orgs/{id}/domains/{domain_id}/verify` | delegated session: `forbidden` | allowed (`delegatedAllow`), same rule and answer |
| `PUT …/domains/{domain_id}/assignments` | `forbidden` | **unchanged** |
| `DELETE …/domains/{domain_id}` | `forbidden` | **unchanged** |
| `POST /v1/orgs/{id}/setup-requests` and its approve route | | **unchanged** |

Also new:

1. Verify's `conflict` for a record that is not there yet carries a payload `{"txt_found":false,"txt_name","txt_value"}`. Code and message stay the same. It lets MCP tell "not there yet" from "verified by another organization" without reading the message.
2. Limits, for delegated sessions only, so the console behaves as before:
   - An add is refused with `conflict` when the organization already has 20 `pending` domains; the message says to verify or remove some. The count is read just before the insert, so two adds at once can pass it by one, which is harmless.
   - Adds and verifies together: 10 a minute per user, else `rate_limited`. Each verify makes a DNS lookup of up to 10 seconds.
3. Audit actions stay `domain.add` and `domain.verify`; `via` already says whether it was the console or an agent. A refused limit is not audited, as for the registry lookups.

A client that relied on the refusal has nothing to do. Contract text for `docs/contract-status.md`: one sentence, in the code PR.

## MCP

**`add_domain`** `{org_id, name}`. Marked as a change (every tool is either read-only or a change), idempotent.

- `name` is a lowercase domain name of at least two labels (the API's rule).
- Calls `POST …/domains`. Returns the domain as `list_domains` shows it: `id`, `name`, `status`, `txt_name`, `txt_value`, `next`.
- When the organization already has that name, it reads the list and returns the existing domain with `"already": true`, so a retry is safe. The TXT value never changes.
- The description says: call `list_domains` first. A name under a domain that is already verified needs no add, only `propose_setup`. It also says who may use it, that nothing is reachable yet, and that `verify_domain` comes after the TXT record.

**`verify_domain`** `{org_id, domain_id}`. Marked as a change, idempotent, open world (it reads public DNS).

- Calls `POST …/verify` once and returns the domain with `"verified": true` or `false`.
- "Not there yet" is a normal answer, not a tool error: `verified: false`, the exact record, and "DNS changes can take a few minutes; try again in a minute or two". A DNS failure (`unavailable`) and a name another organization holds (`conflict`) stay errors.
- The tool does not wait or poll.
- On success `next` names `propose_setup` with the `domain_id`.

**Wording changes**, so that the agent finds the one-tap path:

- The server instructions list "assigning domains" as the person's step, no longer "domains".
- `list_domains`: the description, each `next` and the empty-list text name `add_domain`, `verify_domain` and `propose_setup`. Only assigning by hand and deleting are called console steps.
- `set_routes`, refusing a name under a verified domain that is not assigned: the sentence gives the ready `propose_setup` arguments (`org_id`, `project_id`, `domain_id`, `domain_pattern`) first. The Assign link stays as the second way.
- `set_routes` and `check_readiness`, for a name under no verified domain: name `add_domain` first. The Domains page link stays, for a person who prefers it or an agent whose user is not an owner or admin.
- `check_readiness` fix `assign_domain`: the same `propose_setup` arguments.

The links for `dcae` are being fixed in another thread and touch the same sentences. Whichever PR reaches `dev` second merges the other's wording.

## Rules and docs to change in the code PR

- `AGENTS.md`, the `deploybot-api-change` and `deploybot-mcp-tool` skills: "domains" in the list of the person's steps becomes "assigning and deleting domains".
- `mcp/docs/design.md`, `mcp/README.md`, `api/docs/design.md`, `console/static/llms.txt` ("There is no MCP tool for verifying a domain"), `docs/contract-status.md`.
- `CHANGELOG.md`: "Agents can add a domain and check its DNS record. You only approve which project may use it, with one link. MCP: `add_domain`, `verify_domain`."
- deploybot-site `static/llms.txt` has the same sentence. The site states what the latest release does, so that is a small PR of its own once this is released.

## Security

| Threat | Answer |
|---|---|
| A misled agent adds and verifies a domain an attacker owns | It can, and nothing follows: no project may use it until the person approves an assignment, and the page shows the full name. |
| A misled agent proposes a harmful assignment | Same as today (v1.76): only the person who asked can approve, on a console page that a delegated session cannot call. |
| Taking a name from another organization | Unchanged: needs that zone's DNS, and a verified name belongs to one organization. |
| A lapsed domain becomes verified again with its old assignments | Only when the TXT record is back, which the daily check does today without anyone. |
| Filling the list, or using the server for DNS lookups | 20 pending domains, 10 calls a minute. The lookup is always the TXT record of `_deploybot.<a stored name>` through the server's own resolver. |
| Telling whether another organization uses Deploybot for a name | The same `conflict` the console gives today, now under the rate limit. |

## Alternatives

- **A. One approval page for add, verify and assign.** The agent proposes all three, gets a TXT value with the link, and one Approve runs them. The person's taps are the same, one. But a DNS record that has not spread yet fails in the person's hand and asks for a second tap; the TXT value has to live in the request and outlast it when it expires after 24 hours; and it needs two new steps in the setup request, its page and three languages. It would show the person two steps that grant nothing.
- **B. The agent assigns too, with `confirm`.** No tap at all, and it is what the item first asked for. An agent misled by text it reads could then point any verified name of the organization at any of its projects, alone. Possible later as a setting an organization turns on, if the one tap proves annoying.
- **C. Change nothing but the links (`dcae`).** Leaves three console steps.

## Out of scope

- Deleting a domain over MCP. A mistyped pending domain is removed on the Domains page.
- Writing DNS records. The agent uses its own DNS tool or asks.
- Several names in one `propose_setup`. A second request for the same project replaces the first, so two names take two approvals, or one wider pattern. Worth its own item if it comes up.

## Tests

- API: both routes move to the allowed list in `delegated_routes_test.go`; assignments and delete stay refused. As a delegated session: owner and admin allowed, org member and outsider refused; another organization's domain id is `not_found`; the 21st pending add and the 11th call in a minute are refused, and the same calls from the console are not; verify found, not found (payload), DNS failure, taken; audit `via`.
- A delegated add and verify leaves `set_routes` refused until a setup request is approved in a console session, then allowed: the whole flow in one test.
- MCP: arguments, the paths called, `already`, `verified: false` as a normal result, `next` per state, the `propose_setup` arguments in the refusal and in the readiness fix, with and without a console origin; annotations; tool count.
- Gates: `go` and `db` from the path map, `console` because `CHANGELOG.md` and `llms.txt` change.
- After the release: one real name put live with a single tap.

## Rollout and rollback

One server release, no migration, any order with the agents. Rollback: the earlier server refuses both routes again. Domains added or verified in between stay valid, since they are ordinary rows.

## Decisions for Joe (all decided 2026-12-25, as recommended)

- **D1. What does the person approve?** Recommended: only the assignment; the agent adds and verifies by itself. Otherwise A (all three on the page) or B (nothing, the agent confirms).
- **D2. Who may?** Recommended: owners and admins of the organization, as in the console.
- **D3. Limits.** Recommended: 20 pending domains per organization and 10 calls a minute per user, for agents only.
- **D4. Deleting stays in the console.** Recommended: yes.
