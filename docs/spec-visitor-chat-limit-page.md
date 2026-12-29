# The visitors' chats' daily limit on the Server settings page (api-v1 v1.138)

Rev 1, 2026-12-29. **Approved by Joe on 2026-12-29** (decision card "Approve showing and changing the visitors' chat limit on Server settings?", answer "Approve the design"). Defect Drainer `DEF-20261229-server-settings-show-and-change-the-visi-1q3q`. Tier 3: a new route and a change to a console page. bot-control-plane only: the API, the console and the demo server. No migration, no bot-agent change, no MCP tool.

Joe, 2026-12-29, about the limit of US$5 a day: "where I can see the application setting for this cap is from environment variable, is from the server setting page." Joe also approved the rule that a spending cap belongs on the product's settings page when it has one.

## What Joe gets

A row on Server settings, "Visitors' chats: daily limit":

- The amount, such as **US$5.00 a day**, and where it comes from: saved here, or the demo server's own setting.
- **Spent today: US$0.42**, when it was read, and when the next day starts, in local time.
- **Change**: a box for an amount in US dollars. It says what the amount means for a month if every day used all of it, and that the key's own monthly limit in the Claude Console still applies. Save asks for the passkey. It works within about 3 minutes, without a restart.
- **Use the demo server's setting**: removes the saved amount, also with the passkey.

`/server-settings?set=visitor-chats` opens the form directly, for a link in a message. It works on a phone.

One amount covers both chats, the one of deploybot.dev and the demo's, as today.

## Why it needs more than a box

The chats run in the demo server, a program of its own. The page belongs to the API, which cannot reach into the demo server. The demo server already asks the API every 3 minutes whether chats are kept, with a key that can do little else. The same visit now carries the limit one way and the spending the other way.

## Decisions

| # | Question | Proposal |
|---|---|---|
| D1 | Where the amount is saved | With the other settings saved in the console, sealed, in the table that exists. The page shows this one, since it is not a secret. |
| D2 | Which amount counts | The one saved on the page. Without one, `DEMO_CHAT_DAY_USD` of the demo server. This is the other way round than for keys, where the host's file wins, because this variable belongs to another server. |
| D3 | The connection | The key for the demo server, on the same page since `docs/spec-visitor-key-on-server-settings.md` (before: on Visitor questions). Without it the page says that the demo server is not connected and leads to the key. So changing the limit here works only while keeping visitors' chats is on. A second key only for this is not worth its steps. |
| D4 | When it takes effect | At the demo server's next question to the API, at most about 3 minutes later. The page says "Saved. In use within 3 minutes", then shows the amount the demo server reports as in use. |
| D5 | The API can't be reached | The demo server keeps the last amount it got. After a restart it uses its own variable until the API answers. |
| D6 | Smallest and largest | 0 stops the answers, and the form says so before Save. Otherwise at least the price of one answer, which the demo server reports. No largest amount of ours: the monthly limit at Anthropic is the last guard. |
| D7 | Who | The server's owner, with a fresh passkey for each change. Agents are refused, as on the whole page. Each change leaves an audit row and a bell notice with the old and the new amount. |
| D8 | An exception to an older rule | `spec-server-keys-in-console.md` says that a setting which weakens a guard stays on the host. Raising this amount does that. It is accepted here because a wrong value can only cost money up to the monthly limit at Anthropic, and D7 protects it. |
| D9 | Today's spending | What the demo server counted since its start or since the day began (00:00 UTC). A restart starts it at 0, and the page says so. Not stored in the database: it is a view, and the bill is in the Claude Console. |

## Contract (api-v1 v1.138)

- `POST /v1/visitor-chats/spending`, the demo server's key only. In: `{amount, spent, least}` in micro-USD, whole numbers from 0, and `resets_at`. Out: `{amount}`, the saved amount, or null. `404` without the current key, as the key's other routes. Rate limited, a small body, unknown fields refused. The API keeps the last report in memory.
- Group `visitor-chats` in `challenge`, `save` and `clear` of `/v1/server-settings`. `validation`: not an amount in US dollars, or below the smallest.
- The answer of `/v1/server-settings/read`, `save` and `clear` gains `visitor_chats`: `{key, connected, saved, in_use, spent, least, resets_at, reported_at}`, and so does `challenge` for this group, since the form is opened by a link too. Older consoles ignore it.
- Notices about this group carry `amount_from` and `amount_to`, in micro-USD.

## Acceptance

1. The owner saves US$2.50 with one passkey prompt. The demo server uses it at its next question, without a restart, and both chats stop together when it is spent.
2. Raising the amount after the limit was reached brings both chats back. A chat page that is already open needs a reload.
3. Clear returns to the demo server's variable.
4. Without the key, with a removed key, or with the API down, the chats go on with the last amount or the variable, and the page says what is true.
5. A person who is not the owner, an agent session, and a save without a fresh passkey change nothing, each tested.
6. A report with a wrong number, an unknown field or another key is refused, and the page shows no text that came from the demo server.
7. English, Simplified and Traditional Chinese; usable at 390 px.

## As built

- The setting's name in the store is `VISITOR_CHATS_DAY_USD`. It is read when it is needed and is no setting of the API's environment.
- The demo server counts as connected for 10 minutes after its last report. After a change it reports once more at once, so the page shows what is in use.
- Clear keeps its usual name on the page; its question says that the demo server's own setting counts again.

## Not in it

The daily limits of the signed-in console assistant. They are in the code today and fall under the same rule; that is a separate item.

## Rollback

The older API does not know the route: the demo server gets 404 and uses its variable. The saved row stays unused.
