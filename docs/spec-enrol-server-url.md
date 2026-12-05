# Enrol server URL without hand-editing (api-v1 v1.71)

Rev 1, 2026-12-05. Approved by Joe 2026-12-05 ("yes": scope (a), and the recommended answers to decisions 2–4). DD `DEF-20261205-hosted-enroll-server-url-placeholder-fri-z7s4` (requirement, P2). Tier 3: an api-v1 field, an MCP result and a console flow. No migration, no agent-protocol change, no installer change.

Pairs with: the browser-approved enrolment spec (`docs/spec-host-enroll-approve.md`, DD `…-d89t`, api-v1 v1.70), and the short agent enrol runbook (DD `…-fc8w`) that moves the agent steps out of bot-agent `docs/install.md`.

## Problem

An AI agent preparing a host follows install.md "Enrol with an AI agent". Step 6 hands the person `install.sh enroll --server '<server URL>' --runner` and must leave `<server URL>` as it is unless the person pasted the console's instructions (which carry the URL). In a chat- or voice-first session the person asks the agent to prepare the host **before** opening the console, so they get a command they have to edit by hand. On pi0 (2026-12-05) Joe had to ask the agent to fill it in.

What exists today:

- The API knows the URL: `BOT_API_AGENT_WS_URL`, used only in the join-token `install_command`.
- The console shows the enrol command with the real URL, and puts it in the agent instructions, but only on the card shown **after** a join token is made.
- `llms.txt` names the hosted console and MCP URLs, not the enrol URL, and tells agents never to guess it.

The "never guess" rule stays: the join token is typed into whatever server the command names, so a wrong or injected URL sends the token there. The fix is to give the agent and the console the URL **from the server the person signed in to**, not a guess.

## Changes

### API (api-v1 v1.71)

1. `GET /v1/me` gains `"agent_server_url": string`: the configured `BOT_API_AGENT_WS_URL`, exactly the value `install_command` already embeds (config already rejects quotes and whitespace). Every session kind that may call `/v1/me` gets it, including delegated (MCP) sessions (`delegatedAllow`, unchanged). It is public information (every host dials it), so no role check. No other route changes; `install_command` and the join-token answers are unchanged.
2. `docs/contract-status.md`: one sentence for v1.71.

### MCP

3. `list_orgs` adds `enrol_server_url` to its result and one line to its text: `Enrol server URL (from this Deploybot server): <url>`. Its description says: use this value for `--server` in the enrol command; never another.
4. `CHANGELOG.md` bullet at release (the changelog is written by the release commit): "Agents connected over MCP get the enrol server URL from `list_orgs`, and the console's Add a host card shows a ready enrol command (also over `ssh -t`) before you make a token."

### Console

5. Add a host card (`AddHostGuide.svelte`), step 5: shows the enrol command with the real URL before any token exists (`enrolCommand(me.agent_server_url)`; the value goes through `acceptedServerUrl` as today, and falls back to the placeholder if it fails). The created-token card keeps taking the URL from `install_command` as today.
6. Both cards add a second command for running from another machine: `ssh -t <host> "sudo <bundle dir>/install.sh enroll --server '<url>' --runner"`, with `<host>` and `<bundle dir>` left for the person (the console knows neither). See decision 3.
7. The agent instructions copied from the console (`agentPrompt`) already carry the URL; no change.

### Docs (other repos, same release)

8. deploybot-site `static/llms.txt`: under "Hosted service", add `enrol server URL wss://api.deploybot.dev` (decision 2), and change the agent line to: "Get the enrol server URL from Deploybot MCP `list_orgs` (`enrol_server_url`) or from the console instructions. On the hosted service it is `wss://api.deploybot.dev`; a self-hosted server has its own. Never use any other value."
9. bot-agent agent runbook / install.md step 6 (owned by the runbook thread for `…-fc8w`): same rule, in the same words: MCP `list_orgs` first, then the console instructions, else leave the placeholder.

## Contract diff

| | Before | After |
|---|---|---|
| `GET /v1/me` | `{user, identities, projects, orgs, …}` | same plus `agent_server_url` (string, always present) |
| MCP `list_orgs` | `{orgs:[…]}` | `{orgs:[…], enrol_server_url}` |

Additive. Older clients ignore the field; the console and MCP treat a missing field (older API) as "no URL" and show the placeholder.

## Tests

- API: `/v1/me` carries `agent_server_url` equal to the config value, for console and delegated sessions (`install_command_test.go` pattern).
- MCP: `list_orgs` result and text with and without the field; description test.
- Console (`pnpm check`, `pnpm test`): guide shows the real command when `/v1/me` has a valid URL, the placeholder when it is missing or fails `acceptedServerUrl`; ssh variant text; loopback `ws://` adds `--insecure-dev` as today.
- Site: `pnpm test` and `pnpm guard` (the new URL is on our own host).

## Rollback

Revert the API, MCP and console commits; the field disappears and both clients fall back to the placeholder. llms.txt reverts on its own. No data changes.

## Decisions for Joe

1. **Scope:** chosen by Joe 2026-12-05: (a). (a) all of the above: API field, MCP, console and docs (recommended: works for self-hosted servers too and keeps "from the server you signed in to"); (b) docs only: llms.txt and the runbook name the hosted URL, no code.
2. **Hosted URL in llms.txt:** confirm the hosted value is `wss://api.deploybot.dev` (the installer adds `/agent/v1/ws`), and that llms.txt may name it as the hosted default (recommended yes, with the "self-hosted has its own" note).
3. **ssh -t variant in the console:** add it with `<host>` and `<bundle dir>` placeholders (recommended), or leave the console as it is and let agents build the ssh form.
4. **Installer default:** `install.sh enroll` with no `--server` keeps failing (recommended), rather than defaulting to the hosted server, which would send a self-hosted user's token to the hosted service.
