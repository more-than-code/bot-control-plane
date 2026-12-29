# A public demo anyone can try

**Rev 4, 2026-12-29, adds Part C, more tabs in the visitor's console. Joe approved it the same day.**

**Rev 3, 2026-12-27, adds a waiting line, 10 minute visits and the real console (last section but one), all approved by Joe the same day.** What Rev 2 describes has no api-v1 change and no migration.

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

**Differences in the build of step 2** (2026-12-28; the limits above are as approved, and two of them changed later):

- No `list_versions` and no `health_history` tool. The three versions are in the prompt, and `status` gives the health. Fewer tools, the same abilities.
- No limit on the number of messages, in a visit or from an address (Joe, 2026-12-29: "don't cap a message, just cap on like the spent"). One daily amount for this chat and the one of deploybot.dev together, the setting `DEMO_CHAT_DAY_USD`, replaces the US$2 of D7. Product Kit's `guardrail.Budget` keeps it.
- What was spent is counted in memory, as everything of the demo is: a restart starts the day again. The workspace's monthly limit holds.
- The conversation is kept in memory with the seat, never in the page's request, and goes when the visit ends. When the owner has switched it on, the ended chat is first handed to the API, which keeps it for 30 days without anything that says whose it was, unless the visitor said no (Joe, 2026-12-29; `docs/spec-visitor-questions.md`). `POST /demo/chat/{turn_id}/stop` ends a running answer.
- An action asked for in the chat waits up to 40 seconds for its result; after that the answer says that the work goes on.
- The console's assistant and this chat share the facts and the model's wiring (package `support/`). The console's tools are not in this process.
- The monthly limit of the workspace is US$70, not 50 (`docs/spec-support-agent.md`, D16).
- Not measured yet: the cost and the delay of real conversations. Both are recorded here before the chat is turned on.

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

## Addition of 2026-12-27: a waiting line, 10 minutes, and the real console

