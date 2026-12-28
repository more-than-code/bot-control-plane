# Approval pages open compact

Rev 2, 2026-12-28. **Approved by Joe on 2026-12-28** (decision card "Approve the compact approval pages as shown in the pictures?": "Approve as shown"); rev 2 adds the measurements of the built pages. Defect Drainer `DEF-20261228-approval-pages-are-too-long-on-a-phone-o-fe2j` (requirement). Tier 3: a user-visible flow on every approval page. Console only: no api-v1 change, no migration, no agent change, no MCP change. The view itself is Product Kit's (`web/v0.82.0`, "Compact by default"); this spec says how Deploybot's pages use it.

![The pages today and compact, on a phone](images/approval-compact.png)

The pictures come from the try-out Joe saw, with made-up data.

## Problem

On a phone of 390 by 844 the Decline button of a one-permission request ends 1929 px down, more than two screens. Measured the same way: unlock 1850, copy 1948, a new database 2128, two new hosts 2184, a setup with four changes 2568. Product Kit's project reports that Joe finds the screens too long.

## What changes

A decision that waits opens compact. "Show everything", a row on the page above the form, brings back today's page. The choice stays on that device for all approval pages until "Show less". Once a request is answered, its page looks as it does today.

Where the buttons end on the built pages, in px, with the same made-up requests:

| Page | Today | Compact | | Page | Today | Compact |
|---|---|---|---|---|---|---|
| One permission | 1929 | 841 | | GitHub login | 1734 | 1005 |
| Four changes | 2568 | 1506 | | Secret value | 1538 | 1145 |
| Unlock | 1850 | 1001 | | File | 1740 | 1307 |
| Remove one host | 1451 | 1046 | | One host by code | 1630 | 1306 |
| Copy two values | 1948 | 1151 | | Two hosts | 2184 | 1496 |
| New backups | 2128 | 1280 | | Device sign-in | 1178 | 913 |
| Backups, schedule off | 2064 | 1391 | | App consent | 1450 | 1077 |
| Restore | 1848 | 1556 | | Move / rehearsal | 1834 / 1726 | 1502 / 1394 |

| Always shown | Behind "Show everything" |
|---|---|
| The level, who it is for, what it touches | The story strip and the agent's own words |
| Every row where something happens, with its sentence | The sentences of rows where nothing happens |
| How long it lasts; the sentence too when the level is High | How to undo it, at Medium and Low |
| Lists with boxes, codes to compare, warnings, problems, fields, the passkey line | When the link ends, and settings the rows already say |

## The rule, and what it moves

The compact view never hides what a person needs before approving. Compared page by page, these facts stand today only in a part the compact view leaves out, so their sentences move into a row that always shows:

| Page | Fact that would be hidden | Where it goes |
|---|---|---|
| Setup | What Deploy access lets people and their agents do | The "Changes in Deploybot" row |
| Setup | The host does not allow the project yet; a fact that could not be read; a project made in the last day | Those lines of "After that" stay in view, the others do not |
| Remove hosts | Containers on a machine that still runs keep running | The "Changes" row |
| Device, app consent | The app can deploy, restart and stop | The "Changes" row (on the consent page the version bump alone would hide it) |
| Unlock | The app can also restart services | The "Changes" row |
| GitHub login | The project's deploys use it to pull private images | The "Changes" row |
| Copy values | The project's services can use them from their next deploy | The "Changes" row |
| Database backups | Encrypted copies leave the host for the backup storage | The "Changes" row |
| Database backups | The schedule is off, so no backup runs by itself | The "Changes" row |
| New hosts | A project can deploy there only when the host allows it | The "Changes" row |

These stay in view although the kit would allow leaving them out:

- Backups: every setting that changes, with its old value, and every setting the rows do not say (URL key, schemas, network, how long copies are kept).
- Restore: the backup, a different source, what is replaced, and the schemas that are removed. Move: both databases and the schemas.
- Setup: the list of changes with its boxes, and every address that goes live with the edge.
- Unlock: the code, and that the app chose its name itself. When the person may only decline, the app's details too.
- Several hosts: which app asked.
- One host by code: name, system, address and code. The rows move above the fields, as on the page for several hosts.

## Build

1. `@more-than-code/product-kit-web` v0.82.0 in `console/` and `demo/web/`, with the three Traditional Chinese kit texts.
2. `ApprovalView` around the parts of each waiting page: setup, unlock, copy, database, restore, move, remove, connect, fill, fill-file, enroll (both) and device. The consent page gets it from the kit's card. The form stays right after it.
3. The moved sentences in English, Simplified and Traditional Chinese.
4. The fill page gets only the wrapper; its fields come from PR 367 and PR 365 (DD eny8). For a value that is not a secret, the compact view keeps that it is saved as readable text, that it will not be hidden and who can read it.

## Acceptance

- On a 390 by 844 screen a request for one permission shows both buttons without scrolling.
- For every page a test renders the compact view and finds each fact in the tables above.
- "Show everything" shows all that today's page shows. A second page then opens in full; "Show less" undoes that.
- Ticks and typed text stay when the view is switched.
- Answered, expired and missing requests look as today.
- English and both Chinese scripts, no sideways scroll.

Not tested before release: a real iPhone and a screen reader. The kit has not been tried on them either.

## Alternatives and rollback

- Only the version bump: changes the consent page alone and leaves the long pages long.
- Full pages with buttons that stay at the bottom of the screen: the buttons are near, but the person still has to read the whole page to find what matters.
- Rollback: revert the pull request. Nothing is stored on the server; the device's choice is one `localStorage` key.
