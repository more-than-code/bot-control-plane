# Sent pictures in My reports (api-v1 v1.136, migration 0084)

Rev 4, 2026-12-29. **Waits for Joe's approval**, and for his choice of the place (P1). Defect Drainer `DEF-20261227-my-reports-does-not-show-the-pictures-a-wyqd` (requirement, P3). Tier 3: a table, a new read route and a changed promise in the Privacy Policy. bot-control-plane, plus one deploybot-site PR. No bot-agent change.

Direction from Joe, 2026-12-27: "sent, it works, but in report history no image shawn", then, to the question whether to keep a copy, "a small copy in its own supabase storage?" This changes P1 of `spec-report-pictures.md` ("Deploybot keeps no copy"). That a copy is kept is Joe's direction. That it need not be in Supabase is a proposal of this revision, so it is asked.

## What a person gets

- On the My reports page, an open report shows the pictures that went with it and with its additions, small, and larger on a press. The row, the enlarged view and "No longer available" are Product Kit's (`ReportList` with `pictures`).
- It is a smaller copy: sharp enough to see what was sent, not the original. The original goes to Defect Drainer, as today.
- The line above Send says that a small copy is kept, so that the person can see it later.
- Deleting the report deletes its copies too.
- Reports sent before this release show no pictures. Reports sent by an agent have none.

## P1. Where the copies are kept

