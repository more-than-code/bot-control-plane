# Sent pictures in My reports (api-v1 v1.121, migration 0075)

Rev 3, 2026-12-27, after the security review of rev 1 (PR 343) and Joe's rule that every job works from a phone; what changed is listed at the end. **Waits for Joe's approval.** Defect Drainer `DEF-20261227-my-reports-does-not-show-the-pictures-a-wyqd` (requirement, P3). Tier 3: a table, a new read route, a new outside service for users' files, and a changed promise in the Privacy Policy. bot-control-plane, plus one deploybot-site PR. No bot-agent change.

Direction from Joe, 2026-12-27: "sent, it works, but in report history no image shawn", then, to the question whether to keep a copy, "a small copy in its own supabase storage?" This changes P1 of `spec-report-pictures.md` ("Deploybot keeps no copy").

## What a person gets

- In My reports, an open report shows the pictures that went with it and with its additions, small, and larger on a press. The row, the enlarged view and "No longer available" are Product Kit's (`ReportList` with `pictures`).
- It is a smaller copy: sharp enough to see what was sent, not the original. The original goes to Defect Drainer, as today.
- The line above Send says that a small copy is kept, so that the person can see it later.
- Deleting the report deletes its copies too.
- Reports sent before this release show no pictures. Reports sent by an agent have none.

## Decisions

