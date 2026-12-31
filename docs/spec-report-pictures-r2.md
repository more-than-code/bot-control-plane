# Report pictures in Cloudflare R2 (api-v1 v1.149, no migration)

Rev 1, 2026-12-31. **Approved by Joe on 2026-12-31** (decision card "Approve keeping Deploybot's report pictures in Cloudflare R2 instead of Supabase?", 2026-12-30 23:47 UTC). Built 2026-12-31. Defect Drainer `DEF-20261230-keep-report-pictures-in-cloudflare-r2-in-i8df` (requirement, P3). Tier 3: settings, fields of a route and a console form change. bot-control-plane, plus one deploybot-site PR for the Privacy Policy. No bot-agent change.

Joe is leaving Supabase (2026-12-30), and the small copies of the pictures people send with a report (api-v1 v1.136, `spec-report-picture-copies.md`) can be kept only there today. This moves them to a private Cloudflare R2 bucket. On 2026-12-30 the Supabase bucket held no file, so nothing has to be copied.

## What Joe does, once, from a phone

1. Makes a key on Cloudflare's R2 API tokens page: Object Read & Write, for the bucket `deploybot` only.
2. Opens a link an agent gives. The form shows the Cloudflare account and the bucket filled in. Joe pastes the key's ID and its secret, and confirms with the passkey.
3. An agent restarts the API, after the usual unlock.

People who send reports see no difference.

## Decisions

