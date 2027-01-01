# Public demo

`deploybot-server demo` serves the page where anyone can try Deploybot (`demo.deploybot.dev`): a visitor gets one of 12 seats on a demo server for 10 minutes, or waits in line for one, and deploys, breaks and rolls back a small app of ours with buttons or by asking the assistant in the page's chat. Its page `/ask` is the support chat that deploybot.dev shows in a frame ("The landing page's chat" below). Design and reasons: [`docs/spec-public-demo.md`](../docs/spec-public-demo.md).

| Path | What it is |
|---|---|
| `*.go` | The server: seats, limits, sign-in of the demo account, the two chats (`chat*.go`, `ask.go`), and the calls to Deploybot. |
| `web/` | The page (SvelteKit static app on Product Kit's shell). `webui/` embeds its build into the binary. |
| `app/` | The sample app visitors deploy, `cmd/deploybot-demo-app`, image `ghcr.io/more-than-code/deploybot-demo-app` in the versions `v1`, `v2` and `broken` (`docs/containers.md`, "Demo app image"). |
| `setup/` | `demo-vm.sh`, run once as root on the demo server: host policy, firewall and Docker's resolver. |
| `entries/` | The setup: a seat's catalog entry (`seat.json`) and its env set (`seat-env.json`), and this server's entry (`demo.json`). |

The server keeps nothing but one file, the demo account's OAuth grant. Seats and the waiting line live in memory: a restart ends every session with its chat, resets every seat and empties the line.

## Settings

A missing or wrong setting stops the start; the message names the setting, never its value.

| Variable | Value |
|---|---|
| `DEMO_LISTEN` | Address to listen on, default `127.0.0.1:8092`. |
| `DEMO_PUBLIC_ORIGIN` | The page's own origin, `https://demo.deploybot.dev`. |
| `DEMO_SEAT_DOMAIN` | Parent of the seats' addresses, `demo.deploybot.dev`: seat 7 is `s07.demo.deploybot.dev`. |
| `DEMO_API_ORIGIN` | Origin of the Deploybot API, which signs the demo account in. |
| `DEMO_MCP_ORIGIN` | Origin of the Deploybot MCP server; `/mcp` is added. |
| `DEMO_HOST_ID` | Id of the demo server in Deploybot. |
| `DEMO_IMAGE_V1`, `DEMO_IMAGE_V2`, `DEMO_IMAGE_BROKEN` | The three images, as `sha256:…` digests. The repository is fixed in the code. |
| `DEMO_TOKEN_FILE` | Path of the grant file on a volume. Written with mode 0600; each new grant is saved before it is used. On the hosted demo it is `/home/nonroot/grant.json`, set in the env set: the agent refuses an entry whose own `env` has a name with `TOKEN` in it (`bad_spec`). |
| `DEMO_TURNSTILE_SITE_KEY`, `DEMO_TURNSTILE_SECRET` | Cloudflare Turnstile. The secret goes in through Deploybot's secret link. |
| `DEMO_TRUSTED_PROXIES` | Address ranges of the proxy in front, required. In a bridge network this is the network's gateway; Docker's default ranges, `172.16.0.0/12,192.168.0.0/16`, cover it. If it is wrong, every visitor looks like one address and only one seat can be taken. |
| `DEMO_OPEN` | `true` opens the demo. Anything else closes it: the page shows the film, and running sessions end at their time. |
| `DEMO_CONSOLE` | `true` shows visitors their own project in the real console ("The visitor's console" below). Anything else turns the button and the pages off. The API must name the demo account's client in `BOT_API_PROJECT_VIEW_CLIENTS` first. |
| `DEMO_CHAT_API_KEY` | The Claude API key of both chats, a secret in the env set. Without it there is no chat, on the page or at `/ask`, and the buttons work as before. |
| `DEMO_KEEP_CHATS_KEY` | The key for the demo server, made on the console's Server settings, a secret in the env set. Without it no chat is kept, and the console can't show or change the chats' daily limit. |
| `DEMO_CHAT_MODEL` | Default `claude-haiku-5-5`. A model without a known price stops the start. |
| `DEMO_CHAT_DAY_USD` | What both chats together may cost in a UTC day, in US dollars, such as `2.50`. Default `5`. With `0` both rest. An amount saved on the console's Server settings page counts instead (`spending.go`). |
| `DEMO_VISITS_DAY` | How many visits an address may start in a day (a visit is one seat). Default `10`. |
| `DEMO_VISITS_HOUR` | How many visits may start in an hour, over all addresses. Whoever is in line already still gets theirs. Default `90`. |
| `DEMO_JOINS_HOUR` | How often an address may join the waiting line in an hour. Default `20`. |
| `DEMO_ASK` | `off` closes the chat of `/ask` alone. Default `on`. |

## Routes

Errors are `{"error": "<code>"}`. Every POST needs the page's own origin and the header `X-Deploybot-Demo: 1`.

| Route | Answer |
|---|---|
| `GET /demo/state` | `{open, free, site_key, seat, line, chat, ask, host}`. `chat` says whether a visit comes with the chat, `ask` whether `/ask` has its own. `free` is false while anyone waits. `line` is null, or the visitor's place in line: `{place, about_seconds, offer_seconds}`, where `offer_seconds` is null until it is their turn. `seat` is null, or the visitor's own seat: address, `ends_at` and `seconds_left`, container status, version and the one before, health, the last action and its state, the last 50 log lines, when it was read, and `console`, the path of their project in the console, when that is on. `host` is the server the demo runs on ("The demo's server" below), or null. |
| `POST /demo/session` | `{"turnstile": "…"}` takes a seat (200, the seat) or, when none is free or others wait, a place in line (202, `{line}`), and sets the session cookie (HttpOnly, SameSite=Strict). When it is the visitor's turn, the same call with an empty `turnstile` takes the seat held for them. |
| `POST /demo/action` | `{"action": "deploy", "version": "v1"}`, or `restart`, `rollback`, `stop`, `remove` without a version. 202: the work goes on, and `/demo/state` shows it. |
| `POST /demo/chat` | `{"turn_id": "<uuid>", "text": "…", "retry"?: true}`: one message, answered as the AI SDK's UI message stream (`text/event-stream`). Only within a visit. A proxy in front must not buffer it. |
| `GET /demo/chat/conversation` | The chat of the visit as the page shows it when it opens, and `keep`: `off`, `on` or `no`. |
| `POST /demo/chat/forget` | "Don't keep", for good. |
| `POST /demo/chat/{turn_id}/stop` | Ends the visitor's running answer. For any other turn it does nothing. |
| `POST /demo/ask/start` | `{"turnstile": "…"}` opens a conversation at `/ask` and sets its cookie (HttpOnly, SameSite=Strict). It ends the browser's old one. |
| `POST /demo/ask`, `POST /demo/ask/{turn_id}/stop` | As the two of `/demo/chat`, within such a conversation. |
| `POST /demo/end` | Ends the session and resets the seat, or leaves the line. |
| `GET /demo/connect`, `GET /demo/callback` | Sign the demo account in (below). |
| `GET /health` | The process's own health. |
| `GET /ask` | The assistant's page for deploybot.dev, `?lang=zh-CN` or `zh-TW` for Chinese. The only page that can be shown in a frame, and only by `https://deploybot.dev`. |
| `GET /projects/{id}`, `GET /hosts/{id}`, `/v1/…` | The visitor's console (below), when `DEMO_CONSOLE` is on. |
| anything else | The page. |

Codes: `line_full`, `no_place` (no seat is held for this visitor any more), `has_seat` (this address has a seat or a place in line), `closed`, `check_failed` and `unavailable` (the Turnstile check said no, or could not be made), `rate_limited`, `busy`, `nothing_deployed`, `nothing_to_roll_back`, `no_session`, `forbidden`, `bad_request`; from the chat `chat_off`, `chat_failed`, and the kit's `message_empty`, `message_too_long`, `chat_busy`, `chat_full` and `chat_resting`, the last with `resetsAt` and `Retry-After`.

Limits: one seat or place in line per address, the visits and joins that `DEMO_VISITS_DAY`, `DEMO_VISITS_HOUR` and `DEMO_JOINS_HOUR` allow, 36 places in line, one action in 5 seconds per seat, 120 requests a minute per address.

## The waiting line

First come, first served (`line.go`). A free seat is held for the first in line for 60 seconds. A place whose page has not asked for its state for 90 seconds is given up; a hidden tab keeps asking every 15 seconds, which browsers may slow to once a minute. The jokes in the waiting room are the `wait_` texts of `web/src/lib/i18n/`, in the order of `web/src/lib/waiting.ts`.

## The demo's assistant

Product Kit's `visitorchat` runs both chats, this one and the page `/ask` (`ask.go`), each under its own rules. Here (`chat.go`): a topic check first, then at most 6 tool calls and 600 tokens a model call. A message has at most 500 characters. No number of messages stops a visitor: the limit is on cost, `DEMO_CHAT_DAY_USD` a day for this chat and `/ask` together, kept by Product Kit's `guardrail.Budget`. With `DEMO_KEEP_CHATS_KEY` this server tells the API every few minutes what was spent and takes the amount the owner saved on the Server settings page; while the API does not answer, the last amount stays. When it is used up both chats rest until 00:00 UTC and say so, and the buttons go on.

- Its tools are the five buttons, the panel's status and the log (`chat_tools.go`). They take a version at most and go through the visitor's own session, like a button. The process holds no other tool, and no tool takes a text a visitor types. What happens to an ended chat: "Keeping chats" below.
- A conversation lives in memory with the seat and goes when the visit ends, which also stops a running answer. A question the topic check refused is not kept. The log never holds a message; a failed model call is logged by its status only.
- What it knows about Deploybot is `support/llms.txt`, shared with the console's assistant. The topics it may answer include every name under "Features" there.
- What was spent is counted in memory, so a restart starts the day's amount again. The monthly limit of the key's own Claude Console workspace holds either way: never put this key in a workspace without one.
- To turn it off, clear `DEMO_CHAT_API_KEY` and deploy the entry again.

## The visitor's console

**Open in the console** shows a visitor their own project in the real console (`console.go`, spec Parts B and C). They can do there what the demo page's buttons do; the rest is view only. This server serves the console's build, with a `meta` tag that turns on its demo mode, at `/projects/{id}` and, for the demo's server, `/hosts/{id}` to the browser whose session holds that seat. Anyone else goes to the start page. When the visit ends there, the console opens the start page with `?ended=time` or `?ended=early`; the page then shows the end message and "Create your account", and takes the word out of the address.

- Of `/v1` it answers `me`, the project, its hosts, catalog, services and routes, the deploys of the entry `app` with their logs, the entry's status and log lines, and the demo's server with its charts and main disk. Every other path or method, each write included, is 404 and never reaches the API. Answers have the API's form, `{code, msg, payload}`.
- `env-sets` is answered from `entries/seat-env.json`, once the entry uses that set. It says that `API_KEY` is a secret; its value never reaches this server.
- The server's page shows its Overview only. What the server is comes from this server's own copy ("The demo's server" below). The charts (`readings.go`) are seven metrics over one of four ranges, the whole server's figures only, read with `query_metrics` when a visitor looks, kept 30 seconds and shared by all visitors: at most 28 reads in that time. `from` and `to` only choose the range. No action waits for a chart, and a chart that can't be read says so.
- Each answer is built from listed fields. Nobody's id, name or email is among them, and nothing from before the visit.
- `me`, services, status and logs are this server's own copy. The rest comes from the API with a view-only token for that one project (oauth-v1 v1.7), which stays in memory. Answers are kept 5 seconds, with the visit, and go when it ends.
- Deploy, Restart, Roll back, Stop, Remove and End demo in the console call this server's own `POST /demo/action` and `POST /demo/end`, and it follows them with `GET /demo/state`, all as the demo page does. The token never writes.
- The assistant in the console's header is the demo page's chat, on the same `/demo/chat`: one conversation for both. When it opens it reads back what was said so far, and shows the same notice about keeping the chat and the same "Don't keep". `me` says whether there is a chat.
- The page's build and the console's both use `/_app/`; a file the page does not have comes from the console's.

## The landing page's assistant

`/ask` answers questions about Deploybot for visitors of deploybot.dev, who open it there with a button (`docs/spec-site-chat.md` in deploybot-site). It works while the demo is closed, and a visit and a conversation here know nothing of each other.

- Its rules are in `ask.go`: no tools, messages of 500 characters, 10 answers at once, and the day's amount it shares with the other chat.
- The human check comes before the first question, under its own name (`ask`), so a pass for one page is worth nothing on the other.
- A conversation is in memory for 30 minutes after its last message, at most 500 of them; then the quietest makes room.
- A link in an answer to a page of deploybot.dev changes that site's page, and the chat stays open there (Product Kit's `SiteChat`, `site/v0.7.0`, with its script). `askInstructions` lists the pages the assistant may send people to; their addresses and section names are deploybot-site's, so a change there needs one here.
- Escape in the chat asks deploybot.dev to close the panel around it: a key pressed inside a frame does not reach the site.
- Its words are in `web/src/lib/ask/`, in the page's three languages ("Languages" below).

