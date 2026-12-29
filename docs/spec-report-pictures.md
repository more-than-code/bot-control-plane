# Pictures in Help and feedback (api-v1 v1.119, no migration)

Rev 1, 2026-12-27. **Approved by Joe on 2026-12-27** (decision card "Add pictures to the feedback form, and should Deploybot keep a copy?", answer "Add them, keep no copy"). Defect Drainer `DEF-20261227-help-and-feedback-add-pictures-to-a-repo-s7bq` (requirement, P2). Joe, 2026-12-27: "It seems the report or the feedback has no way to add images." Changes D3 of `spec-support-agent.md`, which left pictures out. Tier 3: the request format of two routes and what we tell users about their data. bot-control-plane, plus a sentence in deploybot-site's Privacy Policy. No bot-agent change.

## What a person can do

- On `/account/help`: add up to 4 pictures to a report before sending it, and to a note added to a sent report. PNG, JPEG or WebP, at most 5 MB each. A picture shows small in the form and can be removed.
- The line above Send says that we cannot hide a password or key that shows in a picture, so check it first.
- My reports keeps showing the text only.

The form, the picture row and its buttons are Product Kit's (`ReportCard`, `ReportAdditionCard` with `pictures`). Nothing is drawn here.

## Decisions

| # | Question | Choice |
|---|---|---|
| P1 | Does Deploybot keep a copy? | **No.** The pictures stay in the browser until Send, go to the API in the same request as the text, and from there to Defect Drainer. No table, no file, no log holds one. The other way (a table that holds them, so that My reports can show them) puts users' screenshots in a second place and in our backups. A change is proposed in `spec-report-picture-copies.md`. |
| P2 | What is removed from a picture | Product Kit removes place, time, device and the file's name. It does not change what the picture shows, and the redaction of texts cannot read it. That is why the form says so. |
| P3 | Limits | 4 pictures, 5 MB each, 20 MB together, for a report and for a note alike. The daily limits of reports and notes stay as they are. |
| P4 | Agents over MCP | No pictures. `send_report` stays text only. |
| P5 | Delete | Deleting a report removes its pictures in Defect Drainer, as it does the text. |

## API (api-v1 v1.119)

| Route | Today | With this |
|---|---|---|
| `POST /v1/reports` | JSON body | The same JSON body still works, unchanged. Also `multipart/form-data`: first a part `report` with that same JSON, then 0 to 4 parts `picture`. |
| `POST /v1/reports/{id}/additions` | JSON body, `note` needed | As above, with a first part `addition`. The note may be empty when there is a picture. |

- New refusal: `400 invalid_pictures` (too many, too large, or not a PNG, JPEG or WebP; the type is read from the bytes). A part with another name or in another order: `400 invalid_body`.
- A delegated (MCP) session that sends `multipart/form-data` gets `400 invalid_body`.
- Answers, other refusals and all other routes do not change. An older console or app keeps working.

## Load and abuse

- Reading: the size limit holds while reading, not after it. A person has one report on its way at a time, and that place is taken before a multipart body is read. At most 1 multipart body is read or sent at once on the whole server; a second is refused with `409 conflict` and the form offers to try again. So a slow or large upload cannot fill the server's memory or hold back text reports.
- A person can send 30 multipart requests a day, refused ones included; past that the answer is `429 rate_limited` before the body is read. Without it, a person over the daily limit could keep the place busy, because that limit is checked after the read.
- Measured on 2026-12-27: one upload of 20 MB, read, cleaned and sent to a stand-in, takes 75 MB at the peak, the same for the sixth in a row as for the first, because the memory of the last one is freed before the next is read. The API's container on us1 has 160 MB and uses about 25 MB. Two at once took up to 170 MB, which is why there is one place and not two.
- The read time of a multipart body is at most 2 minutes, because a phone may be slow; the server's 30 seconds stay for every other request.
- The push to Defect Drainer gets 30 seconds in place of 10.
- Pictures are never decoded, resized or served by Deploybot, and no log or audit row holds more than their number.

## Privacy Policy (deploybot-site)

Merged when this goes live: a report can hold pictures you choose; we pass them to our issue tracker without the place, time, device and file name, but with everything they show; Deploybot keeps no copy; deleting the report removes them there.

## Acceptance

1. A report with 4 pictures arrives in Defect Drainer with 4 pictures and without their metadata; a note with one picture and no text arrives too.
2. A fifth picture, one over 5 MB, a GIF, and a text file named `a.png` are refused with `invalid_pictures`, and nothing is sent.
3. The JSON request of today gives the same answer as before, from the console, the phone app's client and MCP.
4. A second multipart request at the same moment is refused at once, while a text report still goes through.
5. After sending, no table and no log holds a picture or its name.
6. A person's 31st multipart request in a day is refused with `rate_limited` before its body is read, also when the 30 before it were refused; another person's still goes through.
7. The form passes the kit guard and the phone check at 390 px in the three languages, and its warning is above Send.

## Tests

Routes against the kit's stand-in for Defect Drainer: each acceptance line, a body cut off half way, parts in the wrong order. The memory of full uploads is measured and written in the pull request. Console: the form with pictures, the refusals, the three languages.

## Rollback

Deploy the server before it. No data changes; the console of the older server sends text only.
