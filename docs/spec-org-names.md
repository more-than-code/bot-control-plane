# Unique organization names, first come, first served (api-v1 v1.85, migration 0052)

Rev 1, 2026-12-24. DD `DEF-20261224-local-code-the-kit-now-ships-org-forms-c-kbmy`, the organizations part. Tier 3: an API contract, a migration and a user-visible flow. No agent-protocol change. **Waits for Joe's approval; no code before it.** Background: the [plan](https://claude.ai/artifact/AeuHrMRjxz3QT2uWPV56xD).

Direction from Joe, 2026-12-24 11:27 UTC, given in the Product Kit project and sent here with their Allow: names are first come, first served, and "The unverified one can use that name, but if someone can verify it is Microsoft, then the previous one should be changing the name." Verification and its badge are designed in the kit (Product Kit `DEF-20261224-verified-badge-on-organizations-ksap`). This spec neither builds them nor waits for them; "Room for a name to be given up" says what it leaves open.

## Problem

An organization has a free-text name of up to 80 characters that any number of organizations can share, and a `slug`, a server-side identifier made from the first name, which never changes and which the console never shows. Neither is a name a person can choose, change and rely on being the only one. Product Kit has that: `server/handle` for the rules and `handle-field` for the form. Deploybot still has its own name boxes and no uniqueness.

Expected: each organization can have one unique name, written like a GitHub login (`more-than-code`), under the kit's rules, set from the kit's name box.

## Decision for Joe

**Q1. Does the free-text name stay beside the unique one?** Recommended: **yes**, as GitHub does with a display name. The console goes on showing "More Than Code", Chinese names stay possible (the unique name takes only letters, digits and hyphens), and nobody has to do anything on release day.

What it costs: the free-text name stays open to everyone, so an unverified organization can still *display* "Microsoft" after it has lost the name `microsoft`. Today only an organization's own members, the members of its projects and whoever runs the agent on its hosts see that text, and it is on no public page. The badge design must therefore put the badge beside the unique name, not beside the free text alone.

If no: the unique name replaces the free text everywhere, each organization must pick one, and "More Than Code" becomes `more-than-code` in every menu. The spec then needs a second revision (a forced choice for existing organizations, and no Chinese names).

The rest of this spec assumes yes. In the text below, *name* is the free text and *unique name* is the new one, `handle` in the API.

## Decisions

| # | Decision | Source |
|---|---|---|
| D1 | First come, first served. GitHub is never asked (`SkipGitHub`). | Joe |
| D2 | The kit's rules unchanged: 1 to 39 lower-case letters, digits and single hyphens; the kit's reserved list; an organization can go back to its old names and nobody else can take them; a deleted organization's names stay taken. | kit |
| D3 | A change is possible once in 30 days, counted from the last change. Picking the first unique name is not a change, so the first change can follow at once. | kit |
| D4 | Only the owner sets the unique name. Owners and admins still edit the free-text name, as today, with no limit. | kit; the free-text rule is unchanged |
| D5 | A new organization made in the console needs a unique name. Over the API it is optional, so today's clients keep working. An organization without one works as normal: that covers every existing organization and the personal one a person gets at sign-up. | this spec |
| D6 | Deploybot's own organization gets `more-than-code` in the migration. The name is on the kit's reserved list, so its owner could not take it in the console, and one name does not justify an operator role. | this spec |
| D7 | `slug` stays as it is: in the API, never shown, never changed. The unique name is a new field, because a slug is set for every organization, may be up to 64 characters and may break the kit's form (`u-3f2a…` for a personal organization). | this spec |

## Room for a name to be given up

Joe's rule means the verified organization takes a name and the earlier holder has to choose another. The kit's rule today is the opposite, "a name never passes to another organization", so the kit has to change first. What this spec does so that Deploybot can follow without a second redesign:

1. **Nothing refers to an organization by its unique name.** Routes, links, audit rows, hosts, projects and agents keep using the id. A test checks that no other table and no route takes a `handle` as a key. Losing a name breaks no link and stops no service.
2. **"No unique name" is an ordinary state everywhere** (D5), in the API as `null` and in the console as an invitation to pick one. An organization that gives up its name goes to that state; it does not need a stand-in name.
3. **A name's row can move.** Names are rows with an `org_id`, not a column on the organization, so a takeover is an update of one row and the history stays.
4. **The running API cannot move one.** The `deploybot_api` role gets no right to change `org_id` or delete a name, so no bug or stolen session can take a name away before the verified design adds that step, its audit row and its notice on purpose.
5. **For the kit's design** (ksap): the displaced organization must be able to choose a new name at once, whatever its 30-day limit says; it may not go back to the name it lost; and it is told, in the bell and by mail, by when.

