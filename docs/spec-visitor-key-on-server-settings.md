# The visitors' chats' key on Server settings

Rev 2, 2026-12-29. **Approved by Joe on 2026-12-29 ("Approve, move it").** Tier 3 because a flow in the console changes. Console only: no contract change, no migration, no demo server code; in the API only the sentence of one refusal, which named Visitor questions. It replaces rev 1, which moved the key into the demo's env set.

Joe, 2026-12-29: "shall we keep it in a separate, dedicated entry like a visitor questions, or just keep it under account server settings? That's my question."

## What changes for Joe

Server settings already lists the server's keys and the visitors' chats' daily limit. The key of the demo server joins them, right above that limit, as **Visitors' chats: key for the demo server**:

- a badge, On or Off, and since when;
- **Make a key**, or, with a key, **New key** and **Remove key**, each with the passkey and the questions asked today;
- a new key shown once, with the line that says where to save it.

Visitor questions keeps the chats and the weekly summaries. Its first card says only whether chats are kept, since when, how many, and has a button to Server settings.

The key works as it does today: the same routes, check and passkey. The key made on 2026-12-29 stays valid and nothing has to be saved again.

## Changes in the console

| Where | Change |
|---|---|
| `server-settings` | A section with the key, moved out of `visitor-questions/+page.svelte` into its own component. It reads `GET /v1/visitor-chats/key` with the page. When that read fails, the section says so and the rest of the page works. Whether there is a key comes with the page's own list. |
| `SavedKeys.svelte`, `KeysForm.svelte` | Where the daily limit needs a key, the button leads to the key's section on the same page and no longer to Visitor questions. |
| `visitor-questions` | The buttons and the key go; the button to Server settings comes. |
| Texts | The ones that name Visitor questions as the place of the key, in English, Simplified and Traditional Chinese. |
| Docs | `console/docs/design.md`, `demo/README.md`, `api/README.md`, D8 of `docs/spec-visitor-questions.md`, D3 of `docs/spec-visitor-chat-limit-page.md`, a changelog line. |

## Acceptance

1. Make, replace and remove work on Server settings, each with its own passkey prompt; closing the prompt changes nothing.
2. Visitor questions has no button that changes the key, and its link opens the key's section.
3. After making a key, the daily limit's row no longer asks for one, without a reload.
4. A new key is shown once and is gone after leaving the page.
5. The key in use before the release goes on working.
6. No text in any of the three languages sends the owner to Visitor questions for the key.
7. Usable at 390 px, in light and dark.

## Rollback

The older console shows the buttons on Visitor questions again. No data changes.