## Keeping chats

`keep.go`, on the kit's `visitorchat` Keeper; the design is `docs/spec-visitor-questions.md`. Both chats, the visit's and the one of `/ask`.

- Nothing is kept without `DEMO_KEEP_CHATS_KEY`, and nothing until the API has answered `204` to `GET /v1/visitor-chats/open`. The server asks at its start and every 3 minutes. Only a `404` turns the keeping off again and drops what waits; any other answer changes nothing.
- An ended chat waits here for a random time of up to 6 hours, at most 200 chats and 10 MB, and is then posted to `/v1/visitor-chats` without passwords, addresses and the other details `support.PrivateText` takes out. At an orderly stop the waiting ones go at once, within 3 seconds. A chat that is open at a restart is lost.
- A chat goes only if its page showed the notice about keeping with every message, and nobody pressed "Don't keep".
- To turn it off: **Remove key** on the console's page. Before turning it on: the Privacy Policy says so.

## Languages

The page and `/ask` are in English, Simplified and Traditional Chinese, with the terms of `console/docs/i18n-terms.md`. A new text needs all three (`web/tests/i18n.test.ts`).

- The page's texts are in `web/src/lib/i18n/`, and what it shows of the kit's own text in Traditional in `kit-zh-TW.ts` there, which `/ask` uses too. A joke of the waiting room is written anew in each language, not translated word for word.
- A first visit follows the browser's language; only a choice made with the switch in the header is kept. `/?lang=zh-CN` or `zh-TW` opens the page in that language, for a link from a page in Chinese; the next visit without it follows the browser again.
- The choice has the console's own name in the browser's storage, so **Open in the console** opens in it too. After a `?lang=` link without a choice, the console follows the browser.
- The sample app, its log and the film are in English.

