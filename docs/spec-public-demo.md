# A public demo anyone can try (no api-v1 change, no migration)

Rev 2, 2026-12-25. Rev 1 was **approved by Joe on 2026-12-25** (decision card in the project thread, "Approve as written"). Rev 2 takes in the review of PR 247 (`/mnt/project-files/public-demo/review-pr247.md` in the project files): D5 and the outbound rule changed what Joe approved, and **Joe approved both on 2026-12-25** (decision card "Yes, both changes"); the rest are corrections. Defect Drainer `DEF-20261225-public-try-the-demo-deploy-on-a-demo-vm-0fy2` (requirement, P2). Tier 3: a new user-visible flow that strangers reach from the internet. Design notes with the reasoning: <https://claude.ai/artifact/8rNV8ktrEdE73aRf5CXJfk>.

Direction from Joe, 2026-12-25 (project chat and the thread's decision card):

- A "Try the demo" link on deploybot.dev; visitors deploy to the Azure VM kept from the SUSE install test, open the result over the internet, and do the same by asking an agent in a chat on the page.
- "Surely use the shell code from product kit. Don't invent yourself in the local."
- The chat uses his Claude API key, with Haiku, a spend cap, and a guardrail that only allows deployment topics and tasks. The guardrail's mechanism and enforcement come from Product Kit, with a slot for rules; the rules are Deploybot's.
- Decision card "Choose what strangers may run on the public demo VM": **Only our own demo app.**

## Problem

Nobody can try Deploybot without enrolling a host of their own. The landing page has a film, but nothing a visitor can do.

## What the visitor gets

1. **Try the demo** on deploybot.dev opens `https://demo.deploybot.dev`, a separate small app. The site keeps its rule of no client JavaScript.
2. After a human check the visitor holds a **seat** for 20 minutes: one temporary Deploybot project on the demo VM and one public address, such as `https://s07.demo.deploybot.dev`.
3. The page shows a live panel (what runs, its health, its address, the last log lines), a button for every action and, from step 2 of the build, a chat that does the same actions.
4. The guided story: deploy version 1 and open it; deploy version 2 and see it change; deploy the version that fails its health check and watch the old one come back by itself; read the logs; restart or stop.
5. When the time ends, or on **End**, the seat is cleaned and given to the next visitor. When no seat is free the page says so and shows the film.

## Decisions

| # | Question | Decision or recommendation |
|---|---|---|
| D1 | What visitors may run | **Joe, 2026-12-25: only our own demo app.** One image, `ghcr.io/more-than-code/deploybot-demo-app`, in three tags (`v1`, `v2`, `broken`), pinned by digest in the seat's catalog entry. No image name, command, environment value, file or text comes from a visitor. |
| D2 | Sign-in | None. A Cloudflare Turnstile check before a seat, one seat per client address at a time, 5 sessions per address a day. |
| D3 | Seats | 12 projects, `demo-s01` to `demo-s12`, made once. 20 minutes each. A fixed pool because `runner.toml` lists projects by name, holds at most 32, and is read when the agent starts. |
| D4 | Where the demo's Deploybot side lives | A new organization, **Deploybot Demo**, on the live service. It owns only the demo VM. Not a second Deploybot server. |
| D5 | Who the demo app is to Deploybot | One demo account: **admin of the 12 seat projects** and nothing else (rev 2; Joe, 2026-12-25). Switching the version needs `set_entry_image`, which needs project owner or admin (`CapCatalogEdit`). So the account could also change those 12 projects' entries, env sets and routes; what can run stays bounded on the host by `runner.toml`, and the image holds no shell or other program, since an admin can change an entry's command. It is not an owner or admin of any organization: the personal organization its first sign-in creates is removed in setup. The demo app holds an OAuth grant for it and calls the hosted MCP server, as any AI agent does, so the API already refuses it every privileged step. |
| D6 | Chat model and key | **Joe, 2026-12-25: Claude Haiku 5.5** (`claude-haiku-5-5`) on his key. The model is a setting. The key is its own key in its own Claude Console workspace. |
| D7 | Spend cap | Two layers: the demo app stops the chat at US$2 a day; the key's workspace has a monthly limit of US$50 set in the Claude Console. Buttons keep working when the chat is stopped. |
| D8 | Guardrail | **Joe, 2026-12-25:** Product Kit enforces, Deploybot supplies the rules (below). No guardrail code is written here. |
| D9 | Order of the build | Step 1: seats, buttons, live panel, public address, reset. Step 2: the chat, when Product Kit has released the chat screen and the guardrail. The landing page link goes live with step 1. |
| D10 | Where the code lives | In this repo: package `demo/`, started as `deploybot-server demo`, with its page in `demo/web/`. It reuses the release image and the kit versions this repo already pins. The other choice is a repo of its own, which needs a second release path. |

## How abuse is stopped

| Abuse | What stops it |
|---|---|
| Mining, or any program of their own | The VM's root-owned `/etc/bot-agent/runner.toml` allows only the demo image pattern and no programs or shell. The helper refuses anything else on the host, whatever the demo app, the chat or the API ask for. |
| Phishing or spam pages on our domain | The demo app serves fixed content. No visitor text or file reaches a page. |
| Spam email, attacks on other machines | The image makes no outbound calls. A root-owned host firewall rule on the VM drops every new connection that starts in a container: to the internet, to the host itself and to `169.254.169.254` (instance metadata). The VM has no managed identity. (Rev 2; Joe, 2026-12-25. Azure network security groups cannot filter by host name.) |
| Using up the VM | A seat holds one entry: at most 2 containers (the running one and the copy kept for rollback) with `memory_mb` 64. `max_containers = 26` on the host (24 for the seats and two spare; the edge is not counted). The limits of D2. |
| Using the chat as a free AI | The rules below, and D7. |
| Reaching another seat | The seat is chosen on the server from the visitor's session cookie. No route, tool or prompt takes a project, a seat or a host as input. |
| Reaching real hosts or data | D4 and D5: the demo account has no role outside the 12 seat projects. |

Free choice of image is out of scope. Deploybot can cap a container's memory but not its CPU, its number of processes or its outbound network, so it could not contain a stranger's image. It would also need sign-in and a separate domain for the apps, so that a hostile page never shares a site with `deploybot.dev`.

## The demo app

One process, `deploybot-server demo`, deployed on us1 as a Deploybot entry of Joe's own organization. The demo VM runs only bot-agent, the edge and the seats' containers, and holds no key.

**State.** Seats and sessions are kept in memory: a restart frees every seat and the sweep cleans them. One thing must survive a restart: the demo account's refresh token, which rotates on every use (oauth-v1 §4.2; using an old one revokes the whole grant). It is kept in one file on a named volume, written before the new access token is used. If the grant is ever revoked, the demo closes itself (see Rollback) and logs one line; Joe signs the demo account in again.

**Its own routes** (not part of api-v1; same origin as its page):

| Route | What it does |
|---|---|
| `POST /demo/session` | Checks the Turnstile token and the limits of D2, takes a free seat, sets an HttpOnly, SameSite=Strict session cookie. Answers the seat's address and end time, or `no_seat`, `rate_limited`, `closed`. |
| `GET /demo/state` | The seat's entry status, health, version, and the last 50 log lines, from the server's copy. The page asks every 3 seconds; the server keeps one poller per seat with a session, shared by all its tabs, that asks Deploybot every 5 seconds for status and every 10 for logs, and at most 4 such calls run at once across all seats. The agent runs 4 tasks at a time and queues 16, and a deploy holds its place through the health wait. |
| `POST /demo/action` | `{"action": "deploy" \| "restart" \| "rollback" \| "stop" \| "remove", "version": "v1" \| "v2" \| "broken"}` (`version` for `deploy` only). Anything else is `bad_request`. At most 1 action in 5 seconds per seat. |
| `POST /demo/end` | Cleans the seat and ends the session. |
| `POST /demo/chat` (step 2) | One chat turn, streamed with the kit's `uistream`. |

Every write route checks the kit's CSRF header (`writecheck`) and the session cookie, whose name starts with `__Host-`, so a seat's page cannot set it. Besides the limits of D2: at most 120 requests a minute per address over all routes, and at most 60 new sessions an hour in all. Client addresses come from the kit's `clientip`; limits use the kit's `ratelimit`.

**Calls to Deploybot.** Only these MCP tools, with the seat's project fixed by the server: `list_catalog`, `set_entry_image`, `deploy_entry`, `confirm`, `entry_status`, `entry_logs`, `restart_entry`, `rollback_entry`, `stop_entry`, `remove_entry`, `service_health_history`. `set_entry_image` is called only with one of the three pinned digests.

**Reset.** At the end of a session, for every seat when the demo app starts and before any seat is given out, and for every seat without a session in an hourly sweep: `remove_entry` for the seat's entry, then `set_entry_image` back to `v1`. End during a deploy waits for that deploy to finish first. A seat whose reset fails stays out of the pool and is tried again after 1 minute, then 2, 4 and so on up to 30.

**Isolation on us1.** The demo app is the one process strangers reach, and it shares a machine with the live API. It runs in its own project and Docker network, joins no shared network, has `memory_mb` 256, and its env holds only its own settings: no database address and no Deploybot secret. It reaches Deploybot only through the public MCP address.

**Log lines.** The demo image writes fixed lines only, so the panel shows nothing a visitor wrote. They are still shown as text, never as HTML.

## The chat (step 2)

**Rules, supplied by Deploybot to the kit's guardrail slot:**

- Topics: deploying and running services with Deploybot, and what the visitor sees in the demo. Anything else gets one line saying the chat only helps with the demo.
- Tools: `list_versions`, `deploy`, `status`, `logs`, `restart`, `rollback`, `stop`, `remove`, `health_history`. Each maps to the calls above for the visitor's own seat and takes no project, seat or host.
- Limits per session: 20 messages, 500 characters a message, 6 tool steps a turn, replies of at most 600 output tokens.
- Product facts come from deploybot-site's `static/llms.txt`, copied in at build time, so the chat claims nothing the site does not.
- Log lines and tool results reach the model as untrusted data.

**Cost.** Haiku 5.5 is US$0.10 per million input tokens and US$0.50 per million output tokens (Anthropic's price list on 2026-12-25, for prompts up to 100K tokens). A full session is estimated at 25 model calls of about 7,000 tokens in and 250 out: about 2 cents before caching. The build measures real sessions before the link goes live and records the number here.

**The key** is entered through Deploybot's secret link into the demo entry's env set. It is never logged, and never sent to the browser or the demo VM.

## What Product Kit must ship first

Per the kit rule in AGENTS.md, none of this is written here.

| Piece | Product Kit item | Needed for |
|---|---|---|
| Chat screen: message list, composer, streaming, states, for a visitor who is not signed in | `DEF-20261225-shared-chat-screen-for-an-in-app-agent-m-tb3k` | Step 2 |
| Guardrail mechanism with a rules slot, and a spend cap for a chat with no signed-in person | `DEF-20261225-chat-guardrail-the-kit-enforces-each-pro-biaj` | Step 2 |

Already in the kit and used as released: `server/agent`, `server/uistream`, `server/turns`, `server/llm/anthropic`, `server/usage`, `server/ratelimit`, `server/clientip`, `server/writecheck`, `server/webui`; from the web package the app shell, theme, `agent-progress`, `markdown`, `notice`, `button`, `card`.

## One-time setup (Joe or Ops; not an agent session)

1. Create the organization Deploybot Demo, enrol the Azure VM into it (a host enrolled elsewhere is enrolled again, which gives it a new id for `DEMO_HOST_ID`), and create the demo account and the 12 projects with one catalog entry each.
2. On the VM, as root, run `demo/setup/demo-vm.sh` (`look`, `prepare`, `verify`), which does the root parts of this step and the next. `runner.toml`: `enabled = true`, `projects` with the 12 slugs, `images = ["ghcr.io/more-than-code/deploybot-demo-app"]` (checked with `bot-agent policy check`; a `@sha256:*` suffix is `invalid: parse` and turns all images off), `max_containers = 26`, `allow_public_ports = false`, `edge = true`, no program keys. The pattern allows every tag of that repository, so only the release workflow of this repo may push to it; the helper always runs a resolved digest.
3. Network. Azure rules: inbound 80 and 443 only. On the VM, as root, a firewall rule kept across reboots (Docker's `DOCKER-USER` chain and the host's input chain) that drops every new connection from the Docker bridge networks, including to the host and to `169.254.169.254`. The VM itself may make outbound connections on 80, 443 and DNS, which the agent, the image pulls, agent upgrades and the edge's certificates need; the edge uses the host network, so the rule does not touch it. Docker gets the host's own resolver as its `dns`, or lookups from containers fail. No managed identity on the VM. On a host with SELinux enforcing and bot-agent 0.2.26 or older, the edge can't read its config; the stopgap until a release labels the folder itself is `chcon -t container_file_t /var/lib/bot-agent-runner/edge` as root, then a deploy or route change so the API tries again.
4. DNS: `demo.deploybot.dev` to us1; `s01` to `s12.demo.deploybot.dev` to the VM, DNS only, because Cloudflare's certificate does not cover names two levels down. On us1 its own Caddy, not Deploybot's edge, serves `demo.deploybot.dev`: a site block to `127.0.0.1:8092` that passes `CF-Connecting-IP` on as `X-Forwarded-For`. Verify the domain for the demo organization and assign one name to each seat project; each gets a route to its entry's port.
5. The Turnstile site key and secret, the Claude key and its workspace limit.
6. Sign the demo account in to the demo app once (the OAuth consent page), then remove the personal organization that its first sign-in created and check acceptance 7.
7. The demo organization's owner gets a deploy problem in the console bell for every `broken` deploy. Its owner is therefore an account other than Joe's daily one, or Joe accepts the noise.

## Contracts

No api-v1, oauth-v1 or agent-protocol change, and no migration. The demo app is a client of the hosted MCP server. Its own routes above are new and are documented in `demo/README.md`.

The server binary gains a third mode, `deploybot-server demo`. `api` and `mcp` are unchanged, and a server that never starts the mode runs none of this code.

## Differences in the build of step 1

- Health comes from `list_services`, not `service_health_history`: that tool needs a service id that only `list_services` returns. `list_projects` replaces `list_catalog`; it checks that the signed-in account holds exactly the 12 seat projects.
- Three changes and four reads run at once, so one of the agent's four places stays free for status reads while others deploy.
- The sample app's images are published by a workflow of their own, `demo-image.yml`, on a merge into `dev`, not by the release workflow. Only that workflow may push to the repository. A new image runs nowhere until its digest is put into the demo's settings.
- The limit of 120 requests a minute counts the `/demo/` routes, not the page's own files.
- More error codes than listed above (`demo/README.md`, "Routes").

## Alternatives considered

- **A second Deploybot server for the demo.** More isolation, but another server to release, back up and watch. The demo account's reach is already that of any customer's member.
- **Give each visitor a console session.** Shows more of the product, but puts anonymous sessions on the live API. Not in this version.
- **Let visitors connect their own AI agent to a demo MCP endpoint.** Closest to the product's real use, but needs sign-in. A later step.
- **A recorded walk-through only.** No risk and no cost, but it is the film the page already has.

## Rollback

- `DEMO_OPEN=false` in the demo entry's env set closes the demo: `POST /demo/session` answers `closed` and the page shows the film. Running sessions end at their time.
- Removing the link from deploybot-site, stopping the demo entry and stopping the VM in Azure each stand alone. Nothing else depends on the demo.
- No stored data to migrate back.

## Cost

About US$50 a month: the VM (2 vCPU, 4 GB) about US$39 in Australia East by a third-party price list, about US$8 for its disk and address (an estimate), and the chat typically US$1 to US$5. The figures are approximate until the VM's first bill.

## Acceptance

1. A visitor with no account finishes the five-step story, and the app answers at the seat's address with a valid certificate.
2. The `broken` version is replaced by the previous one without any action from the visitor, and the panel says so.
3. A second browser cannot see or change the first one's seat. A request that names another seat, project or host changes nothing.
4. A thirteenth visitor is told no seat is free. A sixth session from one address in a day is refused.
5. After End or 20 minutes the seat has no containers and is on `v1`; a killed demo app leaves no seat taken after the next sweep.
6. On the VM, a deploy of any image outside the pattern is refused by the helper (run once by hand, as the demo account, during setup). From inside a seat's container no outbound connection works: not to the internet, the host or `169.254.169.254`.
7. The demo account's token gets `forbidden` or `not_found` on a project, host and organization outside the demo.
8. Step 2: an off-topic message gets the one-line refusal and uses no tool; the 21st message is refused without a model call; at the daily cap the chat stops and the buttons work; no reply, log or page contains the key.
9. `DEMO_OPEN=false` closes the demo within a minute.

## Tests

- Unit: seat pool (take, free, expiry, restart), limits per address, action validation, reset order, refresh-token rotation written before use, closed mode.
- Integration, against a fake MCP server: every route with and without a session, CSRF, another session's cookie, the sweep at start and each hour, a failing reset and its retries, End during a deploy, and 12 seats with 4 slow deploys (no `busy`, the panel keeps updating).
- Step 2: the kit's guardrail test helper with Deploybot's rules; a recorded Claude stream for a tool turn; the cap.
- A phone check of the page at 390 by 844 (skill `phone-usability`), in light and dark.
- Path map: `demo/**` joins a group whose checks read it, and `scripts/path-map.test.mjs` proves it.

## Open questions for the build

1. Whether the hourly reset needs anything on the VM to clear old images, beyond what the host check already reports.
