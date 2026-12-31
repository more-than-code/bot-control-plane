# Sent pictures in My reports (api-v1 v1.136, migration 0084)

**The place changed with api-v1 v1.149:** the copies are kept in Cloudflare R2, not in Supabase. `spec-report-pictures-r2.md` replaces what this spec says about the storage, its account, its settings and its setup. The rest stands.

Rev 5, 2026-12-29. **Approved by Joe on 2026-12-29 for the place: his existing Supabase project**, in his words: "I would like to use Subabase storage, the existing one, since Subabase is now on its Pro plan", and "there's a way to control the access, limited access from deploy board, just access its own bucket." They answered the decision card "Approve small picture copies in My reports, and choose where to keep them?", which said that the choice approves the plan. Rev 5 writes that choice out, narrower than the card described it. Defect Drainer `DEF-20261227-my-reports-does-not-show-the-pictures-a-wyqd` (requirement, P3). Tier 3: tables, a new read route, an outside service for users' files, and a changed promise in the Privacy Policy. bot-control-plane, plus one deploybot-site PR. No bot-agent change.

First words from Joe, 2026-12-27: "sent, it works, but in report history no image shawn", then "a small copy in its own supabase storage?" This changes P1 of `spec-report-pictures.md` ("Deploybot keeps no copy").

## What a person gets

- On the My reports page, an open report shows the pictures that went with it and with its additions, small, and larger on a press. The row, the enlarged view and "No longer available" are Product Kit's (`ReportList` with `pictures`).
- It is a smaller copy: sharp enough to see what was sent, not the original. The original goes to Defect Drainer, as today.
- The line above Send says that a small copy is kept, so that the person can see it later.
- Deleting the report deletes its copies too.
- Reports sent before this release show no pictures. Reports sent by an agent have none.

## Where the copies are kept

A private bucket of its own, `deploybot-reports`, in Joe's existing Supabase project (Sydney), through Product Kit's `server/storage`. The project also holds files and backups of other products, so two things keep them apart:

1. **Deploybot reaches only its own bucket.** The same way as Briefed, Skill Forge and Tutored there, read in the project on 2026-12-29: a database role for each product, with no other rights, and policies that name its bucket.
2. **The others cannot read Deploybot's pictures.** That project's service key and dashboard open every bucket, so each copy is encrypted before it leaves the API.

Not chosen: Deploybot's own database (recommended in rev 4) and a second Supabase project.

## Decisions

