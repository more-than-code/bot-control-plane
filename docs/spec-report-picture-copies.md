# Sent pictures in My reports (api-v1 v1.121, migration 0075)

Rev 2, 2026-12-27, after the security review of rev 1 (PR 343; what changed is listed at the end). **Waits for Joe's approval.** Defect Drainer `DEF-20261227-my-reports-does-not-show-the-pictures-a-wyqd` (requirement, P3). Tier 3: a table, a new read route, a new outside service for users' files, and a changed promise in the Privacy Policy. bot-control-plane, plus one deploybot-site PR. No bot-agent change.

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
| C2a | The key to the bucket | A token for a role of its own, `deploybot_storage`, whose policies name this one bucket. The kit refuses the project's service key, which opens every bucket. |
| C3 | Who makes the small copy | The browser, before Send: at most 2,000 px on the longer side, JPEG, at most 500 KB. The API does not trust it: it reads the type from the bytes and takes the metadata out, with the same code that cleans the originals. It never decodes a picture, as today: that costs memory (the API has 160 MB) and is a common way in for attacks. The cleaning is a private function of the kit's `feedback`; exporting it is a Product Kit item, and the build waits for that tag. |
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
- **Storage's check.** With an ended or wrong token, the kit's delete says "done" and its read says "not there". So the API checks at start, once an hour, and before each round of deletes: it puts a small file, reads it, deletes it and reads it again. While that fails, `files_to_delete` keeps its rows, no copy is stored, pictures answer 503, the log has one line, and the owner gets one bell notice and sees the state on the Server settings page.
- **Size.** At most 2 MB a report or addition; at 50 reports a day on the whole server, 100 MB a day at the very most, plus additions.
- **Memory.** A copy adds at most 2 MB to an upload whose peak is 75 MB. The one place for uploads stays. A person has at most 4 `GET`s of pictures at a time and the server 8; more wait up to 10 seconds. Each has a write deadline of 30 seconds.

## Settings

`BOT_FILES_URL`, `BOT_FILES_KEY` (the publishable key), `BOT_FILES_TOKEN` or `BOT_FILES_TOKEN_FILE` (secret), `BOT_FILES_BUCKET`. All or none; some of them stops the start with a clear line. The Server settings page shows whether storage works and when the token ends, and the owner gets a bell notice 30 days before.

They stay in the host's file and not in the console: the rule of `spec-server-keys-in-console.md` keeps an address where the server sends data on the host. So Joe pastes one block on us1 once, as for Defect Drainer.

## Setting up, once, at the release

1. The bucket (private, 1 MB a file, `application/octet-stream` only), the role and its policies (select, insert, delete; no update): the SQL of Product Kit's README, in the Supabase project. It adds a role and policies for this bucket and touches no other bucket. An agent runs it only on Joe's yes; otherwise Joe pastes it.
2. The token, for one year. It is made on Joe's own computer, never on us1: the project's signing secret can make a key for every product in that project, so it goes to no server. The block reads it hidden and passes it on standard input only, never as an argument or an exported variable; it is tested with a marker value first. us1 gets only the finished token.
3. The check: put a file, read it, delete it, read it again. Then, with the same token, read and delete a known test file in another bucket, which must be refused, and ask the project's Data API for its tables, which must show none of another product.

A token cannot be taken back alone. If it leaks, dropping the role's policies stops it at once; that line of SQL is in `api/README.md`. What it opens is unreadable files, which it could also delete.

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
8. With an ended token, no row leaves `files_to_delete`, pictures answer 503 and the owner is told. A file without a row, as another server would leave it, is never touched.
9. The peak memory of a full upload with copies is measured and stays under 100 MB.

## Rollback

Deploy the server before it: it ignores the table, and the console of that server sends no copies. Then run the 0075 down file if wanted, and empty the bucket by hand, because no server deletes from it any more. The Privacy Policy sentence goes back only once the bucket is empty.

## What changed in rev 2

From the security review of rev 1: each copy is sealed with a key of its own, because the Supabase project is shared; the server cleans the copy itself; the sweep that listed the bucket is gone, and a list of files to delete takes its place; storage is checked before it is believed; the signing secret never reaches us1; the token has a life and a way to stop it; limits on reads and on the total; exact words for "deleted" in the Privacy Policy and in the form.