Rev 3. It takes in the security review of PR 318 ([review comments](https://github.com/more-than-code/bot-control-plane/pull/318#issuecomment-8110834271)). Where an approved part differs from the text above, it wins. **Part A was approved by Joe on 2026-12-27** (decision card "Approve the waiting line and 10 minute visits for the demo's first version?", answer "Yes, in the first version"). **So was Part B** (decision card "Approve letting demo visitors see their own project in the real console?", answer "Yes, view only"); it is built after the first version opens. They are two separate requirements, built separately:

- **Part A**, the waiting line and the 10 minute visit: `DEF-20261227-public-demo-10-minutes-a-visit-and-a-wai-eprp`. Tier 3 as a user-visible flow; only `demo/` changes.
- **Part B**, the visitor's own project in the real console: `DEF-20261227-public-demo-visitors-see-their-own-proje-p1ld`. Tier 3: a new kind of token (oauth-v1 v1.7, api-v1 v1.127, migration 0079; the numbers first reserved here, v1.117 and 0073, stayed unused).

Joe's words, 2026-12-27 (by voice, so some may be misheard):

- "So since user want to use a demo to see what created in the console, so they have to log in with the provided account." and "so one login should lock out the others."
- "we have a queue there if it's full, so the visitor have to wait"
- "Since we will give a user 10 minutes, so if 10 minutes is out, they have to they will be just kicked out of the room. So if he want to use, they have to rejoin the queue."
- "Yeah, the countdown could be reused the announcement." (the strip at the top of the page from `docs/spec-announcements.md`, PR 310)

### Part A: the waiting line and the 10 minute visit

**Today.** When all 12 seats are taken the page says so, shows the film, and waits; whoever presses first gets the next seat. A visit lasts 20 minutes (D3), and the time left is a small "12:34 left" beside the page title. The visit already ends by itself and the seat is cleaned.

| # | Question | Proposal |
|---|---|---|
| A1 | Length of a visit | **10 minutes** instead of 20 (Joe). No extension. |
| A2 | Visits a day per address | **10** instead of 5, so the time a person may use in a day stays the same and going again works. |
| A3 | New visits an hour, all together | **90** instead of 60: 12 seats of 10 minutes can start 72 an hour. |
| A4 | Who is next | First come, first served. While anyone waits, a new visitor joins the end even if a seat is just free. |
| A5 | How a place is held | The page asks for its state, every 3 seconds when shown and about every 15 seconds in a hidden tab. A place with no request for **90 seconds** is given up. Shorter would drop people who only switched tabs: browsers slow a hidden tab to one request a minute. |
| A6 | A seat comes free | It is held for the first in line for **60 seconds**, with a button "Start the demo" and the tab title "Your turn". Not pressed in time: the place is gone and the next person is asked. |
| A7 | Human check | Once, when joining. Taking the offered seat needs only the button, so nobody loses a turn to a slow check. |
| A8 | Length of the line | At most **36**, about half an hour. Beyond that the page says the line is full and shows the film. |
| A9 | Places per address | One, seat or place, as today for a seat. People behind one office address share it. |

**What the visitor sees while waiting:** "You are number 4 in line. About 6 minutes.", "Leave the line", and the film. The time is worked out from when the seats end, plus one minute each for cleaning, rounded up; people who leave early make it shorter. It is a rough guide and the page says "about".

**The tone** (Joe, 2026-12-27: "the wording should be user friendly. Just like in the gaming … So let the waiting more entertainment", "Not just plain languages. Which will be boring."): the waiting room reads like a game's loading screen. Beside the plain place and time, a robot and a joke that changes every 6 seconds, such as "Polishing the rollback button. It gets pressed a lot." The seats are "rooms" there. The jokes promise nothing, are not read out by a screen reader, and stand still for people who ask for less motion. The list is `demo/web/src/lib/waiting.ts`, its words the `wait_` texts of `demo/web/src/lib/i18n/`, written anew in each language.

**The countdown** is the announcement strip: one line across the top of the page, over everything the visitor does.

| Moment | Strip |
|---|---|
| Running | Calm look: "Your demo ends in 7:32", and **End demo** |
| 2 minutes left | Warning look and icon: "Less than 2 minutes left." and **Create your account** (new tab) |
| Time is up | The strip goes. The page says "Your 10 minutes are up and your app was removed.", with **Create your account** first and **Go again** second |

"Create your account" opens `https://console.deploybot.dev/signup`. "Go again" joins the line; with nobody waiting it starts at once. A visitor who pressed **End demo** sees the same page with "Your demo has ended". A screen reader hears the two-minute warning and the end, not every second.

**For now** (2026-12-28) the demo page and the console show the countdown in the kit's plain notice; the strip replaces it once the kit has it.

**Product Kit.** The strip is the kit's to build, and the kit does not have it (`DEF-20261227-announcement-banner-for-the-app-shell-do-u5s7`, on hold with the announcements). A note there asks for what the countdown needs: the plain strip without the announcement rules (a calm and a warning look, text that changes, one action, no close button). The announcement feature itself stays on hold. Until the kit releases it, the visit keeps today's "7:32 left" beside the title, and the two-minute warning uses the kit's `notice`, which is in use here. So Part A does not wait for the kit.

**Routes of the demo app** (its own, not api-v1):

| Route | Change |
|---|---|
| `POST /demo/session` | Without a seat to give, or with people waiting: takes a place and sets the same cookie, answers 202 with `line`. From a visitor whose turn it is: takes the held seat, no Turnstile token. `no_seat` is replaced by `line_full`; `no_place` answers a call without a token when no seat is held for the visitor any more. |
| `GET /demo/state` | Gains `line`: null, or `{"place", "about_seconds", "offer_seconds"}`; `offer_seconds` is null until it is the visitor's turn. `free` is false while anyone waits. |
| `POST /demo/end` | Also leaves the line. |

A place is a random secret in the `__Host-` cookie, as a seat is, and becomes the seat's session when the seat is taken, with a new secret. Joins count against a limit of their own for each address (`DEMO_JOINS_HOUR`, a setting since 2026-12-29), so joining and leaving can't be used to hammer the human check; a visit counts (A2, A3) when the seat is taken. The limits turn people away only when they join: whoever is in line still gets their seat if the hourly total fills up meanwhile, which the line's length bounds.

The seats' app addresses are on the same site as the demo page, so SameSite alone does not stop a request from there: every POST of the demo keeps the kit's `writecheck`, which also checks `Origin`.

The line lives in memory beside the seats. A restart empties it; the page then says that the place is gone and offers to join again. Closing the demo empties it too.

**Fit with the rest.** An action still running at 10 minutes finishes before the seat is cleaned, as today. The chat's limits per visit (step 2) stay. Part A changes no contract, migration or setting.

**In the first version?** Yes, this is recommended. It is small and stays inside `demo/`, the demo server has never been started, and changing 20 to 10 minutes after opening would be a visible change. It needs one server release before the demo opens.

**Rollback:** the previous server image. Nothing is stored.

**Acceptance, Part A**

1. With 12 seats taken, visitors 13 and 14 get places 1 and 2 and a time. When a seat ends, 13 is offered it, not 14 and not a newcomer.
2. An offer left for 60 seconds goes to the next in line. A closed page loses its place within 90 seconds; a tab in the background for 10 minutes keeps it.
3. Two requests at once for the same offered seat start one visit.
4. At 10:00 the visitor is out, their buttons answer `no_session`, their app's address stops answering once the seat is clean, and the page offers the account and the line.
5. The five-step story fits in 10 minutes, measured on the real demo VM before opening. If it takes more than 7, the story is shortened, not the visit lengthened.
6. The 37th person waiting gets `line_full`; a second place from one address is refused with `has_seat`.
7. A phone at 390 by 844 shows place, time and film without sideways scrolling, in light and dark.

**Tests, Part A:** the line with a fake clock (order, lapse, offer, expiry, cap, one per address, estimate, restart, closed), the race in 3, every route with a place's cookie where a seat's is needed (refused), every POST with another origin, a seat's app address included (refused), and the page's states. Texts that say 20 minutes change in the same pull request: `demo/README.md`, `demo/run.go`, the start page.

### Part B: your own project in the real console

Changed while building the demo app (2026-12-28), none of it something a visitor may do or see: the demo page's files stay under `/_app`, services come from the demo app's own copy, and the bell's reads are refused, since the console does not ask for them in the demo. `DEMO_CONSOLE` is off unless it is `true`.

**What the visitor gets.** A button **Open in the console** on the demo page. It opens the real Deploybot console, in a new tab, at the visitor's own project: the app, its state, health, address, logs and deploy history, following what the visitor does on the demo page. The same countdown strip is on top, with "View only" and a way back. When the visit ends, the console closes with it.

**The provided login.** Each of the 12 spots is its own login, made for the visitor when they start and gone when they leave. One visitor holds it, so nobody else is in that spot at the same time, and it is empty for the next. There is no user name or password to type: a password shown to one visitor would still work for them, and anyone they send it to, after their turn.

| # | Question | Proposal |
|---|---|---|
| B1 | How the visitor is signed in | By the seat's own cookie on `demo.deploybot.dev`. **The demo app serves the console itself**, so there is no session on `console.deploybot.dev`, no new way to sign in there, and no clash with a visitor who has an account of their own. |
| B2 | View only, or may they act | **View only.** What a visitor may do is the demo page's five buttons. The console's own controls (images, commands, env values, addresses, members) are wide, and each would have to be proved safe for strangers. Seeing the real console follow the buttons answers what Joe asked for. |
| B3 | Which pages | The project's **Catalog & services** page with its logs and deploy history. Not: Members (it shows real people's email addresses), Hosts (it shows the policy and every seat's processes), Settings, env sets, files, registries, databases, organization and account pages. |
| B4 | Where the data comes from | The real API, through a new weak token (B5). The demo app passes on a short list of reads and refuses the rest. |
| B5 | The token | A new kind, `project_view`: one project, reads only, 5 minutes. It is weaker than what the demo account already holds. |

**How a page is served**

1. The console build is already in the server image. The demo app serves it for `/projects/{id}` only, and only to a browser whose cookie holds a seat of that project; anything else goes to the demo's start page. Both builds use `/_app` for their files; the demo app looks in the demo page's build first and then in the console's. File names there carry a hash of their content, so two different files never share a name. Each page keeps its own content security policy; the console's has no outside script.
2. The console asks `/v1/…` on its own origin, as always. The demo app answers only this list, by exact method and path, with the seat's project and the one entry of that project; the ids in the path must match and are never passed on as typed:

| Request | Answer |
|---|---|
| `GET /v1/me` | Made up by the demo app: "Demo visitor", no email, no organization, one project with the role `viewer`, and `demo` (below) |
| `GET /v1/projects/{id}` | From the API, listed fields only |
| `GET /v1/projects/{id}/hosts` | The demo's one host. From the API: id, name and status only. No policy, access, machine data or other projects |
| `GET /v1/projects/{id}/catalog`, `…/routes` | From the API, listed fields only, `my_actions` = `logs`, `status` |
| `GET /v1/projects/{id}/services` | From the demo app's copy that the demo page uses, so both pages say the same |
| `GET …/catalog/{name}/deploys`, `…/deploys/{deploy_id}` | From the API; who deployed is always "Deploybot Demo" |
| `POST …/catalog/{name}/status`, `…/logs` | From the demo app's copy that the demo page uses, so the console adds no load on the host |
| Everything else, the bell's reads and every write included | 404 `not_found`, and never reaches the API |

   Answers are **built from listed fields**, never the API's answer with some removed: a field added to the API later stays out until someone adds it here. User ids are replaced by one fixed id. Reads are kept for 5 seconds **per visit**, not per project: the copy belongs to the seat's session and is dropped when it ends, so the next visitor never gets it. They count toward the 120 requests a minute per address.
3. `demo` in `/v1/me` is `{"ends_in_seconds", "back_url"}`. With it the console shows the strip, hides the account menu, the bell, search and the tabs of B3, and shows links to pages it can't open as plain text. The real API never sends it. `back_url` must be a path on the page's own origin, starting with one `/`; anything else is ignored, and so is all of `demo` when the console is not on the demo's origin. The console learns that from a `meta` tag the demo app puts in the page it serves (no script, so the page's policy stays as it is), not from `/v1/me`.
4. When the seat ends, is given back or runs out, the next request answers 401 and the console goes to the demo's end page. The cookie is checked on every request, so an old tab can't see the next visitor's project.

**The weak token.** The demo app now has a token that works only at the MCP server. MCP answers are not in the shape the console reads, and rebuilding them would drift from the console. So the token exchange (oauth-v1 §4.3) gains a second use:

- A client **named in a server setting** may exchange its own live `mcp_access` token for a `project_view` token for one named project. The setting, `BOT_API_PROJECT_VIEW_CLIENTS`, is empty by default and on us1 holds the demo's client id, which is not a secret. Anyone can register a client, so without this list every agent would get a new door to the API. The user's role in that project is checked when the token is made.
- The token holds one project, is always the role `viewer` whatever the user's role, has no organization or host role, lasts 5 minutes, can't be refreshed or exchanged again, and ends with the grant.
- **Refused wherever a session is read, except on the marked reads.** The token is stored under a hash of its own (SHA-512/256 of `project_view:` and the token), which only the marked routes look up. Every other reader takes the SHA-256 of what it was sent and finds nothing: the rest of `/v1`, the console's cookie and `/auth`, `/oauth`, the device routes, the agent socket, the MCP server, and **any older server version**. This matters because today's code takes a kind it doesn't know for a full console session. It is accepted as a bearer only, never as a cookie. (Corrected while building, 2026-12-28: the approved text said "the hash of `project_view:` and the token". With the usual SHA-256, whoever holds the token could send `project_view:` and the token as the bearer, and an older server would have found the session. With another hash function nothing can be sent that matches.)
- `route()` makes that lookup before the handler, only for a marked route. A mark is allowed only on a route that a delegated session may already read and that carries a project id, which must be the token's own. So it can never read more than an agent of the same person can today.
- Each exchange writes one audit row with the client and the project, never the token.

The browser never gets this token. Like the rest of the demo's keys it stays in the demo app's memory, and is never logged.

**Contracts (before and after)**

| Contract | Before | After |
|---|---|---|
| oauth-v1 v1.7, §4.3 | Exchange only for `bot-mcp-server`; other clients get `unauthorized_client` | Also a client named in `BOT_API_PROJECT_VIEW_CLIENTS`, with `client_id`, `scope=project_view`, `project_id`, `resource` = the API's origin, and a `subject_token` issued to that same client. Someone else's token, a project without a role, or an ended grant: `invalid_grant`. Any other client, or a call without the scope: `unauthorized_client`, as today. Counted in the per-IP limit |
| api-v1 v1.127 | Kinds `console` and `api_delegated` | Also `project_view`, only on the reads above that go to the API (project, hosts, catalog, services, routes, and the two deploy reads). For another project `not_found`. Everywhere else the answer for a token that does not exist, which is `unauthorized` |
| api-v1 v1.127, `/v1/me` | | `demo` is a reserved field that only the demo app sends |
| Migration 0079 | `sessions_kind_chk` with five kinds | A sixth, `project_view`, and `app.sessions.project_id` (null; deleted with the project), required for that kind and forbidden for the others |

Existing clients see no difference. The build reads the numbers again before it starts.

**What could go wrong, for the security review**

| Risk | What stops it |
|---|---|
| A visitor reaches another seat, project or host | The project comes from the cookie on the server. The API checks again: the token is for one project. |
| A visitor changes something through the console | No write is on the list; the token can't write either. |
| Real people's data leaks (members, ids, host policy) | Members is not served; listed fields only; one fixed id. A test puts marker values in every field of the API's answers and looks for them in what the browser gets. |
| The new kind is taken for a full session somewhere, also by an older server | Only the marked routes can find the token (its own hash). Tested over every registered route. |
| A stolen `project_view` token | One project, viewer, 5 minutes. The demo's projects hold no secret. |
| A stranger's page frames or drives the console | `frame-ancestors 'none'`, the `__Host-`, SameSite=Strict cookie, and no write under `/v1`. Since Part C the console also has the five actions, the end of the visit and the chat: each needs the write check, which accepts only the demo's own origin, besides the cookie. |
| A visitor takes it for their own account | "View only" and the countdown on every page, and no account menu. |
| Next visitor sees the last one's history | Deploy history stays in the project. The demo app shows only deploys and log lines from the start of this visit. |

**Alternatives considered**

- *A real session on `console.deploybot.dev` for the visitor.* Anonymous sessions beside customers' ones on the live console, and a visitor with an account would be signed out of it.
- *A user name and password per spot, changed after each visit.* What Joe's words say most directly. Same drawback, plus 12 accounts with real sign-in, and passwords to reset every 10 minutes. The spot already is the login.
- *Filling the console from MCP answers.* No contract change, but a second copy of the API's shapes to keep in step.
- *Letting the visitor act in the console.* Possible later, one control at a time, if visitors ask.

**Order and rollback.** Part B comes after the first version is open and does not hold it up. Its strip needs the kit's release (u5s7), as no local copy is allowed. Pull requests: the token (contracts, migration, API); the console's demo mode; the demo app. Taking `DEMO_CONSOLE=true` out of the demo's env set turns the button and the pages off. Rolling back the API: put the older one back, then run the down file, which deletes the sessions of that kind and the column. An older API can't find such a token, so no order or wait is needed for safety; turning the demo's console off first only avoids errors there.

**Acceptance, Part B**

1. A visitor opens the console from the demo page, sees version 1 running, deploys version 2 on the demo page and sees it in the console within 15 seconds. No sign-in page appears.
2. A second browser gets the start page at the same address. After the visit, the first one's open console tab shows nothing of the next visit, and the next visitor sees nothing of the last one, also in the first 5 seconds.
3. Every `/v1` path outside the list answers 404 from the demo app and causes no call to the API.
4. With a `project_view` token, as a bearer or as the console's cookie, every registered route of the server outside the marked ones (`/v1`, `/auth`, `/oauth`, the agent socket, MCP) is refused as for an unknown token, and the marked ones are refused for another project, also one the same user may read.
5. No answer to the browser holds an email address, a user id, another project's name or a host's policy.
6. A person signed in at `console.deploybot.dev` stays signed in there, and the demo's console never shows their projects.
7. Phone check at 390 by 844, light and dark, in all three languages.

**Tests, Part B:** the route table test (4) that fails when a new route is marked without a project id; the route walk over every registered route, not only `/v1`; the code of the release before, which looks up the bare hash, finds no session; exchange by a client not in the setting and with an empty setting, with another client's token, an ended grant, a refresh token and no role; the migration up, down and up; the marker test (5); the list by method and path; a seat that ends between two requests; the console's demo mode, and `demo` with an outside or `javascript:` address (ignored).

### Part C: more of the real console

**Rev 2, 2026-12-29, adds deploying from the console (C9 to C11, and the words in C7), and changes the strip (C12).** **Approved by Joe on 2026-12-29** (decision card "Approve deploying from the demo's console, and the new strip?", answer "Approve both"), after the independent security check passed; its six points are written in below. Rev 1 was **approved by Joe on 2026-12-29** (decision card "Approve Hosts, Settings and the assistant in the demo's console?", answer "Approve as written"). Defect Drainer `DEF-20261229-demo-open-the-hosts-and-settings-tabs-in-srkn` (requirement). Tier 3: a user-visible flow. It changes B2 and B3; the rest of Part B stays. No contract version and no migration.

Joe, 2026-12-29: "Apart from the host tab added into that console for demo, any tab else like settings, so to make it more realistic." And: "how about also put that assistant icon in the header of that demo console, so user can chat from that place as well." And: "since we can deploy it from the demo page by clicking buttons or ask the assistant … we should also allow user to deploy the versions from the console, the demo console."

![The Hosts and Settings tabs, and the assistant, in the visitor's console](images/demo-console-tabs.png)

The picture is a sketch: its charts are made up, and the console's own components are used.

**What the visitor gets.** Three tabs, as in the real console: **Hosts**, **Catalog & services** and **Settings**. The button on the demo page still opens Catalog & services.

- **Catalog & services** gets the app's own actions, where the real console has them: **Deploy** opens a form with the three versions (Version 1, Version 2, Broken version), and **Restart**, **Roll back**, **Stop** and **Remove** ask first, as in the real console. The row follows the action until it ends.
- **Hosts** lists the demo's server. Its name opens the host's own page: what it is, where it runs, and its charts for the last hour, 6 hours, 24 hours or 7 days. A visitor's own deploy shows in the charts.
- **Settings** shows the app's variables, one of them a secret whose value stays hidden, and that protection is off.
- **The assistant's icon** in the header opens the demo's own assistant in the console's side panel. It answers questions and does on the visitor's app what the demo page's buttons do, so a visitor can say "deploy version 2" and watch the console change.

| # | Question | Proposal |
|---|---|---|
| C1 | Which project tabs | Hosts and Settings join Catalog & services. **Members** stays closed: it is about real people, and a made-up list shows nothing useful. **Databases** stays closed: it would need a real database and backups for every seat, or invented ones. |
| C2 | Which part of the host's page | **Overview** only, without buttons (snapshot, disk check, agent upgrade), alerts, policy, networks and agent version. The other tabs cover the whole server, so they would show other visitors' apps. |
| C3 | Is what Settings shows real | **Yes.** Each of the 12 seat projects gets an env set `app` that its app really receives: `APP_ENV` = `demo`, `LOG_LEVEL` = `info`, and `API_KEY`, a random value Deploybot makes for each seat, never a real one, which opens nothing. The sample app reads none of them, and never shows or logs an environment value. |
| C4 | Files, registry logins, networks, rename, delete | Not shown. They would be empty cards or buttons that do nothing. |
| C5 | Settings for a viewer | The real console shows Settings to a project's admins only. The demo shows a view-only version, with the line "In a project of your own you can change all of this." |
| C6 | Which assistant | **The one of the demo page**: the same conversation, limits, daily budget, key and five actions. Never the signed-in console's assistant, which has a key, stored chats and tools of its own. |
| C7 | Is it still view only | Everything but the app's five actions is. The strip says: "Your demo project. You can deploy versions of the app; the rest is view only." The assistant can do no more than the same five actions; without the chat's key there is no icon. |
| C8 | Earlier messages | A chat begun on the demo page goes on in the console, and the other way round. The assistant remembers it already; each page shows the earlier messages when it opens or is loaded again (`GET /demo/chat/conversation`, #406). Reading it back needs the seat's cookie, like sending a message, so it is only ever the visitor's own chat. |
| C9 | How the console's actions are sent | **Through the demo page's own `POST /demo/action`**, unchanged: one of five action names and, for a deploy, one of three version names. The same cookie, write check, one action at a time and rate limit. `/v1` still answers no write, and the view-only token still only reads. |
| C10 | Why not the real console's Deploy drawer | It deploys the image that the entry names, and choosing another image is the entry's edit form, with commands, ports, variables and files. That form can't be limited safely to three versions. So the demo has a small form of its own, made of the same Product Kit pieces and put in the same place. |
| C11 | What stays closed | New entries, editing an entry, images by name, addresses, permissions, settings, and every action on the host. They are not shown. |
| C12 | Is "Back to the demo" needed | **No, once the console can do everything the demo page can** (Joe asked, and approved this, on 2026-12-29). The demo page is still open in its own tab. The strip then shows the time left, **Create your account** (a new tab, as on the demo page) and a small **End demo**, which asks first and uses the demo page's own `POST /demo/end`. Until then the link stays and must work: today it does nothing (`DEF-20261229-back-to-the-demo-does-nothing-in-the-dem-to59`). |
| C13 | Keeping visitors' chats | `docs/spec-visitor-questions.md` (#395, approved by Joe on 2026-12-29) keeps them for 30 days. The console's panel shows the same notice and the same button "Don't keep this chat" as the demo page, from Product Kit's chat screen, and the choice covers both pages. |

**Where the data comes from.** The view-only token gets no new read.

| Request | Answer by the demo app |
|---|---|
| `GET /v1/projects/{id}/hosts` | As today, plus when the host was last seen |
| `GET /v1/hosts/{id}`, only the demo's host | Id, name, state, last seen, and the listed specs of the demo page's server card (`docs/spec-host-provider.md`), so never the address, kernel version or policy |
| `GET /v1/hosts/{id}/metrics` | CPU, memory, disk, disk IO, network, load and temperature. `m` must be one of these; the demo app turns `from` and `to` into one of the four ranges and never passes them on. Only the server's own totals, no per-app figures |
| `GET /v1/hosts/{id}/disks` | The main disk and its size |
| `GET /v1/projects/{id}/env-sets` | From a fixed list in the demo app, the same file the seats are set up from. It says that `API_KEY` is a secret with a value. The demo app never holds that value |

- Host readings come through `list_hosts`, `query_metrics` and `host_disk_usage`, the MCP reads that `docs/spec-host-provider.md` already gives the demo server, with its own fixed host. The disk's size is read once a day and what the server is every 10 minutes, for the demo page's card too. The charts are kept for 30 seconds and shared by all visitors, since they are the same for everyone, and are read only while someone looks. The host itself is never asked. The bound for all visitors together is 28 reads in 30 seconds (7 readings in 4 ranges), one at a time for each. Readings and actions share the demo's sign-in, so an action never waits for a reading, and a slow, refused or limited reading never makes an action fail.
- The host's page is a new address of the demo app, served as the project's page is: only with the seat's cookie, only for the demo's host id, and never in a frame.
- Everything else stays 404 and never reaches the API, writes included. Every answer still needs the seat's cookie.
- The chat uses the demo page's own `POST /demo/chat` and its stop, unchanged, with the same cookie and write check. `demo` in `/v1/me` gains `chat`: whether to show the icon. No new route.
- The five actions use `POST /demo/action`, and the page follows a running one with `GET /demo/state`, both the demo page's own. An action begun on one page, or by the assistant, shows as running on the other, and a second one is refused with the demo page's words.
- When a reading fails, the chart says so, as in the real console.

**Console.** In demo mode only: `demoMove` also lets the demo's host page through, the two tabs show, the entry's menu has the five actions, and the parts named in C2 and C4 are left out, not shown as errors. Tabs of the host's page other than Overview are not listed, and a typed address for one opens Overview. The icon and the panel are Product Kit's, as in the real console, but with a session of their own: links to My chats and Help, report cards and prepared changes are left out. When an answer that did something ends, the page reads itself again at once. The real console does not change. New texts in English, Simplified and Traditional Chinese.

**Setup, once.** An agent makes the env set in the 12 seat projects and adds it to their entry `app`, over MCP, after Joe's yes. It asks nothing of the VM. This comes before the new demo version, so that Settings is true from its first minute. `demo/entries/seat.json` holds the same.

**Order.** After the server card of `docs/spec-host-provider.md`, which brings the readings and Product Kit's host card; the pull request that adds a read also adds it to the tool list in `demo/README.md`. Settings does not need it and can go first. First the fix of the link "Back to the demo", by itself. Then four pull requests: the actions with the new strip, Settings, the assistant, then Hosts. They go out with a normal server release.

**Rollback.** The older server image. The env sets do no harm.

**Alternatives**

- *Give the view-only token more reads.* Its rule is project reads only; host pages are outside it, and the demo server can read these figures without it.
- *Let the visitor change a variable and see it in the app.* The most convincing of all, but it lets a stranger's text into Deploybot. A choice between fixed values would be safe; worth a look if visitors open Settings often.
- *Answer the real console's `/v1` writes in the demo app.* The real drawer would then work, but the demo app would have to read and refuse much wider requests. Three version names are easier to keep safe.
- *Members with only "Demo visitor" in it.* Easy, but it teaches nothing.

**Acceptance, Part C**

1. From the demo page a visitor opens Hosts, the host's page and Settings, with no error and no dead button, at 390 by 844 and on a computer, in light and dark, in all three languages.
2. A deploy on the demo page shows in the host's charts within two minutes.
3. No answer holds an address, kernel version, policy, another project's name, a person or a secret's value. The marker test of Part B covers the new answers.
4. Another host's id, an unknown `m` and an odd range are refused or replaced by a listed range, without a call to the API.
5. "Deploy version 2" typed in the console's chat deploys the visitor's own app, and the open page shows it without a reload. Messages sent on both pages count together. When the visit ends, the chat ends on both. While chats are kept, both pages show the notice and the button, and a "no" on one counts on both.
6. Each of the five actions works from the console and shows on the demo page, and the broken version is put back by itself, as on the demo page. Two actions at once: one runs. An unknown action or version is refused.
7. "Back to the demo" opens the demo page for as long as it is there. After C12, "End demo" ends the visit on both pages, and "Create your account" leaves the visit running.
8. No request goes to the signed-in assistant's routes, and `/v1` still answers no write.
9. What Settings lists is what the seat's entry really has.
10. The real console looks and works as before.

**Tests, Part C:** the list by method and path, the host's page included; the marker test, with the variables' names and a marker value in it; the sample app's pages, health answer and logs hold no environment value; the actions, the end of the visit and the chat refused from any origin but the demo's own; an action while readings are slow or refused; one shared read for many visitors, none without one; a seat that ends between two requests; the fixed list equal to `demo/entries/seat.json`; the console's tabs, moves, actions and assistant with and without demo mode; the chat off.

## Open questions for the build

1. Whether the hourly reset needs anything on the VM to clear old images, beyond what the host check already reports.
