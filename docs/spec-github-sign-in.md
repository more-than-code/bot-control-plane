# Sign-in methods and GitHub sign-in (api-v1 v1.97, migration 0060)

Rev 1, 2026-12-26. **Approved by Joe on 2026-12-26** (decision card in the project thread, "Approve as written"). Defect Drainer `DEF-20261225-adopt-product-kit-s-shared-sign-in-metho-vcmt` (requirement, P3). Tier 3: sign-in, a migration, new routes and a new console page. bot-control-plane only; no agent-protocol change, no bot-agent PR, no MCP tool.

Direction from Joe, 2026-12-26 (project chat): "Yes to both", answering "Shall I start the specs for the Users page and GitHub sign-in?". This spec is that start.

## Problem

1. A person cannot see, add or remove the ways to sign in to their account. Someone who signed up by email cannot add Google, and nobody can add a second way in before losing the first.
2. Deploybot still joins a Google sign-in to an existing confirmed account whenever the addresses match. Product Kit tightened that rule in `server/v0.58.0`: a provider joins only when it runs the mailbox. Deploybot pins `server/v0.50.0` and cannot take a newer kit server without this work (the release is breaking for it).
3. There is no GitHub sign-in. Deploybot's users are developers, most have a GitHub account, and Google cannot be reached from mainland China.

## What the kit provides (read at server v0.63.0 and web v0.65.0)

Nothing here is written in Deploybot; all of it is adopted.

| Piece | Kit | What it does |
|---|---|---|
| Join rule | `account.SignInWithIdentity`, `Identity.HostsMailbox` | A sign-in seen before opens its account, found by the provider's number for the person, never by address. A new one with a verified address: no account has the address, a new account; an account never confirmed it, the sign-in takes the account over (its password, sessions and links go); an account confirmed it, joined only if the provider runs that mailbox (Gmail, Google Workspace), else `sign_in_first` and nothing is stored. |
| Methods | `account.Methods`, `ProveOwner`, `AddIdentity`, `RemoveIdentity` | List, add, remove. A change needs a proof: the password, or a session at most 10 minutes old. The last way in cannot be removed. A removal signs every other session out. 10 proofs an hour. |
| Store | `Store.LinkIdentity(ctx, Join)`, `Identities`, `UnlinkIdentity`, `LabelIdentity`; `accounttest.Run` | Deploybot writes these four against its tables; the kit's test checks them, races included. |
| Google | `signin/google` | The handshake (signed state cookie, PKCE, nonce); fills in `HostsMailbox` by Google's own rule and the label. |
| GitHub | `signin/github` with `Email: true` | The handshake; reads the person's number, login and verified primary address; `Result.Identity()`. GitHub never runs a mailbox, so it never joins a confirmed account by itself. |
| Page | web `sign-in-methods`: `SignInMethodsCard`, `signInMethodsText` | The card with Add and Remove and the proof step. |
| Sign-in page | web `sign-in`: `SignInCard` `methods.github`, `ongithub`, `refusal` | The "Continue with GitHub" button and the sentences for `sign_in_first`, `identity_unverified`, `identity_conflict`, `identity_taken`, `wrong_account`, `proof_needed`, `last_method`. |

## Decisions

| # | Question | Recommendation |
|---|---|---|
| D1 | Who may make an account with GitHub | Anyone whose primary address GitHub has verified, as with Google and email today. Without a verified address (or when the person withholds it) a new person is refused with "GitHub gave no verified address" and offered the other ways in; a person already known by their GitHub number still gets in. |
| D2 | GitHub's address already has a confirmed Deploybot account | Never joined automatically. The sign-in page says to sign in as before and add GitHub under Sign-in methods. This is the kit's rule: GitHub checked the address once, perhaps years ago, and it may be someone else's now. |
| D3 | Which GitHub app | A new OAuth app only for sign-in, registered by Joe. Not the "Connect GitHub" app: that one asks to read packages, and a sign-in should ask for the address only. The kit also needs an OAuth app here, since a GitHub App's token carries no address permission. |
| D4 | Google's handshake | Move the console's Google sign-in to the kit's `signin/google`, so the mailbox rule and the "add Google" flow are the kit's code and not a local copy. The two token-returning routes `GET /v1/auth/google/start` and `POST /v1/auth/google/callback` have had no caller since the console moved into the API binary; they answer `410 gone`. |
| D5 | The proof for a change | The kit's: the password, or a sign-in within the last 10 minutes. An account without a password (everyone who uses Google only) is asked to sign in again and comes back to the page. A passkey is not accepted as proof, because the kit has no such proof; if that is wanted, it is a Product Kit item, not built here. |
| D6 | Telling the person | After every add, removal and automatic join: a bell notice, and an email to the account's address when the server sends email. Both say what to do if it was not them. |
| D7 | Left out | GitHub Enterprise Server, Sign in with Apple, membership by GitHub organization, and any MCP tool. Accounts are never merged. |

