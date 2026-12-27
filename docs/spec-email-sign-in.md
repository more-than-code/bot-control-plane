# Sign up and sign in with email and a password, from Product Kit (api-v1 v1.84, migration 0051)

Rev 5, 2026-12-22 (rev 5 follows the kit's fixed confirm step: the person chooses the password on the verify page and sign-up asks for none, Joe 2026-12-22; rev 4 keeps every existing Google user proven and limits the sweep, the review's follow-up on rev 3; rev 1 the same day; rev 2 records Joe's approval and the sender address; rev 3 answers the security review on PR #182, findings 1 to 13, see "Review answers"). DD `DEF-20261222-google-only-sign-in-shuts-out-users-in-m-xpmw` (requirement, P2). Tier 3: new sign-in routes, a migration, a new credential and a user-visible flow. No agent-protocol change.

Direction from Joe, 2026-12-22 (project chat): "you can check if [Product Kit] provide the normal email, the self-registered, self-service email-based sign up and sign in. If yes, then we implement it." and "we adopt it since this is the common shell code owned by product kit. You don't invent it yourself."

Approved by Joe, 2026-12-22 07:37Z (project chat): "both", answering the post that asked "Do you approve these choices?" for sign-up (D3), self-hosted servers (D4) and password reset (D5), and suggested the sender `no-reply@deploybot.dev`.

The kit has it. Section "What the kit provides" says what was read; section "Decisions" says which lines Joe settled and which this spec proposes.

## Problem

Google is the only way to sign in to Deploybot (`api/internal/auth`: `StartGoogle`, `FinishGoogle`), and Google is blocked in mainland China. A person there cannot open the console. MCP sign-in and `deploybot login` fail too, because both end on a console page that needs a console session: `/oauth/consent` (`GET /v1/oauth/requests/{id}`) and `/device` (`GET /v1/auth/device/{user_code}`). The host agent is not affected; it only dials the API.

Expected: a person can create an account with an email address and a password, prove the address by a mailed link, and sign in with them, with no request to a Google host. Google sign-in stays for everyone who uses it.

## What the kit provides (read at server v0.32.0, which this build pins)

- `server/account`: `Register`, `ConfirmRegistration`, `ResendVerification`, `SignIn`, `Forgot`, `InspectReset`, `Reset`, `ChangePassword`, `ChangeEmail`, `SignInWithIdentity`, over a `Store` the product writes (13 methods), with `accounttest.Run` as the contract test and `accounttest` in-memory store. Deploybot pinned v0.17.0; v0.30.0 to v0.32.0 fix the two faults the review found ("The kit's confirm step") and need `pgx` v5.9.2.
- Its rules, which Deploybot takes as they are: one scrypt per sign-in whatever the outcome; "no account" and "wrong password" answer alike; limits count every address, stored only as an HMAC; mailed links are single use, stored as a SHA-256, and the page posts the token so a mail scanner does not use it up; a second registration of an unproven address changes nothing until its own link is confirmed; a Google proof of an address takes an unproven account over. Confirming a registration sets the password typed on the confirm page; the one given to `Register` never signs in.
- `server/password`: scrypt hashes, 10 to 1024 characters.
- `server/mail`: one sender, Resend over HTTPS, no retry. `mail.Sender` is the interface, so another provider can be added in the kit.
- Not in the kit: a schema (each product keeps its tables), the mail text, and any web piece for sign-up, sign-in, forgot, reset or verify pages (web v0.24.0 has none). See "Product Kit items".

Deploybot's own sessions (`app.sessions`, the HttpOnly cookie, 7 days) stay as they are. The kit's `server/session` is not adopted here: nothing in this requirement needs it.

## Decisions

| # | Decision | Source |
|---|---|---|
| D1 | The method is email and password with a mailed verify link, using the kit's `account`, `password` and `mail`. No Deploybot copy of that logic. | Joe |
| D2 | One account per address. A person who has a Google account in Deploybot and wants a password uses "Forgot password" on the sign-in page: the reset link sets one (the kit's rule for an account with no password). A person who registered by email and later signs in with Google at the same address is linked to the same account, because Google vouches for the address (`SignInWithIdentity`). Today that second case is refused as a conflict (`UpsertGoogleUser`). | this spec, the kit's rule |
| D3 | Anyone may register, as anyone with a Google account may today. An account that has not confirmed its link cannot sign in, has no organization, and cannot be added to a project by email. Its personal organization is created when the link is confirmed. | Joe (approved 2026-12-22) |
| D4 | Email sign-in is on only when the server has mail settings. A self-hosted server without them shows Google only, as today. Google settings become optional: a server needs at least one of the two, so a server in mainland China can run with email only. | Joe (approved 2026-12-22) |
| D5 | A password reset signs the person out everywhere: console sessions, MCP sessions and grants, CLI sessions, and every approval still in flight ("Reset" below). Passkeys stay, and a pending 24-hour passkey removal stays (v1.81). The bell shows "Password was reset" for 7 days in the next session, and an audit row is written. | Joe (approved 2026-12-22) |
| D6 | (Replaced for the mail by `docs/spec-email-language.md`, api-v1 v1.106: one language per mail.) The mail is written in English and Simplified Chinese in one message (Chinese-language text is also reported to pass QQ's filters better). The pages are in the console's three languages (`docs/spec-console-i18n.md`): the cards' text is the kit's, its Traditional Chinese is in `console/src/lib/i18n/zh-TW/kit.ts`. | this spec |
| D7 | Not in this version: change of address, change of password while signed in (reset covers it), sign-in by mailed code, an SMTP sender, an operator switch to close registration. Each can be added when someone needs it. | this spec |
| D8 | The person chooses their password once, on the page the mailed link opens. Sign-up asks only for a name and an address, so a stranger who registers someone's address never has a password on the account. | review finding 1, Joe (2026-12-22, "Once, after opening the email") |

## Server

New package `api/internal/account` wires the kit: an `account.Service` over Deploybot's store, the mail sender, and the routes below. It holds no sign-in rule of its own.

**Store.** `account.Store` is implemented by the Postgres store and the memstore, and both pass `accounttest.Run`. Google sign-in moves onto the same store: `FinishGoogle` keeps its handshake and calls `account.SignInWithIdentity` in place of `UpsertGoogleUser`, which is gone, so the linking rule exists once; `RecordGoogleSignIn` then stores what Google reported. `account.Config.SkipVerification` is never set and no setting reaches it. The link token prefix (`dbl_`) differs from every other token prefix Deploybot has.

**The kit's confirm step.** Product Kit `DEF-20261222-account-confirming-a-stranger-s-verify-l-e0ja` (P1) is fixed: `ConfirmRegistration` takes a new password and sets it, for a first link and a resent one, and `Register` hashes before it looks the address up, so a taken address costs the same scrypt as a new one. The kit's `Register` still takes a password; since the page has none, the server passes a random one that it neither stores in the clear nor returns. What is left of the timing difference is the short database write for a new address, behind the limit of 10 registrations a minute per caller; it is accepted. The kit has no call that shows a verify link's address without using it, so `/auth/verify/inspect` reads it through the store's `PeekLink` under the kit's own limiter.

**Disabled users.** The store returns a disabled row like any other, so the kit never tries to create a second account for that person. Deploybot refuses in two places of its own: after a flow returns a user id and before a session is opened (the answer is `invalid_credentials` for a password sign-in, the existing refusal for Google), and before a mail is sent (the `Later` result is dropped). Registering a disabled person's address answers like any taken address. Since `docs/spec-signup-taken-address.md` the owner of a taken address gets an email that says how they sign in; a disabled person still gets none.

**Becoming verified.** An account turns from unproven to proven by three paths: a confirmed link, a reset, and a Google sign-in at its address. The store step of each (`ConfirmRegistration`, `ResetPassword`, `LinkIdentity`) creates the personal organization in the same transaction when it flips `email_verified`, and reports that it did, so `account.verified` is audited on all three.

**Reset.** `ResetPassword` is one transaction that sets the password and deletes, for that user: every row of `app.sessions` (console and MCP kinds, which covers the CLI), `app.oauth_grants` with their refresh tokens, `app.oauth_codes`, `app.oauth_requests`, `app.device_codes` approved by the user and not yet redeemed, and the unused rows of `app.account_links`. `DeleteConsoleSessions` (Sign out everywhere) is not enough and is not reused.

**Stale addresses.** `app.users.email` is the address at a person's first Google sign-in: `updateGoogle` updates the identity's address and never the user's. The migration brings the two in line where they differ and the new address is free. Where it is taken, the row keeps its old address and stays proven: it is a real person who signs in with Google, keeps their organizations and is still found by member add. Only mail is withheld. After the migration, and for any later drift, no reset or verify mail is sent to an account whose Google identity's address differs from `users.email`: the answer is unchanged and nothing is sent, so an old mailbox cannot take the account. A registration at such an address changes nothing and issues no link, because the address belongs to a proven account (the kit's `ErrEmailTaken`, answered like any other). Such a person keeps Google sign-in and gets a password only once change of address exists (D7).

**Migration 0051** (forward and down):

- `app.users`: `password_hash text NOT NULL DEFAULT ''` and `email_verified boolean NOT NULL DEFAULT false`. The migration sets `email_verified = true` for every existing row (each is a person who signed in with Google), then sets `users.email` to the Google identity's address where they differ and no other user holds it. A later insert that omits the column is unproven.
- `app.account_links`: `id`, `user_id`, `purpose` (`verify`, `reset`, `change_email`: no route uses the last one in this version, but the kit's store contract exercises it), `token_hash bytea` (32 bytes, unique), `email`, `pending_password_hash`, `pending_name`, `created_at`, `expires_at`, `used_at`. Explicit grants to `deploybot_api`; a test runs the store as that role.

**Limits.** The kit's `DefaultLimits` (for example 10 sign-ins a minute per address of the caller, 20 an hour per account address, 3 sign-up mails an hour to one address). The counter is the kit's `ratelimit.MemStore`, as Deploybot's other sign-in limits use: the API is one process. The kit's note asks for a shared store when a product runs several instances. That would be a table here, added when the API does. The per-address sign-in limit lets a stranger who keeps guessing lock a person out of password sign-in for that hour; that is the kit's rule and is accepted (Google sign-in and a reset still work).

One limit is Deploybot's own, because anyone can make the server mail any address and the sending domain's standing with QQ and 163 is what the feature rests on: at most 300 account mails an hour for the whole server (`BOT_API_MAIL_HOURLY_CAP`), counted with the kit's `ratelimit`. Over it nothing is sent, the answers stay the same, and one log line an hour says so. A flood can therefore delay real sign-ups for up to an hour, which is the lesser harm. Since `docs/spec-signup-taken-address.md` a daily share for each kind of email comes on top, and a used-up share is refused openly, the same for every address.

**Sweep.** The minute sweep deletes an account that was never proven and has no identity (`email_verified` false and no row in `app.user_identities`), with its links, 7 days after it was created. Such a row can only be an unconfirmed sign-up: it has no session, organization or membership, so nothing else refers to it. The sweep also deletes used or expired links after 7 days.

**Settings.** Email sign-in is on when all three are set, and the API refuses to start with only some of them:

- `BOT_API_RESEND_API_KEY` or `BOT_API_RESEND_API_KEY_FILE`: the Resend key, as an env value or a file like the other secrets (v1.50; both set is refused).
- `BOT_API_MAIL_FROM`: such as `Deploybot <no-reply@deploybot.dev>`; optional `BOT_API_MAIL_REPLY_TO`.
- `BOT_API_ACCOUNT_SALT` or `BOT_API_ACCOUNT_SALT_FILE`: one line of at least 16 random characters for the limiter's HMAC. Not shared with any other key.

`BOT_API_GOOGLE_CLIENT_ID` and `BOT_API_GOOGLE_CLIENT_SECRET` become optional (with `BOT_API_OAUTH_REDIRECT_URIS`), but not one without the other; with neither method configured the API refuses to start. Email sign-in needs `BOT_API_CONSOLE_EMBED=on`, because its routes and pages are the console's.

**Routes (api-v1 v1.84).** All are browser routes on the console origin, beside `POST /auth/signin`, because they set or need the session cookie. Each passes the console write check (`consoleWriteAllowed`), takes the caller's address from the kit's `clientip`, answers `Cache-Control: no-store`, and is refused with `not_found` when email sign-in is off.

| Route | Body | Answer |
|---|---|---|
| `GET /auth/methods` | | `{"google": bool, "email": bool}` for the sign-in page |
| `POST /auth/register` | `email`, `name`, `human_token` (v1.107) | `200 {}` whether the address is new, unproven or taken; `bad_request`, `rate_limited`, `sign_ups_full` and the `human_check_…` codes (v1.107, `docs/spec-signup-taken-address.md`) |
| `POST /auth/verify/inspect` | `token` | `{"email": …}` without using the link up; `invalid_token`, `rate_limited` |
| `POST /auth/verify` | `token`, `password` | sets the new password and the session cookie, `{"next": …}`; `invalid_token`, `weak_password` (the link is not used up), `rate_limited` |
| `POST /auth/verify/resend` | `email` | `200 {}` always, or `rate_limited`, `sign_ups_full` (v1.107) |
| `POST /auth/signin/password` | `email`, `password`, `next` | sets the session cookie, `{"next": …}` (a safe path, as after Google); `invalid_credentials`, `email_unverified` (only after the password matched), `rate_limited` |
| `POST /auth/forgot` | `email` | `200 {}` always, or `rate_limited` |
| `POST /auth/reset/inspect` | `token` | `{"email": …}`; `invalid_token`, `rate_limited` |
| `POST /auth/reset` | `token`, `password` | `200 {}`, no session: the person signs in with the new password; `weak_password`, `invalid_token`, `rate_limited` |

Status codes: `bad_request` and `weak_password` 400, `invalid_credentials` and `invalid_token` 401, `email_unverified` 403, `rate_limited` 429 with `Retry-After`. The console must not take these 401s for an ended session.

`POST /auth/register` answers the same for a taken address, where the kit returns `ErrEmailTaken`, so the form does not say who has an account. The page says "If this address is new, we sent you a link. Already have an account? Sign in or reset your password."

For forgot and resend the lookup and the mail happen after the answer (`account.Later`), so timing says nothing. `Register` is not a `Later`; its timing is described above ("The kit's confirm step"), and its mail is sent after the answer too. A failed send is logged as the provider's status code only. No token, password or address is logged; audit rows carry the user id and never the address typed on a failed attempt.

Member add by email, for a project (`POST /v1/projects/{id}/members`, `projects.go`) and for an organization (`orgs.go`), finds only users with `email_verified`; an unproven account answers `not_found`, as an unknown address does today.

Audit: `account.verified` (account created), `account.password_reset`, `account.identity_linked`. Bell, 7 days: password reset; Google linked to an account that had a password, naming the Google account's address.

## Console

Pages, all without the app frame's signed-in parts: `/signin` gains an email and password form beside "Sign in with Google" (each shown only when `GET /auth/methods` says so), with links to `/signup` and `/forgot`; `/signup` (name and address only); `/verify` (reads the token, shows the address, asks for a new password, and posts both); `/forgot`; `/reset` (shows the address from inspect, takes the new password). The mailed links carry the token in the URL fragment (`/verify#…`, `/reset#…`), so it reaches no server log or referrer.

The pages are the kit's cards (`sign-in`, product-kit `web/v0.36.0`), not a Deploybot copy. `next` works as it does for Google sign-in (`safeNext`), so a person sent to `/signin` from the MCP consent page or the `deploybot login` page returns there after either method. No page loads anything from a Google host; a test checks the built sign-in pages for that.

## MCP and the CLI

No change to `mcp/` or `cmd/deploybot`. Both flows send the person to a console page, and that page accepts any console session. The acceptance test signs in by email and completes an MCP connection and a `deploybot login`.

## Account takeover and recovery

- Whoever controls the mailbox controls the account, as whoever controls the Google account does today. A reset link lasts one hour, works once, and signs every session out (D5).
- A stranger who registers someone else's address gets nothing: they never choose a password, the account cannot sign in until the link in that mailbox is confirmed, and whoever confirms it chooses the password there. An owner who opens such a mail and confirms it has made an account that is theirs alone, under the name the stranger typed.
- Secret reveal is unchanged: it still needs a passkey check, and a new password does not add, remove or replace a passkey. On an account that has a passkey, a stolen mailbox therefore gets a console session but not saved secret values, unless the 24-hour passkey removal runs its course unseen. On an account with no passkey yet, the mailbox holder can add the first one and reveal, because a first passkey needs only a console session in the shipped mode. Both are the same as a stolen Google account today (v1.81).
- Linking trusts Google's `email_verified` for the address, which Google may have checked long ago. It is the kit's rule and today's rule for creating accounts; the bell notice on the password account is the check on it.
- A person with a password only who loses the mailbox has no self-service way back. There is no operator tool for it in this version.

## Mail delivery, and what is not proven

- The API sends through Resend from its own host, so the person's network only has to receive mail. The sending domain needs SPF, DKIM and DMARC records; public reports say QQ and 163 refuse or delay mail without them and limit new senders. None of this was tested from here.
- Not tested: whether `console.deploybot.dev` and the API host open from a mainland network. The Chinese pages thread could not test that either.
- So the release is announced on the Chinese pages only after one real sign-up from a mainland network with a QQ or 163 address. Until then those pages keep their note that sign-in needs Google.

Joe's steps before release (privileged, not done by a thread): a Resend key for Deploybot, the sender address, the DNS records for the sending domain, and the three settings on us1.

## Product Kit items

- Filed by the security review and released in server v0.30.0 to v0.32.0: `DEF-20261222-account-confirming-a-stranger-s-verify-l-e0ja` (verify links and `Register` timing).
- Filed with this spec (`DEF-20261222-web-shared-pieces-for-email-sign-up-sign-2ody`): web pieces for the sign-up, sign-in, forgot, reset and verify pages (form, password field with show and hide, the "check your mail" state, the refusal texts). The console PR waits for the kit release that has them.
- Proposed, not filed: an SMTP sender in `server/mail` for a self-hosted server that cannot use Resend. Filed when a self-hoster asks.
- Deploybot's passkey package is still waiting to be lifted (`DEF-20261217-shared-passkey-package-server-check-and-d8zg`); this spec does not touch it.

## Build order

1. Product Kit: the web pieces (its own item and release).
2. bot-control-plane PR 1: kit server v0.32.0, migration 0051, the store on both back ends with `accounttest.Run`, `api/internal/account`, the routes, Google on `SignInWithIdentity`, settings, `CHANGELOG.md`, `docs/contract-status.md`, `api/docs/design.md`, `api/README.md`.
3. bot-control-plane PR 2: the console pages on the kit pieces.
4. Release, Joe's mail setup, the mainland test, then deploybot-site: the Chinese pages and `llms.txt` drop the Google note.

Rollback: unset the mail settings and email sign-in is off; accounts and passwords stay in the database and Google sign-in is unaffected. The migration's down drops the table and the two columns.

## Acceptance

- Register, confirm, sign out, sign in, forgot, reset and sign in again, on Postgres and on the memstore; `accounttest.Run` passes on both stores, and the store runs as `deploybot_api`.
- An unconfirmed sign-up (never proven, no identity) cannot sign in, has no organization, and is not found by project or organization member add; it is gone 7 days after it was created.
- A stranger registers an address; the owner opens that mail: the password the owner types on the verify page is the only one that signs in. A resent link behaves the same.
- An account that becomes proven by a reset or by a Google sign-in gets its personal organization and an `account.verified` row, as one confirmed by link does.
- A disabled user: password sign-in, Google sign-in, forgot and resend open no session, send no mail and create no second account.
- A Google user whose identity's address differs from `users.email` after the migration (the new address was taken) stays proven, keeps signing in with Google, is found by member add, is never swept, gets no reset mail, and a registration at their old address issues no link. The migration test covers a free and a taken address.
- Register does the kit's one scrypt for a new and a taken address (the kit's own test); a taken one answers the same. It sent no mail until `docs/spec-signup-taken-address.md`; now its owner is told how they sign in.
- Over the hourly mail cap nothing is sent and the answers do not change.
- An existing Google user sets a password by "Forgot password" and then signs in either way to the same account, with the same organizations and passkeys.
- An email account that signs in with Google at the same address is linked; a Google sign-in at an unproven account's address clears its password and sessions.
- A reset removes every console, MCP and CLI session of the user, their grants and refresh tokens, and leaves passkeys. A device code or an OAuth code approved before the reset cannot be redeemed after it, and an open OAuth request cannot be approved.
- Register, forgot and resend answer the same for an address with and without an account; no log line or audit row holds a token, password or typed address.
- With no mail settings: the new routes answer `not_found`, the sign-in page shows Google only. With no Google settings: it shows email only and makes no request to a Google host.
- MCP connect and `deploybot login` complete from an email session.
- Every new route is in `delegated_routes_test.go` terms a browser route: none is reachable with a delegated token.

## Review answers (rev 3)

Security review on PR #182, 2026-12-22. 1: D8, "The kit's confirm step", the verify routes and page. 2: the same kit item; "Routes". 3: "Reset" and Acceptance. 4: "Stale addresses" and the migration (rev 4: those rows stay proven, only mail is withheld, and the sweep takes only accounts with no identity). 5: "Disabled users". 6: "Becoming verified". 7: the migration's default. 8: `change_email` in the links table; organization member add. 9: "Sweep" and the hourly mail cap. 10: 13 methods. 11: the passkey sentence. 12: `SkipVerification`, the token prefix, the lock-out sentence. 13: the bell notice names the Google address.

## Settled with Joe

D3, D4 and D5 are approved as written, and later revisions change none of them. D8 is his choice of 2026-12-22, on the question whether to ask for the password only once, on the page the sign-up email opens. The sender is `Deploybot <no-reply@deploybot.dev>` on the hosted server; Joe did not name another, and it is only the value of `BOT_API_MAIL_FROM`, so it can change without a release. The Resend account, its DNS records and the key stay with Joe; the key is never sent through a chat.
