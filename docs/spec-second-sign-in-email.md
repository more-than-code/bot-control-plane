# A second email with a password, as one more way in (api-v1 v1.112, migration 0068)

**Approved by Joe on 2026-12-27** (decision card in the project thread, "Approve as written" on "Approve the spec for adding a second sign-in email (PR 305)?", answered after rev 2 and its security review were posted).

Rev 2, 2026-12-27, answers the security review of rev 1 (comment on PR 305): D12 to D15 are new, a notice after a password reset through the second address, a reserve so that a full day's share never silences a notice, what happens to an unconfirmed registration, and how a waiting link is voided. D1 to D11 and Q1 are unchanged.

Rev 1, 2026-12-27. Defect Drainer `DEF-20261227-add-a-second-email-with-a-password-to-a-k3jk` (requirement, P3). Tier 3: sign-in, a migration, new routes, a new console page and new emails. bot-control-plane only; no agent-protocol change, no bot-agent PR, no MCP tool.

Asked by Joe, 2026-12-26 (voice, as project memory `github-sign-in` records it): a signed-in person can add another sign-in method, a different email address included, when no account uses it yet; "They want to bind." His rules, the same day:

- Two accounts are never merged.
- The original email stays the account's main one. Invites and product mail use it.
- The added email is only another way to sign in.
- An address that has an account is refused, and only a mail to that address says so, not the page.

Product Kit designed and built it on those rules and released it in `server/v0.67.0` and `web/v0.74.0` (Product Kit item qilu). This spec adopts it. Deploybot adds no sign-in rule and no page of its own (Joe, 2026-12-22: "You don't invent it yourself").

## Problem

Someone who signs in to Deploybot with Google or GitHub can get a password only for the account's own address, through "Forgot your password?". They cannot sign in with another address they own, their work address say. If they lose the Google or GitHub account, the account's own mailbox is the only way back.

## What the person gets

On **Sign-in methods**, a person with no password sees **Add** beside "Email and password". They type an address; their account's own address is filled in and can be changed. The page then says, for every address the same, that an email is on its way.

The email has a link. It opens a page in the console that shows the address and asks for a password, once. After that:

- They sign in with the new address and that password, or as before.
- Sign-in methods shows the address in a row "Second email", with Remove.
- "Forgot your password?" with the second address sends the reset link there.
- The account's email everywhere else is unchanged: the account menu, the Users page, invites, host problem emails, protection emails.
- Their other devices, MCP connections and CLI sign-ins are signed out, as after a password reset.

Their main address gets one email when the request is made and one when it is done. The bell shows the second.

## What the kit provides (read at server v0.67.0 and web v0.74.0)

Checked against the source of `server/account` (`email_signin.go`), the kit README ("A second address, with a password", "A second email with a password") and both changelogs. The Product Kit project's report matches the source.

