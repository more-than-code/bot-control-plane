# A Users page for the person who runs the server (api-v1 v1.98, migration 0059)

Rev 1, 2026-12-26. **Approved by Joe on 2026-12-26** (decision card in the project thread, "Approve as written"). Defect Drainer `DEF-20261225-console-adopt-the-kit-s-owner-only-users-2bix` (requirement, P3). Tier 3: a migration, one new route, one new field and a new console page. bot-control-plane only; no agent-protocol change, no MCP tool and no bot-agent PR.

Direction from Joe, 2026-12-26 (project chat): "Yes to both", answering "Shall I start the specs for the Users page and GitHub sign-in?".

## Problem

Nobody can see who has an account on a Deploybot server without reading the database. Since email sign-up (v1.84) anyone may register, so the person who runs the server has no view of who did.

Product Kit has a shared answer: one account is the product's **owner**, and only that account sees a Users page. Deploybot adopts it and writes none of it itself.

## What the owner gets

A page `/users`, "Users", reached from the account menu. It lists every account, newest first:

| Column | From |
|---|---|
| User | the account's name; the email when there is no name |
| Email | the account's address |
| Joined | when the account was made |
| Last used | the latest moment any live session of the account was used: console, agent (MCP) or CLI. Empty when the account is signed out everywhere. |

Badges beside a name: **Owner**, **You**, **Not confirmed** (an email sign-up whose link was never opened) and **Blocked** (an account disabled by hand in the database). The page searches and sorts in the browser. It is view only: it has no buttons that change anything.

Everyone else never learns the page exists: the menu item is missing, `/users` shows the console's ordinary "not found" page, and the route answers 404.

## Decisions

| # | Question | Recommendation |
|---|---|---|
| D1 | Who is the owner | One account per server, marked in the database. The database itself refuses a second one. It is not an organization role: an organization's owners see nothing new. |
| D2 | How the owner is set | By hand, with one SQL statement on the server's database, and no other way: no route, page, tool, setting or sign-in sets or moves it. This is Product Kit's rule, and it means no bug in the API or console can hand the page to someone else. A new server has no owner until that statement runs, and then nobody sees the page. |
| D3 | Where the page is reached | An item "Users" in the account menu, above "What's new", for the owner only. The DD item says "a last tab", but Deploybot's console has no page tabs; the account menu is where its account-wide pages live. |
| D4 | What it shows | The four columns and four badges above, nothing more. No avatar, no organizations or projects, no sign-in method. Columns are added when real use shows the need. |
| D5 | Can the owner act on a user | No. Blocking and deleting accounts are not built in Deploybot today and are not part of this item. |
| D6 | Agents | No MCP tool, and the route is refused to agent (MCP) sessions, the owner's included. A list of everyone's email is the person's to read, in the console. |
| D7 | Privacy Policy | No change. The page shows only what the policy already lists under "Account details" and "Technical data" (name, email, sessions), to the party the policy says holds them. |

## API (api-v1 v1.98)

| Route | Change |
|---|---|
| `GET /v1/me` | Adds `"owner": true` for the owner. The field is absent for everyone else, so nothing changes for them. |
| `GET /v1/users` | New. For the owner: `200` with `{"users": [...], "total": N}`. For anyone else: `404 not_found`, the same answer as an address that does not exist, checked before anything is read. Console sessions only. |

One user in the list:

```json
{
  "id": "…",
  "name": "Alex",
  "email": "alex@example.com",
  "joined_at": "2026-12-01T09:30:00Z",
  "last_used_at": "2026-12-25T21:04:11Z",
  "owner": false,
  "you": false,
  "verified": true,
  "blocked": false
}
```