Not built here: verification, the badge, a deadline, a notice, any way to take a name from an organization.

## API (api-v1 v1.85)

1. **`Org` gains `handle`** (string or `null`) wherever it is returned: `GET /v1/me` `orgs`, `GET`, `POST` and `PATCH /v1/orgs/{id}`. `null`: no unique name yet. `name` and `slug` are unchanged.
2. **`POST /v1/orgs`** takes an optional `handle`. The organization, its owner and its unique name are stored in one transaction: when the name is refused, nothing is made. Without `handle` the answer is as today, with `"handle": null`.
3. **New `PUT /v1/orgs/{id}/handle`** `{"handle"}` → `200` with the `Org`. Owner only: a member or admin gets `forbidden`, anyone else `not_found`. The current unique name again → `200`, nothing changes. There is no route to clear one.
4. **`PATCH /v1/orgs/{id}`** does not take `handle` (it is open to admins, D4).
5. **Refusals**, with the kit's codes so that its form can word them:

   | Code | Status | When |
   |---|---|---|
   | `invalid_input` (new) | 400 | not a name by the kit's form |
   | `name_unavailable` (new) | 409 | reserved, or another organization has or had it; the answer does not say which |
   | `rename_too_soon` (new) | 409 | changed less than 30 days ago; `payload.rename_after` (RFC 3339) says from when |
   | `rate_limited` | 429 | more than 10 names asked for in an hour, per person, over items 2 and 3 together (the kit's `CheckRule`); with `Retry-After` |

6. **Delegated sessions:** the new route is `delegatedDeny`, like every organization write. MCP `list_orgs` returns `handle` (it passes the `orgs` list through) and its description names it. No new MCP tool: the kit's `rename_org` and `create_org` are not adopted (AGENTS.md, organizations are read-only over MCP).
7. **Audit:** `org.create` detail gains `handle`; new action `org.handle` with detail `from` (or null) and `to`. A refusal for the role is audited, as on the other organization writes.

Contract diff, before → after:

| | Before | After |
|---|---|---|
| `Org` | `id, name, slug, role, created_at, acme_email?` | plus `handle` (string or null) |
| `POST /v1/orgs` body | `{name}`; `handle` → `bad_request` | `{name, handle?}` |
| `PUT /v1/orgs/{id}/handle` | none | new |
| Error codes | | plus `invalid_input`, `name_unavailable`, `rename_too_soon` |

Everything is additive. The only consumers are the console, which ships in the same binary, and MCP.

## Migration 0052

```sql
CREATE TABLE app.org_handles (
    name     text PRIMARY KEY,
    org_id   uuid NULL REFERENCES app.orgs (id) ON DELETE SET NULL,
    current  boolean NOT NULL DEFAULT false,
    taken_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_handles_name_chk CHECK (length(name) <= 39 AND name ~ '^[a-z0-9]+(-[a-z0-9]+)*$')
);
CREATE UNIQUE INDEX org_handles_one_current ON app.org_handles (org_id) WHERE current;
CREATE INDEX org_handles_org_idx ON app.org_handles (org_id);

INSERT INTO app.org_handles (name, org_id, current)
SELECT slug, id, true FROM app.orgs
WHERE slug = 'more-than-code' AND deleted_at IS NULL;

REVOKE ALL ON TABLE app.org_handles FROM deploybot_api;
GRANT SELECT, INSERT ON TABLE app.org_handles TO deploybot_api;
GRANT UPDATE (current, taken_at) ON TABLE app.org_handles TO deploybot_api;
```

- This is the kit's reference table. The `REVOKE` matters: default privileges already give the API role every right on a new table in `app`, and point 4 above depends on it not having them.
- The `INSERT` is D6. On production the slug `more-than-code` is Joe's organization (read with `list_orgs`, 2026-12-24). Another installation without that organization gets no row.
- No older table changes. Organizations are soft-deleted, so their rows stay and their names stay taken; `ON DELETE SET NULL` covers a delete by hand.
- **Down:** drops the table and its `app.schema_migrations` row. Unique names and their history are lost; nothing else is.

**Rollback:** the older server ignores the table, so going back to it needs no down migration, and the names are there again after the next upgrade. **Order:** migrate, then the API.

## Store

- `api/internal/db` and `api/internal/memstore` each implement the kit's `handle.Store` (`Look`, `Rename`, `Hold`). The person owns the organization when their `org_members` role is `owner` and it is not deleted. `Rename` locks the organization's row first, so two changes at once cannot both pass the 30-day rule.
- `CreateOrg` takes the unique name, `""` for none. The primary key decides between two people asking at once.
- `GetOrg`, `ListUserOrgs` and `RenameOrg` return the current unique name.
- The kit's `handletest.Run` runs against both stores, and the grant test runs the store code as `deploybot_api` and checks that it cannot update `org_id` or delete a row.
- An ownership transfer moves nothing: names and their dates belong to the organization.

## Console

Texts in English, Simplified and Traditional Chinese, in the same pull request. The kit's own texts for the rule and the refusals are already in all three.

- **New organization** (`NewOrganization.svelte`): two boxes, **Name** as today and the kit's `HandleField` labelled **Unique name**. The second fills itself from the first while the person types, until they edit it; a name with no Latin letters leaves it empty. A refusal shows under the box and the dialog stays open with both texts kept.
- **Organization → Settings** (`OrgSettingsSection.svelte`): a new card **Unique name** above Delete, with `HandleField` and Save for the owner. Without one it says that the organization has no unique name yet. An admin sees the name, or that there is none, and that only the owner can set it. The Rename card for the free-text name stays.
- **Organization page:** the unique name stands under the title. Menus and every other page go on showing the free-text name.
- No reminder in the bell and no forced choice for existing organizations.
- `HeaderNav`'s organization menu stays local, and so does `RenameForm.svelte`, which renames a service (plan). `handle-field` joins the frozen list in `AGENTS.md`, and `server/handle` too.

## Security

- The caller's right is checked in the route and again in the store, under the lock.
- `name_unavailable` is one answer for a reserved, a current and an old name, and the 10-an-hour limit slows guessing. That a name is taken can be learned, as on any product with unique names; whose it is cannot.
- Look-alikes across alphabets cannot occur, because the form is ASCII. Look-alikes such as `micros0ft` can; first come, first served accepts that until the badge exists.
- The unique name is never trusted as proof of who an organization is, and no page may say so.

## Alternatives not chosen

- **Make `slug` the unique name:** one field fewer, but every slug would need checking against the kit's form and reserved list, and "none yet" could not be told from a made-up `u-…`.
- **Give every existing organization its slug as its unique name:** nobody chose those, and a slug can be a reserved word.
- **An operator role** (`server/operator`) to hand out reserved names: worth it when verification needs one, not for one name.
- **A check-as-you-type route:** the refusal on submit says the same, and such a route makes guessing easier.

## Build order

1. **PR 1, server:** migration 0052, both stores, the API, MCP description, `docs/contract-status.md`, changelog bullet.
2. **PR 2, console:** the dialog, the settings card, the page line, texts, `console/docs/design.md`, `AGENTS.md`.
3. **Separately:** a Product Kit request for an organization menu that has links, New organization and the one-organization case (plan, step 4).

## Acceptance

- `handletest.Run` passes on Postgres and memstore, with 0 skipped.
- Migration up, down and up again on the test database; with an organization whose slug is `more-than-code`, it holds that unique name afterwards, and without one the table is empty.
- As `deploybot_api`: create, set and change work; `UPDATE … SET org_id` and `DELETE` are refused by the database.
- Create with a taken name makes no organization. Two creates at once with one name make one.
- Owner sets, changes and goes back; the second change within 30 days answers `rename_too_soon` with the date; an admin gets `forbidden`, a stranger `not_found`, an MCP session is refused.
- An organization with no unique name can do everything it can today: every existing organization test passes unchanged apart from the new field.
- In a browser at 390 px and 1280 px, in English and Chinese: create, a refused name, first name, change, the too-soon date, and the admin's view.
