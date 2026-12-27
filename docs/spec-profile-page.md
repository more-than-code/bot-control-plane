# A Profile page: your name, your picture and your own activity (api-v1 v1.123, migration 0076)

Rev 2, 2026-12-27: brought in line with Product Kit's release (server v0.73.0, web v0.78.0) and with what the build found; the changes are listed under "What rev 2 changes". Rev 1 was **Approved by Joe on 2026-12-27** (decision card in the project thread, "Approve as written": the picture also shows beside the name in member lists; own activity is a 30-day list only the person sees). Defect Drainer `DEF-20261227-profile-page-where-a-person-edits-their-2429` (requirement, P3). Tier 3: new routes, a migration and a user-visible flow. bot-control-plane only; no agent-protocol change, no MCP tool and no bot-agent PR. The shared parts are built in Product Kit first (below, "Who builds what").

Direction from Joe, 2026-12-27 (project chat): "We may also need a profile page where profile can be edited like a name and avatar, like GitHub." Three minutes later: "So profile page can show users' activities of themselves, similar to GitHub profile pages."

## What rev 2 changes

Nothing Joe chose changed. Rev 2 records what the kit's release does and what the build found:

- A picture over 256 KiB is refused with `413 picture_too_large` (rev 1 named no code). Animated PNG and WebP files are refused as `invalid_picture`.
- The name rule also refuses direction and other hidden characters, and a name with nothing visible. The 100 characters are counted as a browser counts them, so many emoji count as two.
- The person places the crop (move and zoom). It is not cut automatically.
- The picture answer also sends `Cross-Origin-Resource-Policy: same-origin`. It is cached for long only when `v` is the stored version, and `private, no-cache` otherwise. An unknown account, a disabled one and one without a picture get the same 404.
- `avatar_url` is left out of the project's member list for agent (MCP) sessions, which may read that list: D9 refuses them the picture.
- Saving a name, saving a picture and removing one each write an audit row (`profile.name`, `profile.picture`, `profile.picture_remove`), like every other change. The row never holds the name. They show in Your activity as "Changed your account".
- D8 was too broad: three notes about something that already happened show a name without an email address (below, D8).
- Only changes that were saved count against the hourly limit (D10).

## Problem

Nobody can change the name or picture of their Deploybot account.

- The name is what the person typed at sign-up, or what Google or GitHub said. The picture comes only from Google or GitHub; an email account never has one.
- No page and no route changes either.
- A person cannot see what they did in Deploybot. The records exist (the audit log holds a row for every change, with who made it), but only a project's or organization's audit list and the server owner's page about a user (v1.113) read them.
- Every Google or GitHub sign-in writes the provider's name and picture over the stored ones (`RecordSignIn`, `api/internal/db/accounts.go`). So even with an edit form, the edit would be lost at the next sign-in.

## What the person gets

A page `/account/profile`, "Profile", the first item of the account menu. One card:

| Row | What it does |
|---|---|
| Picture | Shows the current picture, or the name's first letter. "Change picture" picks a file; the person places it in a square and saves. "Remove" goes back to the letter. |
| Name | A text field with Save. |
| Email | Shown, not editable here. A link "Sign-in methods" leads to the page that manages addresses. |

Under the card, **Your activity**: what the person did in the last 30 days, newest day first. One line per kind of action and project, for example "Deployed 3 times in shop · through an AI agent" or "Added a host · in the console". Only the person sees it; nobody else's Profile page exists. An empty month says so in one sentence.

The new name and picture show at once in the account menu, and wherever the person's name shows to others: the member lists of organizations and projects (name and picture), and the name alone in the Users page, emails and the notes that say who did something. A later sign-in with Google or GitHub no longer undoes them.

## Decisions

