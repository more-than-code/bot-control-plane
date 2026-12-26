# A Server settings page for the person who runs the server (api-v1 v1.102)

Rev 3, 2026-12-26 (rev 2 added the passkey check and the comparison with a phone app; rev 3 makes the check fresh every time, with no grace time, and hides each value until it is shown, on Joe's comment). **Waiting for Joe's approval; no code before it.** Defect Drainer `DEF-20261226-console-owner-only-page-showing-which-se-lbnc` (requirement, P3). Tier 3: two new routes and a new console page. bot-control-plane only; no migration, no agent-protocol change, no MCP tool and no bot-agent PR.

Direction from Joe, 2026-12-26 (project chat, by voice): "So we have no way to review these node secrets from the web console", then "Yes" to an owner-only page that shows which settings are in place and never their values, with everyone else locked out. Later the same day: "it's passkey and it's not in console. So no one can see it … because they don't have my phone access." And on rev 2: "no grace time for this one … whenever I review a field, in that console page, should be asked for the passkey. Not like the current console page for the settings."

## Problem

The API reads its own settings (the database address, the secrets key, the sign-in apps, the Resend key and about forty more) from environment values when it starts. On a Deploybot host they come only from a root-owned file (bot-agent `docs/spec-host-env-run-pin.md`). Nothing in the console shows them, so checking that a key is in place, or why email sign-in is off, needs a shell on the host.

## What the owner gets

A page `/server-settings`, "Server settings", reached from the account menu, below "Users". It lists every setting the running API read at its start, in groups:

| Group | Settings |
|---|---|
| Server | listen address, public origin, console origin, console served by the API, trusted proxy, device sign-in address, problems on or off, the host that serves this Deploybot |
| Database | the API's database address, the migration database address |
| Sign-in | Google client ID, secret, issuer and redirect addresses; the account salt (email sign-in); GitHub sign-in client ID and secret |
| Mail | Resend key, sender, reply-to, hourly limit |
| Secrets and logins | the secrets key; Connect GitHub client ID and secret, token refresh on or off; private registries allowed |
| Agents and hosts | MCP client secret and address; the agents' address, latest agent version, release check, release webhook secret; enrol by approval and its time limit; edge certificate issuer |

Opening the page asks for the owner's passkey, every time. Each row then shows the setting's variable name (the name the owner types in the file, such as `BOT_API_RESEND_API_KEY`) and only whether it is in place:

- **A secret** shows **Set** or **Not set**, and for a set one whether it came as a value or from a file. Never the value, its length, a part of it, a hash of it, or the file's path. It has no Show button (D12).
- **A setting that is not a secret** shows **Set**, **Not set** or **Default**, with a **Show** button. Show asks for the passkey again, for that one field, and then shows its value until the owner leaves or reloads the page. The next field asks again.

**No grace time (D10).** Every passkey check on this page is used once, for one thing: the list, or one field. A check made a moment ago, here or anywhere else in the console, does not count, and a check made here does not count anywhere else.

Above the list, one line per feature that depends on several settings says whether it is on: Google sign-in, email sign-in, GitHub sign-in, mail, Connect GitHub, stored secrets.

The page is view only: no button changes anything. One sentence says the settings come from the server's own file and take effect when the server restarts.

Everyone else never learns the page exists, exactly as with the Users page: the menu item is missing, `/server-settings` shows the console's "not found" page, and the routes answer 404.

## Decisions

| # | Question | Recommendation |
|---|---|---|
| D1 | Who may open it | The server's owner only: the one account marked `is_owner` (api-v1 v1.98, `docs/spec-users-page.md`), read from the database on every call. Organization owners see nothing new. With no owner set, nobody sees the page. |
| D2 | Can a setting that is not a secret show its value | Yes, one field at a time, each behind its own passkey check (D10). "Sender: Deploybot <…>" or "Console origin: https://…" is what makes the page useful for finding a wrong setting. The other choice, no Show at all, leaves only Set or Not set. **Joe's call.** |
| D3 | What counts as a secret | Every key, password, salt and client secret, and both database addresses (they hold a password). Decided per setting in one table in the code, and a setting with no entry is treated as a secret. |
| D4 | Can the page change a setting | No, and no later version of this page should. The file on the host is the only source on purpose: a console that could write it would let a stolen console session change the server's keys. |
| D5 | Where it is reached | The account menu, "Server settings", below "Users", for the owner only. |
| D6 | Agents | No MCP tool, and both routes are refused to agent (MCP) sessions, the owner's included. |
| D7 | The MCP server's own settings | Left out. It is another process, and the API cannot see its environment. Its one secret, the client secret, is on this page from the API's side. |
| D8 | Row labels | The variable name, not a translated label: it is the name the owner needs in the file, and it saves about forty texts in three languages. Group headings, states and the feature lines are translated. |
| D9 | Privacy Policy | No change: the page shows no person's data. |
| D10 | The passkey check | Fresh every time, no grace time (Joe, 2026-12-26). Opening the list takes one check; showing one field's value takes one more, for that field only. Each check is a passkey prompt (Face ID, fingerprint or screen lock on a device that holds the owner's passkey) answered inside the same request that returns the data, and its challenge is used once. The 5-minute check of api-v1 v1.81, which guards showing a saved secret again, is neither read nor set by this page. A stolen session cookie, an unattended signed-in browser or an agent holding the session can open nothing. An owner with no passkey is sent to add one first. |
| D11 | Console page, or only in a phone app | The console page with the passkey check, now. Compared below. If the phone app is built, the page can move there and leave the console; that is a later decision. **Joe's call.** |
| D12 | Can the page show a secret's real value | No: Set or Not set only, so the values never leave the server. **Open: the coordinator is asking Joe whether "review a field" meant secrets too.** If he wants it, that is a larger change (the values would travel to a browser) and gets its own revision of this spec before any code. |

