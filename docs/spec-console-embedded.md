# The console served by the API (one binary, no Node)

Status: rev 1, approved by Joe 2026-12-01 ("yes", all six recommendations,
D1–D6 as marked). §12 holds amendments: A1–A3, found while building PR 2,
narrow the design and change no decision; A4–A6 record how PR 3 (#60) departed
from §4.4 and §9, which Joe accepted on 2026-12-01 when #60 merged, on the
condition that they are written here. A7 is a further departure, made in PR 4;
Joe chose it on 2026-12-01 ("Reuse the code (A7)"). A8 (PR 7a) splits PR 7 and renames
the theme cookie D6 names, because the old one is HttpOnly. A9 (PR 7b) records how
the static switch departs from §4.2, §4.4, §9 and D5. A10 (PR 8) records
how the release change departs from §4.3, §4.5 and §9. Tier 3: it changes the api-v1
contract (cookie sessions on `/v1`, new browser routes), the release images and
a user-visible flow (sign-in). api-v1 **v1.65** (v1.64 is claimed by PR #56,
the database backup job). No migration, no agent-protocol change, no bot-agent
change, no MCP change.

Joe's direction (project thread "Judge serving the console from the API",
2026-12-01): Defect Drainer already serves its UI as a static app embedded in
its Go binary, and Skill Forge is moving the same way; he asked whether
Deploybot should do the same. The thread's judgment was yes, with the
conditions in §3 built in; Joe answered "Drive it" (draft it).

## 1. Problem

Deploybot's server side is two programs in two images:

- `deploybot-server` (Go, distroless): the API, the MCP server, migrations;
- `deploybot-console` (SvelteKit 2 with `@sveltejs/adapter-node`, on
  `node:24-bookworm-slim`): a backend-for-frontend (BFF). The browser never
  calls the API. Server loads and form actions do, with
  `Authorization: Bearer <bot_session cookie>`.

That costs us:

- two images to build, check (`scripts/check-images.sh`), push and pin by
  digest, and a fourth production deploy step (migrate → api → mcp →
  **console**), with a window where the console and the API are different
  versions;
- a Node runtime on us1 (heap capped at 160 MB, plus a `node` healthcheck that
  starts a ~40 MB process every 30 s) on a small OpenVZ host;
- a self-hosted Deploybot that needs Node next to Go;
- about 8.5k lines of server-side TypeScript (`hooks.server.ts`, 18
  `+page.server.ts`, 7 `+server.ts`, 6k lines in `src/lib/server/`) that mostly
  reshape what `/v1` already returns.

Joe's other products (Defect Drainer, Skill Forge) ship one Go binary with
the UI embedded. Deploybot is the odd one out.

## 2. Goal

One binary and one image. `deploybot-server api` serves the console as static
files embedded with `go:embed`, and the browser calls `/v1` on the same origin
with an HttpOnly session cookie. Production deploys become migrate → api → mcp.
The console looks and behaves the same: same pages, URLs, components, tokens
and deep links (`console_url` from MCP keeps working unchanged).

Not goals: a redesign, a new UI framework, changes to MCP, the agent or the
public site (deploybot-site, already separate).

## 3. Decisions for Joe (recommended marked ★)

- **D1, framework.** ★ A: keep SvelteKit and Svelte 5, switch to
  `@sveltejs/adapter-static` with `ssr = false` and a single fallback page
  (`200.html`). Routes, layouts, components, `$lib` and the tests of pure
  modules stay. B: drop SvelteKit for plain Vite + Svelte and a client router:
  more rewriting for no gain.
- **D2, origin.** ★ A: the API process answers both hostnames. Caddy sends
  `console.deploybot.dev` to the API port (8190) as well; on the console host
  the API serves the embedded files plus `/v1` and the browser routes (§4.2).
  `BOT_API_PUBLIC_ORIGIN` (the API host, OAuth issuer, agent websocket) is
  unchanged. B: serve the console under a path of the API host
  (`api…/console/`): changes every console URL, deep link and OAuth redirect.
