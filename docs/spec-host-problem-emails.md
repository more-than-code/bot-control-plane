# Email host problems to the people who run the host (api-v1 v1.95, migration 0058)

Rev 1, 2026-12-25. **Approved by Joe on 2026-12-25** (decision card in the project thread, "Approve as written"). Defect Drainer `DEF-20261225-host-problems-are-never-sent-by-email-onp3` (requirement, P3). Tier 3: a new kind of email, a migration, one new route and a new console page. bot-control-plane only; no agent-protocol change and no bot-agent PR.

Direction from Joe, 2026-12-25 (project chat): "go ahead", answering "I recommend yes, limited at first to a host going offline or running low on disk or memory. If you agree, I'll write a short design for you to approve first."

## Problem

Deploybot already notices these problems, but it only shows them in the console bell, as desktop notifications while a console tab is open, and in the MCP tool `list_problems`. Someone away from the console does not learn of them.

## What the person gets

One email when a problem starts, in English and then Simplified Chinese, like the sign-in emails (since api-v1 v1.106 in the person's own language only, `docs/spec-email-language.md`):

> **Subject:** us2 is offline
>
> us2 has not reported for 12 min.
>
> Open us2: `https://console.deploybot.dev/hosts/…`
>
> You get this because you are an owner or admin of the organization that runs this host. Turn these emails off: `https://console.deploybot.dev/account/emails`

When several problems are due together, one email lists them all ("3 host problems").

## Decisions

| # | Question | Recommendation |
|---|---|---|
| D1 | Which problems | Three that already open in the bell as "needs action": the host is offline (no report for 10 min), low on memory, or a disk is nearly full. The thresholds stay those of the bell and the host's alert settings. Busy CPU, high load, deploys, backups and health checks are not included. |
| D2 | Who gets it | Every owner and admin of the organization that owns the host: the same people who see the problem in the bell. It goes to their account's address. |
| D3 | Can a person turn it off | Yes. One switch per person, on by default, covering all their organizations. Every email links to it. |
| D4 | Can one host be left out | Yes, with the switch it already has: turning alerts off for a host also stops all its emails, offline included. That suits a host someone switches off on purpose. The bell keeps showing it as offline, as today. A host that is not always on never opens these problems. |
| D5 | Repeats | One email per problem, none while it stays open. If the same problem ends and comes back, no second email within 6 hours of the first; if it is still there after that, one is sent. A person gets at most one email in 10 minutes, and whatever starts in between goes into the next one. |
| D6 | An "all clear" email | Not in this version. The link shows the host's state now, and leaving it out halves the mail. It also keeps D5 honest: nobody is told "back online" and then not told about the next outage inside the 6 hours. |

## What it cannot do

**It cannot report the outage of the machine Deploybot runs on.** If us1 or its network is down, nothing is sent. That needs a check from outside, which is not part of this item. After such an outage, a host that has not reconnected yet when the first sweep runs can still give one false email.

## Sending

A step at the end of the existing minute sweep (`SweepProblems`), after the detectors. It does nothing unless mail is set up and `BOT_API_PROBLEMS` is on.

1. Read the open problems of kind `host_offline`, and of kind `host_resource` for memory and disk. Skip hosts whose alerts are off.
2. Skip a problem opened less than 2 minutes ago. When the server's own network comes back, hosts can look offline for a moment; agents retry at least about every 30 seconds, so a false one resolves inside the 2 minutes. An email for a lost host therefore leaves about 13 minutes after its last report.
3. For each owner and admin with the switch on, collect the problems that are due under D5, and send one email.
4. Record the result per person and problem. A failed send is tried again after the 10 minutes, three times at most. The record is written after the provider accepts, so a crash in between can repeat one email but never lose one.

Sending runs off the sweep's goroutine, one run at a time, each send within the kit sender's 10 seconds, so a slow provider never delays the detectors.

**Addresses.** Same rule as the sign-in emails (`account.mailable`, moved to where both can use it): the address is confirmed, the account is not disabled, and its Google identity, if any, still has that address.

**Limits.** (Since 2026-12-29 these numbers, and the 6 hours and 10 minutes of D5, are the defaults of settings: `BOT_API_MAIL_NOTICES_*` and `BOT_API_MAIL_PROBLEM_*`, `api/README.md`.) At most 20 of these emails a day per person and 60 an hour for the whole server, counted in memory with the kit's `ratelimit`, apart from the sign-in emails' own limit so that neither can use up the other. Over a limit the problem waits; one log line an hour says so. Resend's free plan allows 100 emails a day for everything together, by its published limits on 2026-12-25.

**Text.** Built from the problem's kind and numbers, not from its stored title. An organization's admin can add any existing user, so nothing that a host or an organization can word freely goes in:

- host names are already limited to `a-z`, `0-9` and `-`;
- a disk's path is shown only when it is at most 64 characters of letters, digits, `/`, `_` and `-`, otherwise the email says "a disk";
- the organization's name is left out;
- HTML is escaped, and links go only to the console's own address.

No address, subject or body is logged; a failed send logs the provider's status code.

## Server settings

No new setting. Today the Resend key, the sender address and the account salt must be set together, and setting them opens email sign-up. Emailing host problems should not force that, so they split:

| Set | Today | v1.95 |
|---|---|---|
| None | Google sign-in only | the same, no emails |
| Key and sender | the server refuses to start | host problem emails on, email sign-in off |
| Key, sender and salt | email sign-in on | email sign-in on, host problem emails on |
| Any other part of them | the server refuses to start | the same |

Host problem emails also need `BOT_API_CONSOLE_ORIGIN` for the links; without it the server refuses key and sender alone. The start log says which of the two is on.

**Joe's steps on us1**, unless they were already done for email sign-in: a Resend account, the DNS records for the sending domain, and the key and sender in the server's settings. The key never goes through a chat. Exact steps come with the release.

## API (api-v1 v1.95)

| Route | Change |
|---|---|
| `GET /v1/me` | Adds `problem_emails: {"available": bool, "on": bool}`. `available` is whether this server can send them. |
| `PUT /v1/me/problem-emails` | New. Body `{"on": bool}`, answers `200` with the same object. The caller's own switch only. Console sessions only: refused to agent (MCP) sessions, like the bell's read marks. |

Additive: no field or route is removed or changes meaning. No MCP tool changes.

## Migration 0058

- `app.users` gains `problem_emails boolean NOT NULL DEFAULT true`.
- New table `app.problem_emails`: `user_id` (cascade), `kind`, `subject`, `problem_id`, `tries`, `tried_at`, `sent_at` (null until accepted); primary key `(user_id, kind, subject)`. `deploybot_api` gets select, insert, update and delete. The hourly clean-up removes rows not tried for 30 days.
- The down script drops both. People's switches are lost; nothing else is.

## Console

- New page `/account/emails`, "Email notifications", in the account menu under Passkeys: the address, one switch "Host problems", and one line saying what it covers. Signed out, the link goes through sign-in and back.
- The menu item is hidden when `available` is false; the page then says that this server does not send emails.
- The host's alert settings say that turning alerts off also stops emails about the host.
- English, Simplified and Traditional Chinese in the same pull request, checked at phone width.

## Alternatives not chosen

- **Daily digest.** Arrives too late for an offline host.
- **Choosing problem kinds or organizations per person.** Nobody has asked; one switch and the per-host switch cover the cases known today.
- **One-click unsubscribe in the mail app.** Needs a header that the kit's sender does not have. It would be a Product Kit item if wanted later.
- **A separate mail setup for alerts.** Two keys to look after for one sender.

## Rollout and rollback

One pull request: migration, server, console, `CHANGELOG.md`, `api/README.md`, `api/docs/design.md`, `docs/contract-status.md`. Deploy order as usual: migrate, then api. The first sweep after a start emails whatever is open at that moment, in one email per person.

To roll back, deploy the older API; 0058 can stay. A server that has only the key and sender set must first remove them, because an older API refuses to start with that pair.

deploybot.dev's Privacy Policy does not name Resend or these emails today, so a deploybot-site pull request adds both before they are turned on there.

## Acceptance

1. A host silent for 10 minutes gives each owner and admin one email, and none to other members or to people with the switch off.
2. Low memory and a full disk do the same; busy CPU and load send nothing.
3. A problem that stays open for a day sends one email. One that comes back after an hour sends none until 6 hours after the first, then one if it is still open.
4. Three hosts lost together give one email that lists three.
5. A restart of the API repeats no email.
6. A host with alerts off, and one that is not always on, send nothing.
7. A refused send is tried three times at most, 10 minutes apart, and no log line holds an address or the text.
8. An unconfirmed or disabled account, and one whose Google address changed, get nothing.
9. A disk path with a dot, a space, a line break or HTML never appears in the email.
10. Every row of the settings table behaves as written.
11. `PUT /v1/me/problem-emails` is refused to a delegated session and changes only the caller.
12. The store code runs as `deploybot_api` in a test, and 0058 runs up, down and up again.
