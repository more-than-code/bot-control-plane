# Spec: list an org's domains and their pending steps over MCP (api-v1 v1.82)

DD 3zrs. Joe gave the direction on 2026-12-17 ("Go ahead" on building it for the next release). This spec waits for Joe's approval of the contract change below.

## Goal

An agent setting up a site can read an org's domains, each with its state and the exact DNS TXT record to add, without opening the console in a browser. On 14 Dec the Tutored Ops agent had to read the Domains page in Chrome to learn the TXT record for tutored.app.

Out of scope here: adding a domain from MCP (the owner's 14 Dec note on 3zrs). It needs a proposal step the person approves, like `propose_setup`, and comes as a later step of 3zrs. Verify, assign and delete stay console only.

## Contract change (api-v1 v1.82)

Before (v1.35 item 1 and item 7): all domain reads and writes are console only; a delegated (MCP) session gets `forbidden` on every `/v1/orgs/{id}/domains` route.

After:

| Route | Delegated session | Role | Body |
|---|---|---|---|
| `GET /v1/orgs/{id}/domains` | allowed (`delegatedAllow`) | org owner or admin, unchanged | unchanged |
| `POST /v1/orgs/{id}/domains` | `forbidden`, unchanged | | |
| `POST …/domains/{domain_id}/verify` | `forbidden`, unchanged | | |
| `PUT …/domains/{domain_id}/assignments` | `forbidden`, unchanged | | |
| `DELETE …/domains/{domain_id}` | `forbidden`, unchanged | | |

Additive for clients: no field, status or route changes. A client that relied on the read being refused to MCP has nothing to do.

Why the read is safe for a delegated session: the session acts as the same person, and the role check (org owner or admin) is unchanged. The fields are the domain names, their state, the assignments (project ids and names of the same org, which `list_projects` already shows that person) and the TXT record, which is published in public DNS by design and proves control only to whoever can write that zone. Nothing in the body is a secret.

## MCP: new tool `list_domains`

- Args: `org_id` (uuid, required). Strict schema.
- Calls `GET /v1/orgs/{id}/domains`. Read-only; does not contact any host.
- The result is rebuilt, never passed through. Per item: `id` (uuid), `name` (lowercase DNS name), `status` (`pending`, `verified` or `lapsed`; any other value drops the item), `txt_name` (must equal `_deploybot.<name>`), `txt_value` (`deploybot-verify=` and 16 to 128 base64url characters; it is not run through the token redaction, since the agent must copy it exactly), `verified_at`, `last_check_at` (RFC 3339 or null), `assignments` (`project_id`, `project_name` through `publicString`, `pattern` by the v1.52 rule, and `name`, the pattern written out), and `next`, one sentence:
  - `pending`: add the TXT record `txt_name` = `txt_value` at the domain's DNS provider, then ask the person to Verify it on the Domains page (console_url).
  - `lapsed`: the last check did not find the TXT record; add it again, then ask the person to Verify (console_url). New routes under it are refused until then.
  - `verified` with no assignment: assign it to a project with `propose_setup` (`domain_id`, `domain_pattern`), which the person approves, or the person assigns it on the Domains page.
  - `verified` with assignments: `set_routes` can use hostnames under it in the assigned projects.
- Top level `console_url`: the org's Domains page (`orgDomainsURL`), empty without a console origin.
- Summary: `N domains` with a preview of `name (status)`, then the next steps. With no domains: an org owner or admin adds one on the Domains page.
- Errors: a project member who is not an org owner or admin gets the API's `forbidden`, as for `list_hosts` with `org_id`.

`list_routes` (empty project) and the readiness `verify_domain` next step name `list_domains` so the agent learns the TXT record without a browser.

## Tests

- API: `delegated_routes_test.go` lists the GET as allowed; the four writes stay in the delegated-deny list; a delegated read of the list answers the items.
- MCP: args validation, path called, item rebuild (bad status, bad txt fields, bad pattern dropped), `next` per state, `console_url` with and without an origin, the tool count and the read-only annotation.

## Rollback

Revert the PR. No migration, no agent change.

## Docs

`docs/contract-status.md` gets the v1.82 sentence; `mcp/docs/design.md` gets the tool row; `CHANGELOG.md` a bullet. The frozen contract copy is updated by Main Dev at release.
