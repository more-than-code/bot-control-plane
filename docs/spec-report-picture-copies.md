# Sent pictures in My reports (api-v1 v1.121, migration 0075)

Rev 1, 2026-12-27. **Waits for Joe's approval.** Defect Drainer `DEF-20261227-my-reports-does-not-show-the-pictures-a-wyqd` (requirement, P3). Tier 3: a table, a new read route, a new outside service for users' files, and a changed promise in the Privacy Policy. bot-control-plane, plus one deploybot-site PR. No bot-agent change.

Direction from Joe, 2026-12-27: "sent, it works, but in report history no image shawn", then, to the question whether to keep a copy, "a small copy in its own supabase storage?" This changes P1 of `spec-report-pictures.md` ("Deploybot keeps no copy").

## What a person gets

- In My reports, an open report shows the pictures that went with it and with its additions, small, and larger on a press. The row, the enlarged view and "No longer available" are Product Kit's (`ReportList` with `pictures`).
- It is a smaller copy: sharp enough to see what was sent, not the original. The original goes to Defect Drainer, as today.
- Deleting the report deletes its copies too.
- Reports sent before this release show no pictures. Reports sent by an agent have none.

## Decisions

| # | Question | Choice |
|---|---|---|
| C1 | Where | A private bucket of its own, `deploybot-reports`, in the Supabase project Joe already has, through Product Kit's `server/storage`. Not in our database: pictures would grow it and every backup. Not a new Supabase project: it separates little that the bucket's own key does not, and costs more. |
| C2 | The key | A token for a role of its own, `deploybot_storage`, whose policies name this one bucket. The kit refuses the project's service key, which opens every bucket. |
| C3 | Who makes the small copy | The browser, before Send: at most 2,000 px on the longer side, JPEG, at most 500 KB. Drawing it again leaves the place, time and device behind. The server never decodes a picture, as today: that costs memory (the API has 160 MB) and is a common way in for attacks. |
| C4 | Who can see one | Only the person who sent it, signed in, through our API. No public link and no signed link, so nothing to leak. The server's owner sees the original in Defect Drainer, as today. |
| C5 | How long | As long as the report. |
| C6 | Storage is down or not set up | The report is sent all the same, and shows no picture. A server without the settings works as today and keeps no copy. |

## API (api-v1 v1.121)

| Route | Change |
|---|---|
| `POST /v1/reports`, `POST /v1/reports/{id}/additions` (`multipart/form-data`) | After the `picture` parts, 0 or as many parts `copy`, in the same order: JPEG, at most 500 KB each. Another number, type or size: `400 invalid_pictures`, and nothing is sent. Without `copy` parts, as in v1.119. |
| `GET /v1/reports` | Each report gains `pictures`: a list of `{"id"}`, those of the report first, then those of its additions, oldest first. |
| `GET /v1/reports/{id}/pictures/{picture_id}` (new) | The JPEG. The caller's own, not deleted; anything else is `404 not_found`. `image/jpeg`, `nosniff`, `Content-Disposition: inline`, `Cache-Control: private, no-store`, and a content policy that allows nothing. Refused to agent (MCP) sessions. `503 unavailable` when storage does not answer. |

An older console sends no copies and ignores the new field. The JSON request does not change. MCP does not change.

## Storage

- Migration 0075, `app.report_pictures`: `id uuid` (also the object's whole name in the bucket, so a name there says nothing about a person), `user_id`, `report_id`, `addition_id` (null for the report's own), `position`, `created_at`. A foreign key to `app.reports` deletes the rows with the account. `deploybot_api` gets select, insert and delete; a test runs the store code as that role.
- **Order of a send.** Defect Drainer takes the report first. Then the rows are written, then the copies are put. A copy that fails loses its row and is logged without a name. A retry of a report that has rows already stores nothing twice.
- **Delete.** Defect Drainer first, as today; then the rows go in the same transaction as the text; then the objects. If storage does not answer, the person is still told the report is deleted, because nobody can reach the copy any more, and the sweep removes the object.
- **Sweep.** Once a day and at start, the API lists the bucket and deletes every object without a row. A row is always written before its object, so a copy on its way is never swept. This also covers a deleted account and a crash half way. So one bucket belongs to one server: a second server pointed at the same bucket would delete the first one's copies. `api/README.md` says so.
- **Size.** At most 2 MB a report or addition; at 50 reports a day on the whole server, 100 MB a day at the very most, plus additions.
- **Memory.** A copy adds at most 2 MB to an upload whose peak is 75 MB. The one place for uploads stays. A `GET` holds one copy, and at most 4 run at a time.

## Settings

`BOT_FILES_URL`, `BOT_FILES_KEY` (the publishable key), `BOT_FILES_TOKEN` or `BOT_FILES_TOKEN_FILE` (secret), `BOT_FILES_BUCKET`. All or none; some of them stops the start with a clear line. The token's end date shows on the Server settings page.

They stay in the host's file and not in the console: the rule of `spec-server-keys-in-console.md` keeps an address where the server sends data on the host. So Joe pastes one block on us1 once, as for Defect Drainer.

## Setting up, once, at the release

1. The bucket (private, 500 KB, `image/jpeg` only), the role and its policies: the SQL of Product Kit's README, in the Supabase project. It adds a role and policies for this bucket and touches no other bucket. An agent runs it only on Joe's yes; otherwise Joe pastes it.
2. The token, made on us1 in the pasted block from the project's JWT secret, which is typed hidden and not kept.
3. The check the kit asks for: put a file, read it, delete it, read it again, and try to list another bucket, which must fail.

The release can go out before this is done: until then nothing is kept.

## Privacy Policy (deploybot-site, published when copies are switched on, not before)

"We keep no copy in Deploybot" becomes: we keep a smaller copy, so that you can see what you sent; only you can open it in Deploybot; it is deleted with the report or your account. Supabase joins the list of providers: it stores these copies, in Sydney. The release bullet in the changelog of v0.2.66, "Deploybot keeps no copy", stays as it was true then; the new release's bullet says what changed.

## Acceptance

1. A report with 2 pictures and an addition with 1 show 3 pictures in My reports, at 1280 and 390 px, in the three languages.
2. Another person, the server's owner, an agent session and a signed-out browser get no picture (each tested), also with the right id.
3. After Delete, the rows and the objects are gone, and the address answers 404. With storage down, Delete still succeeds and the next sweep removes the objects.
4. With storage down, or without the settings, a report with pictures is sent and arrives in Defect Drainer.
5. A `copy` that is not a JPEG, is over 500 KB, or does not match the number of pictures is refused, and nothing is sent.
6. A copy made from a photo with a place in it holds no metadata, and no log line holds a picture's id.
7. The sweep deletes an object without a row and keeps one with a row.
8. The peak memory of a full upload with copies is measured and stays under 100 MB.

## Rollback

Deploy the server before it: it ignores the table, and the console of that server sends no copies. Then run the 0075 down file if wanted, and empty the bucket by hand, because no server sweeps it any more. The Privacy Policy sentence goes back only once the bucket is empty.
