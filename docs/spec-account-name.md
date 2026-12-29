# An account goes by its own name (api-v1 v1.131)

Rev 1, 2026-12-29. **Approved by Joe on 2026-12-29** (card "Approve as written"). Defect Drainer `DEF-20261229-show-the-account-s-address-or-username-a-vo5l` (requirement). Tier 3: an api-v1 addition and a user-visible flow. No migration, no agent change, no MCP change, no new kit version needed.

![The menu today, after a sign-up with email or Google, and after one with GitHub](images/account-name.png)

The picture is a sketch with made-up names.

## Problem

The organization menu calls a person's own account "Your account". It doesn't say which account that is. Joe, 2026-12-29, in the Product Kit project, on a picture of this menu (passed on by the project's coordinator): "each account shows its account address", "whichever comes first, it becomes the primary account username or email", and a GitHub username "should also be unique in our product".

Product Kit has the rule since `web/v0.83.0` (README, "What the person's own account is called"). Our menu is our own code, so this spec applies the rule here.

## The rule

| First signed up with | The account is called |
|---|---|
| Email or Google | The main email address |
| GitHub | Its username, unique in Deploybot |
| GitHub, but the username is taken, reserved or not a valid name | The main email address, until the person picks a username |
| Neither is known (an older API, the public demo) | "Your account", as today |

- Adding another way to sign in later changes nothing.
- When the person changes their main email address, the name follows it.
- When a person who signed up with GitHub removes GitHub as a way to sign in, the account goes by the main email address (the kit's rule).
- Sign-in still finds people by the provider's permanent id. This name is never used to recognise anybody.

## What the person sees

- **Menu, phone sheet, header button, breadcrumb, page title, projects list:** the name alone. Long names end in "…" where the space is fixed.
- **The account stays first in the menu, with a small "You"**, also on the phone sheet. An organization's name is free text, so somebody could name one "ann@example.com"; that one never gets the mark.
- **Sentences, choices in a form and approval pages:** "Your account (ann@example.com)", so nobody takes the address for another person's or for an organization.
- **The approval page for a new database backup** uses the same words. It prints the stored name ("Ann's org") today.
- **Account settings, only after a sign-up with GitHub:** a "Username" card with the kit's name box. It is where a person picks a username when theirs was taken, or changes it, once in 30 days as for organizations.
- **Turning the account into an organization:** the name box starts with the username, or empty. It never starts with the address, because others would see it. The username stays with the organization, also when it gets another name, and the new account goes by the main email address. That is the kit's rule (`org.Converter`, checked by its test suite); the dialog says so in one line.
- **Account settings no longer offer to turn the account into an organization** (Joe, 2026-12-29, after the approval: "we can just remove that button for the turn into an organization button under that settings"). A project's Members tab still does, the only way to share a project of the account. A link to the account's Members tab opens its projects.
- All texts in English, Simplified and Traditional Chinese.

## API (api-v1 v1.131)

`GET /v1/me` gets one more field. Nothing else changes.

| | Before | After |
|---|---|---|
| `GET /v1/me` | no such field | `"account": {"name": "ann-dev", "github": true}`, or `null` for a person without an account |

- `name` is worked out by the rule above. `github` says that the person signed up with GitHub, which is when the Username card shows.
- `orgs[].name` keeps the stored name and `orgs[].handle` the unique one. `handle` can now have a value on a personal organization.
- The name goes to its own person only. `/v1/me` already carries their address, to their AI agents too. No other answer, email or log gets it.
- The change is an addition: an older console ignores it, and a newer console with an older API shows "Your account".
- The public demo builds its answers from a fixed list of fields, so visitors see "Your account" and never the demo account's address.

## Server

- **What came first.** `CreateUser` writes the user and the identity of a sign-up with one time. A `github` identity with the user's own `created_at` is a sign-up with GitHub. Anything else is email or Google, and both show the main email address. Nothing new is stored.
- **The username.** After a sign-in with GitHub, when the account was made with GitHub and has no unique name, the server asks the kit's `handle.Service.Rename` for the login GitHub just reported. This covers a new account at once and an existing one at its next sign-in. Until then an existing one goes by its email address.
- A refusal by the kit (taken, reserved, not a valid name) leaves the account without a username. Any other error is logged and tried again at the next sign-in. Neither stops the sign-in.
- The name comes from what GitHub reports during that sign-in, never from a request and never from the label we stored earlier: a login given up on GitHub can pass to somebody else.
- Usernames and organization names share one list (`app.org_handles`), so `ann-dev` can't be both. Getting a username is written to the history like any other change of a unique name.
- `PUT /v1/orgs/{id}/handle` serves the Username card as it is: owner only, and closed to AI agents.

## Security

- An organization called like a person's address or username: the "You" mark, the first place and "Your account (…)" in every decision tell them apart.
- Taking a name first: a person who signs up with GitHub now takes their login's name. First come, first served already holds here, and the kit's reserved names stay closed.
- A name that is "not available" can now mean that somebody with that GitHub username uses Deploybot. The answer doesn't say whether a person or an organization has it.

## Not in this change

- MCP's `list_orgs` keeps the stored name with `personal: true`.
- Emails keep the words they have.
- A username for people who signed up with email or Google.

## Acceptance

1. A sign-up with email, and one with Google, shows the main email address; adding GitHub later changes nothing.
2. A sign-up with GitHub as `Ann-Dev` shows `ann-dev`; adding a second email later changes nothing.
3. A sign-up with GitHub whose name is taken or reserved succeeds, shows the email address, and shows the chosen username after the person picks one in Account settings.
4. An account made with GitHub before this version gets its username at its next sign-in, once. A name the person chose since is not replaced.
5. An organization named exactly like the address appears after the account and without "You".
6. The name box for turning the account into an organization never contains the address.
7. No answer to another person contains the name from `account`; a visitor of the demo sees "Your account".
8. The menu, the phone sheet and one approval page hold a 60-character address at 390 px without scrolling sideways, in all three languages.

## Tests, order, rollback

- Store tests against PostgreSQL and the in-memory store for 1 to 4, HTTP tests for `/v1/me` and the sign-in callback, console tests for 5, 6 and the wording (`personal-spaces.test.ts` changes where it reads "Your account"), a demo test for 7, and screenshots for 8. Gates: `go`, `db`, `console`, `charts` as the path map selects.
- One pull request, API and console together, since one binary serves both. It touches the approval pages that open pull request 383 may also touch, so it merges the latest `dev` before review.
- Rollback: the older server shows "Your account" again. Usernames given in between stay with their accounts and do no harm.
