# The visitors' chats' key in one place (api-v1 v1.142)

Rev 1, 2026-12-29. **Waits for Joe's approval; not built.** Tier 3: a route's request changes and so does a console page. bot-control-plane only: the API and the console. No migration, no bot-agent change, no MCP tool, no change to the demo server's part.

Joe, 2026-12-29: "We just generate and keep the key in one place, not separate places." And: "why not just enter that deploy project? Its settings, the env set".

## What changes for Joe

The key lives only in the env set `demo` of the project Deploybot, as `DEMO_KEEP_CHATS_KEY`. It is generated there, with the Generate that env sets already have. Nothing is copied from page to page.

Visitor questions no longer makes a key. It has one switch:

- **Keep visitors' chats: on.** The page shows which env set the key is in, and Joe confirms once with the passkey. When only one env set has the key, it is already chosen.
- **Off**, with the passkey: no chat is kept from then on, and the demo server uses its own daily limit again.

To change the key later: Regenerate it in the env set and deploy the demo. The switch stays as it is.

The key made on 2026-12-29 goes on working, before and after this change, without a new one.

## Why the page still asks which env set

The API and the demo server are two programs. The API has to know which key to trust. Anyone with a project of their own on this server can save a secret with the same name, so the name alone is no proof. The owner says once which env set counts, and nobody else can.

## Decisions

| # | Question | Proposal |
|---|---|---|
| D1 | What the API stores | The project and the env set, with the other settings saved in the console (`app.server_settings`, sealed), so no migration. No copy and no hash of the key. |
| D2 | How a call is checked | The API reads the secret `DEMO_KEEP_CHATS_KEY` of that env set, opens it and compares in constant time. No such env set, no such key, no value, a value that can't be opened, or a value under 32 characters: `404`, as with keeping off. The rate limit stays in front, and wrong keys are limited per address before anything is opened. |
| D3 | Which env sets can be chosen | Those of projects where the owner is owner or admin, that hold this key as a secret with a value. |
| D4 | Who can change the key afterwards | The project's owners and admins, as for each of its secrets. Such a key can only hand over chats and report spending: it reads no chat. On a protected project the change needs an unlock, as today. |
| D5 | The key that exists | Its hash goes on being accepted until the owner turns the switch on with an env set. Then the hash is deleted. |
| D6 | The daily limit (v1.138) | Uses the same check, so it follows. Its page links to Visitor questions as today. |

## Contract (api-v1 v1.142)

- `GET /v1/visitor-chats/key` gains `from`: `{project_id, project_name, set}` or null, and `choices`, a list of the same. `made_at` stays while the old hash counts.
- `POST /v1/visitor-chats/key` takes `{project_id, set}` with the passkey, and answers `{from}`. It no longer makes a key. `validation` when the env set is not one of the choices.
- `DELETE /v1/visitor-chats/key` removes both the choice and the old hash.
- Still for the server's owner only, refused to agents, each change with an audit row. The console is served by the same program as the API, so no older page is left with the old request.

## Acceptance

1. With the key only in the env set and the switch on, a chat is kept. Nothing was copied.
2. After Regenerate, the old value gets `404` at once, and the new one works.
3. A secret of the same name in another project gets `404`.
4. The key of 2026-12-29 works before the switch is used, and after it.
5. Off, a deleted env set and a deleted key each end the keeping. The page says which.
6. Another person, an agent session, and a call without a fresh passkey change nothing, each tested.
7. No answer, log line or audit row holds the key.
8. English, Simplified and Traditional Chinese; usable at 390 px.

## Rollback

The older API knows only the hash. If the switch was already used, nothing is kept until a key is made the old way. No kept chat is lost.
