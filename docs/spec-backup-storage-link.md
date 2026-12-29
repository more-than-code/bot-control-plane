# A link that saves the backup storage's credentials

Rev 2, 2026-12-29 (after a separate security review). **approved by Joe 2026-12-29 (decision card "Yes, build it").** Defect Drainer `DEF-20261229-backup-storage-a-link-with-everything-bu-co6g` (requirement). Tier 3 because it adds a page people see and an MCP tool. No api-v1 version, no migration and no agent change: the page uses the routes of api-v1 v1.91 as they are.

Joe, 2026-12-29: "give me the links, then I fill in the credentials and save it, just like a setting pages", and, about the form in the organization's settings: "this is not the form like the fill in form for other operations like the save a value environment field in the project settings. I need that kind of screen, the link."

## Problem

An agent that helps to set up a bucket knows its endpoint, region and name. It cannot hand them over: it sends the person to the organization's settings, where the form is closed and empty, and the person copies three values out of the chat. Every other secret has a page of its own behind a link (`/fill`, `/fill-file`, `/connect`).

## The flow

1. The agent calls the MCP tool `request_backup_storage` with the organization, endpoint, region and bucket.
2. The tool checks the values and answers with one link.
3. The person opens it. The page shows where the backups will go, and asks only for the access key ID and the secret access key.
4. **Make a recovery key**, save it, paste it back, **Save** with the passkey. This part is the same as in the settings form, which keeps the current recovery key when a storage is replaced.
5. The API tries the bucket as today, and the page says "Backup storage saved" or what is wrong.

The agent never sees the secret or the recovery key, and cannot save: `PUT` and the recovery-key route stay refused to MCP sessions (`delegatedDeny`).

## The page

`/backup-storage/<org id>?endpoint=…&region=…&bucket=…`, a page of its own in the style of `/fill` (`ApprovalView`, `ApprovalGlance`, `ApprovalEffects`, `PageHeader`, all from Product Kit, already adopted).

- Shown as facts, not as fields: organization, endpoint, region, bucket, each in full and never shortened; Save sends exactly what is shown. An endpoint with a path is refused here and by the tool, because the path could name another bucket than the one shown. At the large providers (AWS, Cloudflare R2, DigitalOcean Spaces, Backblaze B2, Wasabi, Google) a host with a bucket's name in it is refused for the same reason. The settings form still takes one. A wrong value is changed in the settings form, which the page links to.
- What saving does: the backups of every project in this organization go to this bucket. When the organization already has a storage, the page shows the endpoint, region and bucket, now and new, marks what differs, and Save asks once more with both destinations named. If the storage was changed after the page opened, Save sends nothing and asks to reload.
- Both key fields are always empty and required. The page never takes them from the storage that is set, so a link cannot move the backups to another bucket with the saved secret.
- The fields and the recovery key part come from `BackupStorageForm.svelte`, split so that both places use the same code. No second copy.
- With a storage already set to exactly these values, the page says so and offers no form; a new key is entered in the settings form.
- A value that is missing or not valid, the organization's id included (checked before any request): no form, one sentence, and the link to the settings form.
- Someone who is not an owner or admin of the organization gets the usual "not found" or refusal.
- English, Simplified and Traditional Chinese; built for a phone first.

## The MCP tool

`request_backup_storage` `{org_id, endpoint, region, bucket}`. It reads `GET /v1/orgs/{id}/backup-storage` (already allowed to MCP sessions, owners and admins only), so someone without the right learns it at once. The result has the link, and the storage that is set now without its secret, so a second call tells the agent whether the person has saved it. It takes no secret and no access key ID, which is easy to mix up with the secret; a call with an extra field is refused. `how_to` and the description of `request_database_setup` name the tool.

## Why the values travel in the link

The other fill links store a request in the database, because the agent's proposal has to be held until the person decides. Here nothing is secret in the proposal, and the API checks everything again at Save. The Add domain link (`domains.add`) works this way. It needs no table, route or expiry.

The price: anyone can write such a link, not only the person's own agent. So the page treats the values as a proposal:

| Threat | Answer |
|---|---|
| A stranger's link names their own bucket | The page shows the host and bucket above the form and says that all backups will go there. The page says: go on only if you use the storage at this endpoint and the bucket there is your own; the replace question says it again. The try at Save is no protection here: a stranger can open their bucket to other accounts, and then a key with wide rights works. A key limited to one bucket, as our guide describes, fails. The stranger could not read the files, but would see database names, times and sizes, and could delete them. The API refuses an endpoint that is not a public https address. |
| The secret reaches a stranger's server | The API signs requests with the secret and never sends it. This page always asks for the secret again. |
| Backups go to the wrong place | Files are encrypted before they leave the host. Replacing a storage is confirmed on its own, with the old and new place named. The passkey alone is not that confirmation: a check from the last 5 minutes counts. |
| Opening the link changes something | Opening only reads. Save is an ordinary console write with the CSRF rule and the passkey. |
| A secret in the address | The tool has no field for one, and the page ignores every other parameter. |

## Contract diff

- **Before:** MCP offers nothing for the backup storage; the console has the form in the organization's settings.
- **After:** the MCP tool `request_backup_storage` and the console page above.
- **Unchanged:** every `/v1` route, the settings form's behaviour, the database, the agent protocol.

## Alternatives not chosen

- **A stored request with an expiry**, as `/fill` has. A table, four routes and a contract version for three values that are not secret. If Joe wants the link to end after 24 hours, this is the way.
- **Opening the settings form filled in.** Less work, but not the screen Joe asked for.
- **Keeping the credentials as environment values of a project.** The storage belongs to the organization and the API uses it itself, and those values are readable by whoever can deploy in that project.

## Rollout and rollback

One server release. Rollback: the previous image; nothing is stored by this change.

## Tests

- MCP: each value's check, no secret accepted, the link's exact address, a caller who is no owner or admin, the current storage in the result without a secret.
- Console: reading the address (valid, missing, wrong, extra parameters), the replace text, the same values as now, saved, refused by the storage, an endpoint with a path or a bucket's name refused, a storage changed since the page opened, empty key fields when a storage is set, a wrong organization id, the replace question, passkey asked again, phone width, three languages; the settings form still works.
- Gates: `go` and `console` through the path map.
- By hand, before the release: a save on the live page with a real bucket.

## Decision for Joe

- **D1. Build this page?** Recommended: yes, as above, with a link that holds the three values and does not expire. It gives no access by itself, so an expiry would protect nothing.
