# Every email in Deploybot's look

Rev 1, 2026-12-27. **Design approved by Joe on 2026-12-27** (decision card "Use this new design for all Deploybot emails?", after seeing the pictures: "Yes, use this design"). He is asked again before it goes live. Defect Drainer `DEF-20261227-emails-have-no-branding-bare-text-and-on-8eg5` (requirement). Tier 3: a text people see. No api-v1 or agent-protocol change, no migration, no MCP change.

Asked by Joe, 2026-12-27: "I wonder the email, like the branding is adopted from Product Kit, since I think it's all plain text links. Without any branding or decoration."

## Design

Product Kit's `server/mail` has a shared layout since server/v0.70.0 (`mail.NewLayout`, `Layout.Message`). `api/internal/brandmail` gives it Deploybot's brand and is the one place that does. The kit is frozen here.

| Part | What Deploybot gives |
|---|---|
| Logo | `/brand/icon-192.png` of the server's own console. Over plain http (development) no picture, only the name, because the layout takes https pictures only. |
| Colours | The console's tokens as fixed values, light and dark. |
| Footer | The address it was sent to, `https://deploybot.dev`, `support@deploybot.dev`. |

| Email | In the layout |
|---|---|
| Confirm, reset, add an address, taken address; sign-in method notices; protected project and passkey notices | Subject as heading, the text (and its tip as a second paragraph), one button, "if this was not you" in the quiet box |
| Host problems | One box per problem: red for offline, amber for memory and disk, with its link; then why the person gets it and the link to turn these emails off |

The words, the languages, who gets an email, when, and the daily limits stay as they are. Two things change in the host problem email: a single problem does not repeat the subject as its title, and a text that only repeats its title is left out.

## Consequences

- In the plain-text part a link stands on its own line under its label, and a footer follows.
- The layout refuses an email without a valid address or text. It is then logged and not sent, like a failed send.
- An email with 50 problems, the most one holds, stays under 100,000 bytes, so Gmail does not cut it.
- A mail app fetches the logo from the console. It is the same file for everyone, with nothing in the address that names the reader.

## Acceptance

1. Every email the server sends has the logo, the colours and the footer, in its one language, with an HTML and a plain-text part.
2. Each looks right in Chromium at 375 and 680 pixels, light and dark, with no sideways scroll.
3. Before release: one email of each kind looked at in real mail apps, light and dark, with the logo loading. Then Joe is asked before it goes live.

Rollback: the previous server version; nothing is stored.