| # | Question | Recommendation |
|---|---|---|
| D1 | Where the page is | `/account/profile`, first item of the account menu, for every signed-in person. The email address in the menu itself is a separate item (thread "Show account email in console") and is not changed here. |
| D2 | The name | 1 to 100 characters after trimming, no control, direction or other hidden characters, not unique (two people may share a name; lists show the email beside it). An empty name is refused, so the letter in the avatar always has a source. Changing it does not rename the person's organizations. |
| D3 | The picture is uploaded, not a link | The person picks a PNG, JPEG or WebP file. The person moves and zooms it in a square, and the browser cuts it and shrinks it to 256 × 256 before sending, so a phone photo of several megabytes becomes about 30 KB. No address of a picture elsewhere can be typed: the server would have to fetch it, or every viewer's browser would call a stranger's server. |
| D4 | Where the picture is kept | In Deploybot's own database, one small row per account. A self-hosted server has no file store to rely on, and at 256 × 256 a picture is small enough. The server accepts at most 256 KiB, a square of at most 512 × 512, read from the bytes and never from what the browser says; it removes the metadata (a photo says where and when it was taken) and keeps the pixels. No SVG, no GIF, no animation. |
| D5 | Who sees the picture | The person, in the account menu and on the Profile page, and the people who can already see their name: the member lists of organizations and projects get a small picture beside each name. Any signed-in person can load a picture whose address they know; the address holds the account's random id, and a picture is not a secret. Smaller choice, if you prefer: only the person sees it for now, and member lists come later. |
| D6 | Google and GitHub | Until the person edits something, nothing changes: sign-in keeps the name and picture in step with the provider. From the first time they save a name, sign-in leaves the name alone; from the first time they upload or remove a picture, sign-in leaves the picture alone. The two are separate, so someone who only fixes their name keeps their Google picture. There is no "back to my Google picture" button; add it when someone asks. |
| D7 | Proof | None beyond being signed in. A name or a picture gives no access. These routes are account routes, exempt from the protected-project guard for the same named reason as `PUT /v1/me/language`. |
| D8 | Pretending to be someone else | A person can type any name, as at sign-up today. Every member list and the Users page show the email address beside the name, an approval names the person by email address, and that cannot be changed here. Three notes show a name alone: who upgraded an agent, who applied a host's config file, and who connected GitHub. They tell what happened and ask for nothing; adding an address there would show it to people who cannot see it today. |
| D9 | Agents | No MCP tool. The write routes are refused to agent (MCP) sessions: a profile is the person's own. Reading a picture is refused too; `GET /v1/me` already gives agents the name. |
| D10 | Limits | 20 profile changes an hour per account (Product Kit's rate limiter), so the routes cannot be used to fill the database. |
| D11 | Privacy Policy | It gains one sentence: a picture you upload is kept on the server until you remove it or the account is deleted. A deploybot-site pull request after the release (the site may only describe what is released); it can go with item tjat, which fixes the Google picture wording. |

### Your activity

| # | Question | Recommendation |
|---|---|---|
| D12 | Where it comes from | The audit log, by the rows where the person is the actor. Nothing new is recorded. The index for "what did this person do" exists since migration 0069. |
| D13 | What a line says | The kind of action, how many times that day, whether in the console or through an AI agent, and the project's name when the person can still open that project. The kinds and their wording are the fixed table the owner's page already uses (`user_activity_kinds.go`); an action the table does not know is counted under "Other actions". Reads and refused actions are left out. Sign-ins are shown, so a sign-in the person does not recognise stands out. |
| D14 | What a line never says | Secret names or values, image names, host names, log lines, a deploy's free-text reason, other people's names. The same list as the owner's page, although it is the person's own data: one rule is easier to keep right, and the detail is one tap away in the project's own lists. |
| D15 | How far back, and the shape | 30 days, as a list. No year-long grid of squares as on GitHub: with a few actions a week it would be mostly empty. A longer range or the grid can follow when someone misses it. |
| D16 | Who else sees it | Nobody. There is no public profile and no address for another person's activity. The owner's page about a user (v1.113) stays as it is. Agents cannot read it either. |

## Who builds what

A profile form is not specific to Deploybot, so the shared parts are Product Kit's and are filed there. Deploybot adopts them from a release and copies none of it.

| Part | Where |
|---|---|
| The profile card: name field, picture chooser with the square crop and shrink, Remove, its texts | Product Kit web, a new `profile` entry |
| The account menu shows a picture from the app's own server. Today `avatarSrc` takes only `https://` addresses and shows the letter for anything else. | Product Kit web, `account-menu` |
| The name rule and the picture check (type from the bytes, size, square, metadata removed). The cleaner exists inside `server/feedback` but is not exported. | Product Kit server |
| Routes, store, migration, the page, the member list pictures, Traditional Chinese texts, changelog | Deploybot, this spec |

If Product Kit's design differs in a detail (a limit, a text), Deploybot follows the kit and this spec is updated before code.

## API (api-v1 v1.123)

| Route | Change |
|---|---|
| `PUT /v1/me/profile` | New. Body `{"name": "Alex Chen"}`. `200` with the user as in `GET /v1/me`. `400 invalid_name` for an empty or too long name, or one with a control or hidden character. |
| `PUT /v1/me/avatar` | New. The body is the picture itself, at most 256 KiB. `200` with `{"avatar_url": "…"}`. `400 invalid_picture` for a file that is not a PNG, JPEG or WebP, is animated, is not square, or is over 512 × 512; `413 picture_too_large` over the size. |
| `DELETE /v1/me/avatar` | New. `204`. The account then has no picture, whatever Google or GitHub say. |
| `GET /v1/users/{id}/avatar` | New. The picture's bytes with its own type, `X-Content-Type-Options: nosniff` and a `Content-Disposition` that never opens it as a page, `Content-Security-Policy: default-src 'none'; sandbox` and `Cross-Origin-Resource-Policy: same-origin`. The same `404` when the account has no uploaded picture and when there is no such account. Any signed-in console session. |
| `GET /v1/me/activity` | New. `200` with `{"days": [...]}` for the signed-in person, built as below. Console sessions only (`delegatedDenyRead`). It writes no audit row: a person reading their own activity is not an event. |
| `GET /v1/me` | `user.avatar_url` is, for an uploaded picture, a path on the API's own origin: `/v1/users/{id}/avatar?v=<version>`. `<version>` changes with each upload, so the picture can be cached for a long time (`Cache-Control: private, max-age=31536000, immutable`). For a provider's picture it is the `https://` address as today, and `""` when there is none. |
| Member lists (`GET /v1/orgs/{id}/members`, `GET /v1/projects/{id}/members`) | Each member gains `avatar_url`, with the same meaning. An agent session does not get it in the project's list. |

- All three write routes: console sessions only (`delegatedDeny`), with the console's CSRF check, counted against D10's limit (`429` over it).
- `GET /v1/users/{id}/avatar` is `delegatedDenyRead`.
- `days` has the shape of the owner's `GET /v1/users/{id}/activity` (v1.113): the last 30 UTC days that have an entry, newest first, each `{"day": "2026-12-27", "events": [{"kind": "deploy", "count": 3, "via": ["mcp"], "project": {"id": "…", "name": "shop"}}]}`. `project` is absent for an action outside a project and for a project the person can no longer open. Only allowed actions count; the console shows the day in the person's own time zone setting as a date, without regrouping.
- Additive: no field or route is removed. One meaning widens: `avatar_url` could only be an `https://` address or empty, and can now also be a path that starts with `/v1/`. The console is the only reader; the MCP server does not pass it on.

## Migration 0076

```sql
ALTER TABLE app.users
    ADD COLUMN name_edited_at timestamptz,
    ADD COLUMN avatar_edited_at timestamptz;

CREATE TABLE app.user_avatars (
    user_id      uuid PRIMARY KEY REFERENCES app.users(id) ON DELETE CASCADE,
    content_type text NOT NULL CHECK (content_type IN ('image/png', 'image/jpeg', 'image/webp')),
    image        bytea NOT NULL CHECK (octet_length(image) BETWEEN 1 AND 262144),
    version      text NOT NULL,
    updated_at   timestamptz NOT NULL
);

GRANT SELECT, INSERT, UPDATE, DELETE ON app.user_avatars TO deploybot_api;
```

- `name_edited_at` and `avatar_edited_at` are null until the person edits; `RecordSignIn` writes the provider's name only while the first is null and the provider's picture only while the second is null (D6).
- Uploading sets the row and `avatar_edited_at`, and clears `users.avatar_url`. Removing deletes the row, clears `avatar_url` and sets `avatar_edited_at`.
- `version` is the first 16 hex characters of the picture's SHA-256.
- Down: drop the table and the two columns. Uploaded pictures and the knowledge of who edited are lost; names stay as they are, and the next Google or GitHub sign-in writes the provider's values again. `app.users` is an older table, so the migration joins the down-and-forget test helpers.
- The picture rows are read only by id, one at a time; no list query ever selects `image`.

## Console

- `src/routes/account/profile/+page.svelte` with Product Kit's profile card, inside the usual `PageHeader` and `PageBody`. The calls go through `$lib/api`; saving refreshes the layout's user so the menu changes at once.
- Account menu: a first link "Profile".
- Organization and project member lists: a 24 px picture or letter before the name, with the kit's `Avatar`.
- Every text through `t()`, in English, Simplified and Traditional Chinese, in the same pull request. Words: "Profile" 个人资料 / 個人資料, "Picture" 头像 / 頭像; added to `console/docs/i18n-terms.md`.
- The Content Security Policy needs no change: `img-src` already allows the console's own origin.
- "Your activity" under the card is Deploybot's own section (the records and their wording are Deploybot's): a plain list by day, the kind's icon, the sentence and the project as a link. It loads after the card, with a skeleton, and a failure shows an error line without hiding the card.
- Phone: the card is one column; the crop step is the kit's bottom sheet below 640 px.

