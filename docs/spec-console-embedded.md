# The console served by the API (one binary, no Node)

Status: rev 1, approved by Joe 2026-12-01 ("yes", all six recommendations,
D1–D6 as marked). §12 holds three amendments found while building PR 2; they
narrow the design and change no decision. Tier 3: it changes the api-v1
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
| everything else that is not `/v1`, `/oauth`, `/agent`, `/hooks`, `/health` | The embedded files: `/_app/immutable/*` with `cache-control: public, max-age=31536000, immutable`; any other path is the fallback page with `no-store`. |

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
- Each form action becomes a function in `src/lib/actions/` called from the
  component instead of `use:enhance` posting `?/name`. The shaping,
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
3. Console: static adapter, `src/lib/api.ts`, the shell, sign-in, sign-out,
   projects list, account, notifications. Removes `(site)`.
4. Console: the project page (the largest: about 940 lines of actions).
5. Console: hosts and orgs pages.
6. Console: request pages (fill, fill-file, connect, invite, device, OAuth
   consent), then remove `adapter-node` and `src/lib/server`.
7. Server image builds the console in (Dockerfile; `release.yml` keeps both
   images for the overlap). Tier 3, reviewed.
8. Ops cutover (Caddy), then one release later: remove the console image,
   its checks and bundle (Tier 3, reviewed).

PRs 3–6 merge into dev only together with PR 2 already in, and the Node
console keeps building until PR 6, so dev is releasable at every step.
Rough size: PR 2 about 1k lines of Go and tests; PRs 3–6 rewrite about 8.5k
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

## 12. Amendments (found while building PR 2)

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
  (SvelteKit `kit.csp` hash mode, PR 3); a browser applies both. The API
  does not compute hashes.
