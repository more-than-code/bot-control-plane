# Reveal a saved secret value again after a passkey check (api-v1 v1.81, migration 0049)

Rev 2, 2026-12-17 (rev 1 the same day; rev 2 answers the security review on PR #166: M1, M2, L1 to L3; H1 is open, see "Open items"). DD `DEF-20261217-secrets-can-t-be-revealed-again-so-deplo-2j8w` (requirement, P2). Tier 3: new routes, a changed answer on two existing routes, a migration, a new sign-in factor and a user-visible flow. No agent-protocol change.

Direction from Joe, 2026-12-17 (voice, answering the six questions put to him in the thread): "Yes, go as suggested. And who, I would say project owners and admins."; then "5 minutes per browse session", "all current secrets", agents and MCP never; then "Okay, go ahead … You can just go ahead for development. Then deployment." Section "Decisions" says which lines he answered and which this spec chose.

## Problem

A secret env value can be read back only once, right after it is generated (v1.27 item 3: `POST …/keys/{key}/reveal` while `reveal_pending`). A typed secret can never be read back; the console shows a short preview. So Deploybot cannot hold a value that the person later needs somewhere else (for example a generated key that must also be pasted into Vercel).

The console session is a Google sign-in that lasts 7 days (`consoleSessionTTL`). Deploybot has no passkey, authenticator code or any other second check today, so "reveal again" on the session alone would let a stolen session cookie or an unattended signed-in browser read every secret.

Expected: a project owner or admin can reveal a saved secret value again in the console after a fresh passkey check; every reveal is audited and rate limited; the value never reaches logs, audit details, deploy history, agents or MCP.

## Decisions

| # | Decision | Source |
|---|---|---|
| D1 | The check is a passkey (WebAuthn, user verification required). Google stays the only sign-in; a passkey never signs anyone in. No authenticator codes in this version. | Joe |
| D2 | Who may reveal again: a project member with role owner or admin. An org owner or admin with no role in the project may not, although v1.24 lets them act as admin elsewhere. This is an audit line, not a barrier: an org owner or admin can add themselves to the project as admin (`member.add`, audited, shown on the Members tab) and then reveal at once. No waiting period for new members in this version. | Joe ("project owners and admins"); org roles left out, see Open item 1 |
| D3 | Agents and MCP never reveal. The routes refuse `api_delegated`; MCP only returns a console link. | Joe |
| D4 | One value per reveal, one audit row per reveal. No reveal-all, no export. | Joe |
| D5 | A passkey check lasts 5 minutes and belongs to the console session that made it. | Joe |
| D6 | Every secret value stored now can be revealed: typed or generated, in an env set or in an entry's private keys. Retired values (v1.74), secret files and registry logins cannot. | Joe |
| D7 | The show-once reveal of a just-generated value (`reveal_pending`) stays as it is, with no passkey. | Joe (default accepted) |
| D8 | At most 30 reveals per person per 10 minutes. | Joe (default accepted) |
| D9 | Adding a passkey: the first one needs a console session created (a Google sign-in completed) at most 10 minutes ago; a further one needs a current passkey check. Each add shows in the bell for 7 days and is audited. **Under revision: review finding H1, see Open item 1.** | Joe accepted the first-passkey rule; the rest is this spec |
| D10 | Removing a passkey needs a current passkey check, or a console session created at most 10 minutes ago (the way back in when every passkey is lost). **Under revision: review finding H1, see Open item 1.** | this spec |
| D11 | The passkey code is built in Deploybot (`api/internal/passkey`); product-kit holds no sign-in code today. A Product Kit item is filed to lift it later. | this spec, see Open items |

## What the passkey does and does not protect

- It is meant to stop a stolen session cookie, an unattended signed-in browser, and any script or agent holding the session from reading values: each needs the device's Face ID, fingerprint or screen lock. Rev 1's D9 and D10 do not yet deliver this for an unattended browser or a cookie stolen within 10 minutes of sign-in (review finding H1): a session's age is not a re-authentication, because the Google sign-in uses `prompt=select_account`. The code does not start until Open item 1 is settled.
- An account with no passkey yet has no more protection than its session, until its owner adds one.
- It does not stop someone who controls the person's Google account and a device: they can sign in fresh and add a passkey (D9, D10). The bell notice and the passkey event list (both read from audit rows, so they outlast a removed passkey) make that visible; nothing more is promised. A waiting period after a first passkey was considered and left out (it would block the ordinary first use, which is the feature's whole point on day one).
- A project owner or admin can already replace any secret and run a container that prints its env to an attacker-chosen place, so reveal does not widen what that role can reach; it makes reading direct and audited.