| | A. Deploybot's own database (recommended) | B. A Supabase project of its own | C. The Supabase project Joe has |
|---|---|---|---|
| Who else can reach them | Nobody new | Nobody of another product; Supabase holds them | Every server with that project's service key |
| Cost | None | About US$10 a month (Supabase's price for one more project on the Pro plan, read 2026-12-29) | None |
| Work for Joe | None | Make the project and an account, save four values | Make an account, save four values |
| Delete | At once, with the report | At once unreadable; the file goes later if storage is down | The same |
| New risk | None | A password to a second service on the server | The same, and that account is a foothold in the project of the sister products |
| Suits | Small copies, up to a total of 200 MB | Large files | Large files |

Why A now, although rev 1 to 3 followed Supabase: profile pictures (api-v1 v1.123, approved 2026-12-27) are kept in this database since v0.2.67, for the same reason, so the place exists and is in use. A copy of at most 256 KB is as small as one of those. And three security reviews showed what the outside place costs: encryption, a second account, an hourly check, a list of files to delete, and an exception to the rule for keys saved in the console. The rest of this spec describes A. "The other choice" says what B and C add.

What A costs: us1's disk and the database's backups grow by at most 200 MB (C5).

## Decisions

| # | Question | Choice |
|---|---|---|
| C1 | Who makes the small copy | The browser, before Send: JPEG, at most 1,600 px on the longer side, and smaller or stronger compressed until it is at most 256 KB. |
| C2 | What the API trusts | Nothing of it. It reads the type and size from the bytes, takes the metadata out (place, time, device) and never decodes the picture. That code is Product Kit's and private today (`internal/picfile`; `profile.CheckPicture` uses it, but only for a square of 512 px). A check for a small JPEG of any shape is a Product Kit item, and so is making the copy in the browser. The build waits for the tag; nothing is copied here. |
| C3 | Who can see one | Only the person who sent it, signed in. No public link. The server's owner sees the original in Defect Drainer, as today. Whoever may read Deploybot's own database can read the copies there, like the reports' text: Run SQL (since v0.2.70) opens a registered database to its project's owners and admins with a passkey, and to an agent they allow. |
| C4 | How long | As long as the report. |
| C5 | Limits | 20 MB a person and 200 MB on the server, counted from the rows. Past either, the report is sent without copies, and for the server's limit the log says so and the owner gets one bell notice. |
| C6 | The copy cannot be saved | The report is sent all the same, and shows no picture. |

## API (api-v1 v1.136)

| Route | Change |
|---|---|
| `POST /v1/reports`, `POST /v1/reports/{id}/additions` (`multipart/form-data`) | After the `picture` parts, 0 or as many parts `copy`, in the same order: JPEG, at most 256 KB each. Another number, another type or over the size: `400 invalid_pictures`, and nothing is sent. Without `copy` parts, as in v1.119. |
| `GET /v1/reports` | Each report gains `pictures`, and each of its `additions` too: a list of `{"id"}`, in the order sent, `[]` when there are none. An answer holds no picture data. |
| `GET /v1/reports/{id}/pictures/{picture_id}` (new) | The JPEG. The caller's own, not deleted; anything else is `404 not_found`. `image/jpeg`, `nosniff`, `Content-Disposition: inline`, `Cache-Control: private, no-store`, `Cross-Origin-Resource-Policy: same-origin`, and a content policy that allows nothing. Refused to agent (MCP) sessions. |

An older console sends no copies and ignores the new fields. A newer console on an older API reads a missing field as none. The JSON request does not change. MCP does not change. The limit of 30 picture requests a day for each person still comes before the body is read; the body may be 1 MB larger.

## Storage

- Migration 0084, `app.report_pictures`: `id uuid` (the key), `user_id`, `report_id`, `addition_id` (null for the report's own), `position`, `image bytea` (1 to 262,144 bytes, checked), `created_at`. A foreign key to `app.reports` deletes the rows with the account, and an index leads with `user_id, report_id`. `deploybot_api` gets select, insert and delete; a test runs the store code as that role.
- **Order of a send.** Defect Drainer takes the report first, as today. Then the copies are saved, all or none, in one transaction that first takes a lock for the person and one for the server and then counts the limits, so two sends at once cannot pass them. A retry of a report or an addition that has copies stores nothing twice. If the report was deleted meanwhile, nothing is saved.
- **Delete.** The copies go in the same transaction as the report's text. A database backup keeps them until that backup ends, as it does the text.
- **Memory.** Copies add at most 1 MB to an upload whose peak is 75 MB, and the one place for uploads stays. The page loads one picture at a time from the database; at most 4 are read at once for a person and 8 for the server, and one more waits up to 10 seconds, then gets `503 unavailable`. The row is read whole and the connection given back before the answer is written, with a deadline of 30 seconds.

No setting, no key and no setup step. No outside service. The Server settings page does not change.

## Privacy Policy (deploybot-site, published on release day)

"We keep no copy in Deploybot" becomes: we keep a smaller copy, so that you can see what you sent; only you can open it in Deploybot; it is deleted with the report or your account (our database's backups keep it until they end). The old changelog bullet of v0.2.66 stays, since it was true then; the new release's bullet says what changed.

## Acceptance

1. A report with 2 pictures and an addition with 1 show 3 pictures on My reports, each under its own text, at 1280 and 390 px, in the three languages.
2. Another person, the server's owner, an agent session and a signed-out browser get no picture (each tested), also with the right id.
3. After Delete, and after an account is deleted, the rows are gone and the address answers 404.
4. When the copies cannot be saved, or a limit is reached, the report is sent and arrives in Defect Drainer.
5. A `copy` that is not a JPEG by its bytes, is over 256 KB, or does not match the number of pictures is refused, and nothing is sent.
6. A copy sent by another client with a place in its metadata is stored without it.
7. The database and the in-memory store answer the same, and the code works as the role `deploybot_api`.
8. The peak memory of a full upload with copies is measured and stays under 100 MB.
9. Two sends at once, just under a limit, do not pass it. The owner is told once when the server's limit is reached.
10. Migration up, down and up again.

## Rollback

Deploy the server before it: it ignores the table, and its console sends no copies. Then run the 0084 down file, which deletes the copies. The Privacy Policy sentence goes back only after that.

## The other choice: Supabase (B or C)

If Joe picks B or C, this part replaces "Storage" and gets its own look before the build. It is rev 3 with the points of its security review answered.

- The table holds a random key for each copy in place of the picture, wrapped with the server's secrets key. The file in the bucket is sealed with it, so the bucket alone, or a database backup with the bucket, opens nothing.
- A table `app.files_to_delete`, filled by a trigger, names the files to delete. The API never lists the bucket and never deletes a file for lack of a row.
- The API signs in as an account made only for Deploybot, and the bucket's policies name both the bucket and that account. The account's address is at a domain Joe owns and only Joe reads its mail, because a recovery mail signs its reader in; the form treats the address as a secret. Tokens live one hour and are never logged.
- An hourly check, and one before each round of deletes, puts, reads and deletes a small file with a new random name. While it fails, nothing is stored or deleted, pictures answer 503, and the owner is told. A failed renewal of the token counts as a failed check.
- Four values are saved on the Server settings page behind a passkey: the project's id, its publishable key, the account's email and its password. **This does not fit rule 4 of `spec-server-keys-in-console.md`** ("No setting saved in the console may hold an address, a host name, a proxy or a region"). It needs this second exception, which Joe would approve with B or C: "a value may also choose the account as a fixed-length id inside a host name whose domain is fixed in the code." The id matches `^[a-z]{20}$`, no other typed value reaches the address, and a group that cannot be used is skipped at start.
- Product Kit's `server/storage` takes a fixed token today; a token that renews itself is a kit item.
- With C only: sign-up in that project is switched off if no product needs it, and the setup check runs as Deploybot's account too: read and delete of a known file in another bucket are refused, and the Data API shows no table of another product. It is repeated when a sister product starts to use sign-in. Read on 2026-12-29: that project has no sign-in users, no table granted to signed-in users and no storage policy open to them. Whether sign-up is open could not be read.
- After the project's id is changed, or the database is restored from a backup, files stay behind, unreadable, until someone empties the old bucket by hand. `api/README.md` gives the exact call; an agent runs it only on Joe's yes.
- The Privacy Policy also names Supabase, in Sydney.

## What changed

- Rev 2, after the first security review: sealed copies, a list of files to delete in place of a sweep, a check of the storage, exact words for "deleted", limits.
- Rev 3: Joe's rule that every job works from a phone. An account in place of a yearly token.
- Rev 4: after the third review and two days of other work in `dev`. Deploybot's own database is recommended, as for profile pictures; Supabase is the other choice, with the review's points answered. New numbers, since v1.121 and 0075 are far behind `dev`; pictures of an addition sit under that addition, as its text does since v1.134.