## Server

Kit server from v0.50.0 to the newest release at build time (at least v0.58.0; v0.51 to v0.63 are otherwise additions only).

**Migration `0060_identity_label`.** `ALTER TABLE app.user_identities ADD COLUMN label text` (nullable), with `label = email` filled in for the Google rows there are. Down drops the column. The provider check already allows `github`. A GitHub identity whose address was withheld stores `email = ''`, `email_verified = false`. `deploybot_api` gets what `UnlinkIdentity` needs on `app.user_identities` (DELETE, if it is missing), with the test that runs the store as that role.

**Store.** `LinkIdentity` takes the kit's `Join`; new `Identities`, `UnlinkIdentity`, `LabelIdentity`, in `api/internal/db` and `api/internal/memstore`. `accounttest.Run` passes with 0 skipped. `RecordGoogleSignIn` becomes one function for any provider (address, last sign-in).

**Settings.** `BOT_API_GITHUB_SIGNIN_CLIENT_ID` and `BOT_API_GITHUB_SIGNIN_CLIENT_SECRET_FILE` (or `..._SECRET`, by the existing rule that only one of the pair is set). GitHub sign-in is on when both are set and the console origin is known. The state cookies are signed with a key the API makes at start: a restart ends sign-ins that were under way, as it does today.

**Browser routes** (console origin, outside `/v1`, none takes a token):

| Route | Change |
|---|---|
| `GET /auth/methods` | Answers `{"google","email","github"}`. |
| `POST /auth/signin` | Body gains `"provider"`: `"google"` (the default) or `"github"`. Same write check, same limit per address, same answer `{"authorize_url"}`. |
| `GET /auth/google/callback` | Now the kit's handshake. |
| `GET /auth/github/signin/callback` | New. `/auth/github/callback` stays the Connect GitHub page. |

Both callbacks: a handshake that was started to add a method goes to `AddIdentity` and back to `/account/sign-in`, with `?error=<code>` on a refusal, and opens no session. Otherwise `SignInWithIdentity`, allowed to create an account; a refusal goes to `/signin?error=<code>` (`sign_in_first`, `identity_unverified`, `identity_conflict`); a disabled account gets today's "This account cannot sign in"; a failed handshake gets today's "Sign-in could not be completed" page. The GitHub token is used once and dropped; nothing of it is stored or logged.

**`/v1` routes** (api-v1 v1.97; console only, refused to delegated sessions: the read is `delegatedDenyRead`, the writes `delegatedDeny`):

| Route | Answer |
|---|---|
| `GET /v1/me/sign-in-methods` | `{"password": bool, "identities": [{"provider","label"}], "fresh": bool}`, the kit's shape. |
| `POST /v1/me/sign-in-methods/{provider}` | Body `{"password"?}`. Checks the proof, starts the handshake, answers `{"url"}`. `provider` is `google` or `github`, and must be on. |
| `DELETE /v1/me/sign-in-methods/{provider}` | Body `{"password"?}`. Removes it, signs every other session out (MCP and CLI sessions too) → `{}`. |

Refusals, by the kit's codes: `proof_needed` (403), `wrong_password` (401, not an ended session), `last_method` (409), `email_unverified` (409), `rate_limited` (429), `not_found` for a provider that is off. `GET /v1/me` `identities[]` gains `label`.

**Audit and notices.** `account.identity_linked` (it exists) carries the provider and how it came about (sign-in or the methods page); new `account.identity_removed`. The bell's `google_linked` notice becomes one notice per add, join or removal, naming the provider and its label. The emails are two new texts beside the sign-in emails, English then Simplified Chinese, sent only when mail is configured.