| # | Question | Choice |
|---|---|---|
| R1 | R2 beside Supabase, or in its place | In its place. One storage means one form, one check and one text. The Supabase settings and their code go. |
| R2 | What the owner may set | The account's id, the bucket's name, the key's ID and its secret. The address is made in the code: `https://<account id>.r2.cloudflarestorage.com`. Nobody can type an address, so the server can be pointed at R2 only. |
| R3 | What keeps Deploybot to its own bucket | The key, which Cloudflare limits to one bucket. It replaces the Supabase role, its policies and its account. |
| R4 | A key made for every bucket by mistake (Cloudflare's form preselects that) | Refused at Save. See "The check at Save". |
| R5 | Where in the bucket | Under `report-pictures/`, so the bucket can hold other files of Deploybot later. |
| R6 | What stays as it is | Sealing each copy with a key of its own, who can see one, the limits, the list of files to delete, the hourly check, the table and every report route. |

## Settings

The group keeps its name, `report-pictures`, and its rules: all four or none, sealed in the database, used from the next start, and the host's file wins.

| Before (v1.136) | After | Secret | Accepted |
|---|---|---|---|
| `BOT_FILES_PROJECT` | `BOT_FILES_ACCOUNT` | no | exactly 32 characters of `0-9` and `a-f` |
| none (fixed in the code) | `BOT_FILES_BUCKET` | no | 3 to 63 small letters, digits and `-`, starting and ending with a letter or digit |
| `BOT_FILES_KEY`, `BOT_FILES_EMAIL` | `BOT_FILES_ACCESS_KEY_ID` | no | visible characters, as Product Kit checks them |
| `BOT_FILES_PASSWORD` or `_FILE` | `BOT_FILES_SECRET_ACCESS_KEY` or `_FILE` | yes | the same |

`BOT_REPORT_PICTURES_PERSON_MB` and `BOT_REPORT_PICTURES_TOTAL_MB` do not change.

- **Old names on the host** do not stop the start. One log line says that they are no longer used and names the new ones.
- **Old values saved in the console** are not read. The first save of the new group deletes them.
- Rule 4 of `spec-server-keys-in-console.md` already allows a fixed-length id inside a host name whose domain is fixed in the code. Its text gets the new names, and `TestSavedGroupsAreTheApprovedOnes` changes with it.
- Buckets under a Cloudflare jurisdiction (such as EU) have another address and are not supported.

## Contract (api-v1 v1.149)

| Route | Before | After |
|---|---|---|
| `POST /v1/server-settings/challenge`, group `report-pictures` | `project`: the project saved now, or "" | `account` and `bucket`: the ones saved now, or "". `project` goes. |
| `POST /v1/server-settings/save` | the four old names | the four new names; an old name is `validation` |
| `read`, `save`, `clear` answers | rows with the old names | rows with the new names |

No other route changes. The console is served by the same program as the API, so both change together. These routes are refused to agent (MCP) sessions, as before. MCP does not change.

## The form

The link is `/server-settings?set=report-pictures&account=…&bucket=…`. As today, only values of the right shape are taken from it, and they leave the address bar at once. The key's ID and secret are never taken from a link.

A link from someone else could name another account. The secret is still safe: it signs the request and is never sent. The save would fail, since the key does not belong to that account. The form shows the account with "Check that this is your account", and says so when it differs from the saved one, as it does today for the project. An account id that does not exist gets no answer from Cloudflare at all, so that message names the id.

English, Simplified and Traditional Chinese texts name Cloudflare R2 instead of Supabase, say where the key is made and that it must be for this bucket only.

## The check at Save

After the passkey, last of all checks, and nothing is saved if one fails:

1. Put, read, delete and read again one small file, as today.
2. Ask for the list of a bucket with a random name that does not exist. A key for one bucket is refused (403). A key for every bucket learns that there is no such bucket (404), and the save is refused with "This key opens every bucket. Make one for this bucket only."

**Tried on 2026-12-30** with a real key for one bucket: 403 `AccessDenied`, the same as for another bucket that exists. The answer to a key for every bucket is not tried, since nobody has made one; Cloudflare's list of error codes names 404 `NoSuchBucket` for a bucket that does not exist. So only that code refuses a key. If R2 answers something else, such a key is saved, and the form's text carries the warning alone.

At the start and once an hour only step 1 runs. The longer and longer wait after a refused sign-in goes, since there is no sign-in any more: a refused key is tried again every 15 minutes.

## Code

- `api/internal/config/files.go`, `saved.go`, `settings.go`, `config.go`: names, shapes and the address.
- `api/internal/api/report_copies.go`: `storage.NewS3` instead of `storage.New`, the prefix, step 2. `server_keys.go`, `server_settings.go`: messages and the challenge.
- `console/src/lib/owner-settings.ts`, `routes/server-settings/KeysForm.svelte`, three language files.
- Product Kit `server` v0.86.0 or newer, which has `storage.NewS3`. No kit code is copied.
- Docs in the same PR: `api/README.md` ("Report pictures", with the Supabase SQL removed), `api/docs/design.md`, `docs/containers.md`, `docs/contract-status.md`, notes in `spec-report-picture-copies.md` and `spec-server-keys-in-console.md`, `CHANGELOG.md`. The changelog says plainly that a server that keeps pictures in Supabase stops showing them, and that new reports keep theirs once R2 is set.

## Privacy Policy (deploybot-site, when R2 is switched on)

The list of providers says that Cloudflare stores these copies, encrypted. Corrected while building: the page does name Supabase, and says that the copies are stored in Australia. Both go. The bucket is in Cloudflare's Oceania region, so the page says that instead.

## Order

1. Joe approves this spec.
2. Build, separate review, merge into `dev` after the tag of v0.2.76, then a release.
3. Joe makes the key and saves it by the link; an agent restarts the API.
4. An agent checks with a test report that its picture shows in My reports and is gone from the bucket after Delete.
5. The Privacy Policy sentence is published.
6. On Joe's own yes, the empty Supabase bucket, its account and its role are removed.

Leaving Supabase does not wait for this. In between, reports arrive with their pictures as always, but no small copy is kept.

## Acceptance

1. With the link and a key for one bucket, one passkey prompt saves the group. After a restart a sent picture shows in My reports, and its file is under `report-pictures/` in the bucket.
2. Delete removes the file; with R2 down it is removed within 15 minutes of R2 coming back.
3. A wrong secret, another account, a missing bucket and (if step 2 works) a key for every bucket are refused, each with its own words, and nothing is saved.
4. An account id that is not 32 characters of `0-9a-f` (such as an address) is refused in the console, by the API and at the start.
5. Old names on the host and old saved values do not stop the start. Without the new settings, reports are sent and no copy is kept.
6. No log line, answer, link or notice holds the secret (a marker value is searched for).
7. The file in the bucket is not a picture and opens only with its own row's key.
8. The form works at 390 px, in light and dark, in the three languages.
9. No code, setting or text of this feature names Supabase any more.

## Way back

Deploy the server before it. While the Supabase project exists and its settings are on the host, it works as before; values saved in the console have to be saved again. Pictures sent in between do not show there, and their files stay in R2, unreadable, until the folder `report-pictures/` is emptied by hand.

## Not needed any more

`DEF-20261229-report-pictures-form-create-the-account-1ljp`, a button that makes the Supabase account's password, is closed once this is approved.
