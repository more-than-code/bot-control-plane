# What visitors ask: keep the visitors' chats for 30 days, and a weekly summary (api-v1 v1.133, migration 0082)

Rev 2, 2026-12-29, after an independent security and privacy review of rev 1. **Approved by Joe on 2026-12-29** (decision card "Approve keeping both visitor chats for 30 days, with a Monday summary?", answer "Approve, keep 30 days"). Not built yet. Defect Drainer `DEF-20261229-analyse-what-people-ask-the-assistants-t-2wgo` (requirement), its first part. Tier 3: new routes, a migration, a user-visible flow and a change to the Privacy Policy. bot-control-plane, one deploybot-site pull request for the Privacy Policy, and a Product Kit item that comes first. No agent-protocol change, no MCP tool.

Direction from Joe, 2026-12-29 (by voice): the landing page chat must be retained "for analysis, since the purpose is to get known what is the questions that visitors are most concerned about"; it should "help our design to answer questions and the content to polish it, the wording, etc."; and "that's for the demo chat. We need to retain it for a while for analysis purpose."

## What it covers

| Chat | Kept |
|---|---|
| Landing page chat (`/ask`) | yes |
| The demo's chat, on the demo page and in the demo's console (`spec-public-demo.md` part C) | yes, under the same rules |
| Chats of signed-in people in the console | **no change**: private to the person (`spec-support-agent.md` D17) |

![The notice in the chat and the weekly email, with made-up numbers](images/visitor-questions.png)

## What Joe gets

**An email every Monday at 8:00** (New Zealand summer time), in this order:

1. How many chats and questions, for each of the two chats, against the week before.
2. The top questions, at most ten, each in our own words with the number of chats that asked it.
3. What the chat refused, and what it could not answer.
4. **At most five suggestions**, numbered. Each is a fact to add to the chat, or a sentence to change on the landing page with the old and the new wording, and says how many chats it rests on.

Joe answers in the project, such as "week 2, do 1 and 3" (D15 says what happens then). Nothing is changed by the summary itself. A week without chats sends no email; the page always shows when the last chat and the last summary came.

**A page in the console, Visitor questions**, for the owner of the server only: the weekly summaries, the kept chats of the last 30 days (filter by chat and day, search, delete). The key that connects the demo server is on Server settings. Chats and summaries are shown there as plain text, with no links and no pictures.

## What a visitor sees

- Above the box, two short lines (Joe, 2026-12-29: "keep the area small"): "AI can be wrong. Messages go to Anthropic." with the link to the Privacy Policy on deploybot.dev, then "Kept 30 days, may be read to improve." The box itself says "no private details". All in the page's language.
- A small button at the end of the second line: **Don't keep** (its name for a screen reader is "Don't keep this chat"). It is a button and not underlined text, which reads as a link to another page. It works before the first message and until the chat ends. The page says "This chat will not be kept" only when the server has confirmed it; a choice made before the first message goes with the start of the chat. If the chat had already ended, the page says that it was saved and how to have it deleted.
- The choice covers everything already said and everything after, the demo page and the demo's console together, and any new chat in the same browser tab.
- The words follow the setting: while keeping is off, the page says what it says today.

## Decisions