- **D3, session transport.** ★ A: the API sets and reads the existing
  `bot_session` cookie (HttpOnly, SameSite=Lax, Path=/, host-only, Secure on
  https, 7 days), same name and token format as today, so a rollback to the
  Node console keeps everyone signed in. JavaScript never sees the token.
  B: the browser keeps a bearer token in storage: any XSS steals the session.
  Refused.
- **D4, CSRF.** ★ A: a cookie-authenticated `/v1` request that changes
  anything (POST, PUT, PATCH, DELETE) must carry header
  `X-Deploybot-Console: 1` **and** an `Origin` equal to
  `BOT_API_CONSOLE_ORIGIN`, and must not carry `Sec-Fetch-Site: cross-site`
  or `same-site`. The custom header forces a CORS preflight, which the API never
  approves (no CORS headers at all). Any failure is `403 forbidden`
  (`csrf`), audited like `delegated.denied`. B: double-submit token: more state
  for the same protection.
- **D5, cutover.** ★ A: build the embedded console alongside the Node console.
  The API serves it only when `BOT_API_CONSOLE_EMBED=on`. Ops tries it on a
  second hostname, then switches Caddy for `console.deploybot.dev`. The Node
  image is still built for one release as the way back, then removed. B: one
  big switch in a single release: no way back without a full rollback.
- **D6, theme and time zone.** ★ A: `bot_theme` and `bot_tz` become plain
  cookies written by the browser (not HttpOnly; they are preferences, not
  secrets). The inline script in the static `index.html` reads `bot_theme`
  before paint, as it already does for `system`. `POST /theme` goes away.
  B: keep a server route for them: no reason once there is no SSR.

## 4. Changes

### 4.1 API: cookie sessions (`api/internal/api`)

- `Authenticate` takes the bearer from `Authorization` as today; when that
  header is absent **and** the request's host is the console host
  (`BOT_API_CONSOLE_ORIGIN`), it reads the `bot_session` cookie. Never both: a
  request with a header ignores cookies.
- A cookie session must be kind `console`; any other kind is `unauthorized`.
  So a cookie can never act as an MCP or delegated session, and every
  `delegated*` policy keeps meaning what it means now.
- The CSRF rule (D4) runs before the route, for cookie-authenticated
  mutating requests only. Bearer callers (CLI, MCP, tests) are unchanged.
- `rejectMCPAudience` and `rejectDelegated` keep reading only the header.
- Client address: the TCP peer, or `X-Forwarded-For` from
  `BOT_API_TRUSTED_PROXY` (Caddy), as today (`auth_http.go` `clientIP`). The
  BFF hop that set it is gone.

### 4.2 API: browser routes on the console host

New routes, served only on the console host and only when the embed is on.
They are what the console's `+server.ts` and sign-in actions do today:

| Route | Does |
|---|---|
| `POST /auth/signin` (`next`) | Calls the Google start, sets `bot_oauth` (`state`, `next`; 10 min, Lax, HttpOnly), answers `{authorize_url}` (the API builds it, so the console's `BOT_API_OAUTH_AUTHORIZE_HOSTS` check is not needed). CSRF rule applies. |
| `GET /auth/google/callback` | Checks `state` against `bot_oauth` (constant time), deletes it, exchanges the code (`redirect_uri` = console origin), sets `bot_session`, 303 to the safe `next`. Errors: a plain 400 page, never API text. |
| `POST /auth/signout` | Revokes the session (`/v1/auth/signout`), clears the cookie. Works when `/v1/me` is down. |
| everything else that is not `/v1`, `/oauth` (but `GET /oauth/consent` is the console's page, §12 A9), `/agent`, `/hooks`, `/health` | The embedded files: `/_app/immutable/*` with `cache-control: public, max-age=31536000, immutable`; any other path is the fallback page with `no-store`. |

The existing token-returning routes (`POST /v1/auth/google/callback` and
the rest) stay unchanged while the Node console still exists (D5), and are
reviewed for removal with it.

Headers on every console-host response: `x-content-type-options: nosniff`,
`x-frame-options: DENY`, `referrer-policy: same-origin` (§12 A1), and on
HTML a `content-security-policy` (§12 A3; the script hashes come from the
build's `<meta>` policy, SvelteKit `kit.csp` in `hash` mode). Pages
the Node console marks `noindex` keep the meta tag in the static page.

### 4.3 Embedding (`console/` and a new `api/internal/consoleui`)

- `pnpm build` writes `console/build/`. A new package
  `api/internal/consoleui` embeds `dist/` with `//go:embed all:dist`.
- `dist/` holds only a committed placeholder `index.html` ("The console was
  not built into this binary."), so `go build ./...`, `go vet` and
  `go test ./...` keep working on a fresh checkout with no Node. The release
  build, the Dockerfile and `scripts/build-console-embed.sh` copy
  `console/build/` into `dist/` before `go build`; `.gitignore` keeps
  everything else in `dist/` out of git.
- Reproducible: `SOURCE_DATE_EPOCH` already fixes SvelteKit's version name;
  the release gate "linux build twice and `cmp`-equal" now covers the console
  too, because it is inside the binary.

### 4.4 Console port (`console/src`)

- `svelte.config.js`: `adapter-static` (`fallback: '200.html'`), `ssr = false`
  in the root layout, `kit.csp` hash mode. Remove `adapter-node` and
  `hooks.server.ts`.
- Each `+page.server.ts` `load` becomes `+page.ts` calling `/v1` through one
  client module, `src/lib/api.ts` (fetch with the CSRF header, the error
  envelope, `401` → `/signin?next=`, the same messages `ApiError` shows now).
- Each form action becomes a function in `src/lib/actions/`, registered by
  route in `src/lib/client-actions.ts`; components keep `use:enhance` with
  `?/name`, imported from `$lib/forms`, which runs the registered function
  (A5). The shaping,
  validation and redaction helpers in `src/lib/server/` move to `src/lib/` as
  they are (they are pure); `present`/`redact` stay, because API messages are
  still clipped and redacted before display.
- Streaming (`{#await}` on promises from a server load) stays: a `+page.ts`
  can return promises the same way.
- The public `(site)` route group and `src/lib/site/`, `src/lib/legal/` are
  removed: deploybot.dev is served from deploybot-site since 2026-11-29 (PR
  #54) and Caddy already 301s the console host's copies. The `AGENTS.md` line
  "until the cutover the console still serves the same pages" goes with them.
- Rules that change, in `AGENTS.md` and `console/docs/design.md`: "the browser
  never calls the API; server loads and form actions do" becomes "the browser
  calls `/v1` on its own origin through `src/lib/api.ts` with the session
  cookie; it never holds a token". Every other console rule stays (tokens,
  components, `ui/**`, colour literals, `components-reuse.test.ts`).
- Dev: `pnpm dev` proxies `/v1` and `/auth` to a local API (Vite
  `server.proxy`, target from `BOT_API_URL`), still on 5180.

### 4.5 Release and deploy

- `build/docker/server.Dockerfile` gains a Node build stage (pinned like
  today's console image) that builds the console and copies it into `dist/`
  before the Go stage. The final image stays distroless and non-root.
- After the one-release overlap (D5): delete `build/docker/console.Dockerfile`,
  the console image from `release.yml` and `scripts/check-images.sh`, and the
  `bot-console-<tag>.tar.gz` bundle. These are `.github/workflows/` and
  release-script changes, so they go in their own reviewed PR.
- Production: the console catalog entry on us1 is removed after the cutover;
  deploys become migrate → api → mcp. The api entry's memory budget grows by
  the embedded files (a few MB), not by a Node heap.
- Ops (Joe's yes, outside the backup window): add `BOT_API_CONSOLE_EMBED=on`
  to the api env file, a Caddy block for a trial hostname, then switch
  `console.deploybot.dev` to port 8190.

### 4.6 Docs

`api/README.md` (new settings, browser routes), `api/docs/design.md` (auth:
cookie sessions and CSRF, a new decision replacing D6's BFF rule),
`console/README.md` and `console/docs/design.md` (§4.4), `docs/containers.md`
(one image), `README.md` (self-hosting is one binary), `CHANGELOG.md` (one
plain bullet: the console now ships inside the server; nothing changes for
users), and one sentence in `docs/contract-status.md`.

## 5. Contract diff (api-v1 v1.65)

| Surface | Before | After |
|---|---|---|
| `/v1` auth | `Authorization: Bearer` only | Also the `bot_session` cookie, on the console host only, for `console` sessions only, without a header |
| `/v1` writes | No CSRF rule (bearer only) | Cookie-authenticated writes need `X-Deploybot-Console: 1`, `Origin` = console origin, and no cross-site `Sec-Fetch-Site`; else `403 forbidden` |
| Browser routes | In the Node console | `POST /auth/signin`, `GET /auth/google/callback`, `POST /auth/signout` on the API, console host only (§12 A2) |
| Console files | Node server | `GET /*` fallback on the console host from the embedded build |
| Settings | — | `BOT_API_CONSOLE_EMBED` (`on`/`off`, default `off` during the overlap, `on` after) |
| Unchanged | | Every `/v1` route, body and code; `/oauth/*`; `/agent/v1/ws`; MCP; `console_url` links; cookie names and attributes |

## 6. Security

- The session token stays HttpOnly and is never in JavaScript, storage or a
  URL, as today.
- New risk: cookies now authorize `/v1` writes. The CSRF rule (D4) is the
  control. Tests cover a cross-site form post, a `fetch` without the header,
  a wrong `Origin`, a missing `Origin`, and a bearer request (unaffected).
- A cookie on the API host is never read (host check), so a page on another
  hostname that Caddy routes to the API cannot ride the session.
- XSS impact is unchanged: in the BFF a script on the page can already post
  forms as the user. The CSP becomes stricter than today (hashes, no
  `unsafe-inline`).
- The API now serves static files: only from the embedded FS (no disk path),
  no directory listings, no `..`, fixed content types.
- Secret flows (fill value, fill file, reveal once) now travel browser → API
  directly over TLS instead of through the BFF. The API already answers them
  `no-store`; nothing is logged.

## 7. Alternatives considered

- **Keep the Node BFF.** Works, and costs the two images, the fourth deploy
  step and Node on every self-host for good.
- **Embed the Node console's build into a Go reverse proxy.** Still needs
  Node at run time.
- **A Go BFF (server-side templates).** Rewrites the whole UI.

## 8. Rollback

During the overlap: point Caddy back at the Node console image (kept one
release) and set `BOT_API_CONSOLE_EMBED=off`. Same cookie, so nobody is signed
out. After the Node image is removed: roll the api entry back to the last
release that still had it, or rebuild that console image from its tag.

## 9. Work plan (PRs into dev)

1. This spec.
2. API: cookie sessions, CSRF, browser routes, `BOT_API_CONSOLE_EMBED`, the
   placeholder embed (§4.1–4.3). Go tests only.
3. Console (#60, merged): `src/lib/api.ts`, `$lib/forms` and the client
   action registry (A5), the Node `/v1` pass-through (A4), the pure modules
   out of `lib/server`, and the projects list and Connected apps pages.
4. Console: the project page (the largest: about 940 lines of actions), and
   these amendments.
5. Console: hosts and orgs pages.
6. Console, in three PRs (A6). 6a: the request pages (fill, fill-file,
   connect, invite, device, OAuth consent) and open requests. 6b: removes
   `(site)`; What's new and the bell (notifications) in the browser. 6c: the
   GitHub callback page (A2), with Connect GitHub and the connect page's
   Continue in the browser.
7. Console, in two PRs (A8). 7a: the Hosts tabs' host-list re-read, the
   agent upgrade (start and poll) and the config-file apply poll in the
   browser, replacing the Node JSON routes `hosts.json`, `agent-upgrade` and
   `file-applies`; the theme switch writes its own cookie (D6, renamed, A8)
   and `/theme` goes. 7b: the shell (layout data from `/v1/me` in the
   browser), sign-in and sign-out, with the static adapter (`ssr = false`,
   `kit.csp`); then remove `adapter-node`, `hooks.server.ts`, the
   pass-through and `src/lib/server`; the API serves `GET /oauth/consent`
   as the console page (A9).
8. Server image builds the console in (Dockerfile; `release.yml` keeps both
   images for the overlap). Tier 3, reviewed.
9. Ops cutover (Caddy), then one release later: remove the console image,
   its checks and bundle (Tier 3, reviewed).

PRs 3–7 merge into dev only together with PR 2 already in, and the Node
console keeps building until PR 7, so dev is releasable at every step (A6),
except between 7b and 8 (A9).
Rough size: PR 2 about 1k lines of Go and tests; PRs 3–7 rewrite about 8.5k
lines of server TypeScript and about 55 of the 106 console test files, and
touch the ~50 components that post `?/` actions.

## 10. Acceptance criteria and tests

- `go build ./...`, `go vet ./...`, `go test ./...` pass on a checkout with no
  console build (placeholder page).
- The server image serves the console: sign in with Google, see projects,
  deploy, fill a value request, connect GitHub, sign out, on a trial host.
- Go tests: cookie read only on the console host and only for `console`
  sessions; header wins over cookie; each CSRF failure case is `403` and
  audited; the browser routes (state mismatch, expired `bot_oauth`, unsafe
  `next`); static serving (immutable cache on `/_app/immutable`, fallback
  `no-store`, headers, no traversal).
- Console: `pnpm check`, `pnpm test` (ported tests), `pnpm build`;
  `components-reuse.test.ts` and the colour-literal rule unchanged.
- Release gates: the full Go suite with a test database, the linux build
  twice `cmp`-equal including the embedded console, `check-images.sh` on the
  server image.
- deploybot-site `tests/parity.test.ts` still passes (it reads
  `console/src/app.css` and the brand files, which do not move).

## 11. Open items

- Confirm with Ops which hostname to use for the trial (D5).
- Defect Drainer and Skill Forge's own embed code may have helpers worth
  matching (cache headers, CSP); the PR 2 author reads them if Joe points at
  the repos. They are outside this session's repositories.

## 12. Amendments

- **A1, Referrer-Policy.** Every console-host response sends
  `same-origin`, not the per-path table of `src/lib/referrer-policy.ts`.
  Under `no-referrer` a browser sends `Origin: null` on a `fetch` POST, which
  the CSRF rule (D4) must refuse; the table existed only to work around the
  same problem for native form posts. `same-origin` still sends no Referer to
  any other site.
- **A2, GitHub callback.** `GET /auth/github/callback` is a page of the
  static console, not an API route. It is signed in, it holds nothing secret,
  and it does what the Node route does: it sends `{code, state}` (and the
  connect request id) to `POST /v1/auth/github/callback` with the cookie and
  the CSRF header, then goes to the project or connect page. The return
  target is kept in `sessionStorage` by the page that started Connect GitHub,
  instead of the `bot_github_return` and `bot_github_connect` cookies. The
  API's browser routes are `POST /auth/signin`, `GET /auth/google/callback`
  and `POST /auth/signout`.
- **A3, CSP.** The API's header policy is
  `base-uri 'self'; object-src 'none'; frame-ancestors 'none'` on every HTML
  answer. The script hashes come from the build's own `<meta>` policy
  (SvelteKit `kit.csp` hash mode, PR 7); a browser applies both. The API
  does not compute hashes.

The next three record how PR 3 (#60) departed from rev 1. Joe accepted them
on 2026-12-01, when #60 merged, on the condition that they are written here.

- **A4, Node `/v1` pass-through.** Until PR 7 the Node console answers the
  browser's `/v1` itself (`src/routes/v1/[...path]`, `passThrough` in
  `lib/server/api.ts`). It applies the API's cookie-write rule (D4) against
  the console's own origin, forwards the call with the cookie as the bearer,
  and returns the API's status and envelope unchanged; an API `401` clears the
  cookie. `hooks.server.ts` sends `/v1/` there without loading `/v1/me`. A
  ported page therefore runs the same code on the Node console and on the
  embedded one, so pages can be ported one PR at a time. It goes in PR 7.
- **A5, `$lib/forms` and the action registry.** Instead of each component
  calling a `src/lib/actions/` function (rev 1 §4.4), components keep
  `use:enhance` with `?/name`, imported from `$lib/forms`. Its `enhance` runs
  the client action registered for the form's route and name in
  `src/lib/client-actions.ts`, with SvelteKit's submit callback, `update()`
  and `applyAction` behaviour; a form with no registered action falls back to
  SvelteKit's own `enhance` and its server action. `postAction` does the same
  for a component that posts its own action. This keeps the ~50 components
  and their `form` props unchanged while pages move, and once every page is
  ported the fallback has nothing left to post to.
- **A6, PR split.** §9 is re-cut: PR 3 carried the shared pieces and two
  small pages rather than the static adapter and the shell; the shell,
  sign-in, sign-out, notifications and the `(site)` removal move to PR 6, and
  the static adapter and the removal of the Node parts become PR 7. The
  later PRs are renumbered. PR 6 is split for review: 6a the request pages, 6b
  the `(site)` removal, What's new and the bell, 6c the GitHub callback. The
  shell, sign-in, sign-out and the theme move to PR 7: on the Node console
  the hook loads the session, gates every page and writes the theme marker
  while it renders, and sign-in and sign-out need the API's browser routes
  (§4.2), which only the embedded console has; they change together with
  `ssr = false`. Two points for PR 7: the static console cannot read the
  retired `bot_seen_version` cookie that the Node root layout imports once,
  so PR 7 drops that import (a browser that never loaded a page since v1.37
  sees its old release items unread once); and today's `bot_theme` cookie is
  HttpOnly, which stops `document.cookie` from replacing it (D6), so PR 7
  must clear or rename it.

- **A7, shared page code (PR 4; Joe chose it 2026-12-01).** Rev 1 §4.4 rewrites each server load and
  action for the browser. PR 4 instead moves the project page's load and
  actions, and the action helpers they use (`lib/server/catalog-actions`,
  `image-actions`, `edge-actions`, `settings-auto`, `image-versions`,
  `access-actions`), unchanged into `src/lib/` (`$lib/project-page`,
  `$lib/actions/*`), and runs them in the browser against a small event
  (`$lib/browser-event`: url, params, the form data, the layout's user, orgs
  and projects as `locals`). The code reaches the API only through
  `$lib/request-api` `apiFetch(event, …)`, which calls `event.locals.api`: in
  the browser that is `$lib/api` on the page's own origin; on the Node
  console (unported pages, and the tests) it is `lib/server/api.ts`
  `apiFetch`, set in `hooks.server.ts`. A returned `fail`, a thrown
  `redirect` or `error` become the client action's result. The same checks,
  messages and redirects run in both places, the existing tests keep testing
  them, and a page is ported by moving its file rather than rewriting it.
  `connectGitHub` (and the connect page's Continue) stays a server action
  until A2's console callback page (PR 6c). PR 7 removes the Node transport with `lib/server`.

- **A8, PR 7 split and the theme cookie (PR 7a).** PR 7 is split for review:
  7a moves the last browser-facing Node JSON routes and the theme switch to
  the browser while the Node console still renders; 7b switches to the static
  adapter and removes the Node parts (§9). The Hosts tabs read
  `/v1/projects/{id}/hosts` and `/v1/orgs/{id}/hosts` on the own origin with
  the page load's parser; the Upgrade badge calls
  `POST /v1/hosts/{id}/agent-upgrade` and polls
  `GET /v1/hosts/{id}/agent-upgrades` through the shared code (a network
  failure on the start is followed like the API's 503, since the upgrade may
  have started); the config-file apply poll reads the runs the apply action
  tracks, which live in the tab since PR 5 ported the action (before this,
  the Node route saw none of them and the tab fell back to re-reading the
  list). D6 names the cookie `bot_theme`, but the Node console set that
  cookie HttpOnly, so `document.cookie` can neither read nor replace it: the
  browser writes `bot_ui_theme` instead (plain, `SameSite=Lax`, `Secure` over
  https, one year). While the Node console still serves pages, its hook moves
  a `bot_theme` value to `bot_ui_theme` and clears `bot_theme`; a browser
  that first loads the static console without that step shows System once.

- **A9, the static console (PR 7b).** Departures found while switching to
  the static build:
  - `GET /oauth/consent` on the console host went to the API's `/oauth`
    routes and answered 404, so the MCP consent page could not load. The
    API now serves the console page for exactly `GET /oauth/consent`;
    every other `/oauth` path and method stays the API's (§4.2 table).
  - The before-paint theme script is `static/theme-init.js`, loaded from
    `src/app.html`, not an inline script: `kit.csp` hash mode hashes only
    SvelteKit's own inline scripts, and an external file from `'self'`
    needs no hash. The page's CSP meta is `default-src 'self'; script-src
    'self'` plus the build's hashes; `style-src 'self' 'unsafe-inline'`
    (Svelte transitions and bits-ui positioning set inline styles);
    `img-src 'self' data: https:` (Google avatars); `connect-src 'self'`;
    `base-uri 'self'`; `object-src 'none'`. The API's header adds
    `frame-ancestors 'none'` (A3).
  - The static console ignores `bot_theme`: it is HttpOnly and only the Node
    console could move it (A8). A browser that never loaded a 7a Node console
    shows System once.
  - The one-time `bot_seen_version` import (HttpOnly too) ends with the Node
    console; releases seen before it was imported can show as unread once.
  - When `/v1/me` cannot answer (not a 401), the root layout fails with 503
    "Sign-in is temporarily unavailable." and SvelteKit shows its static
    error page, which has no header, so no Sign out button (the Node page had
    one). Reloading retries.
  - `Referrer-Policy` is the API's `same-origin` header on every console page
    (§4.2, A1); the Node console's per-path rule and the layout's referrer
    meta are gone, because nothing posts a native form any more.
  - `setHeaders` in the shared page code does nothing in the browser; the
    API sends the console's headers.
  - D5: after 7b the source has no Node console, so a release cannot build
    the Node console image that D5 keeps as the way back. Joe chose on
    2026-12-01 ("Keep last release's image (A)"): the way back is the last release's Node console
    image, already published and pinned by digest; the switch release builds
    only the server image, and PR 8 removes the console image build from
    `release.yml`. Until PR 8 merges, `release.yml` would build a broken
    console image, so dev is not releasable between 7b and 8 (this changes
    the last paragraph of §9 for that window).

- **A10, the release builds one image (PR 8).** With D5 settled as A9
  says (the way back is the last release's Node console image), PR 8 does
  in one step what §4.5 and §9 item 9 spread over two releases:
  - The server image's Node stage builds the console and the Go stage
    copies `console/build/` into `api/internal/consoleui/dist/` (§4.5).
    `scripts/build-console-embed.sh` does the same for the release bundle,
    and `scripts/release-bundle.sh` refuses to build without it, so the
    bundle binaries, which the image check compares byte for byte with the
    image's, embed the same console.
  - Removed now, not one release after the cutover: `build/docker/console.Dockerfile`,
    the console image in `release.yml`, its checks in `scripts/check-images.sh`
    (the HEALTHCHECK check and the console archive) and the
    `bot-console-<tag>.tar.gz` bundle asset. Nothing could build them
    from the source after PR 7b.
  - `TestConsoleEmbeddedPlaceholder` accepts either the placeholder or a
    console build in `dist/`, so `go test` passes after a release build
    in the same tree.
  - The frozen api-v1 copy (`docs/contracts/api-v1.md`, v1.50 item 5) still
    lists the `deploybot-console` image; Main Dev updates the umbrella
    source and the copies at release (they are not edited here).