## API (api-v1 v1.81)

All routes below are console session only: `delegatedDeny` for writes, `delegatedDenyRead` for the read, plus `requireConsole`. All answers are `Cache-Control: no-store` (as every JSON answer already is). The whole feature is off, with `unavailable` `passkeys need BOT_API_CONSOLE_ORIGIN`, when the console origin is not set: the WebAuthn relying-party id is that origin's host and the allowed origin is that origin exactly.

1. **`GET /v1/me/passkeys`** → `200 {"passkeys":[{"id","name","created_at","last_used_at"}],"events":[{"at","action","name","ok"}],"checked_until":<RFC 3339>|null,"can_add":"now"|"check"|"sign_in"}`. `events` is the caller's own `passkey.add`, `passkey.remove` and failed `passkey.check` audit rows of the last 30 days, newest first, at most 20. `checked_until` is this session's passkey check expiry (D5). `can_add` says what an add needs now: nothing more, a passkey check, or a fresh sign-in (D9).
2. **`POST /v1/me/passkeys/register/begin`** body `{"name"}` (1 to 40 characters, trimmed; default `Passkey`) → `200 {"options": <PublicKeyCredentialCreationOptions JSON>}`. Refused with `forbidden` `sign in again to add your first passkey` or `step_up_required` per D9. Options: resident key preferred, user verification required, attestation none, the user's existing credentials excluded. At most 10 passkeys per user (`conflict`).
3. **`POST /v1/me/passkeys/register/finish`** body `{"credential": <the browser's answer>}` → `201 {"id","name","created_at"}`. The challenge is single use, bound to the session, and expires after 5 minutes. A finished registration also counts as a passkey check for this session; that is only as safe as the add rule (D9), so the two change together.
4. **`DELETE /v1/me/passkeys/{id}`** → `204`. D10; another user's id is `not_found`.
5. **`POST /v1/me/passkey-check/begin`** → `200 {"options": <PublicKeyCredentialRequestOptions JSON>}`, allowing only the user's credentials; no passkey → `conflict` `add a passkey first`.
6. **`POST /v1/me/passkey-check/finish`** body `{"credential"}` → `200 {"checked_until"}`. Verifies origin, relying-party id, challenge, signature and the user-verified flag; a sign count that went backwards refuses and is audited. Failure → `forbidden` `the passkey check failed`.
7. **Reveal again (amends v1.27 item 3 and the v1.33 private-key reveal).** `POST /v1/projects/{id}/env-sets/{set}/keys/{key}/reveal` and `POST /v1/projects/{id}/catalog/{name}/private-keys/{key}/reveal`:
   - `reveal_pending` true: unchanged (D7), owner or admin as today, clears the flag.
   - otherwise, for a secret key with a value: needs D2's role (else `forbidden`) and a current passkey check on this session (else `403` with the new code `step_up_required`, message `confirm with your passkey to show this value`); then `200 {"key","value"}`. Nothing stored changes.
   - a plain key, or a `needs_value` key: `conflict` `KEY has no secret value to show`.
   - Before: not pending → `conflict` `the value of KEY was already shown or was not generated; edit it to set a new value`. After: as above. A console older than this release shows the new message as an error and is otherwise unaffected.