- `AddEmailSignIn(userID, email, proof)`: for an account with no password and a confirmed own address. It answers before it looks the address up, so the answer is the same for a free and a taken address. It returns `NoticeTo` (the own address, to be told at once) and `Later`, which returns the mail to send: `MailAddEmail` (the link), `MailAddressTaken` (no link, to the holder, at most 3 a day to one address) or `MailReset` (they typed the account's own address or one added before).
- `InspectEmailSignIn(userID, token, ip)`: the address a link is for, without using the link up.
- `ConfirmEmailSignIn(userID, keepSessionID, token, password, ip)`: adds the address and sets the account's password. Only the account that asked can finish. It refuses a weak password before using the link, signs out every other session, and returns `NoticeTo` again.
- The address is stored as one more identity: provider `email`, the address as subject and label. No new table and no new `Store` method. A table that allows only some providers must allow `email`.
- `Methods` returns it as `added_email`, not among the providers. `RemoveIdentity` with `email` takes it off; the password stays.
- From then on the address counts as taken for sign-up, a change of address and a first Google or GitHub sign-in with that address.
- The link lasts 24 hours and is of the kind `change_email`: a new request voids an older one.
- `accounttest.Fixture.EmailSignIn` makes the kit's contract test check that the store takes the provider `email`.
- Web: `SignInMethodsCard` takes `onaddemail`; `SetPasswordCard` takes `purpose="add"` for the link's page; 12 new texts in English and Simplified Chinese. Without `onaddemail` the card is as before.

Limits that come with the kit's design, and are not changed here:

- **Only an account with no password can add one.** A person who signed up by email has an address and a password already and gets no Add. The kit has no second address for them.
- **One added address per account.** A second one is refused until the first is removed.
- **After Remove the password stays**, and works with the account's own address. Such an account has a password, so it cannot add another address later.

## Decisions

| # | Question | Recommendation |
|---|---|---|
| D1 | Own rules or the kit's | The kit's, unchanged. Deploybot wires the routes, the mails' wording and its own protections. |
| D2 | Where the routes live | Under `/v1/me/sign-in-methods/email`, beside the provider routes of v1.97. Console sessions only; refused to MCP and CLI sessions. |
| D3 | When it is offered | Only when email sign-in is on (mail settings present). Otherwise the route answers `not_found` and the page shows no Add, as a provider that is off. |
| D4 | The proof before the request | As every sign-in method change (v1.97, v1.103 D14): an account with a passkey answers the passkey question for this one step; an account without one needs a session at most 10 minutes old, or signs in again. |
| D5 | A passkey question again on the link's page | No. The link reaches only the mailbox of the new address, works only in a session of the account that asked, and that request was already proven. A second question adds a tap and closes nothing. |
| D6 | What the emails name | Not the address that was added. The notice says "a second email" and links to Sign-in methods, which shows it. This keeps the v1.97 rule that a notice carries no text another person chose. |
| D7 | Language of each email | The link mail and both notices: the account's language (v1.106). The mail to a taken address: the language of the account that holds it, since that person reads it; English when unknown. |
| D8 | Share of the day's emails | The "sign-in notices" share: 10 changes a day for the whole server, 3 a day for one person. One added address counts as one change and sends up to three emails. See "Emails and limits". |
| D9 | Where Deploybot lists identities itself | `/v1/me` leaves the provider `email` out of `identities`; the address is in `GET /v1/me/sign-in-methods` only. Mail about hosts and protection goes to the account's own address as today. |
| D10 | The link's page | `/add-email`, like `/verify` and `/reset`. For a signed-in person; signed out, it says to sign in first and the link still works afterwards. |
| D12 | A password reset through the second address | When it is done, the account's own address gets a notice and the bell shows it (review M1). A reset through the own address sends none, as today: its link went there. |
| D13 | A full share must not silence a notice | Notices 3a and 3b are never held back. The notice of a removed method and D12's notice pass a full server share for the first 2 a day of one person, as the protection alarms do since PR 292 (review M2). |
| D14 | Voiding a waiting link | "Sign out everywhere" also voids the person's waiting link. So do a new request, a password reset and the 24 hours (review L). |
| D15 | Where the server's owner sees a second address | The audit log (`account.identity_linked`, provider `email`). The Users page is Product Kit's and shows the main address only (review L). |
| D11 | The down script | Deletes the added addresses, then restores the old check. Those people keep their password and sign in with the account's own address. |

## API (api-v1 v1.112)

All additive. Console sessions only; each new route says `delegatedDeny` in `contractRoutes` and joins `delegated_routes_test.go`.

| Route | Body | Answer |
|---|---|---|
| `GET /v1/me/sign-in-methods` | | adds `"added_email"`, left out when there is none. `identities` never holds the provider `email`. |
| `POST /v1/me/sign-in-methods/email` (new) | `{"email", "password"?, "credential"?}` | `{}` for every address, taken or free. The mails go out after the answer. |
| `POST /v1/me/sign-in-methods/email/inspect` (new) | `{"token"}` | `{"email"}`. Uses nothing up. |
| `POST /v1/me/sign-in-methods/email/confirm` (new) | `{"token", "password"}` | `{}`. Ends every other session of the person, MCP and CLI included. |
| `DELETE /v1/me/sign-in-methods/{provider}` | `{"password"?, "credential"?}` | `provider` may now be `email`: removes the second email. The password stays. |
| `POST /v1/me/passkey-check/start` | | the purposes `add_sign_in_method` and `remove_sign_in_method` take the target `email`. |
| `GET /v1/me` | | `identities` leaves out the provider `email`. |
| `POST /v1/me/sessions/signout-all` | | also voids the person's waiting link (D14). |
| `POST /auth/reset` | | unchanged body; through the second address it also sends D12's notice. |

Refusals:

| Code | Status | When |
|---|---|---|
| `has_password` (new) | 409 | The account has a password already, at the request, the inspect or the confirm. |
| `email_taken` (new) | 409 | At confirm only: another account got the address after the link was sent. Nothing changed. The request never answers it. |
| `identity_conflict` | 409 | At confirm: the account has another added address. New as an API code; until now only the provider callback's page used the word. |
| `invalid_token` | 401 | The link expired, was used, or was replaced by a newer request. |
| `wrong_account` | 403 | The link belongs to another account than the one signed in. New as an API code, as above. |
| `weak_password` | 400 | The link stays usable. |
| `email_unverified` | 403 | The account's own address was never confirmed. |
| `proof_needed`, `step_up_required` | as v1.97, v1.103 | The session is older than 10 minutes, or the passkey question was not answered. |
| `rate_limited` | 429 | The person's 3 a day, or the server's share, is used up. |
| `not_found` | 404 | Email sign-in is off. |

One sentence for v1.112 goes into `docs/contract-status.md`. Main Dev copies the contract section at release.

## Migration 0068

```sql
ALTER TABLE app.user_identities DROP CONSTRAINT user_identities_provider_chk;
ALTER TABLE app.user_identities ADD CONSTRAINT user_identities_provider_chk
    CHECK (provider IN ('google', 'github', 'email'));
```

No new table, column or query, so no new grant; the store's `LinkIdentity`, `UnlinkIdentity` and `UserByIdentity` already run as `deploybot_api`. The row holds the address in `provider_subject` and `label`; its `email` column stays empty, as for any method a person adds, so `AddressCurrent` and the sweep of unconfirmed accounts are untouched. The existing unique rule on provider and subject keeps one address on one account.

The down script (D11) is hand-run: `DELETE ... WHERE provider = 'email'`, then the old check. The migration joins the down-and-forget test helpers, since it changes an older table. It is run up, down and up again against the test database by the author and the reviewer.

## Server

- `go.mod`: `product-kit/server` from v0.65.1 to v0.67.0 or newer. v0.66.0 only adds to `approval`; v0.67.0 is additive and makes three flows ask the store `UserByIdentity` once more.
- `api/internal/account`: `AddEmailSignIn`, `InspectEmailSignIn`, `ConfirmEmailSignIn` wrap the kit's. They write the audit rows (`account.identity_linked` with provider `email` and how `methods`; removal as today) and send the mails. The audit row holds the address as its label, as it holds a provider's label today; the mails do not (D6).
- `api/internal/api/sign_in_methods.go`: the three handlers; `knownProvider` for removal takes `email`; `methodProof` is reused for the request (D4). `ProviderName("email")` is "a second email" in each language, for the bell and the removal notice.
- Memstore accepts the provider; `accounts_integration_test.go` sets `EmailSignIn: true` in the kit's `Fixture`.
- Protected projects: the request is one of D14's steps. Inspect and confirm get a named exemption in the test that walks every changing route, with the reason of D5.
- When only the second step of the confirm fails (the address is stored, the password is not), the kit returns both an error and the notice: the notice still goes out, and the person sets the password with "Forgot your password?".

## Emails and limits

Four new emails, each in English, Simplified and Traditional Chinese (D7). None holds the added address (D6).

**1. The link, to the new address**

> **Subject:** Add this email to your Deploybot account
>
> Open this link to use this address as a second way to sign in to your Deploybot account, and to choose a password. It works once, for 24 hours, while you are signed in to that account.
>
> **[Add this email]**
>
> If you did not ask for this, ignore this mail. Nothing changes without this link.

**2. To an address that has an account** (instead of the link)

> **Subject:** This address already has a Deploybot account
>
> Someone, probably you, tried to add this address to another Deploybot account as a second way to sign in. It was not added: this address has an account of its own, and two accounts cannot be joined. You sign in to it with {ways}.
>
> **[Sign in]**
>
> If this was not you, there is nothing to do. Nothing on your account has changed.

**3a. Notice to the account's own address, at the request**

> **Subject:** A second email was requested for your Deploybot account
>
> Someone signed in to your Deploybot account asked to add a second email address with a password. Nothing has changed yet. It is added only if the link sent to that address is opened while signed in to your account.
>
> **[See your sign-in methods]**
>
> If this was you, there is nothing to do. If it was not, someone else is signed in to your account: sign out everywhere, which also cancels this request, then check your sign-in methods.

**4. Notice to the account's own address, after a password reset through the second email (D12)**

> **Subject:** Your Deploybot password was reset with your second email
>
> The password of your Deploybot account was reset with a link sent to your second email address. You were signed out everywhere.
>
> **[Sign in]**
>
> If this was you, there is nothing to do. If it was not, someone else reads that mailbox: choose "Forgot your password?" with this address to set a new password, then remove the second email on Sign-in methods.

**3b. Notice to the account's own address, when it is done**

> **Subject:** A second email can now sign in to your Deploybot account
>
> A second email address and a password were added to your Deploybot account. Your other devices and connected apps were signed out.
>
> **[See your sign-in methods]**
>
> If this was you, there is nothing to do. If it was not, remove the second email on that page, then choose "Forgot your password?" on the sign-in page with your own address to set a new password. Removing the address alone is not enough: the password would still work.

The Chinese texts are written in the build PR with the words of `console/docs/i18n-terms.md`.

Limits:

- A request counts against the person's 3 and the server's 10 when it is made, whether or not it is ever confirmed; the kit counts there, before it looks the address up. So four accounts without a password can use the server's share up by typing addresses.
- That must not silence anything (D13). 3a cannot be lost: without room the request is refused. 3b is sent at confirm without asking the share. The notice of a removed method and D12's notice take the share when there is room, and past it the first 2 a day of one person still go out. This changes `noticeShare`, which today drops a removal notice when the share is full.
- The kit counts one added address as one change of the "sign-in notices" share (`ChangeMails`, 10 a day for the server; `ChangeDay`, 3 a day for one person in Deploybot). When the share is full the request is refused with `rate_limited`, so a change never happens without its notice.
- One change sends up to three emails (the link or the taken mail, and two notices). Until now a change sent one. So the share's worst day is 30 emails, not 10. Only signed-in accounts without a password can cause it, three times a day each. Recommended: keep 10. The other choice is to lower the share to 5 changes a day.
- The mail to a taken address also counts in the kit's 3 a day to one address, together with the sign-up one (spec-signup-taken-address D5).
- `account.SharesOf` and `TestEveryEmailHasAShare` name the new sending places.

## Console

- `package.json` in `console/` and `demo/web/`: kit web from v0.68.0 to v0.74.0, both lockfiles byte-equal. This passes v0.69.0 to v0.73.0. v0.69.0 needs PR 297 in dev first; the step to v0.70.0 belongs to the thread "Explain sign-up with a used email". This build comes after both and takes v0.71.0 to v0.74.0. The Traditional Chinese of every new kit text goes into `zh-TW/kit.ts` (12 for this feature).
- `/account/sign-in`: passes `onaddemail` when email sign-in is offered. An account with a passkey answers the passkey question first, as for Google and GitHub. Remove on the "Second email" row calls the existing removal with `email`.
- `/add-email` (new, static page): the kit's `SetPasswordCard` with `purpose="add"`, `oninspect`, `onsubmit` and `methodsHref="/account/sign-in"`. It is left out of the redirect to the sign-in page, which would lose the link's token. Deploybot's own texts for it (the page title) come in three languages.
- The bell: the existing "method added" item with the name "a second email". The password reset item must show for D12; the console drops it today (DD 2i32), so that fix is part of the console PR.
- `CHANGELOG.md`: one bullet.

## MCP and the CLI

No tool and no change. The routes refuse delegated sessions. Adding the address signs MCP connections and the CLI out once, as a password reset does; they sign in again.

## Security

- **Taken addresses stay private.** The request answers `{}` before the address is looked up, for every address, and only the mail differs. `email_taken` exists only at confirm, for the account that already holds a link to that mailbox.
- **No merge, no takeover of an address.** An address a confirmed account has, as its own or added, is never added. One that was registered and never confirmed can be added; the kit's rule, since that registration proves nothing.
- **A stolen session.** It cannot start this on an account with a passkey (D4). On an account without one it can, within 10 minutes of the sign-in or after signing in again, and the owner is mailed at once (3a) and again when done (3b), with what to do. The same door exists today for adding Google or GitHub.
- **The second mailbox becomes a way in.** Whoever reads it can reset the account's password. That is what the feature is; the person chooses the address. Changes to a protected project still ask for the passkey.
- **A reset through the second address is told (D12).** Without it, whoever reads the second mailbox could reset the password and the owner would only see their devices signed out. The kit's `Reset` returns the user and not the address, so the handler reads the link's address with `InspectReset` first and compares it with the account's own; no kit change is needed.
- **An address someone registered and never confirmed.** After it is added, the kit finds the account it was added to, not the registration: sign-in with that address and the registration's password fails, its confirmation link answers `invalid_token`, and "send again" sends nothing. The unconfirmed row is deleted by the usual sweep after 7 days.
- **A waiting link (D14).** It works only in a session of the account, so ending the sessions already stops it; `POST /v1/me/sessions/signout-all` also calls the kit's `CancelEmailChange`, which voids it.
- **Removing is not undoing.** The password stays after Remove. Mail 3b and the question before Remove send a person who did not add it to the password reset.
- Tokens are in the link's fragment, as the other account links. Log lines name no address.
- Not touched: Google and GitHub handshakes, passkeys, the removal wait for lost passkeys.

## Rollout and rollback

Migrate, then the API. Nothing changes for an account until its owner uses Add.

Rolling the API back without the down script: an added address stops signing in, and the older Sign-in methods page shows it as a provider row named "email". The password and every other way in keep working. With the down script the rows are deleted (D11).

At the release: one line in the Privacy Policy on deploybot.dev (an account can store a second email address), filed as its own item when the build starts.

## Build order

1. Server PR: kit server version, migration 0068, routes, mails, tests. Needs PR 292's limits (in dev).
2. Console PR: kit web v0.74.0, the Add button, `/add-email`, texts. After PR 297 and the step to web v0.70.0 are in dev.

Both ship in the same release: the mails link to a page the console must have.

## Acceptance

1. A Google-only account without a passkey, signed in under 10 minutes ago, adds a free address: the answer is `{}`, the link mail goes to that address and notice 3a to the own address.
2. The same with an address another confirmed account has: the same answer, no link, mail 2 to the holder in the holder's language, at most 3 a day.
3. The link's page shows the address; a weak password is refused and the link still works; a good one adds the address, sets the password, signs out the other sessions and sends notice 3b. The bell shows it.
4. The person signs in with the second address and the password. `GET /v1/me` and the Users page still show the main address, and `identities` holds no `email` row.
5. An account with a passkey is asked for it at the request and at Remove; without the answer the route says `step_up_required`.
6. An account with a password gets `has_password` and sees no Add.
7. A link opened in another account answers `wrong_account`; an expired or replaced one `invalid_token`.
8. Sign-up, a change of address and a first GitHub sign-in with an added address treat it as taken.
9. Remove takes the row away; the address no longer signs in; the password still works with the own address.
10. With mail settings absent the route answers `not_found` and the page has no Add.
11. MCP and CLI sessions are refused on all three new routes.
12. The fourth request of a day by one person, and the eleventh on the server, answer `rate_limited`.
13. Migration 0068 runs up, down and up; the kit's contract test passes with `EmailSignIn: true`; the role test runs the store code as `deploybot_api`.
14. A password reset through the second address mails notice 4 to the own address and shows in the bell; one through the own address sends no notice.
15. With the server's share of changes used up, removing a sign-in method still mails the owner, and so does a reset through the second address, for the first 2 a day of that person.
16. An address registered and never confirmed is added to another account: sign-in with it and the registration's password fails, and the registration's link answers `invalid_token`.
17. After "Sign out everywhere" a waiting link answers `invalid_token`.
18. Each new text exists in English, Simplified and Traditional Chinese.

## Alternatives not chosen

- **Let accounts with a password add a second address too.** The kit does not offer it, and it is not what Joe asked for. If wanted, it is a Product Kit item.
- **Say on the page that the address is taken.** Against Joe's rule: anyone signed in could type addresses and learn who has an account.
- **Name the added address in the notices.** Clearer, but puts text a stranger chose into a Deploybot mail to the owner.
- **Routes under `/auth/`.** Those are the signed-out sign-up and reset routes; these need the session, the write check and the passkey question that `/v1/me/sign-in-methods` already has.

## Open for Joe

- Q1: approve as written, with D5 (one passkey question, at the request) and D8 (keep the share at 10 changes a day). **Answered 2026-12-27: approved as written.**

## Numbers

api-v1 **v1.112** and migration **0068**, the next free ones on 2026-12-27: dev holds v1.111 (PR 293) and 0067; open PRs 298 (v1.105, 0065) and 302 (v1.109) claim nothing higher, and bot-agent has no open contract PR. The build checks again before it merges.