## Counting visits

The page counts in the GoatCounter of deploybot.dev (`web/src/lib/count.ts`), so one dashboard shows the site and the demo. Its Privacy Policy, "Site visits", says so: a change to what is sent changes that text first.

| Name in the dashboard | Counted when |
|---|---|
| `/demo.deploybot.dev` | the demo's page opens |
| `demo-start` | a visitor has a seat (joining the line is not counted) |
| `demo-deploy` | a visitor deploys, with a button or through the assistant |
| `demo-console` | Open in the console is pressed |
| `demo-chat` | a visitor writes to the page's assistant; that chat is always open, so there is no opening to count |
| `demo-signup` | a link to create an account is pressed |
| `site-chat` | `/ask` opens with its chat on. An event, not a page view: deploybot.dev has already counted its own page |

- A request holds the name above, its title, the screen's width and, for the page, the site a visitor came from (its origin only). No cookie, no address of a page, no project, no text. The browser sends it to GoatCounter itself; none of GoatCounter's script runs here.
- Each name is sent once while a page is open, and only on `demo.deploybot.dev`: a copy of the demo elsewhere counts nothing.
- The visitor's console at `/projects/{id}` is the console's own build and has no counter.

## The demo account

An admin of the 12 seat projects, and of nothing else. Someone signed in as that account opens `/demo/connect` once and approves on Deploybot's consent page. The server then checks with `list_projects` that the account is an admin of exactly the 12 seat projects (`demo-s01` to `demo-s12`) as their member, and is not in the organization that owns them (api-v1 v1.126 marks these twelve roles as outside, in migration 0078; adding the account to that organization ends the mark and the demo's sign-in, and only the database's operator can set it again). It keeps the grant only then, so nobody else can connect an account of their own. It makes the same check at every start, and gives out no seat before it passes.

