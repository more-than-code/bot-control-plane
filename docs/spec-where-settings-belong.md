# Spec: where a setting belongs, and when a change counts

Rev 1, 2026-12-29. **Approved by Joe on 2026-12-29** (card, "Approve as written"): the recommendations of Q1 to Q4. Defect Drainer `DEF-20261229-server-settings-one-rule-for-where-a-set-qsdl` (requirement, P3). Tier 3 because Server settings changes for the person who uses it. Console, and one kit release in the API. No new api-v1 version, route or migration; bot-agent is not touched.

Product Kit wrote the rule and Deploybot adopts it (Joe, 2026-12-29: "let Kit write the rule, you adopt it"). It is not repeated here: [Server settings, "Where a setting belongs"](https://github.com/more-than-code/product-kit#server-settings-a-page-for-each-section-and-which-value-wins).

## What the rule means in Deploybot

| Whose values | Where | A change counts |
|---|---|---|
| Of an app that Deploybot runs | Project settings: its variables and env sets | At the app's next deploy; for a program, at its next Start |
| Deploybot's own, changed while it runs | Server settings: the limits, who the assistant prepares changes for | At once. The visitors' amount a day: when the demo server asks next, about 3 minutes |
| Deploybot's own settings and credentials, needed at its start | The file on its host. Server settings shows them, read-only; of a secret only Set or Not set | When the server starts next |

**Why Deploybot's own values are not in its project's settings:** project settings are kept in Deploybot's own database, so it could not read them before it has started. Joe agreed on 2026-12-29 that they stay in the host's file.

Most of this is so today. Two things are not, and two could be clearer. Those are the four questions.

## Questions for Joe

| # | Question | Recommendation |
|---|---|---|
| Q1 | Do the five limits of the assistant that wait for a restart count at once? They are the amounts a day, a person a day and a person in 30 days, the messages a day, and the answers at the same time. | **Yes.** They wait only because the kit's guard reads its limits once. Product Kit changes that (`DEF-20261229-guardrail-guard-takes-its-limits-only-wh-q1j0`); Deploybot adopts the release. |
| Q2 | Do the keys saved on the page count at once? They are the robot check, the agent release webhook, the assistant and the report pictures. | **Not now.** They keep counting after a restart, and the page says so, which the rule allows. Reasons below. |
| Q3 | Do the long read-only tables move to a second page, "Set on the server"? | **Yes.** It is the case Joe named for a second page: a long section of similar rows. |
| Q4 | Does each row from the host's file say how to change it? | **Once, at the top of that page,** not on each row. The answer is the same for all 55, so on every row it would be noise. |

### Q2: why the keys stay as they are for now

- They change a few times a year, and each release restarts the server anyway.
- It is the largest piece of work here: four parts of the running server would have to be exchanged while they are in use. The kit's settings package does not save secrets, so all of it would be Deploybot's own code.
- The restart is a second step between a Save and its use. On a protected project it needs its own unlock.

What Joe gives up: a new key means Save, then a restart, and a key the server can't run with is noticed at that start. The three outside services are already asked at the Save, so a mistyped key is refused there. If Joe wants the keys at once, that becomes a spec of its own with a security review; it changes D5 of `docs/spec-server-keys-in-console.md`.

### Q3 and Q4: the two pages

- **Server settings** keeps its sidebar, its keys and its limits. Its last section, "Set on the server", keeps the features with On or Off. The tables become one row, "The server's file", with how many settings are set, and View.
- **Set on the server** (`/server-settings/file`) has the six tables as they are today, with a sidebar of their titles. Under its title: "Deploybot reads these from a file on the server when it starts. To change one, change the file and start the server again." A key that is saved in the console keeps its mark "saved here", and the sentence says that those are changed on Server settings.
- The passkey: as today, once when Server settings opens. Going from one page to the other asks nothing more. A direct link to the second page asks.
- Links to a table on the main page (such as `/server-settings#database`) lead to the second page.
- The sentence at the top of Server settings no longer says that most changes need a restart; each row that does says it.

## What stays as it is

Which value wins (limits: saved, variable, default; keys: the host's file first), which settings can be saved on the page, the passkey for each Save, the notices and emails, and what always stays on the host (`docs/spec-server-keys-in-console.md`).

## Acceptance

1. Each of the five limits holds the next question after a Save, without a restart; an answer that is running finishes, and today's spending and counts stay.
2. No limit on Server settings says "after a restart". The four keys still do.
3. The second page shows every row that the tables show today, and no value of a secret.
4. From Server settings to the second page and back there is one passkey prompt. A direct link asks for it before anything is shown.
5. Old links to a table reach it on the second page.
6. English, Simplified and Traditional Chinese; 390 px and wide; light and dark; keyboard and screen reader.

## Order and rollback

1. Console: the second page (Q3, Q4). It waits for nothing.
2. API: the kit release with Q1, and the words about a restart.

Each is one pull request into `dev`, with its docs: the rule's link and the table above in `AGENTS.md` and `api/README.md`, D4 in `docs/spec-settings-sections.md`, `console/docs/design.md` and the changelog. Rollback: the server release before it. Nothing is stored differently.
