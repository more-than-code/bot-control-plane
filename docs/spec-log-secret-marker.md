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

## A private key in an env value (DD 6g2c)

An env value holds no line break (`invalid env value`). A private key is saved in one anyway: on one line with `\n` written out, or inside JSON, such as a cloud service account's key file. A program that reads it prints it line by line, and no line is the whole value, so every line was shown.

The API now matches the parts of an env secret by the rule for secret files (agent-protocol v1.5): each line of 16 to 4096 bytes, where a written-out `\n` ends a line too, and each string of 16 to 4096 bytes in a JSON value, with its lines. It also matches a value printed as JSON by a program that leaves `&`, `<` and `>` as they are. Every host has this at once, whatever its agent's version.

The parts are bounded: each has one form, itself, and the env secrets of one entry may have 2,048 parts, about 40 private keys. Above that the whole text reads `[REDACTED]`.

A string in a JSON secret that is no secret itself, such as an address, is hidden from the logs too.

## Many secrets (api-v1 v1.137, DD 924n)

All forms are looked for in one pass over the text (`hideForms`), so the time of a read hardly depends on how many there are. Secrets that overlap in a line become one `[REDACTED]`.

One set of forms is made of at most 8,192 different values and 4 MiB of them, where each line of a secret file counts as a value. Above either, the whole text reads `[REDACTED]`, as for the parts of env secrets. Sixteen private key files have about 500 lines, and a deploy task holds less than 1 MiB. The same holds for what an agent reads of a database (api-v1 v1.129), where the values are the whole project's, and for the commands and outputs of a host session (v1.135) when one project of the organization is above them.

## Limits

- A line of a key, or a string in a JSON value, under 16 bytes stays, such as a key's short last line.
- Not matched: one line of a key in base64, a value inside a longer base64 string (a Basic auth header; the keyword rule covers `Authorization:`), in hex or in URL encoding, the decoded text of a value saved in base64, and a value that the log driver or a line's cap splits over two lines.
- Values under 6 bytes are still not matched: masking them would blank ordinary words. The keyword rule (`password=...`) covers the usual case.
- A stored log tail that already holds the preview of a value that no running copy uses any more keeps it: the API no longer has that value.

## Choices

Hiding it only from AI agents was the other choice: two rules for one line, threaded through every place that stores or replays a result, for four characters nobody needs.

## Rollback

Roll the API image back. Lines stored meanwhile hold `[REDACTED]`.
