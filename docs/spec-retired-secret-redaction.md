# Keep redacting a replaced secret while running copies still hold it (api-v1 v1.74, migration 0048)

Rev 1, 2026-12-11; approved by Joe 2026-12-14 ("Approve as written"). Rev 2, 2026-12-14: implementation notes (section below); migration renumbered to 0048 because 0045 and 0046 were taken on dev and 0047 is claimed by spec PR #142. DD `DEF-20261123-after-regenerate-the-old-secret-still-in-89hd` (P2, found in the 2026-11-23 security review of PR 15). Tier 3: a migration and a change to the redaction promise. No agent-protocol change, no new route, no MCP or console change.

## Problem

Redaction forms come only from the values stored now: `redactValuesCheck` and `redactEnvValues` (`api/internal/api/catalog_image.go`) and `lateForms` (`api/internal/api/late_result.go`), which every log, status, deploy history, late result and audit path uses. Regenerate (v1.54, `env_regenerate.go`) replaces the stored value, but running containers keep the old one until their next deploy (the answer's `used_by` says so). From then on, if the app prints the old secret, it reaches anyone who can read logs or deploy history, including MCP sessions (`entry_logs`, `deploy_history`).

The same gap exists for every other way a secret value leaves the store: a typed edit of a secret key, a set PUT or merge that replaces a secret value, deleting a secret key, deleting a set. Regenerate makes it one click and is offered when a leak is suspected, so it is the urgent case, but the fix covers all of them with one rule.

Expected: a secret value stays redacted for as long as a running copy may still hold it.

## Rule

1. **Retire, don't forget.** When a write replaces or removes a secret value that had a value (not a `needs_value` placeholder), the store copies the old sealed material (`nonce`, `ciphertext`, `key_version`, `generated`, plus `set_name` and `key`) into `app.env_retired_values` with `retired_at` = the write time, in the same transaction. Writes covered: `PutEnvKey` (edit and Regenerate), `PutEnvSet`, `MergeEnvSet`, `DeleteEnvKey`, `DeleteEnvSet`. A plain value is never retired (plain values are not redacted today either). The old value is never re-sealed or decrypted at write time: the row keeps the original AAD (project, set, key), so `openEnv` opens it as before.
2. **Who still needs it.** For an image entry E, a retired row R is *live for E* when E has at least one host whose newest deploy or rollback with outcome `success` started before `R.retired_at`. A host where E's newest success started after `R.retired_at` has the current values. A host E never deployed to does not count. The rule does not look at which sets E references now: a spec edit may have dropped the set while the old container still runs, and redacting an extra exact string is harmless.
3. **Redaction.** `redactValuesCheck` (and so `lateForms` and every caller) adds the forms of every retired row live for the entry, with the same replacement as today: four bullets for a generated value, the preview for a typed one. A retired row that does not decrypt sets `failed`, so callers that fail closed (late results, `image_logs` when secrets cannot be resolved) withhold as they do now.
4. **Pruning.** A retired row is deleted once it is live for no image entry in the project. Checked (a) after a deploy or rollback finishes with `success`, for that project, and (b) by the existing problems sweep, once an hour, for all projects. No age cap: a cap would bring the leak back for a container that keeps running. Deleting a project cascades.
5. **Programs.** Program entries get env per Run and keep no running copy between Runs, so rule 2 applies to image entries only. If a program entry turns out to be long-running in practice, it joins rule 2 with its newest successful Run; the implementation checks this and says so in the PR.

## Contract (api-v1 v1.74)

No shape change. Text amendment to v1.54 item 5 and v1.27 item 7: "After a secret value is replaced or removed (Regenerate, an edit, a key or set delete), the old value stays redacted in the entry's logs, status, deploy history and audit details until the entry has a successful deploy or rollback on every host it ran on." One sentence in `docs/contract-status.md`.

Before: redacted values = the values stored now. After: the values stored now, plus replaced values still live for the entry (rule 2).

## Migration 0048

```sql
CREATE TABLE app.env_retired_values (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  project_id  uuid NOT NULL REFERENCES app.projects(id) ON DELETE CASCADE,
  set_name    text NOT NULL,
  key         text NOT NULL,
  nonce       bytea NOT NULL,
  ciphertext  bytea NOT NULL,
  key_version integer NOT NULL,
  generated   boolean NOT NULL,
  retired_at  timestamptz NOT NULL
);
CREATE INDEX env_retired_values_project ON app.env_retired_values (project_id, retired_at);
GRANT SELECT, INSERT, DELETE ON app.env_retired_values TO deploybot_api;
```

No foreign key to `app.env_sets`: a deleted set's values must outlive it. Down: `DROP TABLE app.env_retired_values;` (forgets retired values, so redaction falls back to today's behaviour; no other data is touched). The down-and-forget test helpers learn the table.

