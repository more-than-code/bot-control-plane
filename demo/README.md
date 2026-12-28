# Public demo

`deploybot-server demo` serves the page where anyone can try Deploybot (`demo.deploybot.dev`): a visitor gets one of 12 seats on a demo server for 10 minutes, or waits in line for one, and deploys, breaks and rolls back a small app of ours with buttons or by asking the assistant in the page's chat. Design and reasons: [`docs/spec-public-demo.md`](../docs/spec-public-demo.md).

| Path | What it is |
|---|---|
| `*.go` | The server: seats, limits, sign-in of the demo account, the chat (`chat*.go`), and the calls to Deploybot. |
| `web/` | The page (SvelteKit static app on Product Kit's shell). `webui/` embeds its build into the binary. |
| `app/` | The sample app visitors deploy, `cmd/deploybot-demo-app`, image `ghcr.io/more-than-code/deploybot-demo-app` in the versions `v1`, `v2` and `broken` (`docs/containers.md`, "Demo app image"). |
| `setup/` | `demo-vm.sh`, run once as root on the demo server: host policy, firewall and Docker's resolver. |
| `entries/` | The two catalog entries of the setup: a seat's (`seat.json`) and this server's (`demo.json`). |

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
| `DEMO_CHAT_API_KEY` | The chat's own Claude API key, a secret in the env set. Without it the page has no chat and the buttons work as before. |
| `DEMO_CHAT_MODEL` | Default `claude-haiku-5-5`. A model without a known price stops the start. |

## Routes

Errors are `{"error": "<code>"}`. Every POST needs the page's own origin and the header `X-Deploybot-Demo: 1`.

| Route | Answer |
|---|---|
| `GET /demo/state` | `{open, free, site_key, seat, line, chat}`. `chat` says whether a visit comes with the chat. `free` is false while anyone waits. `line` is null, or the visitor's place in line: `{place, about_seconds, offer_seconds}`, where `offer_seconds` is null until it is their turn. `seat` is null, or the visitor's own seat: address, `ends_at` and `seconds_left`, container status, version and the one before, health, the last action and its state, the last 50 log lines, and when it was read. |
| `POST /demo/session` | `{"turnstile": "…"}` takes a seat (200, the seat) or, when none is free or others wait, a place in line (202, `{line}`), and sets the session cookie (HttpOnly, SameSite=Strict). When it is the visitor's turn, the same call with an empty `turnstile` takes the seat held for them. |
| `POST /demo/action` | `{"action": "deploy", "version": "v1"}`, or `restart`, `rollback`, `stop`, `remove` without a version. 202: the work goes on, and `/demo/state` shows it. |
| `POST /demo/chat` | `{"turn_id": "<uuid>", "text": "…", "retry"?: true}`: one message, answered as the AI SDK's UI message stream (`text/event-stream`). Only within a visit. A proxy in front must not buffer it. |
| `POST /demo/chat/{turn_id}/stop` | Ends the visitor's running answer. |
| `POST /demo/end` | Ends the session and resets the seat, or leaves the line. |
| `GET /demo/connect`, `GET /demo/callback` | Sign the demo account in (below). |
| `GET /health` | The process's own health. |
| anything else | The page. |

Codes: `line_full`, `no_place` (no seat is held for this visitor any more), `has_seat` (this address has a seat or a place in line), `closed`, `check_failed` and `unavailable` (the Turnstile check said no, or could not be made), `rate_limited`, `busy`, `nothing_deployed`, `nothing_to_roll_back`, `no_session`, `forbidden`, `bad_request`; from the chat `chat_off`, `chat_failed`, and the kit's `message_empty`, `message_too_long`, `chat_busy`, `chat_full`, `chat_limit` and `chat_resting`, the last two with `resetsAt` and `Retry-After`.

Limits: one seat or place in line per address, 10 sessions a day per address, 90 new sessions an hour in all (whoever is in line already still gets theirs), 20 joins of the line an hour per address, 36 places in line, one action in 5 seconds per seat, 120 requests a minute per address.

## The waiting line

First come, first served (`line.go`). A free seat is held for the first in line for 60 seconds. A place whose page has not asked for its state for 90 seconds is given up; a hidden tab keeps asking every 15 seconds, which browsers may slow to once a minute. The jokes in the waiting room are in `web/src/lib/waiting.ts`.

## The chat

Product Kit's guardrail runs every message under the rules in `chat.go`: a topic check first, then at most 6 tool calls and 600 tokens a model call. 20 messages of 500 characters in one visit, 60 messages a day per address, and US$2 a day for the whole chat. At a limit the chat rests and the buttons go on.

- Its tools are the five buttons, the panel's status and the log (`chat_tools.go`). They take a version at most and go through the visitor's own session, like a button. The process holds no other tool, and no text a visitor types reaches Deploybot.
- A conversation lives in memory with the seat and goes when the visit ends. The log never holds a message; a failed model call is logged by its status only.
- What it knows about Deploybot is `support/llms.txt`, shared with the console's assistant.
- What was spent is counted in memory, so a restart starts the day's US$2 again. The monthly limit of the key's own Claude Console workspace holds either way: never put this key in a workspace without one.
- To turn it off, clear `DEMO_CHAT_API_KEY` and deploy the entry again.

## The demo account

An admin of the 12 seat projects, and of nothing else. Someone signed in as that account opens `/demo/connect` once and approves on Deploybot's consent page. The server then checks with `list_projects` that the account is an admin of exactly the 12 seat projects (`demo-s01` to `demo-s12`) as their member, and is not in the organization that owns them. It keeps the grant only then, so nobody else can connect an account of their own. It makes the same check at every start, and gives out no seat before it passes.

It calls these MCP tools and no others: `list_projects`, `list_services`, `set_entry_image`, `deploy_entry`, `confirm`, `entry_status`, `entry_logs`, `restart_entry`, `rollback_entry`, `stop_entry`, `remove_entry`. The project always comes from the seat and the image is always one of the three digests; no text a visitor sends reaches Deploybot.

Three changes and four reads run at once across all seats, because the agent on the demo server runs four tasks at a time.

## Setup

Joe's or Ops' part is "One-time setup" in the spec. The entries:

- **Each seat project** has one entry named `app`, from `entries/seat.json` with the digest of `v1`, on its own host port (18101 to 18112), and a route from its address to that port.
- **This server** has one entry from `entries/demo.json` with the digest of the release that holds it. It has a bridge network, not the host's, so the page that strangers reach can't reach the host's loopback services. Its settings come from an env set; `DEMO_TURNSTILE_SECRET` and `DEMO_CHAT_API_KEY` are secrets in it.

## Work on it

```sh
go test -race ./demo/... ./cmd/deploybot-server/
cd demo/web && pnpm install --frozen-lockfile && pnpm check && pnpm test && pnpm build
scripts/build-console-embed.sh    # puts both pages into the embed folders before `go build`
```

`demo/web` uses the console's `app.css`, brand files, packages and lockfile as they are; a test compares them, so a change there is copied here in the same pull request. The page is in English only.
