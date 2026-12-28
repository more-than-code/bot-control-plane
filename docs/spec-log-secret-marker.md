# A saved secret in a log line shows nothing of itself (api-v1 v1.125)

Defect Drainer `DEF-20261223-logs-an-agent-reads-can-show-the-first-f-dlh9`. Tier 3 by the letter (contract text), small in effect. No migration, no agent-protocol change, no bot-agent PR.

Direction: Joe approved `docs/spec-deploy-agent.md` on 2026-12-28, which has this fixed before the console's assistant reads logs. How it is fixed was settled the same day by the Project's coordinator, under Joe's standing rule that threads settle low-stakes choices themselves; it is not Joe's own word, and Joe is told.

## Problem

When a program prints a saved secret of 16 or more characters, the masked line still shows the first four (`preview(v)`, api-v1 v1.13 item 9). People in the console and AI agents over MCP both see them.

## Contract

| | Before | After |
|---|---|---|
| Env-set secret, or a value that references one, in log lines, stored log tails, status text, error strings and program results | `preview(v)`: `abcd…`, or `••••` for a short or generated value | `[REDACTED]`, as registry logins and secret files already show |
| The preview an agent put in its place before sending (agent-protocol v1.7) | passed on | a preview of four characters becomes `[REDACTED]`; `••••` says nothing about the value and stays |
| `preview` of a key on the env set page and its routes | `preview(v)` | unchanged |

Amends api-v1 v1.13 item 9, v1.22 item 6 and the redaction sentence of v1.27 item 2. A consumer that reads log lines as text is not affected; nothing parses the marker.

## How

The API knows the values, so it also knows what an agent's preview of each looks like and replaces that too. This works on every host at once, whatever its agent's version.

## Limits

- Values under 6 bytes are still not matched: masking them would blank ordinary words. The keyword rule (`password=...`) covers the usual case.
- A value printed in another encoding than base64 or JSON is not matched, as before.
- A stored log tail that already holds the preview of a value that no running copy uses any more keeps it: the API no longer has that value.

## Choices

Hiding it only from AI agents was the other choice: two rules for one line, threaded through every place that stores or replays a result, for four characters nobody needs.

## Rollback

Roll the API image back. Lines stored meanwhile hold `[REDACTED]`.
