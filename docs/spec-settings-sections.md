# Server settings in sections, with limits the owner can change (api-v1 v1.142)

Rev 4, 2026-12-29 (the main page is one page with its sidebar again: "Rev 4" at the end, which replaces "What Joe gets", D3's part about the main page, and "Addresses"; Rev 3: an email when a limit is raised; Rev 2: what the build changed). Rev 1 was **approved by Joe on 2026-12-29, 11:42Z, on a card: "Approve as written"**. Defect Drainer `DEF-20261229-server-settings-sections-with-detail-pag-c3tr` (requirement, P3). Tier 3: a contract change and a changed console flow. bot-control-plane only: the API and the console. No migration, no new route, no bot-agent change, no MCP tool. The pages come from Product Kit (`DEF-20261229-server-settings-one-entry-per-section-de-pnm7`).

Joe, 2026-12-29 (dictated): caps have "many moving parts", so an "environment setting is not that practical"; they should be "baked into server settings", where "the primary page, there is an entry, but the secondary page show all the details under this section". And: "You can let product kit design it, since maybe other products also need this kind of fine-grained control." On the kit's design Joe chose "Build it, saved value wins". That approved the kit's part; this spec was approved after it.

## What Joe gets

**The main page** has one row for each section with its state now, such as "US$5.00 a day, US$0.42 spent today". Nothing is edited there.

**A section's page** has what is used now, its limits with unit and source, its keys, and at the end what only the server's own file can change. One Save covers all changed limits. It lists the old and new values, marks a change that raises a limit, and asks for the passkey once. The [design to try](https://claude.ai/artifact/6yAV7iFUwrr3zmpSAo8RHc) is Product Kit's, with sample numbers.

Every setting the page shows today stays on it, in exactly one section:

| Section | Limits to change | Keys and choices saved here today | View only |
|---|---|---|---|
| Visitors' chats | Amount a day | Key for the demo server (PR 437) | Is the demo server connected |
| Assistant | The six below | Claude key; who it prepares changes for | Model, trial |
| Email | The six below | | Mail key, sender, reply-to |
| Reports about Deploybot | The four below | | Where reports go |
| Sign-in | | Robot check's two keys | Google, GitHub, account salt and the rest of today's group |
| Hosts and agents | | Agent release webhook secret | Today's group "Agents and hosts" |
| Secrets and logins | | | Today's group |
| Server and database | The six added below | | Today's groups "Server" and "Database", without what moved above |

## The limits that become changeable

This is the list to approve. All of them exist as environment variables; the last eight come with PR 436. The smallest and largest are those the variables have today, unless marked *new*.

| Setting | Default | From | To |
|---|---|---|---|
| **Assistant:** amount a day for everyone, `BOT_ASSISTANT_DAY_BUDGET_USD` | US$3 | US$1 | US$100 |
| Amount a day for one person, `BOT_ASSISTANT_PERSON_DAY_USD` | US$0.20 | the cost of one answer | US$100, *new* |
| Amount in 30 days for one person, `BOT_ASSISTANT_PERSON_30_DAYS_USD` | US$1 | the cost of one answer | US$1,000, *new* |
| Messages a day for one person, `BOT_ASSISTANT_PERSON_DAY_MESSAGES` (0: only the cost counts) | 40 | 0 | 10,000 |
| Changes prepared a day for one person, `BOT_ASSISTANT_PERSON_DAY_CHANGES` | 30 | 1 | 10,000 |
| Answers at the same time, `BOT_ASSISTANT_RUNNING` | 20 | 1 | 1,000 |
| **Email:** account emails an hour, `BOT_API_MAIL_HOURLY_CAP` | 300 | 1 | 100,000 |
| All emails a day, `BOT_API_MAIL_DAILY_CAP` | 100 | 100 | 100,000 |
| Notices an hour, `BOT_API_MAIL_NOTICES_HOUR` | 60 | 1 | 100,000 |
| Notices a day for one person, `BOT_API_MAIL_NOTICES_PERSON_DAY` | 20 | 1 | 1,000 |
| Time between two emails about problems, `BOT_API_MAIL_PROBLEM_GAP_MINUTES` | 10 minutes | 1 | 1,440 |
| Quiet time of a problem that returns, `BOT_API_MAIL_PROBLEM_QUIET_HOURS` | 6 hours | 1 | 168 |
| **Reports:** all a day, `BOT_FEEDBACK_DAY_REPORTS` | 50 | 1 | 10,000 |
| For one person a day, `BOT_FEEDBACK_PERSON_DAY_REPORTS` | 10 | 1 | 1,000 |
| Additions for one person a day, `BOT_FEEDBACK_PERSON_DAY_ADDITIONS` | 10 | 1 | 1,000 |
| Additions to one report, `BOT_FEEDBACK_REPORT_ADDITIONS` | 5 | 1 | 1,000 |

**Added on 2026-12-29, 17:42Z**, by Joe's choice "Backups, SQL and AI agents" on a card (D10; `DEF-20261229-backups-sql-and-ai-agents-six-limits-can-34o5`). They stand in "Server and database" and count at once. How long a sign-in or an approval link lasts stays fixed.

| Setting | Default | From | To |
|---|---|---|---|
| Backups, restores and tests asked for, for one database an hour, `BOT_API_DATABASE_MANUAL_RUNS_HOUR` | 6 | 1 | 100 |
| Days a copy stays that no schedule made, `BOT_API_DATABASE_MANUAL_KEEP_DAYS` | 30 | 1 | 90, as for daily copies |
| SQL runs on one database an hour, `BOT_API_SQL_RUNS_HOUR` | 60 | 1 | 1,000 |
| SQL requests of one person's agents an hour, `BOT_API_SQL_REQUESTS_HOUR` | 20 | 1 | 1,000 |
| Organizations one person's agents create a day, `BOT_API_AGENT_ORGS_DAY` | 5 | 1 | 1,000 |
| Projects one person's agents create an hour, `BOT_API_AGENT_PROJECTS_HOUR` | 30 | 1 | 1,000 |

**Added on 2026-12-31** with the approved spec of the logs' age limit (bot-agent `docs/spec-log-age-limit.md`): days the log lines saved with a deploy stay, `BOT_API_DEPLOY_LINES_KEEP_DAYS`, default 30, from 7 to 365, in "Server and database".

The visitors' amount a day can be changed already and moves to its section. The two *new* largest values hold for a saved value only; a variable above them keeps working.

## Decisions

| # | Question | Proposal |
|---|---|---|
| D1 | Which value wins | For the limits: saved here, then the environment variable, then the default (Joe's choice on the kit's card). For keys, and for who the assistant prepares changes for, the server's file wins, as approved before. Everything view only comes from the server's file alone. |
| D2 | The rule against weakening a guard | `spec-server-keys-in-console.md` keeps a limit on the host, with the visitors' amount as an accepted case. This spec accepts the sixteen above too, by name. What makes that safe: a largest value fixed in the code, the passkey for each Save, and the notice. The money is also bounded by the monthly limit of the Claude workspace. Sign-in guards, sizes and protocol values stay out. |
| D3 | The passkey | The main page and the sections without limits ask when they open, as today. Going from the main page into a section and back asks nothing more. A direct link to one of the sections with limits (four, and "Server and database" since the six were added) opens without the prompt and shows only that section's limits, their sources and what was spent; Save asks. That is what the link to the visitors' amount does today. Its keys and view-only rows appear after the passkey. Each Save needs a fresh check made for that section, used once, and never counts for a key. |
| D4 | When a limit counts (the rule for every setting: `spec-where-settings-belong.md`) | At once, without a restart. The visitors' amount: at the demo server's next question, about 3 minutes. Product Kit's assistant and account packages take their limits only at the start today; the change is asked for in pnm7. For a limit where it is missing at build time the page says "in use after a restart". |
| D5 | A saved value that can't be used | Can't be opened, out of range, or it no longer fits the model's price: it is skipped, the variable or the default counts, and the page says why. It never stops the start and never means "no limit". When the database can't be read, the last values read go on counting. |
| D6 | Checks across values | Only one: one answer must fit in both amounts for one person, as at the start today. Where two limits differ, the lower one simply counts first. |
| D7 | Two open tabs | Save carries the value the page showed. If it changed since, nothing is saved and the page shows the new one. |
| D8 | Who is told | One audit row and one bell notice for each Save, with the names and the old and new values. No email (changed by rev 3). A refused Save leaves an audit row. |
| D9 | Agents | Refused on every route, as today. An agent gives Joe a link. |
| D10 | Later limits | Those of `DEF-20261229-move-the-limits-that-are-still-fixed-in-lmc9` and the caps per chat and per address (`DEF-20261229-visitors-chats-settings-to-cap-spending-tv1i`) join this list by name, each with Joe's yes and no new page design. |

## Addresses

- `/server-settings`, and `/server-settings/<section>`: `visitor-chats`, `assistant`, `email`, `reports`, `sign-in`, `hosts`, `secrets`, `server`.
- Old links go on working. `?set=visitor-chats` and `#visitor-key` lead to the section `visitor-chats`. `?set=` with the other four groups opens that key's form, as today.

## Contract (api-v1 v1.142)

No new route. A change to `/v1/server-settings/*`:

- `read` also answers `sections`: for each, `id` and `limits`, a list of `{name, kind, unit, value, source, saved_at, server_value, default, least, most, pending, reason}`. `source` is `console`, `host` or `default`. Money is in micro-USD. Each entry of `settings` gains `section`. What exists stays.
- `challenge` takes `{purpose: "save", section}` and then also answers that section, for D3.
- `save` takes `{credential, section, changes: [{name, value, was}]}`. `value` null removes the saved one. All changes are saved together or none. It answers as `read` does.
- Refusals: `validation` with the setting's name (a name of another section, a value out of range, D6), `conflict` (D7, or no passkey), `forbidden` (the check), `unavailable` (no secrets key on this server), `not_found` (not the owner).
- The group `visitor-chats` leaves `values` and `clear`: its amount is saved like the other limits. The console is the only client and comes with the same server, so an open older tab gets a refusal and needs a reload.
- Notices of a Save carry `changes` with the old and new values.

## How it is built

- One definition for each limit, in Product Kit's form: name, section, unit, default, smallest, largest. Reading the variable, showing, checking and saving all use it, so a new limit is written once.
- Saved limits go into `app.server_settings`, sealed and bound to their name like the values there now. The table and its grants stay as they are.
- Code that applies a limit asks for its value when it needs it.
- The limits leave the plain list of the page and keep their place in `Config`. A variable set to the same value as the default shows as the server's.
- The page's parts come from a Product Kit release. Nothing of them is written here.

## Acceptance

1. The main page shows every section with its state. Each setting the page shows before this change is in exactly one section (a test compares the lists).
2. The owner changes three assistant limits with one Save and one passkey prompt; the next message is held to them without a restart, or the page says that a restart is needed (D4).
3. For each of the sixteen limits, tests with values other than the default prove the order saved, variable, default, and that removing the saved value brings the next one back.
4. A value outside its range, for another section, or too small for one answer saves nothing, and the refusal names the setting. With several changes, none is saved.
5. An unreadable or out-of-range saved value doesn't stop the start and isn't treated as no limit.
6. Not the owner, an agent session, no fresh check, a check for another section or for a key: nothing changes, each tested.
7. A second tab with an old value is refused and shows the new one.
8. The direct link to a section with limits shows no key's state and no view-only row before the passkey.
9. One audit row and one notice for each Save, with old and new values, and no secret in either.
10. A server that saves nothing behaves exactly as before.
11. The old links work.
12. English, Simplified and Traditional Chinese; 390 px, light and dark.

## Order of work and rollback

Needs first: PR 436 (eight of the variables), PR 437 (the demo server's key on this page) and the Product Kit release. Then PR 1, the API, and PR 2, the console, in one release. Docs in the same PRs: `api/README.md`, `api/docs/design.md`, `console/docs/design.md`, `docs/contract-status.md`, the rule in `spec-server-keys-in-console.md`, and the changelog.

An older server ignores the saved limits it doesn't know: the variables or defaults count again, and the visitors' amount stays. A limit that was lowered on the page is then back at its old value, so a rollback has to check that.

## Not in it

Limits for a single person, organization or plan; the limits still fixed in code; opening the assistant to everyone; a history page.

## Rev 2: what the build changed

Product Kit's release came after rev 1, and the contract follows its shape, so that its page works with it as it is. What the owner can do, see and is asked for is as approved.

| Rev 1 | Built |
|---|---|
| A limit is `{name, kind, unit, value, source, …}`, money in micro-USD | The kit's `settings.View`: `key` (the variable's name in lower case), values as texts (`2.50`, `10m`), `source` `saved`, `server` or `default` |
| Changes are `{name, value, was}` | `{key, value, was}` |
| Refusals `validation` and `conflict` | The kit's `invalid_settings` with every field that is wrong, and `settings_changed` |
| A check for the section | A check for the section and exactly the changes sent, so `challenge` takes `changes` too. Without them it answers the section only |
| The limits "keep their place in `Config`" | They left it: `internal/limits` is their one place |
| D4: at once, or "in use after a restart" | At once, all of them. The assistant's amounts, messages and answers at the same time (five) waited for a restart until Product Kit's `server/v0.84.0` (`spec-where-settings-belong.md`, Q1) |
| D5: when the database can't be read, the last values go on counting | True while the server runs. At its start the database must answer, as before |
| D6: one answer must fit in both amounts for one person | It is the smallest value of both |

Joe accepted these differences on 2026-12-29.

## Rev 3: an email when a limit is raised

Joe, 2026-12-29, on the card "Send you an email when a limit is raised on Server settings?": "Yes, only for a raise". Defect Drainer `DEF-20261229-email-the-owner-when-a-save-raises-a-lim-sp2w`. No contract change.

- One email for each Save that raises at least one limit, to the owner, in the owner's language, with the old and new value of each raised limit and a link to its section. Limits lowered in the same Save are not in it; the bell shows all.
- Raised means a larger amount or count, as the page marks it, and 0 messages a day, which is no limit. Removing a saved value counts too when what applies then is larger. A longer time for copies no schedule made counts too, since deleted data then stays longer. The two waits between emails about problems never send one.
- It is one of the alarms that may go out past the share of the day's emails (`spec-signup-taken-address.md`). The Save stands whether or not the email could be sent.

## Rev 4: one main page with its sidebar again

Joe, 2026-12-29, after seeing v0.2.74: "This is wrong. We should keep previous design, where sidebar is in place, only have secondary detail page for lengthy section with repetitive or similar rows", and "Primary page should have useful info" at a glance. Then: "revert to previous design first", and "the subindex between sections in the sidebar is needed", "there should be subsection titles in between section titles in the sidebar". Defect Drainer `DEF-20261229-server-settings-one-page-with-the-sideba-lwjf`. Console only, no contract change.

- `/server-settings` is the page from before v0.2.74: the sidebar; the keys that can be saved; the features; and the tables by group. It asks for the passkey each time it opens, as before.
- The sidebar has the title of each section ("What you can save here", "Limits", "Set on the server") and under it every title in that section, such as Robot check or Database. Each jumps to its place, and the one in view is marked.
- New on the page is the section "Limits": a row for each part of the server that has limits, with what it is now ("US$5.00 a day · US$0.42 spent today") and Change. It takes the place of the row for the visitors' amount.
- Change opens `/server-settings/<section>` for `visitor-chats`, `assistant`, `email`, `reports` and `server`: only the limits of that part and what was spent. Links from the bell and from the email about a raised limit go there, still without a passkey to look and with one to save (D3).
- `sign-in`, `hosts` and `secrets` have no page any more; their address leads to the main page. `?set=visitor-chats` leads to the visitors' limits, `#visitor-key` to that key on the main page, and `?set=` with the other groups opens that key's form and returns to the main page.
- A further change of how the main page looks is not part of this.