## Console

Kit web from v0.58.0 to the newest release at build time (at least v0.62.0).

- **`/account/sign-in`**, "Sign-in methods": `PageHeader` and `SignInMethodsCard`, with the providers the server has on. `passwordHref` is the reset page. A row for it in the account menu, before Passkeys.
- **Sign-in and sign-up pages**: the GitHub button when `methods.github` is on, and `refusal` from `?error=`.
- **Text**: the kit's 33 new texts (26 `methods_…`, seven `signin_error_…`) are added in Traditional Chinese to `zh-TW/kit.ts`; Deploybot's own few (the menu row, the page title, the two notices) in all three languages, with `console/docs/i18n-terms.md` updated.
- No local copy or patch of a kit component. A gap goes to the Product Kit project.

## MCP and the CLI

No change and no new tool. MCP sign-in and `deploybot login` end on console pages that take any console session, so a person who signed in with GitHub can approve both. Sign-in methods are the person's own: the API refuses those routes to delegated sessions.

## Security

- A person is matched by GitHub's account number, never by login or address. The login is a label, refreshed at each sign-in.
- No automatic join to a confirmed account (D2). The one takeover is the kit's existing rule for an account that never confirmed its address.
- Adding a method needs the proof and the write check; the handshake carries a signed note naming the account, so a callback opened in another account's browser is refused (`wrong_account`).
- State cookie signed, HttpOnly, 10 minutes, cleared by every callback; PKCE S256.
- `sign_in_first` tells someone who controls a GitHub account with a verified address that Deploybot has an account for that address. The kit accepts that; nothing else is revealed.
- Rolling the API back below this release: Google sign-ins keep working; a person who has only GitHub cannot sign in until it rolls forward. Migration 0060 can stay.

## Joe's steps (before GitHub sign-in is switched on)

1. Register an OAuth app on GitHub under the organization: name "Deploybot", homepage `https://deploybot.dev`, callback `https://console.deploybot.dev/auth/github/signin/callback`.
2. Put its client id and secret into the API's settings on us1 (Ops, root). Never in chat.
3. Nothing changes in Google Cloud: the Google callback address stays `https://console.deploybot.dev/auth/google/callback`.

Until step 2, the release runs with GitHub off and everything else on.

## Build order

1. **Server, methods and the rule**: kit server, migration 0060, the store, Google on the kit handshake, `sign_in_first`, the methods routes, notices and emails, the two retired routes. No GitHub yet.
2. **Console**: kit web, the Sign-in methods page, the menu row, refusals on the sign-in page, Traditional Chinese texts.
3. **GitHub**: the settings, `signin/github`, the callback, the button, `docs/` and `CHANGELOG.md`.

Each is its own pull request into `dev`, reviewed by a separate thread.

## Acceptance

1. `accounttest.Run` passes against Postgres and the in-memory store, 0 skipped; migration 0060 runs up, down and up.
2. A Gmail or Workspace Google sign-in whose address has a confirmed email account joins it, and the account gets the notice. A Google account on any other mailbox gets `sign_in_first` and nothing is stored.
3. A new GitHub person with a verified address gets an account and lands on `/projects`; with none, `identity_unverified`. One whose address has a confirmed account gets `sign_in_first`; after signing in as before and adding GitHub on the page, GitHub signs in to that same account.
4. Add and remove need the proof: at once within 10 minutes of signing in, the password after that, a new sign-in for an account with no password. The only way in has no Remove, and the server answers `last_method`.
5. A removal signs the other sessions out and keeps this one.
6. A renamed GitHub login keeps its account, and the page shows the new login after the next sign-in.
7. A delegated (MCP) session is refused on all three `/v1/me/sign-in-methods` routes (`delegated_routes_test.go`).
8. With the GitHub settings unset, `GET /auth/methods` says `github: false`, no button shows and the callback answers 404.
9. The page is checked at 390 px in English and both Chinese scripts, light and dark.

## Numbers

api-v1 v1.97 and migration 0060, checked against the open pull requests on 2026-12-26: PR 252 has v1.96, and the Users page spec (PR 253) has v1.98 and migration 0059. `docs/contract-status.md` gets its sentence with the first code PR.
