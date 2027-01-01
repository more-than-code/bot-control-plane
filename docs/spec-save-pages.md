# A page of its own for each link that saves

Rev 1, 2027-01-01. Defect Drainer `DEF-20270101-links-that-save-a-setting-should-open-a-aqup` and `DEF-20261231-agents-send-people-to-the-policy-tab-to-xh4e`. Tier 3 because it changes pages people see. No api-v1 version, no migration, no agent change.

Joe, 2027-01-01, after saving a log limit for four projects through four links into Settings: "saved, but next better using a dedicated screen for save like approvals", and: "Let product kit designed since it's really universal. Any saving from agent tool should using a dedicated screen instead of the general one, which is not easy to locate, to find." The screen is Product Kit's `SaveCard` (web v0.102.0); these words are the direction this is built on.

## Problem

Some MCP tools only propose a change, and the person saves it. Their links opened a general page (a project's Settings, a host's page, its Policy tab, an organization's Domains) with the change filled in somewhere on it. On a phone the person has to find it, and nothing says what saving does.

## The rule

A link that an agent hands out for a change opens a screen with only that change: an approval page when a request waits on the server, a save page when nothing does. A new tool follows it too (skill `deploybot-mcp-tool`).

## The save pages

| Page | Made by | Parameters |
|---|---|---|
| `/save/log-limit` | `set_log_limit` | `days` (7 to 365, or `off`), `hour` (0 to 23, only when the agent named one), `project` once or more, at most 16 |
| `/save/alerts` | `set_alert_settings` | `host`, and only what changes: `enabled` (`on`, `off`), `mem`, `disk`, `cpu` (a number or `default`) |

- The page stands alone, as the approval pages do: the act as its title, its level and what it touches, who it is for, the value now and the new one, what saving does, one button, and a link to the normal page with the same change filled in, for another value.
- **Anyone can make such a link.** So the page never says who made it. Every value is checked, and one that is missing, given twice or out of range makes the whole link invalid: nothing is left out silently. Level, touches and effects come from the product's own table (`approval-pages.ts`), never from the link. Names are shown as text, with hidden characters as codes.
- Opening a page only reads, and nothing at all for an invalid link or for a place the person may not change.
- Save reads the value once more. If it is not the one the person saw, nothing is sent and the page shows the new one. A value that could not be read counts as not seen. A protected project asks for the passkey, and so do the alerts of a host that runs one; both pages say so.
- Several projects are on one page, each with a tick and a result of its own. They are saved one after another, so one that fails does not stop the others. What is already so, or what the person may not change, has no tick.
- Without an `hour` each project keeps its own, or gets 3 AM in the person's time zone. An hour a project already has keeps its time zone; with several projects the page names each one that keeps another time zone than the rest.
- A log limit is High: what it deletes is gone for good, and apps pause. Turning a host's alerts off is Medium: nobody hears of its problems. The rest is Low.

`set_log_limit` takes `project_ids` beside `project_id`, and leaves projects that have the limit already out of the link. Its answer for one project stays as it was.

## Links that had an approval page already

`check_readiness`, `host_policy_snippet` and `set_routes` linked to the Policy tab and the Assign dialog, although `propose_setup` asks for the same on one approval page. They now name that call instead, with every value, and carry no link for it:

- `check_readiness` puts deploy access, images, the project, the edge and the domain name of one host into one `propose_setup` call. On a host whose policy only its root can change (`managed` false) the lines for root stay, and the other steps go into the call.
- `host_policy_snippet` has only the lines for root, and says to try `propose_setup` first.
- `set_routes` names the `propose_setup` call for an unassigned name.

The links themselves (`policy.*`, `domains.assign`, `alerts.*`, `log.*`) keep working for the console's own buttons and for links in old chats.

## Not in this change

Links where the person types something keep their page: a registry login, a value or a file of an entry, a database's address, a new organization, the Add domain form.

## Tests

`console/tests/save-links.test.ts` (parsing, reading, changes, saving, the pages in three languages, and that every page in `mcp/internal/tools/save_links.go` exists and stands alone), `approval-pages.test.ts` (level and touches), `mcp/internal/tools` (links, one call per host, root-only hosts, several projects).
