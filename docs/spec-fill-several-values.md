# One fill link for several values (api-v1 v1.147, migration 0089)

Rev 1, 2026-12-30. **Approved by Joe on 2026-12-30** (decision card: "Yes, build it as drawn", so D1 to D3 as recommended). Defect Drainer `DEF-20261129-one-fill-link-for-several-env-keys-e-g-a-1r1b` (requirement). Tier 3: an API contract, an MCP tool's arguments, a migration and a page people see. bot-control-plane only; bot-agent, the agent protocol and Product Kit do not change. Builds on value requests (v1.28, v1.33, v1.78) and plain values (`docs/spec-plain-value-requests.md`, v1.128).

Joe, 2026-12-30, while saving four key pairs through eight links: "can we not just use one link for both access key ID and secret access key?"

![The page with two fields, the same text pasted twice, and the page after saving](images/fill-several-values.png)

The picture is a drawing with made-up values, not the built page.

## Today

`request_env_value` takes one key and returns one link. A key pair needs two links, each with its own page and its own 15 minutes. Between the two saves the set holds half a pair, and a deploy at that moment starts the service with an ID and a secret that do not belong together.

## The flow

1. The agent calls `request_env_value` with `values`, a list of keys for **one** env set or **one** catalog entry. Each key says for itself whether it is plain or generated; secret stays the default.
2. The person opens one link, sees one field for each key, and saves once.
3. All values are saved together, or none.

## The page

`/fill/<id>`, the same page as today. A link for one key looks and works exactly as now. With several:

- The title says how many: "Enter 2 values". The banner counts secret and plain ones. The Secrets icon is lit when at least one is secret.
- One block for each key, in the agent's order: the key's name, "Secret, stored encrypted" or "Plain, not hidden", and the field. The parts are the ones the page has: the masked field with Show, the open field for plain, **Type or paste / Generate** on each secret (open on Generate when the agent asked for it), and the notice about who can read a plain value, directly at its field.
- A key that already has a value says so in its own block: "Saving replaces the current value."
- **Save 2 values** needs every field filled. **Decline** declines all of them.
- A refusal is shown at the field it is about. What was typed in the others stays, and nothing is saved.
- After Save: one notice that names every key, and one link to where they are kept. Generated values are then shown once, one after the other, in the dialog the page has today.
- English, Simplified and Traditional Chinese; built for a phone first. Long key names wrap (this also closes DD `klb2`, where one makes the page scroll sideways).

## Rules

1. **One place.** All keys go to the same env set or the same entry. For an entry, a plain key goes to its own `env` and a secret one to its private secrets, as today, so one link can hold both.
2. **Each key keeps today's rules**, checked when asking and again when saving: a secret never becomes plain, a name that looks like a secret is refused as plain, plain with generate is refused, a private secret of an entry must be named in `secret_env` first, a plain value of a program entry is refused. One bad key refuses the whole request, and the message names it. A key may appear only once.
3. **The same text in a plain and a secret field is refused.** Two fields side by side make a new mistake possible: the secret pasted into the plain one. Refusing equal text catches pasting twice. Spaces around the text don't count, and a plain value with the secret inside it (such as `id:secret`) is refused too, unless the secret is so short that it can be there by chance (DD dn3t). The check for known secret forms (v1.128) stays. **Two values swapped by hand can't be detected**, because an ID and a secret often look alike; there the names, the notice at the field and the readable plain field are the protection.
4. **How many.** One request names at most as many keys as one call to create or edit an env set may name today. It uses that same named constant, so no new limit is made.
5. **Unchanged:** who may ask and fill, 15 minutes, single use, the number of open links (a link for several keys counts as one), and the passkey of a protected project, asked once. Nothing is deployed.
6. A new request ends the person's open ones for the same place that share at least one key with it.

## Contract (api-v1 v1.147)