It calls these MCP tools and no others: `list_projects`, `list_services`, `set_entry_image`, `deploy_entry`, `confirm`, `entry_status`, `entry_logs`, `restart_entry`, `rollback_entry`, `stop_entry`, `remove_entry`, and to read about its own server `list_hosts`, `query_metrics` and `host_disk_usage`. The project always comes from the seat and the image is always one of the three digests; no text a visitor sends reaches Deploybot.

Three changes and four reads run at once across all seats, because the agent on the demo server runs four tasks at a time.

## The demo's server

`host` in `/demo/state` tells what the demo's server is and where it runs (`machine.go`, `docs/spec-host-provider.md`): provider, region, place, CPU, memory, main disk, system and whether it is online. During a visit it also says how busy the whole server's CPU, memory and disk are, in percent.

- Only listed fields leave this process: never the server's name, address, kernel, id or policy.
- It reads what Deploybot has stored and never asks the server itself. One copy serves all visitors: what it is every 10 minutes, the load every 30 seconds while someone has a seat, the disk's size once a day.
- `host_disk_usage` also asks for Docker's usage, which the demo account may not see, so each call leaves one refused entry in the audit log.
- A reading that is too old, or can't be made, is left out, and the demo works as before.

## Setup

Joe's or Ops' part is "One-time setup" in the spec. The entries:

- **Each seat project** has one entry named `app`, from `entries/seat.json` with the digest of `v1`, an env set `app` from `entries/seat-env.json`, which the app gets and does not use, on its own host port (18101 to 18112), and a route from its address to that port.
- **This server** has one entry from `entries/demo.json` with the digest of the release that holds it. It has a bridge network, not the host's, so the page that strangers reach can't reach the host's loopback services. Its settings come from an env set; `DEMO_TURNSTILE_SECRET` and `DEMO_CHAT_API_KEY` are secrets in it.

## Work on it

```sh
go test -race ./demo/... ./cmd/deploybot-server/
cd demo/web && pnpm install --frozen-lockfile && pnpm check && pnpm test && pnpm build
scripts/build-console-embed.sh    # puts both pages into the embed folders before `go build`
```

`demo/web` uses the console's `app.css`, `server-facts.ts` (how a server's facts read), brand files, packages and lockfile as they are; a test compares them, so a change there is copied here in the same pull request.
