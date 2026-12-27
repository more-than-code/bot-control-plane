# Announcements: a banner in the console, and email by topic (api-v1 v1.114, migration 0070)

Rev 1, 2026-12-27. **Not approved yet: waits for Joe.** Defect Drainer `DEF-20261227-announcements-a-banner-in-the-console-an-8ckz` (requirement, P2). Tier 3: new routes, a migration, a user-visible flow and a new kind of email. bot-control-plane only; no agent change, no MCP tool. The banner itself is Product Kit's to build: `DEF-20261227-announcement-banner-for-the-app-shell-do-u5s7`.

Direction from Joe, 2026-12-27 (project chat, by voice): "need like the announcement banner. Like other platform, cloud platform do. So once we plan some downtime or we have something new like credit or something … we have to show that banner. In the app, in the web page." Then: "Maybe email channel should also be considered. But we don't flood emails to users." And: "for now we have an opt-in option, the toggle button under email notifications. So we should have some other options like marketing or host problem."

![Mock-up of the banner, the owner's form and the email topics](images/announcements-preview.png)

## Problem

Deploybot has real users and no way to tell them anything. A release restarts the server with no warning, and news or an offer can only be said outside the product. The only email choice a person has is one switch for host problems.

## What people get

### The banner

A band above the console's header, on every page, showing one announcement at a time. Three kinds, told apart by colour, shape and a word, so the kind is clear before reading:

| Kind | Looks | Who sees it | Close button |
|---|---|---|---|
| **Planned downtime** | amber, diamond | everyone, also on the sign-in and approval pages | yes, until one hour before the start; then it returns and stays (D2) |
| **New** | blue, circle | signed-in people, not on approval pages | yes |
| **Offer** | green, square | signed-in people, not on approval pages | yes |

- A downtime notice gives the start and end in the reader's own time zone, and says what is and is not affected. The fixed sentence "Your services keep running" is true: the agents keep containers and programs running without the server and connect again by themselves (bot-agent `docs/design.md`); only the console, MCP and new deploys wait.
- **One at a time.** Downtime comes before New, New before Offer; within a kind the newest first. At most three announcements are published at once.
- **Closing** is remembered in that browser, by announcement. Nothing about it is stored on the server. A closed notice can show again on another device.
- Text only: a title (80 characters), one or two lines (240), and an optional link. No markup. The link must be on the console's own address or on deploybot.dev.
- An announcement has a first and a last moment it shows, and goes away by itself.

### How it reaches a page that is already open

The console reads the announcements again every two minutes while the tab is visible (with the bell's timer), and when the tab comes back to the front. So a new notice appears within two minutes, with no reload.

### While the server itself is down

- **An open page** already holds the downtime's times. When the window has started, or the server stops answering within ten minutes of it, the banner turns to its "now" state (red, octagon, no close button): "Updating now. Back by about 03:20. Your services keep running. This page reconnects by itself." It tries again every 15 seconds, and when the server answers it reloads the page's data.
- **An open page with no downtime announced**, when the server does not answer: the same state with the words "Deploybot's server does not answer. Your services keep running. Trying again." Today such a page fails without saying why.
- **A page opened during the downtime** gets nothing from Deploybot, because the console is served by the server that is down. What shows is the web server's error page. A plain "Deploybot is being updated" page there is a step on the host (us1's Caddy), outside this spec (D7).

### Publishing

A page `/announcements`, "Announcements", in the account menu of the server's owner only, below "Server settings". Everyone else never learns it exists, as with the Users page: no menu item, the console's "not found" page, and the routes answer 404.

- The list shows every announcement and its state: draft, scheduled, showing, ended. "New announcement" stands above the list.
- The form: kind; for downtime the start and how long; title and text in English; Simplified and Traditional Chinese, each optional (an empty one shows the English text); the link; when it shows from and until. Downtime shows from the moment it is published until its end unless set otherwise. Times are entered in the owner's own time zone. A preview shows the banner as people will see it.
- **Publish** asks for the owner's passkey (D4). A published announcement can be changed (also behind the passkey) or ended early with one tap.
- It all works on a phone: the form is the kit's form dialog, a bottom sheet there.

A banner speaks in Deploybot's name to every user, so the texts are shown as text only, characters that print nothing or turn the line around are refused, and the link is limited as above.

### Email, a second and rarer channel

- **Never automatic.** On a published announcement the owner taps "Also email …", sees how many people would get it and how much room today's email limit leaves, and confirms with the passkey. Once per announcement; a downtime whose time changed may send one correction.
- Who gets it follows each person's own switches (below). A downtime notice goes to people with **Service notices** on; New and Offer go only to people who switched **News and offers** on.
- Each email is in the reader's own language (api-v1 v1.106), falling back to English, in plain words, with the same text as the banner, a link to the console, a line saying why they got it, and an unsubscribe link that works with one tap and without signing in (also as the `List-Unsubscribe` header).
- Guidance, not a rule in code: email a downtime only when it is long or at a bad hour; a restart of a few seconds needs the banner only.

### Email choices by topic

The account's "Email notifications" page (`/account/emails`) has one switch today. It gets a short list, built from the kit's settings rows:

| Topic | What it covers | At first |
|---|---|---|
| Host problems | a host goes offline or runs low (exists, v1.95) | on |
| Service notices | planned downtime of Deploybot itself | on |
| News and offers | new features, credits, offers | **off** until the person switches it on (D3) |

Below it one line: "Sign-in and security emails always go out." Those have no switch: confirming an address, password reset, a changed way to sign in, alarms about passkeys and protected projects.

Looked at for this list: what AWS, Google Cloud, Vercel and Claude's own settings offer. They add billing, tips and surveys; Deploybot sends none of those, so they are left out until it does. A later topic is one more row.

## Decisions for Joe

| # | Question | Recommendation |
|---|---|---|
| D1 | Three kinds, looking as in the picture | Yes |
| D2 | May a downtime notice be closed? | Yes, until one hour before; from then to the end it stays |
| D3 | News and offers by email | One switch, off at first. Service notices on at first |
| D4 | Passkey to publish, change, and to email | Yes: it speaks to every user in Deploybot's name |
| D5 | Where announcement emails fit in the daily limit | Their own share, a tenth of the day (10 of the default 100), taken from sign-ups (40 to 30). A send that does not fit today is refused and says how many fit. No kind can use another's share |
| D6 | deploybot.dev | Not in this build. The site runs no script of ours (Joe, 2026-12-13), so a live banner there needs that rule relaxed; the other way is a line added by a pull request. Decide when the first public announcement is wanted |
| D7 | A plain "being updated" page from us1's web server while the server is down | Recommended, as its own small item with Ops; not part of this spec |

## Not in this build

- The phone app: it will read the same public route and use the same kinds; push notifications come with the app.
- An agent proposing a downtime notice for the owner to approve with one tap (for release threads). Useful, and the next step after this.
- Per-organization or per-plan audiences, pictures, scheduling emails, reading statistics.
- Announcements for people who host Deploybot themselves from us: each server has its own owner and its own announcements.

## API (api-v1 v1.114)

| Route | Who | What |
|---|---|---|
| `GET /v1/announcements` | anyone, signed in or not | `{"items":[{"id","kind","title","body","link","starts_at","ends_at","show_until","closable"}]}`: what shows now, in order, in the language asked (`?lang=`, else the account's, else English). Signed out: downtime only. Holds nothing about any person. Limited per network address; the answer may be cached for 30 seconds |
| `GET /v1/admin/announcements` | owner | every announcement with all its texts and its state |
| `POST /v1/admin/announcements`, `PUT /v1/admin/announcements/{id}` | owner | create a draft, change one |
| `POST /v1/admin/announcements/{id}/publish`, `/end` | owner, passkey | publish, end early |
| `GET /v1/admin/announcements/{id}/email` | owner | `{"recipients","room_today","sent_at"}` |
| `POST /v1/admin/announcements/{id}/email` | owner, passkey | send; `409` when it was sent, `429` when it does not fit today |
| `GET /v1/me` | | adds `emails: {"available","service","news"}`; `problem_emails` stays |
| `PUT /v1/me/emails` | the caller, console only | `{"topic":"service"\|"news","on":bool}` |
| `POST /v1/email-unsubscribe` | anyone with the mailed token | switches that topic off for that account; the token names one account and one topic and does nothing else |

- `kind` is `maintenance`, `news` or `offer`. `starts_at` and `ends_at` are the downtime itself and are null for the other kinds.
- The owner routes answer 404 to everyone else and are refused to agent (MCP) sessions (`delegatedDeny`, reads `delegatedDenyRead`). The passkey check is the v1.81 one, five minutes. An owner without a passkey is told to add one first.
- Protected projects: these routes change no project, host or organization; they are a named exemption, guarded by the owner check and the passkey.
- Audit: `announcement.created`, `.changed`, `.published`, `.ended`, `.emailed` (with the count), never an address.
- Additive: no field or route is removed or changes meaning.

## Migration 0070

- `app.announcements`: `id`, `kind`, `texts` (per language: title, body), `link`, `starts_at`, `ends_at`, `show_from`, `show_until`, `published_at`, `ended_at`, `emailed_at`, `created_by`, `created_at`, `updated_at`.
- `app.announcement_emails`: `announcement_id`, `user_id` (both cascade), `tries`, `tried_at`, `sent_at`; primary key on the pair. It makes a send resumable and never double.
- `app.users` gains `service_emails boolean NOT NULL DEFAULT true` and `news_emails boolean NOT NULL DEFAULT false`.
- `deploybot_api` gets the grants it needs on both tables and a test that runs the store as that role. Down file and the down-and-forget helpers as usual.

## Product Kit

- Web: the banner and its place in `AppShell` (u5s7). The console adopts the release; nothing of it is built here. Until then the API, the owner's page and the email topics can be built; the banner's display waits.
- Already in the kit and used: `data-table`, `form-dialog`, `settings` rows, `switch`, `notice`.
- Server: the unsubscribe token and header use the kit's `mail` and `token` if they cover it; a gap is filed, not worked around.

## Build order

1. API, migration, the owner's page, the email topics page (no banner yet).
2. The banner in the console, on the kit release, with the "now" state.
3. Sending by email, with the share (D5) and the unsubscribe link.

Each is its own pull request with texts in English, Simplified and Traditional Chinese, a `CHANGELOG.md` line, and `docs/contract-status.md` when v1.114 is implemented.

## Acceptance

- A published downtime notice shows on an open console page within two minutes, without a reload, in the reader's time zone and language.
- With the server stopped during the window, an open page shows the "now" state and recovers by itself when the server is back.
- A signed-out visitor sees downtime only; New and Offer never show on sign-in or approval pages.
- Closing New or Offer keeps it closed in that browser; a closed downtime notice returns one hour before.
- Someone who is not the owner gets 404 on the page and every owner route; an agent session is refused.
- Publish and email without a fresh passkey check are refused.
- An email goes only to people whose switch for that topic is on, once, in their language, with a working one-tap unsubscribe; it cannot use the share of sign-in, reset or host problem emails.
- The words-hidden test: with the text blurred, the three kinds and the "now" state can still be told apart, in light and dark.

## Tests

Store tests as the API role; route tests for each row above, the owner and delegated refusals and the passkey; the choice of which announcement shows; the share arithmetic; console unit tests for the poll, the "now" state and closing; a browser check at 390 px and on a computer, light and dark, three languages.