| # | Question | Choice |
|---|---|---|
| C1 | Who makes the small copy | The browser, before Send: JPEG, at most 2,000 px on the longer side, and smaller or stronger compressed until it is at most 500 KB. |
| C2 | What the API trusts | Nothing of it. It reads the type and size from the bytes, takes the metadata out (place, time, device) and never decodes the picture. That code is Product Kit's and private today (`internal/picfile`; `profile.CheckPicture` uses it, but only for a square of 512 px). A check for a small JPEG of any shape is a Product Kit item, and so is making the copy in the browser. The build waits for the tag; nothing is copied here. |
| C3 | Who can see one | Only the person who sent it, signed in, through our API. No public link and no signed link. The server's owner sees the original in Defect Drainer, as today. |
| C4 | Encryption | Each copy is sealed (the kit's `seal`, AES-256-GCM) with a random key of its own. The key is in the copy's row, itself sealed with the server's `BOT_SEAL_KEY`. So the bucket alone, or a database backup with the bucket, opens nothing, and a deleted row makes the file unreadable at once. |
| C5 | How Deploybot signs in | An account of its own in the project's sign-in service (Supabase Auth). Its role is `deploybot_storage` instead of the usual `authenticated`, so its tokens have the rights of that role only. The API signs in with the password and gets a token for one hour, again and again. The other products use a long-lived token instead; that needs the project's signing secret, which can make a key for everything, and has an end date to remember. |
| C6 | How long | As long as the report. |
| C7 | Limits | 50 MB a person and 2 GB in all, counted from the rows. Past either, the report is sent without copies; for the total the log says so and the owner gets one bell notice. |
| C8 | Storage is down or not set up | The report is sent all the same, and shows no picture. A server without the settings works as today and keeps no copy. |

## API (api-v1 v1.136)

| Route | Change |
|---|---|
| `POST /v1/reports`, `POST /v1/reports/{id}/additions` (`multipart/form-data`) | After the `picture` parts, 0 or as many parts `copy`, in the same order: JPEG, at most 500 KB each. Another number, another type or over the size: `400 invalid_pictures`, and nothing is sent. Without `copy` parts, as in v1.119. |
| `GET /v1/reports` | Each report gains `pictures`, and each of its `additions` too: a list of `{"id"}`, in the order sent, `[]` when there are none. An answer holds no picture data. |
| `GET /v1/reports/{id}/pictures/{picture_id}` (new) | The JPEG. The caller's own, not deleted; anything else is `404 not_found`. `image/jpeg`, `nosniff`, `Content-Disposition: inline`, `Cache-Control: private, no-store`, `Cross-Origin-Resource-Policy: same-origin`, and a content policy that allows nothing. Refused to agent (MCP) sessions. `503 unavailable` when storage does not answer or its check fails. |

An older console sends no copies and ignores the new fields. A newer console on an older API reads a missing field as none. The JSON request does not change. MCP does not change. The limit of 30 picture requests a day for each person still comes before the body is read; the body may be 2 MB larger.

## Storage

- Migration 0084, `app.report_pictures`: `id uuid` (the key, and the file's whole name in the bucket, so a name there says nothing about a person), `user_id`, `report_id`, `addition_id` (null for the report's own), `position`, `size`, `file_key` (sealed; never logged or answered), `created_at`. A foreign key to `app.reports` deletes the rows with the account, and an index leads with `user_id, report_id`. And `app.files_to_delete`: `id uuid`, `since`, filled by a trigger with the id of every deleted `report_pictures` row. `deploybot_api` gets select, insert and delete on both; a test runs the store code as that role.
- **Order of a send.** Defect Drainer takes the report first, as today. Then the rows are written in one transaction that first takes a lock for the person and one for the server and then counts the limits, so two sends at once cannot pass them. Then the files are put. A copy that fails loses its row, so its file is deleted too if it arrived after all. A retry of a report or an addition that has copies stores nothing twice. If the report was deleted meanwhile, nothing is saved.
- **Delete.** The rows go in the same transaction as the report's text. The API deletes the files at once, and tries again every 15 minutes until storage has taken it.
- **No sweep.** The API never lists the bucket and never deletes a file for lack of a row, so a restore test or a second server cannot empty it. After the database is restored from a backup, or the project's id is changed, files stay behind, unreadable, until someone removes them by hand. `api/README.md` gives the exact call, for this bucket only; an agent runs it only on Joe's yes.
- **Storage's check.** The kit's delete says "done" and its read says "not there" for what the role cannot see. So at start, once an hour and before each round of deletes the API puts a small file with a new random name, reads it, deletes it and reads it again. A probe that could not be deleted joins `files_to_delete`. While the check fails, or the sign-in does, `files_to_delete` keeps its rows, no copy is stored, pictures answer 503, the log has one line, and the owner gets one bell notice and sees the state on the Server settings page.
- **Memory.** Copies add at most 2 MB to an upload whose peak is 75 MB, and the one place for uploads stays. At most 4 pictures are read at once for a person and 8 for the server; one more waits up to 10 seconds, then gets `503 unavailable`. No database connection is held while storage or the browser is slow, and an answer is written with a deadline of 30 seconds.
- **Kit.** `server/storage` takes a fixed token today. A token that renews itself, for the role in `Config.Role`, is a Product Kit item: never logged, the sign-in call only to the project's own address, no redirects, and a failed renewal is an error of the call that needed it.

## Settings

A new group, "Report pictures" (`/server-settings?set=report-pictures`), on the owner's Server settings page: the project's id, its publishable key, the account's email and its password. Behind a passkey like the other groups, sealed in the database, used from the next start, and the host's file wins (`BOT_FILES_PROJECT`, `BOT_FILES_KEY`, `BOT_FILES_EMAIL`, `BOT_FILES_PASSWORD` or `_FILE`). All or none. The bucket's and the role's names are fixed in the code.

- **Joe types only the password.** The first three are not secret. The link can carry them (`project`, `key`, `email`), and the form shows them filled in, to be checked before Save. The password is never taken from a link. A link from someone else could name another project and so receive the typed password: it opens only this one bucket of sealed files, the form shows the project's id above the password with "Check that this is your project", and Save needs the passkey.
- Save tries the values last, after the passkey: it signs in, checks that the token's role is `deploybot_storage`, and runs the storage check. If one fails, nothing is saved.
- **Rule 4 of `spec-server-keys-in-console.md` gets a second, narrow exception**, written there in this pull request: a value may also choose the account as a fixed-length id inside a host name whose domain is fixed in the code. The id matches `^[a-z]{20}$`, the code makes `https://<id>.supabase.co` from it, and no other typed value reaches the address. The group joins that spec's list and `TestSavedGroupsAreTheApprovedOnes`. A saved group that cannot be used is skipped at start.

## Setting up, once, at the release, from a phone

1. Joe adds the user in the Supabase dashboard (Authentication, Users, Add user, "Auto confirm"): the email an agent gives, at a domain Joe owns and with mail that nobody but Joe can receive, and a long random password. Only Joe sees it.
2. An agent runs the SQL through the Supabase connection, on Joe's yes to its exact text: the private bucket (1 MB a file, `application/octet-stream` only), the role, its grants and its four policies as in Product Kit's README, and the new account's role set to `deploybot_storage`. It touches no other bucket, role, account or table.
3. Joe opens the link and types the password.
4. An agent runs the check of the limits with a second, temporary account of the same role, which is deleted afterwards: read and delete of a known test file in another bucket are refused, a list of the buckets shows one, and the Data API shows no table.

That a token carries the role set on the account is how Supabase describes that field; it has not been tried in this project. Step 3 proves it, since a token with another role is refused. If it does not work, stop and revise this spec; do not fall back to the wider role.

**What the account can reach:** add, read and delete in its bucket; its own sign-in (it could change its own password). Not the other buckets, backups or tables. What stays: an edge function of a sister product that accepts any valid token of the project would accept this one too. A leak ends with a new password or by deleting the account; a token already out ends within the hour.

## Privacy Policy (deploybot-site, published when copies are switched on, not before)

"We keep no copy in Deploybot" becomes: we keep a smaller copy, so that you can see what you sent; only you can open it in Deploybot; when you delete the report or your account, the copy can no longer be opened, and its file is removed, normally within a day. Supabase joins the list of providers: it stores these copies, encrypted, in Sydney. The old changelog bullet of v0.2.66 stays, since it was true then; the new release's bullet says what changed.

## Acceptance

1. A report with 2 pictures and an addition with 1 show 3 pictures on My reports, each under its own text, at 1280 and 390 px, in the three languages.
2. Another person, the server's owner, an agent session and a signed-out browser get no picture (each tested), also with the right id.
3. After Delete, and after an account is deleted, the rows and the files are gone and the address answers 404. With storage down, Delete still succeeds, the file does not open, and it is deleted within 15 minutes of storage coming back.
4. With storage down, without the settings, or past a limit, the report is sent and arrives in Defect Drainer.
5. A `copy` that is not a JPEG by its bytes, is over 500 KB, or does not match the number of pictures is refused, and nothing is sent.
6. A copy sent by another client with a place in its metadata is stored without it.
7. The database and the in-memory store answer the same, and the code works as the role `deploybot_api`.
8. The peak memory of a full upload with copies is measured and stays under 100 MB.
9. Two sends at once, just under a limit, do not pass it. The owner is told once when the server's limit is reached.
10. A file from the bucket is not a picture and does not open with another row's key.
11. With a changed password or without the policies, no row leaves `files_to_delete`, pictures answer 503 and the owner is told. A file without a row is never touched.
12. A token whose role is not `deploybot_storage` is refused at Save and at start. An id that is not 20 letters is refused.
13. No log line, answer, link or notice holds the password, a token or a file key.
14. Migration up, down and up again.

## Rollback

Deploy the server before it: it ignores the table, and its console sends no copies. Then run the 0084 down file if wanted, which makes every copy unreadable, and empty the bucket by hand. The Privacy Policy sentence goes back only once the bucket is empty.

## What changed

- Rev 2, after the first security review: sealed copies, a list of files to delete in place of a sweep, a check of the storage, exact words for "deleted", limits.
- Rev 3: Joe's rule that every job works from a phone. An account in place of a yearly token.
- Rev 4: after the third review and two days of other work in `dev`. Deploybot's own database is recommended, as for profile pictures; Supabase is the other choice, with the review's points answered. New numbers, since v1.121 and 0075 are far behind `dev`; pictures of an addition sit under that addition, as its text does since v1.134.
- Rev 5: Joe chose the existing Supabase project, limited to its own bucket. Rev 3's design with the third and fourth reviews' points, and narrower: the account has the role `deploybot_storage`, as the other products there have theirs, so nothing opened to signed-in users reaches it, and that review point is closed for tables and buckets. Joe types one value instead of four.
- Built 2026-12-29, with three small additions. `GET /v1/me` has `reports.pictures: true` while copies are kept, so that the line above Send is only there when it is true. The limits of C7 are settings with those defaults (`BOT_REPORT_PICTURES_PERSON_MB`, `BOT_REPORT_PICTURES_TOTAL_MB`, on the host only), by Joe's rule of 2026-12-29. The passkey prompt for a save of this group answers the `project` that is saved now, so the form can say when a link names another one. Measured: a full upload (4 pictures of 5 MB with 4 copies of 492 KB) takes 82 to 98 MB at the peak, of which the stand-in for the storage holds up to 6; without copies it takes 75.