- Newest first, at most 1000 (the kit's `owner.ListMax`); `total` is how many accounts there are in all.
- The route takes no query parameters. Search and sorting happen in the browser, so no name or address lands in a URL or a request log.
- `last_used_at` is null when the account has no session that is still valid.
- The owner is read from the database on each call (the kit's `owner.Lookup`), never from the session or a cache. Moving the ownership takes effect on the next request.

Additive: no field or route is removed or changes meaning.

## Migration 0059

```sql
ALTER TABLE app.users
    ADD COLUMN is_owner boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT users_owner_not_disabled CHECK (NOT (is_owner AND disabled_at IS NOT NULL));
CREATE UNIQUE INDEX users_one_owner ON app.users (is_owner) WHERE is_owner;
```

- The unique index is what refuses a second owner, two statements at once included.
- The check keeps the owner's account from being disabled, also by hand: clear the ownership first.
- `deploybot_api` needs no new grant: it already reads `app.users`, and no store code writes the column. A test fails if any query outside the tests sets `is_owner`. Column-level grants to forbid it in the database were considered and left out: a caller who could run SQL as `deploybot_api` can already read every account, which is all the ownership gives.
- The down script drops the index, the check and the column. The ownership is lost and is set again by hand; nothing else is.
- Run up, down and up again against the test database, as for every migration.

## Server

- Kit `server/owner` (first in `server/v0.56.0`). The kit's `ownertest.Run` runs against the real migrations and the real store as `deploybot_api`: a new account is never the owner, only the owner passes, the database refuses a second owner, and the ownership moves.
- The kit's `server/v0.58.0` changes `account` in a breaking way; that move belongs to the GitHub sign-in spec (v1.97). Whichever code pull request merges first carries the kit upgrade, and this one needs nothing above v0.56.0.
- **The owner's account cannot be lost.** The sweep that deletes sign-ups nobody confirmed skips the owner. Deploybot has no route that blocks or deletes an account; a later one must call the kit's `CheckNotOwner` first (409 `account_owns_product`), and `api/docs/design.md` says so.
- `GET /v1/users` joins the route table as a console-only read and the lists in `delegated_routes_test.go`.
- Nothing about a listed person is logged.

## Console

- Kit `@more-than-code/product-kit-web` from `web/v0.58.0` to `web/v0.60.0` (`UserList`; v0.59.0 and v0.60.0 are not breaking). `demo/web` takes the same pin and lockfile in the same pull request, as its parity test requires.
- New route `/users` with the kit's `UserList`, the page header and nothing else. Dates use the console's own format and the viewer's time zone.
- A 404 from the route shows the console's "not found" page. Signed out, `/users` goes through sign-in and back.
- The account menu shows "Users" only when `/v1/me` says `owner`.
- Texts: the page title and menu item in English, Simplified and Traditional Chinese. The kit's 23 new texts of v0.59.0 and v0.60.0 get their Traditional Chinese in `zh-TW/kit.ts` (the kit ships English and Simplified Chinese).
- Checked at phone width (390 px) in light and dark, with long names and addresses.

## Boundary with GitHub sign-in (DD vcmt, v1.97, migration 0060)

Agreed with that thread on 2026-12-26. This spec only reads `app.users` and `app.sessions`. Everything about how a person signs in belongs to the GitHub sign-in spec: providers, linking and unlinking, `app.user_identities` and the identities in `/v1/me`. The Users page does not show sign-in methods (D4), so neither spec depends on the other's tables.

## Joe's steps

After the release that carries this is live on us1, one statement on the live database, run as the role that owns the schema. It needs a shell on us1, so it is a laptop or Ops step:

```sql
UPDATE app.users SET is_owner = true WHERE id = '<your account id>';
```

The account id is in `GET /v1/me` in a signed-in browser. It never goes into a repository, a pull request, a log or a chat. To move the ownership later: set `is_owner = false` on the old row first, then run the statement for the new one.

`api/README.md` gets the same two statements for anyone who runs their own server.

## Alternatives not chosen

- **A setting that names the owner's email** (an environment value). Easier from a phone, but the kit rules it out: a setting is one more thing that can be wrong or changed by whoever can deploy.
- **The first account becomes the owner.** On a server open to sign-up that is whoever arrives first.
- **Let organization owners see their members here.** They already have the organization's Members page; this page is about the whole server.
- **Paging and search on the server.** Not needed up to 1000 accounts, and it would put names in URLs.
- **A "Signs in with" column.** Useful once GitHub sign-in exists; add it then if it is missed.

## Rollout and rollback

One pull request: migration, server, console, `demo/web` pin, `CHANGELOG.md`, `api/README.md`, `api/docs/design.md`, `console/docs/design.md`, `docs/contract-status.md`. Deploy order as usual: migrate, then api. Until Joe runs the statement nothing is visible to anyone.

To roll back, deploy the older API; 0059 can stay, since an older API ignores the column.

## Acceptance

1. With no owner set, `/v1/me` has no `owner` field for anyone, `GET /v1/users` answers 404 and the menu has no "Users".
2. After the statement, the owner's `/v1/me` has `owner: true`, the menu shows "Users", and the page lists every account, newest first, with the right badges.
3. Any other signed-in person, an organization owner included, gets 404 from `GET /v1/users` and the "not found" page at `/users`. Signed out, the route answers as every other signed-out call.
4. An agent (MCP) session of the owner is refused.
5. A second `UPDATE … SET is_owner = true` for another account fails in the database, also when two run at once.
6. Disabling the owner's row fails in the database. The sweep of unconfirmed sign-ups never deletes the owner.
7. Clearing the ownership and setting it on another account moves the page on the next request, with no restart.
8. "Last used" is empty for an account with no valid session and follows the newest of its console and agent sessions otherwise.
9. More than 1000 accounts: the newest 1000 are listed and `total` is the real count.
10. The kit's `ownertest.Run` passes on the real migrations with the store running as `deploybot_api`, and 0059 runs up, down and up again.
11. The page reads well at 390 px in English, Simplified and Traditional Chinese, in light and dark.