| Route | Before | After |
|---|---|---|
| `POST …/env-sets/{set}/value-requests`, `POST …/catalog/{name}/value-requests` | `{"key","reason"?,"generate"?,"plain"?}` | or `{"values":[{"key","generate"?,"plain"?}],"reason"?}`. `values` with `key`, `generate` or `plain` beside it is `bad_request` |
| `GET /v1/value-requests/{id}` | one key's fields | adds `values: [{"key","plain","generate"}]`, always. The old fields stay for one key; with several, `key` is `""`, `plain` false and `generate` null |
| `GET …/{id}/fill` | the same plus `replace` | each item of `values` also has `replace` |
| `POST …/{id}/fill` | `{"value"}` or `{"generate"}`; `reveal_pending` | with several: `{"values":[{"key","value"} or {"key","generate"}]}`, every key exactly once. The answer has `reveal_pending: [KEY, …]` for the generated ones |
| a refusal of one of several keys | `code`, `message` | the message starts with the key, and `key` names it |
| `GET /v1/me/requests` | `subject` is `set.KEY` | with several, `subject` lists the keys: `r2: S3_ACCESS_KEY_ID, S3_SECRET_ACCESS_KEY` |

A list with one key is the same as today's form. Existing callers send and get what they do now, with `values` added. No route returns a value to the agent.

**Saving** is one transaction. It locks the place (the entry first, then its private set), then the request, checks every key again, writes all values, recomputes `spec_hash` once, and marks the request filled. For an entry that changed meanwhile: `conflict` `the entry changed; save again`, nothing saved, the link stays open.

**Audit.** Asking writes one `env_set.value_requested` row with the keys. Saving writes the rows of today, one for each key, all with the same request reference, so a key's history reads as before. Names only, never a value.

## Database (migration 0089)

`app.env_value_requests` gains `items jsonb NULL`, a list of `{key, plain, generate_kind, generate_length}`, and `key` may be null. Checks: exactly one of `key` and `items` is set; `items` is a list; an entry's row is plain or has `items`. A request for one key is stored as today, in the old columns. No value is ever in the table. `deploybot_api` already has SELECT and INSERT on it; a test proves the new code as that role.

**Order:** migrate, API, MCP, console, in one server release. **Rollback:** the API first. The older API cannot read a row without `key`, so an open link for several values fails instead of saving half of it, and ends by itself after its 15 minutes. The down file deletes the rows with `items` and drops the column. Saved values stay.

## MCP

- `request_env_value` gains `values`; `key`, `generate` and `plain` stay for one key. Both forms together are refused.
- Its description today says "For a client ID and its client secret, ask twice". It will say: values that belong together, such as an access key ID and its secret, go in **one** call with `values`, the ID with `plain`. The line about several links stays for values in different places. `how_to` says the same.
- `get_env_value_request` returns the state and the keys.

## Contract diff

- **Before:** one key for each request.
- **After (v1.147):** `values` in the two create bodies, the fill body and the two answers; `key` in a refusal; `values` in the MCP tool.
- **Unchanged:** every call for one key, routes, roles, expiry, what an agent may read, the agent protocol.

## Alternatives not chosen

- **One link that opens several requests one after the other.** No migration, but several saves, and half a pair can be left behind.
- **One link across several projects or sets.** It would have made Joe's four pairs one link instead of four. But one mistake would then reach several projects, each with its own owners, protection and passkey. It can come later if four links are still too many.
- **A page where the person adds keys.** The agent knows the names; typing them is what the link saves.

## Tests

- API and both stores: a pair in a set and in an entry; three keys with a generated one; replacing; every refusal of rule 2 for the second key, with nothing saved; a key that became secret or got a value after the link was made; missing, extra and repeated keys when filling; equal text in a plain and a secret field; a protected project asks for the passkey once and saves nothing before it; expired, used and declined links; a request that shares a key with an open one; a fill racing a delete of the set or the entry.
- No answer, audit row or log line holds a value.
- Every existing test for one key passes unchanged. The store code runs as `deploybot_api`; the migration runs up, down, up.
- MCP: both forms, both together refused, the text that says to ask once.
- Console: the cases in "The page", keyboard and focus on the refused field, long names, phone width, light and dark, three languages, next to today's page for one key.
- Gates: `go`, `db`, `console`.

## Decisions for Joe

- **D1. One link for values that go to the same place?** Recommended: **yes**. Four key pairs in four projects are then four links, not eight.
- **D2. Save all or nothing?** Recommended: **yes**, so that no service starts with half a pair. Instead: fields may stay empty and be filled later through another link.
- **D3. Does the agent say for each value whether it is plain or secret?** Recommended: **yes**, as today, with secret when it says nothing. The page shows which is which.