## Console page with a passkey, or only in the phone app

| | Console page behind the passkey (recommended) | Only in the phone app |
|---|---|---|
| Who can open it | The owner's account, in a console session, with a fresh passkey check for the list and for each field | The owner's account, in the app, with the same checks |
| Stolen console session or unattended browser | Refused: no passkey | Refused: no page |
| Exists today | Passkeys are live since v1.81; this is two routes and one page | The app is not built and not decided (thread "Design server commands from phone") |
| What the server needs | Two owner-only routes | The same routes, called by the app |

Both end at the same lock: the owner's account plus the owner's passkey. The app would still read the list from the API, so the routes exist either way; leaving the page out of the console removes a menu item, not the door. What the app could add later is a key that never leaves one phone (a device key in the phone's secure chip), which is part of the app's own design.

What the passkey really protects, said plainly:

- **The settings file stays on the server.** Anyone with root on that host reads the real values, with or without this page. The page only shows whether each one is in place.
- **A passkey is usually not tied to one phone.** A passkey kept in iCloud Keychain or Google Password Manager syncs to the owner's other devices on the same Apple or Google account. So "only my phone" really means "only devices signed in to my Apple or Google account, and unlocked". A passkey on a hardware security key does not sync.
- **Losing the only passkey does not lock the settings away for good**, because the values were never here; but opening this page again needs a new passkey, added by the rules of v1.81 (a real re-login, or the 24-hour hold).
- **Someone who controls both the owner's sign-in account and one of those devices** passes the check. v1.81 says the same of secret reveal.

## API (api-v1 v1.102)

| Route | Change |
|---|---|
| `POST /v1/server-settings/challenge` | New. Body `{"name": null}` for the list or `{"name": "BOT_API_MAIL_FROM"}` for one field. Answers `200 {"options": …}`: a passkey prompt for the owner's own passkeys, user verification required. The challenge belongs to this console session and to that one purpose, expires after 2 minutes and works once. |
| `POST /v1/server-settings/read` | New. Body `{"name": null or the same name, "credential": <the browser's answer>}`. Verifies the answer against that challenge, then answers the list or the one value. |

Both routes, for anyone but the owner: `404 not_found`, the same answer as an address that does not exist, checked before anything else. Console sessions only. They are POST because each uses up a challenge; nothing about the server changes.

The list (`name` null):

```json
{
  "features": [
    {"id": "email_sign_in", "on": true},
    {"id": "github_sign_in", "on": false}
  ],
  "settings": [
    {"name": "BOT_API_RESEND_API_KEY", "group": "mail", "secret": true, "state": "set", "source": "file"},
    {"name": "BOT_API_MAIL_FROM", "group": "mail", "secret": false, "state": "set"},
    {"name": "BOT_API_ENROLL_REQUEST_TTL", "group": "agents", "secret": false, "state": "default"}
  ]
}
```

One field (`name` given): `200 {"name": "BOT_API_MAIL_FROM", "value": "Deploybot <no-reply@example.com>"}`; for a default, the default.

- The list holds no value at all. `state` is `set`, `not_set` or `default`; `source` is `value` or `file`, on a set secret only.
- A read naming a secret, or a name not in the table, is `404 not_found`. A read whose name differs from its challenge's, a challenge used before, expired or made in another session, or a failed passkey answer is `403 forbidden` `the passkey check failed`, and audited.
- The check counts for that one read only. It does not set this session's `checked_until`, and a current `checked_until` does not replace it.
- The answers are what the running process read at its start, not a fresh read of the environment or of any file: they show what the server is using. A changed file shows after the restart that makes it take effect.
- `Cache-Control: no-store`, as on every `/v1` answer. The console keeps a shown value in the page's memory only, never in storage or the URL.
- Limits: the passkey limiter of v1.81 (10 challenges a minute for a person). Over it: `429 rate_limited`.
- Audit: `server_settings.read` for each successful read, with the field's name or `list`, never a value. Failed checks are audited as passkey failures are today.

Additive: no existing route or field changes.

## Server

- One table in `api/internal/config` lists each setting: variable name, group, secret or not, and how to read its state and value from `Config`. The handlers only walk that table, and a secret's entry has no way to read a value.
- **A new setting cannot leak by being forgotten.** A test walks every field of `config.Config` and fails unless the field is in the table. A second test fills every secret field with a marker string and fails if the marker, any part of it, or a file path appears in the list or in the answer to a read of any name.
- The owner check is the kit's `owner.Lookup`, as in `GET /v1/users`, before anything else. Each handler calls `authz.Authorize` with `CapSession`.
- The passkey check uses the existing passkey code (`api/internal/passkey`: the owner's stored passkeys, origin, relying party, signature, user-verified flag, sign count) with a challenge of its own kind that names its purpose. It adds one method there, a check that returns its result to the caller and leaves the session's 5-minute state alone. It runs after the owner check, so nobody else learns the routes exist from a different answer.
- Both routes join `contractRoutes` as `delegatedDeny` and the lists in `delegated_routes_test.go`.
- No store method, no table, no grant.

## Console

- New route `/server-settings`: the kit's page header, one kit data table per group, kit badges for the states. No new kit piece is needed, so there is no Product Kit work item and no kit upgrade.
- The account menu shows "Server settings" only when `/v1/me` says `owner`.
- Opening the page shows the console's passkey prompt, then the list. Show on a row prompts again and then shows that row's value; a refused or cancelled prompt leaves the row hidden with a short message. Reloading or coming back to the page starts again from the first prompt. With no passkey yet the page links to the Passkeys section.
- A 404 shows the console's "not found" page. Signed out, the page goes through sign-in and back.
- Texts in English, Simplified and Traditional Chinese: the title, the menu item, six group headings, the states (Set, Not set, Default, as a value, from a file), Show, the refused-check message, six feature lines and the sentence about the file.
- Checked at phone width (390 px) in light and dark, with long values (a list of redirect addresses) wrapping inside the row.

## Alternatives not chosen

- **Show a secret's last four characters or a fingerprint.** Helps tell two keys apart, but it is part of the secret on a web page. Add it only if telling keys apart turns out to be a real need.
- **Check that each key works** (send a test mail, call GitHub). Useful, but each check is its own feature with its own failure cases. Not in this item.
- **Edit settings in the console.** See D4.
- **An MCP tool.** The same list in an agent's chat is one more place it can be copied from.
- **Fold it into the Users page.** Two different things; the kit's Users page is frozen as it is.

## Rollout and rollback

One pull request: server, console, `CHANGELOG.md`, `api/README.md`, `api/docs/design.md`, `console/docs/design.md`, `docs/contract-status.md`. No migration and no deploy order. Joe has nothing to do on the host: the page appears for the owner account already set for the Users page.

To roll back, deploy the older server; nothing is stored.

## Acceptance

1. With no owner set, both routes answer 404 for everyone and the menu has no "Server settings".
2. The owner sees the menu item and the page, with every setting of the running server in its group.
3. Any other signed-in person, an organization owner included, gets 404 from both routes and the "not found" page at `/server-settings`. Signed out, the routes answer as every other signed-out call.
4. An agent (MCP) session of the owner is refused.
5. A set secret shows Set and "as a value" or "from a file", and has no Show. Neither route's answers hold a secret value, a part of one or a file path, whatever name is asked (the marker test).
6. The list holds no value. Show on a field that is not a secret prompts for the passkey and then shows its value, or the default.
7. Adding a field to `config.Config` without a table entry fails the test.
8. Each feature line matches what the server does: with the account salt unset, email sign-in reads off.
9. No grace time: with a passkey check made seconds ago on a project's secrets, the page still prompts. After the list's check, the first Show still prompts, and so does every Show after it. A check made here does not let a saved secret be shown elsewhere without its own check.
10. A challenge works once, only in its session, only for its named purpose and only for 2 minutes; each other use is refused and audited. Another person gets 404 from both routes, with or without a passkey of their own. Each read leaves one audit row with a name and no value.
11. The page has no control that changes anything, and the API has no route that writes a setting.
12. The page reads well at 390 px in English, Simplified and Traditional Chinese, in light and dark.
