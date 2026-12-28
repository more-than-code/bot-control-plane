# A fill link can save a plain value (api-v1 v1.128, migration 0080)

Rev 1, 2026-12-28. **Approved by Joe on 2026-12-28** (21:20Z, decision card in the project thread: "Approve as recommended", so D1 and D2 as recommended). Defect Drainer `DEF-20261228-a-one-time-fill-link-can-t-save-a-plain-eny8` (requirement). Tier 3: an API contract, an MCP tool's arguments, a migration and a user-visible flow. bot-control-plane only; bot-agent and the agent protocol do not change. Builds on value requests (api-v1 v1.28, v1.33, v1.78) and the page design in `docs/spec-approval-effects.md`.

Joe's words, 2026-12-28, as the item records them:

- "Since it's not a secret, can you give me a link to save a plain string?"
- "We should also let that that fill in link to support plain string."
- On where: "the fields in the catalog entry per entry per service", as well as a shared env set in Settings.

## Problem

`request_env_value` always saves the value as a secret. For a value that is not one, such as an OAuth client ID, the person must type it into the chat, or save it as a secret and never simply read it again.

## Goal

An agent can ask for a plain value. The person gets the same kind of one-time link, sees before saving that the value will not be hidden and who can read it, and can read it back later.

## Who can read a plain value later

The two places differ today, and the page has to say so. This spec changes neither rule.

| Saved in | People | AI apps over MCP |
|---|---|---|
| Shared env set (Settings) | Owners and admins of the project, and of its organization | No. Env sets are read as names only (v1.27 item 5) |
| One entry's own `env` | Everyone who can open the entry. By default that includes the project's viewers | **Yes.** `get_catalog_entry` returns inline `env` values to an AI app acting for any of those people |

In both places a plain value is stored as text, not encrypted, and is not hidden in the service's log lines. A secret is encrypted, hidden in logs and never sent to an AI app.

So a plain link opens a road that the fill page does not have today: a value typed there can reach an AI app. The rules below exist for that.

## The flow

1. The agent calls `request_env_value` with `"plain": true` and `set` or `entry`.
2. The page says it before the field:

```
Enter a plain value
An AI agent asked for a value that is not a secret. Only you can fill it.

[Medium]  Plain value
          Saved as readable text that this project's services can use

Entry     api
Key       GITHUB_CLIENT_ID

  !  This value will not be hidden.
     Everyone who can open the entry api can read it, and so can their AI apps.
     If it is a password, a token or a key, press Decline and ask the agent for a secret link.

New value for GITHUB_CLIENT_ID
[ Ov23liExample                         ]     <- readable while you type
One line only.

[ Save as plain ]   [ Decline ]
```

For a shared env set the second line of the notice reads "Owners and admins of this project and its organization can read it in Settings."

3. After Save, the notice and the link to the saved value come from DD `8vxp` (its own pull request). This work adds the case of an entry's plain value to them.

What differs from a secret link, all of it visible: the title, the kind in the banner, the notice, the open field, and the button "Save as plain". The Secrets icon is struck out and the level stays Medium. There is no Generate, because a generated value is always secret. "The value is stored encrypted. The agent never sees it" is not shown, since it would be untrue.

## Rules

1. **The agent asks for plain; secret stays the default (D1).** Without `plain`, everything works as today. A link's kind is fixed when it is made: a secret link cannot be turned into a plain one on the page or in the fill call.
2. **A secret never becomes plain.** A key that is secret, a secret placeholder included, is refused: `conflict` `<KEY> is a secret; ask for it without plain`. For an entry this also covers a key in its `secret_env` and a key that is secret in a set its `env_sets` names. Checked when asking and again under the lock when saving.
3. **A name that looks like a secret is refused** when asking, with the rule that inline `env` already has (v1.39 item 4: password, token, secret, credential, api key, private key; names ending in `_FILE`, `_PATH` or `_DIR` are exempt): `bad_request` `<KEY> looks like a secret; ask for it without plain`.
4. **A value that is clearly a secret is refused** when saving, and nothing is saved: a private key header, an address with a password in it (`postgres://user:password@…`), or a known token form (GitHub, GitLab, Slack, Stripe secret, npm, Docker, Deploybot). `bad_request` `this looks like a secret, so it was not saved as plain; decline and ask the agent for a secret link`. The link stays open. Public forms pass: Stripe publishable keys, JWTs such as a Supabase anon key, a Sentry DSN. This catches known forms only. It cannot tell a GitHub OAuth client secret (40 plain characters) from an ID; there the key's name and the notice are what protects the person.
5. **A plain value can be replaced.** If the key already holds a plain value, the page says "Replace the value of KEY" and the button "Replace value". It does not show the old value. Without `plain`, a plain key with a value is refused as today.
6. **An entry's plain value goes into its own `env`,** the field the entry's form shows (D2). It takes precedence over a key of the same name in a shared set, as inline `env` always has. The key need not exist first. The write passes every rule of an entry edit (reserved names, at most 64 keys, 4096 bytes, one line).
7. **Image entries only.** An AI app cannot edit a program entry today, so `plain` with a program is `bad_request` `edit the program's environment in the console`.
8. **Unchanged:** who may ask and fill (owner or admin of the project; the person who asked), 15 minutes, single use, 20 open requests, a new request for the same place and key replaces the open one, `reason`, decline, and the guard of protected projects at Save. Nothing is deployed: a running service gets the value at its next deploy.

