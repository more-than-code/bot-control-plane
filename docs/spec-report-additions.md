# Added text in My reports (api-v1 v1.134, no migration)

Rev 1, 2026-12-29. **Approved by Joe on 2026-12-29** (decision card "Let My reports show the text you add later, each with its date?", answer "Show it"). Defect Drainer `DEF-20261229-my-reports-doesn-t-show-text-added-later-25sn` (P2). Joe, 2026-12-29: "a bug as I click add more to put some text, but after I refresh this page, I didn't find it. It's the edit text." And: "let product kit have those fixes first." Product Kit did, in web/v0.87.0. Tier 3, because the answer of one route changes. bot-control-plane only.

## The problem

Add more on a sent report sends the note, and the API keeps it, redacted, in `app.report_additions`. `GET /v1/reports` does not return it, so My reports shows only the first text and the note looks lost.

## What a person gets

An open report in My reports shows, under its text, what was added later: each note with its date, oldest first, also right after sending. Notes sent before this release show too. An addition of pictures alone says "pictures only" beside its date. Deleting a report still erases its notes.

## API (api-v1 v1.134)

`GET /v1/reports`, each item:

| | Fields |
|---|---|
| Today | `id`, `kind`, `title`, `details`, `created_at` |
| With this | the same, and `additions`: a list of `{"note", "created_at"}`, oldest first, `[]` when there are none. `note` is `""` when only pictures were sent |

- Nothing else changes: no other route, no request, no refusal. The route stays refused to delegated (MCP) sessions, and each person reads only their own.
- An older console ignores the field. A newer console on an older API reads a missing field as none.
- At most 5 notes of 4,000 characters a report and 20 reports a page, so the answer grows by at most about 400,000 characters.
- No migration: `deploybot_api` can read the table since migration 0071. The notes of a page are read with one more query, by the table's primary key.

## Console

The kit's `ReportList` gets its words for additions, in the three languages. After an addition is sent, the list reloads.

## Not in this

- How many pictures went with an addition: it is not stored, and would need a migration. Showing the pictures themselves is `spec-report-picture-copies.md`.
- My reports on its own page is a pull request of its own, below.

## Alternatives

Returning the notes only from a route of their own, when a report is opened: one more route and a wait on every open, to save an answer that is small in practice.

## Rollout and back

The API and the console ship in one binary. Going back to the version before hides the notes again; nothing stored changes.

## Accepted when

1. A note sent with Add more shows under its report, with its date, without a refresh and after one.
2. Two notes show oldest first, and never under another report or for another person.
3. An addition of pictures alone says so.
4. After Delete, the report and its notes are gone from the answer.
5. The database and the in-memory store answer the same, and the query works as the role `deploybot_api`.

## The page (Defect Drainer w95w, console only)

Joe, 2026-12-29: "also put my report entry, like my chat entry. Don't put it in the bottom since it's hard to reach." Built on Product Kit web/v0.89.0, whose `HelpPage` shows both buttons beside the title and no list.

- Help and feedback: the title with My reports and My chats beside it, then the form.
- `/account/reports`: breadcrumbs, the list with Add more and Delete, the added text. Where the server takes no reports it goes to Help and feedback, which says where to write.
- A closed report that takes no more: "Send as a new report" sends right there, with the old report's kind and title, and the note as its text. With pictures alone, the old title is the text too.
- The page's address joins the pages a report can name (`api/internal/api/report_redact.go`).
