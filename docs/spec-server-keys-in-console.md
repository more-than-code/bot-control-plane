# Saving the server's own keys in the console (api-v1 v1.118)

Rev 2, 2026-12-27 (rev 2 answers the security review on PR #325: a passkey check that names its purpose, the host winning by group, the pair proven in the form, a wider rule for later settings). **Approved by Joe on 2026-12-27** (decision cards in the project thread: "Server settings page", then "Approve as written", after the security review approved rev 2). Defect Drainer `DEF-20261227-save-the-server-s-own-keys-in-the-consol-55me` (requirement, P3). Tier 3: new routes, a migration (0074) and a change to a console page. bot-control-plane only; no agent-protocol change and no bot-agent PR.

Direction from Joe, 2026-12-27 (project chat, by voice, about the sign-up robot check's secret): "can we just save this … where the MCP generated deep link saved into the settings of the Deploybot project?" and "Since we already protected the Deploybot project, so we can save the secrets in settings like other projects did."

## Problem

Deploybot's own server reads its settings from a root-owned file on its host (`/etc/deploybot/*.env`, `runner.toml` `host_env_files`). A new key, such as the Turnstile secret of the robot check, means pasting a block as root on the host. Joe wants a link and his passkey instead, with no terminal (the standing "computerless" requirement, 2026-11-25).

The project's settings cannot take the key today. The root helper refuses any env from Deploybot (`env`, `secret_env`, `env_sets`) on an entry that has a host env file (agent-protocol v1.26, bot-agent `docs/spec-host-env-run-pin.md`, H3). That rule protects something real: anyone who may deploy the entry could add a setting the file does not hold, such as `HTTPS_PROXY`, and read the server's outbound traffic, which carries the file's secrets. A list of forbidden names cannot cover every such setting.

## Two ways, compared

| | A. The owner's Server settings page (recommended) | B. The project's env sets |
|---|---|---|
| What Joe does | Opens a link, types the key, passes his passkey | Opens a link, types the key; then an unlock with his passkey before the deploy |
| Who may save a key | The server's owner only, with a fresh passkey check for each save | Owners and admins of the Deploybot project, during an unlock |
| Root step on the host | None, ever | One edit of `runner.toml` for each new key name (an allowlist `host_env_extra_keys`, the only safe form), so a terminal comes back with every new key |
| The rule that guards the host file | Untouched | Loosened, in the root helper (Tier 3 in bot-agent), plus a new agent release and an upgrade of us1 |
| Path of the value | Stays inside the API and its database, sealed | API, then the agent on the host, then the helper, then the container |
| Other self-hosted servers | Works however the server is run (systemd, Docker, Deploybot) | Only for a server that Deploybot itself deploys |
| Fits "like other projects" | The same link, form and passkey; another page | Yes, the same page |

Recommended: A. The rest of this spec describes A. If Joe chooses B, this spec is replaced by a bot-agent spec for `host_env_extra_keys`.

## What stays on the host, always

A setting may be saved in the console only when a wrong or stolen value cannot (1) stop the server from starting, (2) let someone sign in as another person or read their mail, (3) open the stored secrets, (4) decide where the server sends data or which host it calls (an address, a proxy, `BOT_FEEDBACK_URL`), or (5) weaken a guard (a limit, a cap, an off switch). The robot check is the one accepted case of (5): clearing it turns a guard off, which takes the passkey and leaves an audit row and a bell notice, and the hard limits behind it stay. So these stay in the host's file and the console never writes them:

| Setting | Why it stays |
|---|---|
| `DATABASE_URL`, `BOT_API_MIGRATE_DATABASE_URL` | Needed before the database, where saved values live, can be read |
| `BOT_SECRETS_KEY`, `BOT_SEAL_KEY` | They open the saved values themselves; needed to recover a server from a backup |
| `BOT_API_LISTEN`, the origins, `BOT_API_TRUSTED_PROXY`, `BOT_API_SERVER_HOST` | A wrong value takes the console away, and with it the way to fix the value |
| Google and GitHub sign-in apps, `BOT_API_ACCOUNT_SALT`, `BOT_API_OAUTH_REDIRECT_URIS` | They decide who a person is |
| `BOT_API_RESEND_API_KEY`, sender and reply-to | Whoever holds the mail account reads sign-in and reset emails |
| `BOT_API_MCP_CLIENT_SECRET`, every `BOT_MCP_*` | The MCP server is another process with no database; both sides must hold the same value |
| Connect GitHub app, registry and agent settings | Not asked for; they can join the list later by the rule above |

## What the owner gets

**The first list of settings that can be saved** (D2):

- The robot check: `BOT_API_TURNSTILE_SITE_KEY` and `BOT_API_TURNSTILE_SECRET_KEY`, saved together.
- `BOT_API_AGENT_RELEASE_WEBHOOK_SECRET`.

**On the Server settings page** (`/server-settings`, owner only, api-v1 v1.102), each of these rows gains an action:

- **Not set**: "Set". A form asks for the value (for the robot check, both keys). Save asks for the passkey.
- **Set in the console**: "Replace" and "Clear", each behind the passkey. The value is never shown again, as for every secret on this page.
- **Set on the host**: no action, and the words "Set on the host". The host's file wins, for the whole group (D3).

After a save the row says "Saved. In use after the server restarts." until the running server has read it (D5).

**The link.** `/server-settings?set=robot-check` (or `?set=agent-release-webhook`) opens the form directly, without loading the list, so the owner passes the passkey once, at Save. An agent gives Joe this link; it holds no secret and no token. A person who is not the owner sees the console's "not found" page, as today.

**Checks at Save.** Both robot check keys are present; no line break or control character; at most 512 bytes. The form proves the pair: it shows the Turnstile box with the typed site key, and the save carries the box's token, which the API checks with Cloudflare against the typed secret and the console's own host name. So a site key that does not belong to the secret, or keys from a widget made for another site, are refused with "Cloudflare did not accept these keys". When Cloudflare cannot be reached, the save is refused and nothing changes. The form says where the keys come from (the owner's own Cloudflare account, the widget for this console's address). Saving needs stored secrets to be on (`BOT_SECRETS_KEY`); without it the form says so.

**A saved value can never stop the server.** At start the API reads the host's file first, as today, then the saved values, by group: if the host sets any name of a group, in its plain or its `_FILE` form, the whole group is the host's and the saved one is not used ("Saved, but not in use", reason `host`). The server therefore never runs with one key of a pair from each place. A saved value that cannot be opened (another secrets key after a restore) or that fails the usual checks is skipped with one log line without the value, the feature stays off, and the page shows "Saved, but not in use" with the reason.

## Decisions

| # | Question | Recommendation |
|---|---|---|
| D1 | Where the key is saved | The owner's Server settings page, sealed in the database (A above). |
| D2 | Which settings | The robot check pair and the agent release webhook secret. A later setting joins by the rule in "What stays on the host", in its own reviewed change. |
| D3 | A setting present in both places | The host wins, by group: when the host sets any name of a group (the `_FILE` form counts), the console refuses to save that group and a value saved earlier is not used. Root keeps the last word, existing servers behave exactly as before, and there is never a question of which value is in use. To move a setting to the console, remove its line from the host's file first. |
| D4 | The passkey | A fresh single-use check for each save or clear, with no grace time: the 5-minute check of v1.81 neither counts nor is set. Each check names its purpose (`read`, `save` or `clear`, and for the last two the group), and the server refuses a check made for one purpose when it is offered for another, as protected projects do (their D13). So the check given to open the page can never carry a save. Saving needs a passkey; an owner without one is sent to add one first, as on the page today. |
| D5 | When a saved value takes effect | At the server's next start, like every other setting. On us1 an agent restarts the API after an unlock of the protected project. The other choice, applying it at once, saves that step but means rebuilding live parts of the running server; not worth it for something done a few times a year. |
| D6 | Agents | No MCP tool. Every route is refused to agent (MCP) sessions, the owner's included. The link is a fixed address, named in `api/README.md`. |
| D7 | Telling the owner | An audit row and a bell notice for each save and clear, with the setting's name and never its value. No email in the first version. |
| D8 | Protected projects | The routes change no project, so they carry a named exemption from the protected-project guard. The owner check plus a fresh passkey is the stronger test. |

## This reopens a decision

`docs/spec-server-settings-page.md` D4 says the page never changes a setting, because "a console that could write it would let a stolen console session change the server's keys". Joe's ask of 2026-12-27 reopens that. The answer here keeps D4's purpose: a stolen session, an unattended browser or an agent cannot save anything, because each save needs the owner's passkey at that moment, and the settings whose change would matter most (the table above) stay out of the console's reach. D4 gets a note that points here.

## Who can read or change a saved key

| Who | Can |
|---|---|
| The owner, with their passkey | Save, replace and clear the listed settings. Never read a value back. |
| The owner's stolen session, without the passkey | Nothing here |
| Any other person; any agent session | Nothing: 404 and refusal, as on the page today |
| Someone who can write the database but lacks the secrets key | Delete a saved value (the feature goes off at the next start), or put back an older sealed value of the same setting, such as a secret that was replaced. Accepted for these two settings: an old Turnstile or webhook secret opens nothing, and a leaked one is also revoked at its provider. Cannot read a value and cannot plant one: each value is sealed with its setting's name as associated data, so a value moved from another row or table does not open. |
| Root on the host | Everything, as today |

A person holding the owner's session and passkey could clear or change the robot check and the webhook secret. That turns the robot check off or breaks the release notice; it opens no account and no secret. The list in D2 is kept short for this reason.

## Contract (api-v1 v1.118)

- `POST /v1/server-settings/challenge` gains an optional body `{purpose, group}`: `read` (the default, today's behaviour), `save` or `clear`, the last two with a group (`robot-check`, `agent-release-webhook`). The challenge is kept with its purpose and group and is good for exactly that call, once.
- `POST /v1/server-settings/save` `{credential, values: {"<NAME>": "<value>", …}}`: owner, a fresh check made for `save` and this group, `delegatedDeny`. Exactly the names of one group; the robot check also carries `proof`, the Turnstile box's token. Answers the same body as `read`. Refusals: `not_found` (not the owner), `validation` (unknown name, a name not in the list, half a pair, bad value, a value the provider refused), `conflict` (the group is set on the host, or the owner has no passkey), `unavailable` (stored secrets off, or the provider unreachable).
- `POST /v1/server-settings/clear` `{credential, group}`: the same rules, with a check made for `clear` and this group.
- `read` and both new answers: each setting gains `origin` (`host`, `console` or absent), `editable` (in the list and not set on the host) and `pending` (`restart` when saved after the server started, `unused` with a `reason` code when skipped at start: `host`, `unreadable` or `invalid`).

## Storage (migration 0074)

`app.server_settings`: `name text primary key` (checked against the list by the API), `sealed bytea not null`, `saved_by uuid`, `saved_at timestamptz`. Grants: `deploybot_api` select, insert, update, delete; a test runs the store code as that role. `saved_by` becomes null when that account is deleted. When `BOT_SECRETS_KEY` is changed, saved values are sealed again together with the other stored secrets; where that step is done by hand, `api/README.md` says to save them again. The down migration drops the table.

## What does not change

- A server that saves nothing in the console starts and runs exactly as today. No setting moves by itself.
- The host env file, `runner.toml` and the root helper. bot-agent is untouched.
- The MCP server and its settings.
- What the page shows: secrets stay Set or Not set.

## Acceptance

1. As the owner, with the passkey, the robot check pair can be saved from `?set=robot-check` with one passkey prompt; after a restart the robot check is on.
2. A save without a fresh check, with a used challenge, with a check made to open the page or for another group or purpose, by an owner without a passkey, from an agent session or from a person who is not the owner changes nothing (404 or refusal), each tested.
3. A group the host sets, even by one name or by a `_FILE` form, cannot be saved; a name outside the list cannot be saved; half the pair, or a pair whose proof Cloudflare refuses, cannot be saved.
4. A saved value that cannot be opened does not stop the start; nor does a saved pair when the host's file later gains one of its names: the saved pair is not used, the start succeeds, and the page says so in both cases.
5. No value appears in an answer, a log line, an audit row or a notice (a test saves a marker value and searches all of them).
6. A sealed value copied to another setting's row does not open.
7. The route walk test covers the new routes with their named exemption; `delegated_routes_test.go` lists them as denied.
8. English, Simplified and Traditional Chinese texts; the form works on a phone at 390 px.

## Build

After approval, by a build thread on the default model: PR 1 the store, migration, routes and start-up read; PR 2 the page. Docs in the same PRs: `api/README.md`, `docs/containers.md` ("Secrets"), `docs/contract-status.md`, `CHANGELOG.md`, the note on `spec-server-settings-page.md` D4, and one sentence on the site's Security page at the release. Then Joe saves the robot check keys by the link, and the robot check thread asks for the unlock, restarts the API and tries it with the real Cloudflare.
