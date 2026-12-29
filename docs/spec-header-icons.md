# Header with icons only, one way to the assistant, and a short Help page

Rev 1, 2026-12-29. **Approved by Joe on 2026-12-29** (decision card in the project thread: "Approve, robot face in a bubble", so D1 = a). Step 1 merged with #385; step 3 is built on web/v0.84.0. Defect Drainer: `DEF-20261229-console-header-one-row-of-icons-and-assi-rfsg` (here), `DEF-20261229-shared-frame-icon-only-header-with-an-as-c24x` and `DEF-20261229-account-menu-an-option-to-show-only-the-6unw` (Product Kit). Tier 3: a user-visible flow. Console only: no api-v1 change, no migration, no MCP change, no bot-agent change.

## What Joe asked for (2026-12-29)

- The header's right side in one line, "just use icons instead of that label".
- "change that help icon to deploybot icon variant meaning the assistant".
- The button "Ask the assistant" on Help and feedback repeats the header's: "just keep one".
- Help and feedback keeps an entry to My chats "but don't list it", so that the report form is in the first view.
- The design rule and the frame go into Product Kit.

## Problem

From 1024 px the header shows a bubble with the word "Help", a bell, and a picture with a name (the name from 640 px). The bubble is also drawn larger than the bell: it has no size of its own above 640 px, and its class `max-sm:size-5` switches the button's default icon size off. "Help" names the wrong thing, since the button opens the assistant, which can also prepare a deploy. On Help and feedback the assistant's button and the growing list of chats push the report form down.

## What the person sees after this

Pictures, made with the real console and made-up data: `docs/images/header-icons.png` (header) and `docs/images/header-help-pages.png` (pages).

1. **Header:** assistant, bell, account picture. No words, one button size (32 px, 44 px on a phone) and one line icon size (16 px, 20 px on a phone), at every width, light and dark.
2. **Names:** each icon has a tooltip and a spoken name. The assistant is "Assistant" (助手, 助理), also as the title of its panel. The account's stays "Account: Ann", and its menu still opens with the name and email.
3. **One way in:** the header's icon. "Ask the assistant" and its sentence leave Help and feedback. "Get help" on First steps stays: it opens the assistant on the step the person is stuck on.
4. **Help and feedback:** title, a My chats button beside it, the report form, My reports.
5. **My chats:** a page of its own, `/account/chats`, with today's list (Open, Delete, the note about 30 days). Open shows the chat in the assistant.
6. **The assistant's panel:** its link "Your earlier chats, and the report form" becomes two, "My chats" and "Send a report".
7. **No assistant for this person:** no icon, no My chats button, and `/account/chats` goes to Help and feedback.

## Decision for Joe

**D1. The icon.** All three are in the picture.

- **a (recommended): the robot's face in a speech bubble.** The robot's head and two eyes with a bubble's tail, drawn as a line icon like the bell. It says "Deploybot" and "talk to it", stays clear at 16 px, and takes the text colour in light and dark.
- **b: the whole robot as a line drawing.** Closer to the logo, but the plug and arm crowd at 16 px.
- **c: the logo itself.** On a phone the same blue tile then stands twice in one row, and the one on the left goes to Projects.

The master logo does not change (`console/docs/brand.md`; it gets a line for this variant).

**Decided (Joe, 2026-12-29): a.**

## Who owns what

| Product Kit | Deploybot |
|---|---|
| The rule: icons only on the header's right side, order assistant, bell, account; one size; a tooltip and a spoken name on each | The robot icon |
| The assistant's header button, given an icon and a name; hidden without an assistant | Whether this person has an assistant |
| `AccountMenu` with the picture alone at every width (6unw) | The menu's links |
| The place for the two links in the chat panel | Their words and addresses |
| The layout of Help and feedback: title, entry to My chats, form, reports | The words, sending and reading reports |
| The layout of My chats: list, Open, Delete with its question, empty, loading and failed states | Reading, opening and deleting chats |

What the kit should settle: on a phone, whether the My chats button can sit beside the title instead of on a row of its own; and tooltips, which a touch screen does not show, so the spoken name has to carry the meaning there.

## Steps

1. **Deploybot, after Joe's yes, no kit release needed:** the robot icon, "Assistant" instead of "Help", no word beside it and the bell's size; the texts that say "the assistant in Help" (Server settings, two emails to the owner, one API message) say "the assistant"; "Ask the assistant" and its sentence removed; the list of chats moved below the report form and My reports until step 3, so the form is in the first view at once.
2. **Product Kit:** builds its column of the table and releases it.
3. **Deploybot adopts that release:** the account picture alone, My chats on its own page, the two links in the panel. Nothing of the kit's column is built here before.

Between steps 1 and 3 the account's name still shows beside its picture on wide screens.

Another pull request, #384 (the account's own name in the organization menu), changes the header's left side. Whichever merges second merges `dev` in.

As built (step 3): the kit words the delete question, so it no longer says that a report sent from the chat stays. `/account/chats` joins the pages a report can name (`api/internal/api/report_redact.go`), so "console only" has that one line of exception.

## Acceptance

- At 390, 768, 1024 and 1280 px, light and dark, in three languages: no text on the header's right side (step 3; after step 1, none beside the assistant), equal buttons, no sideways scroll.
- A screen reader hears "Assistant", the bell's count and "Account: Ann"; the keyboard reaches all three in that order.
- On Help and feedback at 390 x 844 the form's title field is in the first view, with 0 chats and with 50.
- There is no second button for the assistant on Help and feedback.
- Without an assistant nothing leads to My chats.
- Deleting the open chat closes it, as today.

## Tests

`console/tests/assistant.test.ts` and `help-page.test.ts`: the button's name and lack of a word, no "Ask the assistant", the order form, reports, chats (step 1), the page and its redirect (step 3). The i18n tests cover the three languages. The gates the path map selects.

## Docs in the same pull requests

`console/docs/design.md`, `console/docs/brand.md`, `console/docs/i18n-terms.md` ("the support agent in Help"), `docs/spec-support-agent.md` (D12, D17), `CHANGELOG.md`.

## Rolling back

The console is part of the server binary; the version before shows the old header. No data changes.
