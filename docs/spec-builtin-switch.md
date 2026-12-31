# Spec: turn Deploybot's built-in services off for one project

**Status:** approved by Joe, 2026-12-31 ("Yes, all three", with one email when database jobs are turned off). DD jqu5.
**Tier:** 3 (migration 0091, api-v1 v1.152, a user-visible flow).
**Builds on:** `docs/spec-builtin-services.md`, `docs/spec-builtin-jobs.md`.

Joe, 2026-12-31: "So per project, mm, we could let the user to opt in or opt out for built-in services. If they opt out, those services won't be deployed, won't be run there." And: "turning off doesn't impact other projects in the same host."

## What a person sees

Three switches in the project, one per Built-in entry. All are on for every project, also for the ones that exist today.

| Switch | Off means, for this project only |
|---|---|
| Database jobs | No backup, restore test, restore or move starts. Settings and all kept backups stay. |
| File copy | No copy starts. |
| Web server | The project's web addresses stop answering. The web server keeps running for the other projects. |

- **Where:** on each Built-in entry in Catalog & services, an icon button named "Turn off … for this project" or "Turn on … for this project", as the other rows have; on a phone it is in the row's menu. An entry that is off shows **Off** in place of its counts.
- **Before turning off**, a dialog says what stops; turning on asks once too. For database jobs: "From now on no new backup is made. The last good one is from 31 Dec, 03:00." For the web server it lists the addresses that stop.
- **On the Databases tab** a notice says that backups are off, with "Turn on". Back up, Test and Restore are disabled with that reason.
- **Who:** the project's owners and admins, in the console. Everyone else sees the state.
- **Deploybot's own project** can't turn its web server off: the console would stop answering, and nobody could turn it on again.
- **No passkey**, as for a pause. A protected project asks for its usual unlock.

## Rules

1. A job that already runs finishes. A waiting one ends with the reason "turned off for this project". A move or a copy that has begun finishes all its steps, so nothing is left half done.
2. While database jobs are off, no backup is deleted. This holds today already: old backups go only after a new good one.
3. No "No recent backup" problem opens while they are off, and an open one closes. The project's activity records who turned it off and when, and the organization's owners and admins get one email. Backups that are off by mistake must not go unnoticed.
4. On again: the schedule goes on at its next normal time. Missed runs are not made up, and the time for "No recent backup" counts from then.
5. An agent can't turn a switch on or off. When it asks for something that is off, the API refuses with a sentence that says so and a link to the switch. A link it made earlier can't be approved while the switch is off.
6. Web server off: the project's addresses leave the host's configuration as if they were removed. Its addresses, domains and certificates stay stored. A final file copy to that project is not affected.
7. SQL on a database has its own approval and is not part of this.

## Contract

- Migration 0091: three columns on `app.projects`, each the time it was turned off, or null: `database_jobs_off_at`, `file_copy_off_at`, `web_off_at`. The API's role gets the grant to change them.
- `PUT /v1/projects/{id}/built-in` with one or more of `database_jobs`, `file_copy`, `web` as true or false. Console sessions only; the guard of protected projects applies.
- A project read adds `built_in` with the three states, for the console and for agents: `{"on", "off_at"}` each, and `off_by`, the person's name, when one project is read.
- `GET /v1/projects/{id}/jobs` and `/v1/hosts/{id}/jobs` add `off` to a database job of a project that turned them off.
- New refusal `built_in_off` (409) on the routes that start or ask for such a job.
- No agent change on the hosts, and no new MCP tool.

## Rollback

Turn everything on, then the API, then the down script. With an older API the switches have no effect, so jobs run and addresses answer again.

## Decisions (Joe, 2026-12-31: as recommended)

| | Question | Recommendation |
|---|---|---|
| S1 | Build all three switches, or only the two for jobs? | All three: the same rule for everything built in |
| S2 | An email to owners and admins when database jobs are turned off? | Yes, one |

## Done when

1. Two projects share a host. One turns each switch off: its jobs stop and its addresses don't answer, and the other project's jobs and addresses go on.
2. No run starts by schedule, by a person or by an approved link while off, and the refusal says why.
3. No backup is deleted while off, and after turning on the next one runs at its normal time.
4. An agent's session can't change a switch.
5. Three languages, 390 px, light and dark.
