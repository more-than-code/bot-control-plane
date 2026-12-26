# A useful first page for new users (api-v1 v1.108, no migration)

Rev 1, 2026-12-26. **Approved by Joe on 2026-12-26** (decision card in the project thread, "Build it as shown"). Defect Drainer `DEF-20261226-console-a-new-user-lands-on-an-empty-pro-lljm` (requirement, P2). Tier 3: a user-visible flow and one new field in `GET /v1/me`. bot-control-plane only.

Direction from Joe, 2026-12-26 (project thread, by voice): "for current, the empty page landed for the signed-in users. Maybe we have to put some useful info … some tips or … how use the MCP tool or whatever you can think of", then "Not MCP only. So I'm just have a example. You can find out more".

## Problem

After sign-up a person lands on `/projects`: a heading, two buttons and "No projects yet." Nothing says what Deploybot is for, what to do first, that an AI agent can do the work, or how to join a team that is already here.

## What the person sees

While they have no projects, `/projects` shows a welcome page instead of the empty table.

![Phone](images/new-user-page/phone.png)
![Desktop](images/new-user-page/desktop.png)

1. **Welcome to Deploybot.** "Run your apps on your own servers, and see how they are doing."
2. **First steps.** Create a project (with the page's one main button, New project), add a host, deploy your app. One short line each. After step 1 the new project opens on its Hosts tab, where the Add a host guide is already open, so step 2 continues there without a change.
3. **Or ask your AI agent to do it.** The MCP address and the Claude Code command, each with Copy, then three example requests with Copy. One sentence says the agent signs in as the person, and that host access, logins and secret values still wait for their approval.
4. **Good to know.** Joining a team (ask for an invite link), emails about host problems, adding a passkey, and help (docs and the support address).

The page goes away by itself when the person has a project, by creating one or by opening an invite. There is nothing to dismiss and nothing is stored.

The agent part is useful later too, so the same block also sits at the top of **Connected apps** (`/account/apps`), always.

## Rules

- Shown only when the project list was read and is truly empty. When it could not be read, or rows were left out, the page is today's list with its message: a person with projects never sees "Welcome".
- A person who may not create a project (a member of organizations, admin of none) sees "Ask an org admin to create a project." in step 1, as today.
- "Hear about problems" shows only when the server sends those emails (`problem_emails.available`).
- The agent part shows only when the server names its MCP address. A self-hosted server shows its own address, never ours.
- New organization leaves this page: the header's organization menu already has it, and a new account already has one. A link that opens New organization filled in keeps working here.
- Text in English, Simplified and Traditional Chinese. The example requests are translated; addresses and commands are not.
- Built from the kit pieces already adopted (`card`, `copy-button`, `page-header`, `button`). No new dependency and no new shared component; the agent block is one local component used in two places.

## Contract: api-v1 v1.108

`GET /v1/me` gains `"mcp_url"`: string, always present: the configured `BOT_API_MCP_RESOURCE`, the address MCP clients connect to; `""` when it is not set. Every session kind gets it. The address is public already.

| | Before | After |
|---|---|---|
| `GET /v1/me` | no `mcp_url` | `mcp_url`: string, `""` when unset |

Additive. An older console ignores it. A newer console on an older API gets no field and hides the agent part. The console accepts only an `https:` URL without credentials, quotes, spaces or shell characters (`http:` for loopback only), because the value goes into a command people paste.

## Decisions

| # | Question | Recommendation |
|---|---|---|
| D1 | A page of its own, or in place of the empty list? | In place: new users already land there, and it leaves by itself. |
| D2 | Tick the steps off as they are done? | No. The page ends at step 1 and the project page continues. Add it if people get stuck later. |
| D3 | Where do the MCP address and command come from? | The API's own setting, so self-hosted servers are right too. A fixed address would need no API change but would be wrong for them. |
| D4 | Keep the agent part reachable afterwards? | Yes, on Connected apps. |

Not in this spec: a guided tour, sample projects, a video, and a link to the public demo (when that is live, a link can join "Need help?").

## Acceptance

- A new account with no projects sees the page in all three languages, light and dark, with no sideways scroll at 320 px and 44 px controls on a phone.
- Copy puts the exact address, command or request on the clipboard.
- With one project, a failed read, or omitted rows, today's list shows.
- With `mcp_url` empty, missing or refused, there is no agent part on either page. Without problem emails, that tip is missing.
- An org member who may not create projects sees no New project button.
- The filled-in New organization link still opens its dialog.

## Tests and rollout

- API: `GET /v1/me` with the setting set and unset, for a console session and a delegated one.
- Console: which view shows for each state above; the address check, with bad values; the text parity test for the languages; the component and kit guards.
- Screens on a phone and a desktop in the pull request.
- One code PR into `dev`: API field, console, `docs/contract-status.md`, `console/docs/design.md`, `CHANGELOG.md`. No setting to add on the hosted server, no release order. Rollback is the previous image.