## Store

- `store.RetiredValue` (the sealed fields above) and `Store.ListLiveRetired(ctx, projectID, entryID) ([]RetiredValue, error)` (rule 2 in one query over `app.image_deploys`), `Store.PruneRetired(ctx, projectID *uuid.UUID) (int, error)` (rule 4; nil = all projects).
- The five writes in rule 1 retire inside their existing transaction. memstore gets the same behaviour (parity tests).

## Tests

- Unit (memstore): Regenerate, then logs for an entry deployed before it redact the old and new values; after a successful redeploy on every host only the new value is redacted and the retired row is pruned; an entry on two hosts redeployed on one still redacts the old value; a typed edit, a key delete and a set delete retire the value; a plain value is never retired; a `needs_value` fill retires nothing; a retired value that fails to decrypt withholds a late result's log tail.
- DB (`go test ./api/internal/db/ -run 'EnvRegenerate|Retired'`): the five writes retire in the same transaction (a failed write retires nothing), `ListLiveRetired` and `PruneRetired` match memstore, the store runs as `deploybot_api`, migration up, down, up.

## Rollback

Roll the API back to the previous release after running the down migration, or leave the table: an older API ignores it. Nothing is sent to agents.

## Alternatives

- Withhold logs for `used_by` entries until they are redeployed (the DD item's second suggestion): simpler redaction, but hides all logs right when a person is checking a suspected leak, and still needs a stored marker, so still a migration.
- Keep retired values in memory only: no migration, but an API restart (every release) brings the leak back.
- Compare a per-deploy hash of the secret values: the API never hashes secret values today (`envPlain` reads plain ones only), and a hash still cannot produce the old string to redact.

## Implementation notes (rev 2)

- **A trigger does the retiring.** `app.env_values_retire`, a deferred constraint trigger on `app.env_values` (AFTER UPDATE OR DELETE, checked at commit), so every write path retires inside its own transaction: the five writes of rule 1 and also a confirmed MCP change (`ApplyEnvSetChange`), a filled value request, a private set sync and a set delete. At commit it compares with the final rows, so a write that keeps a key's ciphertext (reveal, or a set replace that deletes and reinserts the same material) retires nothing, and a failed or rolled-back write retires nothing. A project delete retires nothing. memstore retires in one helper (`setEnvValuesLocked`) with the same comparison. The migration also revokes all on the table from `deploybot_api` before the grant, as 0046 does.
- **retired_at** is the commit time (`clock_timestamp()` in the deferred trigger) in Postgres and the write time in memstore. A deploy counts as fresh only when it started more than `store.RetiredFreshMargin` (5 seconds) after `retired_at` (DD inv7): a deploy that began while the env write was committing, or on an API clock ahead of the database's, may have read the old value. A deploy inside the margin keeps the old value redacted until the next deploy.
- **Rule 2, stricter.** A host's newest swap is its newest `succeeded` deploy or rollback, or an `auto_rolled_back` agent row (`rolled_back` and `unchanged` keep the container that was running). Only a deploy that started after `retired_at` counts as fresh: a rollback, user or agent, may bring back a container with older values, so it keeps the value redacted. Known limit: a rollback after the row was pruned can start a container that holds a value no longer redacted.
- **Pruning** runs at the start of `DeployHook` (every finished deploy, rollback and agent auto action, also with `BOT_API_PROBLEMS=off`) for the project, and in the hourly problems work for all projects.
- **Programs** (rule 5) are left out: a program Run gets its env per Run and keeps no running copy, so only image entries count.
- **Deploy and rollback frames.** Their result tail is redacted with the frame's forms plus the retired forms, because the container being replaced may print an old value.