## Security

- The type is decided from the file's first bytes, the size and the square from its header, before anything is stored. Nothing is decoded on the server, so a crafted file cannot make it allocate a huge image.
- A stored picture is served only with its stored type, `nosniff`, and `Content-Security-Policy: default-src 'none'; sandbox` on that answer, so it can never run as a page on the console's origin.
- Metadata (place, time, device) is removed on the server even though the browser's shrink already drops it; the server does not trust the browser.
- The name is plain text everywhere it is shown (Svelte escapes it; emails already escape names).
- No picture is fetched by the server from any address.

## Acceptance

1. A signed-in person opens Profile from the account menu, changes the name and saves; the menu and a project's member list show the new name without signing in again.
2. They upload a 4 MB phone photo; it is saved as a square of at most 256 KiB without metadata, and shows in the menu and beside their name in member lists for another member.
3. Remove shows the letter again.
4. After editing the name, signing out and in with Google keeps the edited name and still refreshes the Google picture; after uploading or removing a picture, a Google sign-in leaves the picture alone. An account that never edited behaves as today.
5. A text file renamed `.png`, an SVG, a 2000 × 2000 PNG and a 300 KiB file are each refused with the stated code, and nothing is stored.
6. After a deploy through an AI agent and a host added in the console, Your activity shows both under today, with the project's name; a second account sees neither. After the person leaves the project, the line stays without the project's name.
7. An agent (MCP) session is refused on all five new routes. A signed-out request gets `401`.
8. The 21st change within an hour gets `429`.
9. The store code runs as the `deploybot_api` role in a test; the migration runs up, down and up.
10. The page passes the phone check at 390 × 844 in the three languages, light and dark.