## Contract (api-v1 v1.128)

| Route | Before | After |
|---|---|---|
| `POST …/env-sets/{set}/value-requests` | `{"key","reason"?,"generate"?}` | adds `"plain"?: bool`, default false. `plain` with `generate` is `bad_request` |
| `POST …/catalog/{name}/value-requests` | key must be in the entry's private set | with `plain`, the key goes to the entry's `env` (rules 2, 3, 6, 7) |
| `GET /v1/value-requests/{id}` | `set`, `key`, … | adds `"plain": bool`. For an entry's plain value, `set` is `""` and `"entry"` is the entry's name |
| `GET …/{id}/fill` | the same plus `project_name`, `reason`, `replace`, `entry` | adds `plain`; `set` and `entry` as above; `replace` also for a plain value that is there |
| `POST …/{id}/fill` | `{"value"}` or `{"generate"}` | for a plain request only `{"value"}`; answers `{"state":"filled"}` |
| `GET /v1/me/requests` | `subject` is `set.KEY` | for an entry's plain value, `<entry>.KEY` |

All additions are optional, so existing callers see no change. No route returns the value to the agent that asked: `get_env_value_request` still gives only the state. For an entry, that agent can read it afterwards with `get_catalog_entry`, as the page says.

**Saving, for an entry.** One transaction locks the entry, then the request (the order an entry's deletion takes), sets the one key in `env`, recomputes `spec_hash`, and marks the request filled. If the entry changed while the page was saving, the answer is `conflict` `the entry changed; save again` and the request stays open. A catalog edit the agent had planned before is refused at confirm, because `spec_hash` moved; that check exists already, so it cannot undo the new value.

**Saving, for a set.** As today, with the key written plain. Program entries that use the set get a new `spec_hash`, as for a plain edit by hand.

**Audit,** names only: `env_set.value_requested` gains `plain: true` and, for an entry, `entry`. A save writes `env_set.key_put` with `plain: true` for a set, or `catalog.update` with `via: "value_request"`, the key and both hashes for an entry. Never a value, also not a refused one.

## MCP

`request_env_value` gains `plain` (boolean, default false). Its description will say:

- Use it only for a value the issuer calls public, such as an OAuth client ID. When unsure, leave it out.
- A value the agent already knows and that is not a secret does not need a link: `update_env_set` or `update_catalog_entry` sets it.
- For a client ID and its secret, ask twice, and keep both in the same place.
- With `entry`, AI apps can read the saved value.

The first sentence of the tool ("Secret values are never sent through this tool") stays true. The result's text says that the value will be plain and where it goes.

## Migration 0080

`app.env_value_requests` gains `plain boolean NOT NULL DEFAULT false` and `entry_id uuid NULL` (foreign key to the catalog entry, removed with it, with an index). `set_name` may be null. Checks: exactly one of `set_name` and `entry_id` is set; `entry_id` only with `plain`; `plain` never with `generate_kind`. No value column. `deploybot_api` already has SELECT and INSERT on the table; a test proves the new code under that role, the entry update included.

**Order:** migrate, API, MCP. An older API refuses the unknown field `plain`, so it can never save such a value under other rules.

**Rollback:** API first. An open plain link for a set is then saved as a secret, which is the safe direction; one for an entry fails until it expires (15 minutes). The down file deletes open and past plain requests and drops the columns. Values already saved stay where they are.

## Decisions for Joe

| | Question | Recommended | Instead |
|---|---|---|---|
| D1 | Who decides that a value is plain? | **The agent asks for plain, and the page makes it plain to see.** One thing to check for the person, and no switch on a secret link that could be pressed by mistake | The person picks Secret or Plain on every link, with Secret chosen first |
| D2 | Where does an entry's plain value go? | **In the entry's own `env`,** where the console's form shows it and where the item asks for it. AI apps can read it there, which the page says | A plain key in the entry's private set, which AI apps cannot read. It would need a new place in the console to show it |

## Not in this work

- One link for several keys, such as an ID and its secret (DD `1r1b`).
- Making a secret plain. That stays: delete the key and add it again.
- A plain value for a program entry (rule 7).

## Acceptance criteria and tests

1. Set and entry: ask, fill, read back in the console; a viewer reads the entry's value, and does not read the set's. MCP reads the entry's and not the set's.
2. Without `plain`, every existing value request test passes unchanged.
3. Refused when asking and when saving: a secret key, a secret placeholder, a `secret_env` key, a secret key of a set in the entry's `env_sets`, a key that became secret after the link was made. Refused when asking: a secret-looking name, `generate` with `plain`, a program, a reserved name.
4. Each refused value form leaves the store and the request untouched, and appears in no audit row, log line or answer. Each public form passes.
5. An entry changed between load and save is not overwritten; a plan made before the save is refused at confirm; two saves of one link write once; deleting the entry removes its request without a deadlock.
6. Both stores behave the same (parity test); the store code runs as `deploybot_api`; migration up, down and up.
7. Page: title, notice for each place, open field, button, no Generate, in English and both Chinese versions; the secret page is unchanged. Checked at phone width with screenshots in the pull request.
8. A protected project refuses the save without an unlock, for a set and for an entry.

Gates: the path map's selection (`go`, `db`, `console`). An independent review with a security lens before the merge. Docs in the same pull request: `CHANGELOG.md`, `docs/contract-status.md`, `api/docs/design.md`, `mcp/docs/design.md`, `console/docs/design.md`.
