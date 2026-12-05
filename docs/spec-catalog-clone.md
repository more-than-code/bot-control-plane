# Clone a catalog entry (api-v1 v1.66)

Rev 1, 2026-12-02. Approved by Joe 2026-12-02 ("yes", with the three recommended choices). DD `DEF-20261202-clone-a-catalog-entry-service-or-job-fro-xsve`. Tier 3: a new api-v1 route, migration 0043, a new MCP tool and a console flow. No agent-protocol change.

## Problem

To run a second service or job like an existing one (a staging copy, a second worker, the same app with another config), the person or agent retypes the whole entry: image, command, env, env set references, secrets, files, health policy, logging, networks. Nothing copies a definition. Clone copies the **catalog entry** (the deployment definition, kind `image` service or job, or `program`), not a running container. In the console a running instance is already called a "copy" (`CatalogCopyRow`), so this feature is called **Clone** everywhere.

## What a clone copies

| Part | Clone | Why |
|---|---|---|
| `kind` and the whole spec: image, command, entrypoint, env, `env_sets`, shared `secret_env` refs, `files`, `ports`, `restart`, `user`, wait fields, `memory_mb`, `healthcheck`, `health_policy`, `logging`, `networks`, `network` | copied as stored | this is the definition |
| Private secrets (`@<source>.KEY`) | the private set is copied into `@<new>` server side: each key with its value (the sealed bytes as stored), `is_secret`, `generated` and `needs_value`; `reveal_pending` false. `secret_env` refs are rewritten to `@<new>.KEY` | values never leave the server; see decision 2 |
| `volumes` | names prefixed with the new entry's name (`data` becomes `<new>-data`), so the clone starts with its own empty volumes | see decision 1. A host volume is `<project-slug>-<name>`, so an unchanged name means the same Docker volume, and two containers writing one database directory corrupt it |
| Host `ports` | copied, with a warning naming each host port the source also publishes | both deployed on one host would clash; on another host they are fine |
| Routes | not copied | a hostname and path are unique across the instance |
| Permissions (grants) | the defaults of a new entry, as `POST …/catalog` | permissions are console-only and owner-only; a clone must not grant access the person did not set |
| Service health checks, deploy history, last deployed, running containers | not copied | they belong to a running copy on a host, not to the definition |

The target is the **same project** only (decision 3). Env sets, files, registry logins and host access are per project, so another project needs a different design.

## API

1. **Route** `POST /v1/projects/{id}/catalog/{name}/clone`, body `{"name","idempotency_key"}` (strict; unknown fields `bad_request` `invalid json`). `{name}` is the source. Project **owner**, as create. Source not visible to the caller → `not_found`.
2. **Checks**, in this order, all as `POST …/catalog` would run them on the copied spec: authorization, body, the name rules (v1.6, v1.8 rule 1, reserved names), name taken → `conflict` (as create answers it), the prefixed volume name over 48 characters → `bad_request` `volume <vol> becomes <new>-<vol>, longer than 48 characters; pick a shorter name`, then the full image or program validation of the result (a source stored before a newer rule that it now breaks is refused with that rule's message, as its next save would be).
3. **Console session:** applied at once, `201` with the new CatalogEntry plus `"cloned_from":"<source>"` and `"warnings":[string]` (host ports shared with the source: `host port 8080 is also published by web; change it before deploying both on one host`). Entry and private set are written in one transaction.
4. **Delegated (MCP) session:** a program source → `forbidden`, as create. An image source answers `202 {"confirmation_id","plan","expires_at"}`; nothing is written. The plan reads `will clone web as web-staging in <project> (service, image ghcr.io/x/web:1.4)`, then one `; `-separated part each for: private keys copied (names only), volumes renamed (`data → web-staging-data`), the port warnings, `routes, permissions and health checks are not copied` (amendment E). `POST /v1/confirmations/{id}` with the same `idempotency_key` applies it (5 minutes, single use, same user, the v1.12 replay rules). The plan is bound to the source's `spec_hash` and its private keys: if either changed → `conflict` `web changed since the plan; ask for a new one`.
5. **Migration 0043**: `app.catalog_write_confirmations` accepts `action = 'clone'` with `entry_name` the new name, `base_spec_hash` the source's hash, and `body` `{"source":"<name>"}`. The down script deletes `clone` rows, then restores the v1.12 checks. No new grant: `deploybot_api` already has what it needs on the table and on `app.env_sets`/`app.catalog_entries`.
6. **Audit** `catalog.create` with `cloned_from` added to its detail (and the usual private-key names, `via`); `catalog.write_confirmation_issued` with action `clone`. Never a value.
7. `delegated` policy in `contractRoutes`: `delegatedHandler` (the handler plans); joins the lists in `delegated_routes_test.go`.

## MCP

- New tool `clone_catalog_entry(project_id, source, name, idempotency_key)`: returns the plan and `confirmation_id`; `confirm` applies it and returns the new entry with its warnings. Description: copies the definition of a service or job into a new entry; routes, permissions and health checks are not copied; volumes start empty; to change ports or anything else afterwards use `update_catalog_entry`; next tool `deploy_entry`.
- `CHANGELOG.md` bullet.

## Console

- Entry row menu (owners): **Clone `<name>`** (`Copy` icon from `@lucide/svelte`).
- Dialog: a name field (default `<name>-2`, the next free number), and the table above in three short lines: "Copied: image, settings, env and secrets. Volumes start empty (`data → <new>-data`). Not copied: routes, permissions, health checks." The port warning shows live once the name is typed. Buttons Clone and Cancel.
- On success the dialog closes and the new entry's Edit dialog opens, so ports and the rest can be changed before the first deploy.

## Tests

- API: console clone of an image service, a job and a program; private keys copied with flags and readable by the clone's deploy; volume prefix and the 48-character refusal; name conflict; reserved name; viewer and admin refused, owner allowed; delegated plan then confirm; stale plan after the source changed; program source over MCP forbidden; audit detail; routes and grants not copied. Store tests against the test database for the one-transaction copy, as `deploybot_api` (`TestValueRequestsAsAPIRole` pattern), and migration 0043 up, down, up. Memstore parity.
- MCP: tool schema, plan text, confirm result, description test.
- Console: menu item for owners only, dialog default name, port warning, the Edit dialog opening after clone (`pnpm check`, `pnpm test`).

## Rollback

Roll back the API first; then migration 0043 down (it deletes pending clone plans only). Entries made by clone are ordinary entries and stay.

## Decisions for Joe

1. **Volumes:** renamed so the clone starts empty (recommended), or kept, so on one host both share the same data.
2. **Private secrets:** copied with their values, server side (recommended; the agent never sees them), or made empty placeholders the person fills in the console.
3. **Target:** the same project only (recommended for now), or also another project.

## Amendments as implemented (2026-12-02)

- A. The `idempotency_key` is required for a delegated (MCP) session and optional for a console session, as on `POST …/catalog`.
- B. The plan is bound to the source's `spec_hash`, which covers its private key names (v1.8 `env_keys`). The values copied are the ones stored when the plan is confirmed.
- C. A program entry's `port` gives the warning `port N is also used by <source>; change it before running both on one host`.
- D. `CHANGELOG.md` gets its bullet in the release commit, as for every feature.
- E. The plan text starts `will clone <source> as <new> in <project> (…)` and joins its parts with `; `, as the other catalog write plans do.