## Tests

- API: the route tests above, the delegated and protected route lists, `TestHandlersCallAuthorize`.
- Activity: the kinds table test already fails for an audit action with no row; new cases for the project name (member, former member, deleted project) and for refused and read actions being left out.
- Store: memstore and Postgres run the same cases for edit, upload, remove and the three `RecordSignIn` cases of acceptance 4; the role test of acceptance 9.
- Console: the page with the kit card stubbed, the member list cell, the i18n and kit guard tests.

## Rollout

1. Product Kit releases the three shared parts.
2. One code pull request here: kit versions raised, migration, routes, page, texts, changelog bullet "Profile: change your name and picture, and see what you did in the last 30 days", one sentence in `docs/contract-status.md`.
3. After the server release: the Privacy Policy sentence on deploybot.dev (D11).

No release order with bot-agent. Rolling the server back below this release is safe: older code ignores the new table and columns, shows the letter for an uploaded picture, and overwrites names at provider sign-ins as it does today.

## Not in this spec

- Changing the email address (Sign-in methods).
- A year-long activity grid, activity older than 30 days, or exporting it.
- A public profile page, a bio, a username or a time zone.
- Pictures for organizations or projects.
- Pictures on the owner's Users page (the kit's list is frozen; a kit item if wanted).
- Deleting an account.