8. **Key flags.** Each env key object in the console reads (`GET …/env-sets`, `…/env-sets/{set}`, the entry's `private_keys`) gains `can_reveal` (bool): a secret with a value, and the caller meets D2 or the key is `reveal_pending`. Delegated reads never carry it.
9. **Limits** (kit `ratelimit`, per user): reveal again 30 per 10 minutes (D8); passkey check and register begins 10 per minute. Over → `429 rate_limited` with `Retry-After`, as the registry lookups answer today.
10. **`POST /v1/me/sessions/signout-all`** → `204`. Deletes every console session of the caller, this one included, and with them their passkey checks and challenges. MCP and delegated sessions are not touched (they cannot reveal). Audited as `session.signout_all`.
11. **New error code:** `step_up_required` (403). Additive; clients that do not know it treat it as a refusal.

### Where state lives

- Passkeys: table `app.passkeys` (below).
- Challenges and passkey checks: in memory in the API, keyed by session id, like the OAuth states (`auth.Service`): bounded maps, swept each minute. This assumes one API process, which is how Deploybot runs; a second process would need them in the database. A restart forgets them, which only asks for one more Face ID. A session's entries go when it signs out, expires or is deleted. Nothing about a check is written to the session row or the cookie.
- The value: opened with the key the API already holds (`s.openEnv`), written only to the response body. Never logged, never in an audit detail, never in a problem, notification or deploy reason.

### Audit

`env_set.key_reveal` (existing action) gains detail `"again":true` and `"passkey":<passkey id>` on a reveal-again; the private-key reveal's action likewise. New actions: `passkey.add`, `passkey.remove`, `passkey.check` (detail `ok` true or false, and a failure reason from a closed list), `env_set.key_reveal_refused` (detail: set, key, reason `role`, `step_up` or `rate`). Passkey rows carry no project id, so the project and org audit pages do not show them; the person sees their own in the Passkeys section (item 1 `events`). Reveal rows carry the project. No detail holds a credential id, public key, challenge or value.

### Bell

`GET /v1/me/notifications` gains kinds `passkey_added` and `passkey_removed`, one for each of the caller's `passkey.add` and `passkey.remove` audit rows of the last 7 days: "A passkey was added to your account (NAME, date). If this was not you, remove it and sign out everywhere." and "A passkey was removed from your account (NAME, date)." Each links to the Passkeys section, which has **Sign out everywhere** (item 10). They are read from the audit rows, not from `app.passkeys`, so removing the passkey does not remove the notice.

## Migration 0049

```sql
CREATE TABLE app.passkeys (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id       uuid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  credential_id bytea NOT NULL,
  public_key    bytea NOT NULL,
  sign_count    bigint NOT NULL DEFAULT 0,
  transports    text[] NOT NULL DEFAULT '{}',
  backup_eligible boolean NOT NULL DEFAULT false,
  backed_up     boolean NOT NULL DEFAULT false,
  name          text NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  last_used_at  timestamptz NULL,
  CONSTRAINT passkeys_credential_unique UNIQUE (credential_id),
  CONSTRAINT passkeys_credential_len CHECK (octet_length(credential_id) BETWEEN 1 AND 1023),
  CONSTRAINT passkeys_name_len CHECK (char_length(name) BETWEEN 1 AND 40)
);
CREATE INDEX passkeys_user ON app.passkeys (user_id);
GRANT SELECT, INSERT, DELETE ON app.passkeys TO deploybot_api;
GRANT UPDATE (sign_count, backed_up, last_used_at) ON app.passkeys TO deploybot_api;
```

A public key is not a secret, so it is stored plain. Down: `DROP TABLE app.passkeys;` and delete the `app.schema_migrations` row; people add their passkeys again after a later up. No older table changes, so the down-and-forget helpers do not change. The implementation checks how `app.users` rows are deleted today and keeps that path working.

## Store

`store.Passkey`; `ListPasskeys(ctx, userID)`, `CreatePasskey(ctx, p)` (`ErrConflict` on a known credential id or the 11th), `DeletePasskey(ctx, userID, id)`, `TouchPasskey(ctx, id, signCount, backedUp, at)`; `ListUserAudit(ctx, userID, actions, since, limit)` for the bell and the event list; `DeleteConsoleSessions(ctx, userID)`; `ReadEnvSecret(ctx, projectID, set, key)` returning the sealed material of a secret key with a value without changing it (`ErrNotFound`, `ErrConflict` for plain or `needs_value`). Postgres and memstore, with parity tests and a test that runs them as `deploybot_api`.

## Authorization

New capability `authz.CapSecretReveal`: allowed only when `ProjectFacts.MemberRole` is owner or admin (D2). `AllowsProject` does not extend it to an org role. A caller who does not reach the project still gets `not_found` first.

Known edge, stated in D2: an org owner or admin holds `CapMembers`, so they can add themselves to the project as admin and then reveal. That step is audited (`member.add`) and visible on the Members tab. This spec does not block it; refusing reveal-again to a member added in the last N hours is the change if the line should hold.

## Dependency

`github.com/go-webauthn/webauthn`, pinned to its latest release at build time, from the Go module proxy. It is the maintained Go WebAuthn library; writing the CBOR and signature checks by hand would be the wrong economy. Named in the code PR with its version and licence. No console dependency: the browser's `navigator.credentials` and `PublicKeyCredential.parseCreationOptionsFromJSON` / `parseRequestOptionsFromJSON`, with a small base64url fallback for browsers without them.

## Console

- **Env sets and an entry's private keys:** every secret key with `can_reveal` gets a "Show value" row action (in the row menu on a phone). It opens a dialog (a bottom sheet on a phone, per `docs/spec-console-phone.md`):
  1. No passkey yet: "Showing a saved secret needs a passkey on this device (Face ID, fingerprint or screen lock)." with **Add a passkey**; when a fresh sign-in is needed, **Sign in again** returns to this dialog through the existing deep link.
  2. Passkey, no current check: **Confirm with passkey** runs the check.
  3. Checked: the value in a monospace box, masked until **Show**, with **Copy**. The dialog forgets the value when it closes and closes itself after 60 seconds. The value is held only in component state: never in the URL, a store, `localStorage` or a toast.
- The row keeps "Reveal once" while `reveal_pending`, unchanged. The deep link `env.do=reveal` now focuses "Show value" for a key that is not pending. A link only focuses the action: no link, `reveal_url` included, opens the dialog or calls the reveal route without the person's tap, also while a check is current.
- **Account menu → Passkeys** (a section on the account page): the list with name, added and last used dates, **Add a passkey**, **Remove** with a confirm dialog, the recent passkey events, and **Sign out everywhere**. Empty state: one sentence on what a passkey is for here.
- A browser without WebAuthn, or a page not on the console origin: the action is shown disabled with the reason.
- Kit parts only (dialog, bottom-sheet, copy-button, row-menu, notice, account-menu); if the kit account menu cannot take one more link, that is a Product Kit item and the section is reached from the dialog until the kit ships it.
- CSP is unchanged: WebAuthn needs no new source.

## MCP

No tool reveals, checks or manages passkeys. `list_env_sets` gains `reveal_url` on each secret key with a value (the console deep link above; empty without `BOT_MCP_CONSOLE_ORIGIN`), so an agent can hand the person the link to copy a value out; its description and the server instructions say the value is shown only to the person, after a passkey check. `console_url` keeps its meaning.

## Phone and computerless use

Everything is a tap flow on the console origin in a phone browser. Platform passkeys sync through iCloud Keychain or Google Password Manager, so a replaced phone keeps working; with every passkey lost, D10 gets the person back in from any device with a fresh Google sign-in. Nothing needs a computer, a hardware key or a host step. The secrets key is unchanged: reveal uses the key the running API already holds, whether it came from the key file or, later, the KMS envelope.

## Contract diff

| Surface | Before | After |
|---|---|---|
| `POST …/keys/{key}/reveal`, `…/private-keys/{key}/reveal`, key not pending | `conflict` | `200 {"key","value"}` with role D2 and a passkey check; `403 step_up_required` without the check; `conflict` only for a plain or empty key |
| Same routes, key pending | `200`, clears the flag | unchanged |
| Env key objects (console reads) | no `can_reveal` | `can_reveal` bool |
| `/v1/me/passkeys…`, `/v1/me/passkey-check/…` | absent | items 1 to 6 |
| `POST /v1/me/sessions/signout-all` | absent | item 10 |
| `GET /v1/me/notifications` | kinds `release`, `host_update` | plus `passkey_added`, `passkey_removed` |
| Error codes | | plus `step_up_required` |
| MCP `list_env_sets` | `console_url` per secret key | plus `reveal_url` |
| Redaction, agents, deploys | | unchanged |

## Tests

- Unit, API over memstore: reveal-again happy path for a typed and a generated secret, in a set and in private keys; refused without a check, after 5 minutes, with a check made on another session, for a viewer, for an org admin with no project role (D2), for `api_delegated` and MCP sessions, for a plain key and a `needs_value` key; the pending path unchanged; the 31st reveal in a window; each refusal's audit row; no audit detail or log line contains the value (a log-capture test with a marker value).
- Passkeys, with the library's virtual authenticator or recorded fixtures: register and check round trips; wrong origin, wrong relying-party id, replayed or expired challenge, a challenge from another session, user verification missing, a sign count going backwards, another user's credential; first-passkey freshness (session 9 and 11 minutes old); add and remove rules; the 11th passkey; sign-out, expiry and sign out everywhere drop the check; the bell notice and the event list survive removing the passkey; a deep link with a current check shows no value without a tap.
- `delegated_routes_test.go` lists the seven new routes.
- DB: `go test ./api/internal/db/ -run 'Passkey|EnvSecret'` with parity, the `deploybot_api` role test, and migration 0049 up, down, up.
- Console: `pnpm check`, `pnpm test` (dialog states, the value never in the URL or storage, kit guard and components-reuse), and phone screenshots at 390x844 of each dialog state and the Passkeys section.
- MCP: `reveal_url` present for a secret with a value, absent for a plain key, empty without the console origin.

## Docs

`api/docs/design.md` (a decision entry for passkey checks and reveal-again, amending D31), `console/docs/design.md`, `mcp/docs/design.md`, `docs/contract-status.md` (one sentence for v1.81), `CHANGELOG.md` (plain-words bullets), and the deploybot-site claims after the release that ships it.

## Rollout and rollback

Order: migration 0049, then the API with the console it embeds. No agent release and no host step. `BOT_API_CONSOLE_ORIGIN` is already set on us1. Roll back by deploying the previous API: it ignores `app.passkeys`, and the reveal routes answer `conflict` again. Run the down migration only to drop the table.

Build in two PRs into `dev`: (1) API, store, migration and MCP field; (2) console. PR 2 pairs with PR 1 and merges after it.

## Open items

1. **H1, open, Joe's choice (put to him in the review thread): what "a fresh sign-in" means in D9 and D10.** As written, a console session at most 10 minutes old is enough to remove every passkey and add a first one, and signing in again is one click in a browser that is still signed in to Google. Two ways to close it: (a) freshness from the ID token's `auth_time`, stored on the session at sign-in, with `max_age=0` on "Sign in again", only if Google returns that claim for this client (to be confirmed before code); (b) removing or replacing a passkey without a passkey check takes effect after a hold (for example 24 hours), announced in the bell and cancellable from any session, while a first passkey on an account stays immediate. D9, D10, API items 2 to 4 and the lost-passkey path are revised once Joe answers. No code before that.
2. D2, org owners and admins: settled as written. Joe named project owners and admins; on the call the suggestion read to him included org owners and admins and he did not add them (the coordinator's account of the call, 2026-12-17). Widening it later is the existing owner-or-admin rule and one flipped test.
3. D11: a Product Kit item for a shared passkey package (server check, console pieces) is filed when the code PR opens; Deploybot's copy is the one to lift.
4. Out of scope, each a later item if wanted: authenticator codes, passkey sign-in, a reveal for secret files, emailing the person when a passkey is added (Deploybot sends no email today), a read-only "secrets manager" page across projects.