| # | Question | Choice |
|---|---|---|
| C1 | Where | A private bucket of its own, `deploybot-reports`, in the Supabase project Joe already has, through Product Kit's `server/storage`. Not in our database: pictures would grow it and every backup. **The project is shared:** every server that holds its service key, and everyone with its dashboard, can read every file in it. So the files there are unreadable without our database (C2), and a project of its own is not needed. |
| C2 | Encryption | Each copy is sealed before it leaves the API (the kit's `seal`, AES-256-GCM) with a random key of its own, kept in the copy's row. Someone with only the bucket sees noise; someone with only the database has no picture. When the row is deleted, the file can no longer be read by anyone, whether storage answers or not (a database backup keeps the row until it ends, as for the report's text). |
| C2a | The key to the bucket | An account of its own in that project's sign-in service (Supabase Auth), made for Deploybot only. The API signs in with its email and password and gets a token for one hour, again and again. The bucket's policies name this one account, so it opens this bucket and no other. No yearly date, no signing secret, no computer: Joe makes the account and changes its password in Supabase's dashboard, on a phone. A leak ends with a new password or by deleting the account; a token already out ends within the hour. |
| C3 | Who makes the small copy | The browser, before Send: at most 2,000 px on the longer side, JPEG, at most 500 KB. The API does not trust it: it reads the type from the bytes and takes the metadata out, with the same code that cleans the originals. It never decodes a picture, as today: that costs memory (the API has 160 MB) and is a common way in for attacks. The cleaning is a private function of the kit's `feedback`; exporting it is a Product Kit item, as is a token that renews itself in `server/storage` (it takes a fixed one today). The build waits for that tag. |
| C4 | Who can see one | Only the person who sent it, signed in, through our API. No public link and no signed link, so nothing to leak. The server's owner sees the original in Defect Drainer, as today. |
| C5 | How long | As long as the report. All copies together may take 2 GB, counted from the rows; past that a report is sent without copies and the log says so, because the project's space is shared with other products. |
| C6 | Storage is down or not set up | The report is sent all the same, and shows no picture. A server without the settings works as today and keeps no copy. |

## API (api-v1 v1.121)

| Route | Change |
|---|---|
| `POST /v1/reports`, `POST /v1/reports/{id}/additions` (`multipart/form-data`) | After the `picture` parts, 0 or as many parts `copy`, in the same order: JPEG, at most 500 KB each. Another number, another type or over the size: `400 invalid_pictures`, and nothing is sent. Without `copy` parts, as in v1.119. |
| `GET /v1/reports` | Each report gains `pictures`: a list of `{"id"}`, those of the report first, then those of its additions, oldest first. |
| `GET /v1/reports/{id}/pictures/{picture_id}` (new) | The JPEG. The caller's own, not deleted; anything else is `404 not_found`. `image/jpeg`, `nosniff`, `Content-Disposition: inline`, `Cache-Control: private, no-store`, `Cross-Origin-Resource-Policy: same-origin`, and a content policy that allows nothing. Only bytes that open with the row's key are served. Refused to agent (MCP) sessions. `503 unavailable` when storage does not answer or its check fails (below); `404` only when the check passes. |

An older console sends no copies and ignores the new field. The JSON request does not change. MCP does not change. The limit of 30 picture requests a day for each person still comes before the body is read; the body may be 2 MB larger.

## Storage

- Migration 0075, `app.report_pictures`: `id uuid` (also the file's whole name in the bucket, so a name there says nothing about a person), `user_id`, `report_id`, `addition_id` (null for the report's own), `position`, `size`, `file_key` (never logged or answered), `created_at`. A foreign key to `app.reports` deletes the rows with the account. And `app.files_to_delete`: `id uuid`, `since`. A trigger puts the id of every deleted `report_pictures` row there, whatever deleted it. `deploybot_api` gets select, insert and delete on both; a test runs the store code as that role.
- **Order of a send.** Defect Drainer takes the report first. Then the rows are written, then the copies are put. A copy that fails loses its row, so its file is deleted too if it arrived after all. A retry of a report that has rows already stores nothing twice.
- **Delete.** Defect Drainer first, as today; then the rows go in the same transaction as the text. From then on the file is unreadable. The API deletes the file at once; if that fails, it tries every 15 minutes until storage has taken it.
- **No sweep.** The API never lists the bucket and never deletes a file for lack of a row. It deletes only what `files_to_delete` names. So a restore test or a second server with the same settings cannot empty the bucket. The price: after the database is restored from a backup, files made since then stay, unreadable, until someone removes them by hand (`api/README.md` says how).
- **Storage's check.** When the policies do not fit, the kit's delete says "done" and its read says "not there". So the API checks at start, once an hour, and before each round of deletes: it puts a small file, reads it, deletes it and reads it again. While that fails, `files_to_delete` keeps its rows, no copy is stored, pictures answer 503, the log has one line, and the owner gets one bell notice and sees the state on the Server settings page.
- **Size.** At most 2 MB a report or addition; at 50 reports a day on the whole server, 100 MB a day at the very most, plus additions.
- **Memory.** A copy adds at most 2 MB to an upload whose peak is 75 MB. The one place for uploads stays. A person has at most 4 `GET`s of pictures at a time and the server 8; more wait up to 10 seconds. Each has a write deadline of 30 seconds.

## Settings

Four values, saved together on the owner's Server settings page as a new group, "Report pictures" (`?set=report-pictures`), behind a passkey like the other groups and used from the next start: the Supabase project's id, its publishable key, the account's email and its password. No step on us1. They can also stand in the host's file (`BOT_FILES_PROJECT`, `BOT_FILES_KEY`, `BOT_FILES_EMAIL`, `BOT_FILES_PASSWORD` or `_FILE`), which wins, as for the other groups. All or none. The bucket's name is fixed in the code.

This stays inside rule 4 of `spec-server-keys-in-console.md`, "a key may choose the account at a provider whose address is fixed in the code": the form takes only the project's id (20 letters a to z), and the code makes `https://<id>.supabase.co` from it. Someone who could change it would receive files they cannot read. Save comes last after the passkey and the checks: the API signs in with the typed values and runs the storage check below; if either fails, nothing is saved. The page then shows whether storage works.

## Setting up, once, at the release, all from a phone

1. Joe adds a user in the Supabase dashboard (Authentication, Users, Add user, with "Auto confirm"): an address used for nothing else and a long random password. Joe alone sees the password.
2. The bucket (private, 1 MB a file, `application/octet-stream` only) and three policies on `storage.objects` (select, insert, delete) plus one on `storage.buckets` (select), each for `authenticated` with this bucket's name and this account's id. An agent runs this SQL through the Supabase connection, only on Joe's yes to the exact text. It touches no other bucket and no table.
3. Joe opens the Server settings link and types the four values. The page tries them before it saves.
4. The check of the limits, by an agent, once: signed in as a second, temporary account, put, read and delete in this bucket must be refused, and so must a known test file in another bucket.

What this account can reach besides its bucket, read on 2026-12-27: the project has no other sign-in users; no storage policy is open to every signed-in user; no table of another product is granted to them. Other products use database roles of their own. A product that later opens something to every signed-in user of that project would open it to this account too; `api/README.md` says so.

A forgotten password is replaced in the dashboard and on the Server settings page. Until then no copy is stored, and what is stored stays.

The release can go out before this is done: until then nothing is kept.

## Privacy Policy (deploybot-site, published when copies are switched on, not before)

"We keep no copy in Deploybot" becomes: we keep a smaller copy, so that you can see what you sent; only you can open it in Deploybot; when you delete the report or your account, the copy can no longer be opened, and its file is removed, normally within a day. Supabase joins the list of providers: it stores these copies, encrypted, in Sydney. The release bullet in the changelog of v0.2.66, "Deploybot keeps no copy", stays as it was true then; the new release's bullet says what changed.

## Acceptance

1. A report with 2 pictures and an addition with 1 show 3 pictures in My reports, at 1280 and 390 px, in the three languages.
2. Another person, the server's owner, an agent session and a signed-out browser get no picture (each tested), also with the right id.
3. After Delete, the rows are gone, the address answers 404, and the file is gone. With storage down, Delete still succeeds, the file does not open, and it is deleted within 15 minutes of storage coming back. The same after an account is deleted.
4. With storage down, or without the settings, a report with pictures is sent and arrives in Defect Drainer.
5. A `copy` that is not a JPEG by its bytes, is over 500 KB, or does not match the number of pictures is refused, and nothing is sent.
6. A copy sent by another client with a place in its metadata is stored without it. No log line, answer or notice holds a file key.
7. A file taken from the bucket is not a picture and does not open with another row's key.
8. With a changed password, or without the policies, no row leaves `files_to_delete`, pictures answer 503 and the owner is told. A file without a row, as another server would leave it, is never touched.
9. The peak memory of a full upload with copies is measured and stays under 100 MB.

## Rollback

Deploy the server before it: it ignores the table, and the console of that server sends no copies. Then run the 0075 down file if wanted, and empty the bucket by hand, because no server deletes from it any more. The Privacy Policy sentence goes back only once the bucket is empty.

## What changed in rev 2

From the security review of rev 1: each copy is sealed with a key of its own, because the Supabase project is shared; the server cleans the copy itself; the sweep that listed the bucket is gone, and a list of files to delete takes its place; storage is checked before it is believed; the signing secret is not used at all (rev 3); a leaked key has a way to stop it; limits on reads and on the total; exact words for "deleted" in the Privacy Policy and in the form.

Rev 3: Joe's standing rule is that every job can be done from a phone. The yearly token made on a computer is gone. An account of its own takes its place, its values are saved in the console, and nothing is typed on us1.