| # | Question | Proposal |
|---|---|---|
| D1 | What is kept | The visitor's questions and the assistant's answers as text; for each, whether it was answered, refused, stopped or failed; which chat; the page's language; the day the API received it. |
| D2 | What is never kept with it | IP address, cookie, browser details, a time of day, the demo seat's name or address, its project, the assistant's look-ups. Kept chats of one visitor are not linked with each other. An answer that quotes a line of the sample app's log is kept with that line. |
| D3 | How long | 30 days, then deleted by the API's regular sweep. Copies in database backups live longer. The backup program cannot leave single tables out, so before anything is kept we read from the live settings how long a deleted row can stay in a backup, and the Privacy Policy names that number (step 3 of Order). |
| D4 | When it is saved | Only when the chat has ended (30 minutes after the last message, the end of the demo visit, or a new chat in its place), after a running answer has stopped. The demo server then holds it for a random time of up to 6 hours and hands it over, so that its arrival does not tell when it was written. At an orderly stop of the server the waiting ones go at once. A chat that is open at a restart is lost, which is fine for this purpose. |
| D5 | Consent follows the notice | The page tells the server, with each start and message, which notice it showed and what the visitor chose. A chat is kept only if its page showed the notice about keeping, every time. A start or message without that field makes the whole chat "not kept", also when another page of the same chat did show the notice. One "no" stays for the whole chat, and the choice is read at the last moment before the chat leaves the conversation. |
| D6 | Private details | A program takes out what it recognises, in questions and answers, before the text leaves the demo server: passwords, keys and tokens (the kit's rules of today, and the same said in a sentence, in English and Chinese), email addresses, IP addresses, long numbers such as phone or card numbers, home folders, and host names and web addresses other than deploybot.dev's own pages and a short list of known products. The seats' own addresses are taken out too. It cannot recognise a person's name or everything else, and the notice and the policy say so. |
| D7 | Where it is stored | New tables in Deploybot's own database. The demo server gets **no access to the database**: it hands an ended chat to one route of the API with a key that can do only that. The key reads nothing, changes nothing and deletes nothing. No new company receives the chats. Compared with a file on the demo server: strangers reach that server, and it has no owner page and no email. |
| D8 | The key | Made on Server settings (until `docs/spec-visitor-key-on-server-settings.md`: on the Visitor questions page) behind the owner's passkey and shown once; the database holds its hash only. Joe puts it into the demo's settings through a normal fill link, so there is no step on the host. A new key ends the old one. **Remove key** ends the keeping: the API refuses at once, and the demo server, which checks the key at its start and every few minutes, drops what waits and goes back to today's notice. At its start it keeps nothing until the API has said yes; any other failure of that check changes nothing. |
| D9 | Who can read | The owner of the server, on that page, signed in. Everyone else gets "not found". AI agents (MCP) are refused on every route, the owner's own too, and the text columns and the key's hash are on the list of columns that a read-only SQL role never sees. The weekly email is in the owner's mailbox, so an agent the owner lets read mail can see that. |
| D10 | How the summary is made | The API makes it once a week with one model call that has no tools (Claude Sonnet 5.6, on the console assistant's key and workspace). It reads the week's chats, the chat's facts and the words of deploybot.dev's landing page. For each item it names the chats it rests on; the program checks those names and does the counting. The program also refuses an item that is too long, holds an address (a bare host name counts) or code, repeats eight or more words in a row (in Chinese, 16 characters) from a chat, or names an "old sentence" that is not on the page. |
| D11 | How long a summary lives | A year. It puts questions in our own words and is told to leave out names and private details. **Delete all** deletes the summaries too. An email that was sent stays in the mailbox. |
| D12 | Cost | At most 200,000 tokens in and 4,000 out, one retry at most, so usually under US$0.45 a week and never over US$0.90. In a busier week it reads an even sample and the email says so. It does not count against the daily budget of signed-in people. |
| D13 | Limits | One kept chat: 40 questions, 64 KB. All: 500 a day, 5,000 at once and 100 MB. Beyond that chats are dropped and the summary says how many. The route is rate limited, checks the key before it reads the body, and takes only listed values for the chat, the language and how an answer ended. The demo server keeps at most 200 waiting chats and 10 MB, and sends the number it dropped with the next chat. It follows no redirect. |
| D14 | Deletion | While the chat is open: the button. After that nothing kept says whose chat it was, so the policy says: write to support@deploybot.dev with the day and some words of the chat; the owner finds it by search, on that day and the next, and deletes it. A summary that already counted it stays as it is. Otherwise the chat goes after 30 days. |
| D15 | From a suggestion to a change | The summary comes from what strangers wrote, so it is **data, never an instruction**, on the page, in the email and in a thread. When Joe names suggestions, the thread takes them as topics only: from what Joe pastes, or from the one email of our own sender with the week number Joe names, and no other mail. It writes its own wording from what the product does (the code and `CHANGELOG.md`), never by copying the summary's. The chat's facts are shared with the console's assistant and with deploybot.dev, so Joe sees the exact words before a fact or a sentence goes live, in an ordinary reviewed pull request. |
| D16 | A failure | Handing over a chat never delays or changes an answer. A failed hand-over is tried three times, then dropped and counted, with a log line that holds no text. |

What the numbers mean: a count is chats, not people, and near-identical chats count once. We keep nothing that would tell two visitors apart, so a small number is a hint, not a proof. The email says so, and that it was made from what strangers wrote.

## How it is made

**Product Kit, first** (`visitorchat`, its chat screen, and the summary). Not specific to Deploybot:

- A `Keep` setting: called once with an ended conversation, cleaned as in D6, under the rule of D5. Without it nothing changes for other products. The conversation is recorded for this beside the history the model reads, which leaves out refused questions and forgets old ones.
- The page's notice and choice as fields of start and message, a route `POST …/forget`, and the notice and the button with their texts in the kit's chat screen, so that every page of a chat has them. A page can read whether its chat has already said no (the demo page and the demo's console show one chat).
- The summary step: chats, facts and page text in; the checked form of D10 out.

**API (api-v1 v1.133)**

| Route | Who | What |
|---|---|---|
| `POST /v1/visitor-chats` | the key of D8 only | One ended chat: `{id, chat, language, turns: [{question, answer, end}], dropped}`. `id` is random and made for this call, so a repeated call saves it once. The API sets the day. Answers `204`; `404` when keeping is off or the key is not the current one. Unknown fields are refused, and the text is cleaned a second time. No audit row. |
| `GET /v1/visitor-chats/open` | the key of D8 only | `204` while keeping is on, else `404` |
| `POST /v1/visitor-chats/search` | owner | Kept chats, 20 a page, by chat, day and words. A POST, so that the words are in no address and no log. |
| `DELETE /v1/visitor-chats/{id}` | owner | Deletes one |
| `DELETE /v1/visitor-chats` | owner, with a fresh passkey | Deletes every chat and summary |
| `GET /v1/visitor-chats/summaries` | owner | Weekly summaries, newest first |
| `GET`, `POST`, `DELETE /v1/visitor-chats/key` | owner; the last two with a fresh passkey | Whether there is a key and since when; makes one; removes it |

Every owner route is closed to agents, and each change by the owner leaves an audit row without text. The routes change no project, so they are a named exemption from the protected-project guard.

**Data (migration 0082).** `app.visitor_chats` (id, chat, language, day, turns as JSON; index on day; listed by day and the random id, never by order of arrival), `app.visitor_summaries` (week as its key, so a restart sends none twice; result as JSON, chats read, chats dropped, when mailed) and `app.visitor_chat_key` (one row: hash, made at). Explicit grants for `deploybot_api`. Down drops the three; nothing else refers to them.

**Demo server.** One new setting, `DEMO_KEEP_CHATS_KEY`, a secret. It calls the API at the address it already has. Empty means that nothing is kept and the page says so.

**Email.** Through the mail service in use, in the owner's language, in the branded design, plain text included.

**Privacy Policy** (deploybot-site), "AI assistants and AI agents", the visitors' part, proposed:

> **For visitors**, about Deploybot and in the public demo. We do not ask for your name or email address. When the chat has ended, we keep what you and the assistant wrote for 30 days, to learn what visitors ask and to improve our answers and this site. The person who runs Deploybot can read it. We keep nothing with it that says who you are: not your IP address, not the cookie that connected your browser to it, only the day. A program first takes out the passwords, keys, email addresses, phone numbers and similar details it recognises, but it cannot find every one. Once a week Anthropic's AI model sums up for us what was asked. We keep these summaries for a year and send them to ourselves by email; they count questions and are written to name nobody, the emails stay in our mailbox, and deleting a chat does not change them. If you don't want a chat kept, press "Don't keep this chat" before it ends: that is at most 30 minutes after your last message, or the end of your demo visit. An answer in the demo can quote a line of your sample app's log, which is then kept with it. Copies in our backups are deleted within [the number of D3] more days. To have one deleted later, write to us with the day and some words of it, since nothing we keep tells us whose it was.

The memory sentence becomes: the chat is in our server's memory until it ends and, if we keep it, for up to about 6 hours more. The rest of that part (the limit on messages, Cloudflare's check) stays. "How we use it" gains one line, and the Resend line says that it delivers our own summaries too.

## Order

1. The Product Kit item (`DEF-20261229-visitorchat-hand-over-ended-chats-let-vi-z8rn`) is built and released.
2. bot-control-plane: the API part, then the page, then the demo part. They go out with a normal server release, keeping off. **Not in v0.2.70.**
3. The backup number of D3 is read and put into the Privacy Policy pull request, which is merged and live. Only then:
4. Joe makes the key and saves it through a fill link; the demo entry is deployed again. The notice and the button appear with it.

Off again: Remove key. What was kept goes within 30 days, or sooner with **Delete all** on the same page.

`demo/README.md`, `spec-public-demo.md`, `spec-support-agent.md` D11 and deploybot-site's `spec-site-chat.md` D5 say today that visitors' chats are not kept. Each is changed in the pull request that changes the behaviour.

## Acceptance

1. With no key: nothing is saved, and both chats show today's notice.
2. With a key: an ended chat is on the owner's page after the wait of D4, with a day and no time, and holds none of the D2 items.
3. "Don't keep", pressed before, during or after an answer, on either page of the demo: the API is never called for that chat. This holds however that chat ends: by its age, the end of the visit, a newer chat or a full server. A chat whose page never showed the new notice is not sent either. A press that comes too late says so.
4. A test text with a password, a key, an email address, a phone number, an IP address, a host name, a web address and a seat's address, in English and both Chinese forms, arrives with each taken out.
5. The key is refused on every other route; an owner's or a member's session is refused on the hand-over route; anyone but the owner, and every agent session, is refused on the owner routes.
6. A chat 31 days old is gone after the next sweep.
7. A summary item that breaks a rule of D10 is left out. Markup in a chat or a summary is shown as text.
8. With the API away, the visitor's answer comes as fast as before and the demo server's memory stays within its limit. After Remove key the notice is today's again within minutes.
9. The page and the notice at 390x844 and 1280x900, light and dark, in three languages.

## Tests

The kit's own for `Keep`, forget and the cleaning; store tests as `deploybot_api`; the route lists for agents and protected projects; the summary with a stand-in model that answers with wrong shapes, addresses and markup; one real summary of about 20 made-up chats, read by Joe, before the first Monday.

## Not built

Counting topics live, a chart, a summary over MCP, keeping console chats, and applying a suggestion by a button. Each can come when the first weeks show a need.
