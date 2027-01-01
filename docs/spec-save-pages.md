# A page of its own for a link that saves a setting

Rev 1, 2027-01-01. **Waits for Joe's approval.** Defect Drainer `DEF-20270101-links-that-save-a-setting-should-open-a-aqup`; part 2 also settles `DEF-20261231-agents-send-people-to-the-policy-tab-to-xh4e`. Tier 3: a flow people see, and the arguments of an MCP tool. No api-v1 version, no migration, no agent change.

Joe, 2027-01-01, after saving a log limit from four links: "saved, but next better using a dedicated screen for save like approvals". And on 2026-12-31, about a link to the Policy tab: "this better comes with a dedicated approach screen instead of the screen in the normal page".

## Problem

Some links from an AI agent open a normal settings page with a change filled in. The person lands in the middle of a long page, has to find the change among everything else, and the page does not say what the change does in the way the approval pages do. The same change for four projects took four links and four saves.

| Link | Opens today | After this |
|---|---|---|
| `set_log_limit` | the project's Settings | a page of its own, for one or several projects (part 1) |
| `set_alert_settings` | the host's Alerts card | a page of its own (part 1) |
| `host_policy_snippet`, `check_readiness` (allow an image, a project or the edge) | the host's Policy tab | the setup page that exists, through `propose_setup` (part 2) |
| `set_routes`, `check_readiness` (assign a domain) | the organization's Domains | the same setup page (part 2) |

Links that only open a place, or a form in which the person types something (a registry login, a new domain), stay as they are.

## Part 1: two save pages

`/log-limit?project=<id>&project=<id>&days=30&hour=5` (`days=off` for no limit) and `/host-alerts/<host id>?enabled=…&mem=…&disk=…&cpu=…` (only the fields that change).

Both are built from the pieces of the approval pages (`ApprovalView`, `ApprovalGlance`, `ApprovalEffects`, `ApproveLinks`, and a row each in `ACTS`), so they look and behave like them, also in the compact view.

- **Shown:** the change as the title, its level, who it is for, what it touches, each project or field with its value now and the new one, what Save does, and one Save button. Values are facts, not fields. To choose another value, the person follows the link to the settings card.
- **Levels:** log limit: Medium, touches Programs and Data. Removing the limit: Low. Alerts: Low; turning them off: Medium.
- **Always in view for the log limit:** deleted lines do not come back; each app pauses for a few seconds at that hour, with the time zone; when the app is a database, the apps that use it pause too.
- **No Decline button:** nothing is stored before Save, so nothing waits for an answer. The page says to close it to leave everything as it is.
- **Save** uses today's routes, `PUT /v1/projects/{id}/log-limit` and `PUT /v1/hosts/{id}/alert-settings`, once per project or host, with the same rights, audit rows and protection as now. MCP sessions stay refused there.
- **Several projects:** up to 16 in one link, as in `propose_setup`. They are saved one after the other. A project that fails keeps its row with the reason, and Save then tries only those again. A project the person may not change, or that already has this limit, is shown as such and not sent.
- **Changed meanwhile:** before it saves, the page reads the values again. If one is no longer what the person saw, it saves nothing, shows the new values and says so.
- **The hour** is in the time zone of the person who saves, as on the card today. A project that keeps its hour keeps its zone.
- **A bad link:** a value that is missing, given twice or out of range gives one sentence and no Save button. Opening the page only reads. Other parameters are ignored.
- **Whose proposal:** the page can't know who made the link, so it says "The link filled this in", never that a certain agent asked.
- After Save, or when everything is already as proposed, the page says so and lists the values.

The cards in Settings and on the host stay for changes by hand. Their code for links goes away, with its texts. A link made before the upgrade opens the card with nothing filled in; the agent makes a new one.

### MCP

- `set_log_limit` takes `project_ids` (1 to 16) instead of `project_id`; one of the two is required, and `project_id` stays valid. With `project_ids` the result has one row per project (`project_id`, `project`, `current`, `proposed`, `changed`) and one `console_url` for those that change. With `project_id` the result keeps its shape.
- Left out, `hour` means each project's present hour, else 3 AM. If the projects then differ, the tool asks for `hour`, because one page shows one hour.
- `set_alert_settings`: only the address in `console_url` changes.
- `how_to`, both descriptions, `mcp/docs/design.md` and the skill `deploybot-mcp-tool` get the rule: a link for a change opens a page that shows only that change, never a settings page with the change filled in.

## Part 2: no more links to the Policy tab or to Assign

`propose_setup` already makes one link, with an approval page, for allowing an image or a project, for the edge and for a domain, and the agent can read the answer with `get_setup_request`.

- `check_readiness`: for these steps `next` names the `propose_setup` call with its values filled in, and `console_url` is left out, as for every step that has a tool.
- `host_policy_snippet` returns the lines for `runner.toml` and no `console_url`. Its description sends the agent to `propose_setup` first; it stays for hosts whose root manages the policy by hand.
- `set_routes`: the refusal names `propose_setup` only.
- The console's own buttons go on opening the Policy tab and the Assign dialog: there the person is already in the console.

## Contract diff

- **Before:** MCP `set_log_limit {project_id, days, hour?}`; `console_url` in the four tools above leads to settings pages.
- **After:** `set_log_limit {project_id | project_ids, days, hour?}`; `console_url` of `set_log_limit` and `set_alert_settings` leads to the new pages; `host_policy_snippet` and the named readiness steps have none.
- **Unchanged:** every `/v1` route, the database, the agent protocol, `propose_setup`.

## Alternatives not chosen

- **A stored request with Approve and Decline**, as `/setup` has: a table, routes and a contract version for two values that are not secret, and a request that can expire. Its gain is that the agent sees a Decline. `get_log_limit` and `get_alert_settings` already show whether the change was saved. `request_backup_storage` chose the same way.
- **The same settings page with everything else folded.** Less work, but not the screen Joe asked for.
- **Ticks for each project.** Left out until someone needs them: the agent can make a new link.

## Docs and assistants

In the same pull requests: `CHANGELOG.md`, `support/llms.txt`, `docs/log-retention.md`, `mcp/README.md`, `mcp/docs/design.md`, and all texts in English, Simplified and Traditional Chinese. On deploybot.dev the docs are compared with the change at the release.

## Tests

- MCP: both arguments and neither, 0, 1, 16 and 17 projects, the same project twice, differing hours, unchanged projects left out of the link, exact addresses, no address without a console origin; part 2: no Policy tab or Assign link in any result.
- Console: reading the address (valid, missing, twice, out of range, extra), each level, several projects, one that fails and is tried again, one without the right, one in a protected project, changed meanwhile, already as proposed, compact and full view, 390 px wide, light and dark, three languages. The cards still save by hand.
- Gates: the ones the path map selects.

## Rollout and rollback

One server release, no order to keep. Rollback: the previous image; links made in between then open a page that is not found.

Two pull requests: part 1, then part 2.

## Decision for Joe

- **D1. Build both parts as in the preview?** Recommended: yes.
