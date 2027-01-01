# Spec: sign in with client ID metadata documents (oauth-v1 v1.6)

**Status:** draft, waiting for Joe's approval. Tier 3: it changes the OAuth contract (`docs/contracts/oauth-v1.md`) and the consent page. No code before approval.

**Work item:** DD `DEF-20261222-list-the-deploybot-mcp-server-in-claude-4fog` (list the MCP server in Claude's directory and for Gemini), gaps 3 and 4.

## 1. Problem

An MCP client gets a `client_id` today only through dynamic client registration (`POST /oauth/register`, oauth-v1 §2). Registration is limited to 10 per source IP per hour, and a client unused for 30 days is deleted.

That fits clients that register from the user's own machine (Claude Code, Gemini CLI). It does not fit a hosted client. Claude on the web, desktop and phone registers from Anthropic's servers, so every Claude user shares a few source addresses. Once Deploybot is listed in Claude's Connectors Directory, the eleventh registration in an hour is refused with 429 and that person cannot connect. Anthropic's connector documentation recommends a client ID metadata document, or a client Anthropic holds, over dynamic registration for busy servers.

The consent page also marks every client "unverified", because anyone can register any name. A person who connects from Claude's own directory sees a warning on the first screen.

## 2. Goal

- A hosted client such as Claude signs users in without one registration per connection, at any number of users.
- A short list of known clients shows as verified on the consent page.
- Clients that use dynamic registration keep working unchanged.

Not in scope: clients with a secret (Gemini Enterprise needs one; a later item), per-customer OAuth apps, and any change to tokens, grants or the token exchange.

## 3. Design

Support **OAuth Client ID Metadata Documents** (the IETF draft `draft-ietf-oauth-client-id-metadata-document`, which the MCP authorization spec of 2025-11-25 names as the preferred registration method). The client's `client_id` is an `https` URL. The authorization server fetches a small JSON document from that URL and reads the client's name and redirect URIs from it. Nothing is registered ahead of time.

Claude uses a metadata document when the server's metadata has `"client_id_metadata_document_supported": true` and `"none"` in `token_endpoint_auth_methods_supported`, and falls back to dynamic registration otherwise (Anthropic's connector authentication guide, read 2026-12-22). Deploybot already lists `none`.

### 3.1 Switch

`BOT_API_OAUTH_CLIENT_METADATA`: `on` or `off`, default `off`. When off, nothing in this spec applies: the metadata flag is absent and a URL `client_id` is an unknown client, as today. The hosted service turns it on after the checks in §8.

### 3.2 Metadata (§1 of the contract)

When the switch is on, `GET /.well-known/oauth-authorization-server` adds `"client_id_metadata_document_supported": true`. Nothing else changes.

### 3.3 Which `client_id` is a metadata document

At `GET /oauth/authorize`, a `client_id` is treated as a metadata document URL when it starts with `https://`. Registered client ids are opaque strings and never do. The URL must:

- be at most 512 bytes and parse as an absolute URL with scheme `https`;
- have a host that is a DNS name (not an IP literal), no userinfo, no fragment, no port other than 443;
- have a path other than `/`, with no `.` or `..` segment.

A URL that breaks a rule is an unknown client: the HTML page "invalid authorization request", no redirect (contract §3), and no fetch.

### 3.4 Fetching the document

The API fetches the URL with product-kit's `safefetch` (the guard the registry client uses), so it never connects to a private, loopback or link-local address, including after DNS resolution. Rules:

- `GET` with `Accept: application/json`, no cookies, no credentials, no redirects followed.
- Total time 5 seconds. Body at most 16 KiB; a longer body is refused, not cut.
- Status 200 and a JSON content type, otherwise refused.
- A good document is cached for 1 hour, a refusal for 5 minutes, both keyed by the URL. The cache is in memory and holds at most 1 000 entries (oldest dropped).
- At most 8 fetches run at once, and one source IP may cause at most 30 uncached fetches per hour. Over either limit the authorize request gets the same "invalid authorization request" page with HTTP 429 and no fetch is made.

### 3.5 Reading the document

The document must be a JSON object with:

- `client_id`: exactly the URL that was fetched.
- `redirect_uris`: 1 to 10 entries under the existing rules of contract §2 (an exact `https://` URL, or a loopback `http` URL where any port matches).
- `token_endpoint_auth_method`: absent or `none`. Any other value is refused: Deploybot holds no key or secret for such a client.
- `grant_types`, `response_types`: absent, or within the sets contract §2 allows.
- `client_name`: 1 to 64 printable characters. When it is absent or breaks the rule, the URL's host is the name.

Other members are ignored. A document that breaks a rule is refused: the "invalid authorization request" page, no redirect.

### 3.6 Storage

A good document is saved as a row in `app.oauth_clients` with `id` = the URL, kind `public`, auth method `none`, and the name and redirect URIs from the document. Each later good fetch updates the name and the redirect URIs. Grants, codes and tokens point at the row as they do for a registered client, and the token endpoint needs no change: the client sends the URL as `client_id`, with PKCE.

No migration: the table's columns and checks already allow this row. The 30-day idle rule applies to it like any client; the next sign-in creates it again.

`POST /oauth/register` is unchanged, with its limits. It never accepts or returns a URL `client_id`.

### 3.7 Verified clients

`BOT_API_OAUTH_VERIFIED_CLIENTS`: a comma-separated list of exact metadata document URLs, default empty. `GET /v1/oauth/requests/{id}` answers `client.verified: true` when the request's `client_id` is on the list, and `false` otherwise (today it is always `false`). A registered client can never be verified.

For a metadata client the same response adds `client.host`, the host of the `client_id` URL.

Console consent page:

- verified client: the name with a "Verified" label in place of "Unverified";
- unverified metadata client: "Unverified" as today, and the line "Identified by `<client.host>`" under the name, so a document that calls itself "Claude" from another site is visible as such;
- the redirect host stays on the page in every case.

New texts come from `t()` in English, Simplified and Traditional Chinese.

The hosted service lists Claude's document URLs. The builder reads them from a real sign-in (the `client_id` Claude and Claude Code send) and from Anthropic's documentation, and Joe sets the list.

### 3.8 Logs and audit

- First creation of a metadata client is audited as `oauth.client_register`, like a registration.
- A refused fetch or document logs one INFO line, `oauth client metadata refused`, with the rule that failed and the URL's host. No other part of the URL, the document or the request is logged.

## 4. Contract diff (oauth-v1 v1.5 → v1.6)

| Place | Before | After |
|---|---|---|
| §1 metadata | no `client_id_metadata_document_supported` | `true` when the switch is on |
| §3 `client_id` | an id from `/oauth/register` | also an `https` URL of a metadata document (§3.3 to §3.5 here), when the switch is on |
| §3 errors | unknown client → 400 HTML page | the same page for a bad URL or document; 429 with the same page when a fetch limit is hit |
| §3.1 `GET /v1/oauth/requests/{id}` | `client.verified` always `false` | `true` for a listed metadata client; new `client.host` for metadata clients |
| §2 registration | | unchanged |
| §4 token, §5 revocation, §6, §7 | | unchanged |
| Config | | new `BOT_API_OAUTH_CLIENT_METADATA`, `BOT_API_OAUTH_VERIFIED_CLIENTS` |

api-v1 is touched only through the consent read above (a console-only route); it takes the next free api-v1 number at build time.

## 5. Who is affected

- **Claude (web, desktop, phone), Claude Code and other clients that prefer metadata documents:** switch to them by themselves once the flag is advertised. A person already connected keeps their grant until its refresh token ends, then signs in once more under the new client id.
- **Clients that only know dynamic registration (Gemini CLI and others):** no change.
- **bot-mcp-server:** no change. It never sees client ids.
- **Console:** the consent page (§3.7). Account, Connected apps lists the client by name as today.
- **Self-hosted servers:** no change unless the operator turns the switch on. The API then makes outbound HTTPS requests to client hosts, which the operator's firewall must allow.

## 6. Security

- **Server-side request forgery.** The fetch is the new risk: an unauthenticated request makes the API call a URL. `safefetch` refuses private addresses after resolution, no redirect is followed, the port is 443, the body and time are capped, and nothing from the response is shown to the caller except the client name on the consent page (escaped, 64 characters).
- **Load.** The cache, the concurrency cap and the per-IP limit bound what one caller can cause.
- **Impersonation.** Anyone can host a document with any name. The consent page shows "Unverified" and the document's host unless the URL is on the operator's list, and the redirect host as today. A redirect URI still has to be in the document served from the client's own host, so a third party cannot receive a code meant for a listed client.
- **Changed documents.** A client that removes a redirect URI stops being able to use it within an hour. Existing tokens are not touched; they are bound to the person's grant.
- No secret is added anywhere.

## 7. Alternatives

1. **Exempt Anthropic's published address range from the registration limit.** Smallest change. Rejected: it keeps one client row per connection, depends on an address list that changes, and does not give a verified label.
2. **A client Anthropic holds** (they keep a client id, and optionally a secret, in the directory listing). Works for Claude only, needs a new way to create a fixed client, and puts a credential outside Deploybot.
3. **Metadata documents from a fixed list of URLs only.** Safer fetch surface, but the metadata flag is seen by every client: one that prefers metadata documents and is not on the list would fail instead of falling back to registration.

## 8. Acceptance criteria

1. Switch off: metadata has no flag, a URL `client_id` gets the unknown-client page, no outbound request is made.
2. Switch on: metadata has the flag; a sign-in with a valid document completes (authorize, consent, code, token, refresh) with the URL as `client_id`.
3. Each rule of §3.3, §3.4 and §3.5 has a refusal test: bad URL shapes, private and loopback targets, a redirect answer, a slow server, an oversized body, a wrong content type, a `client_id` that differs from the URL, a bad redirect URI, an auth method other than `none`.
4. A second authorize within an hour makes no second fetch; a refused document is not fetched again for 5 minutes; the concurrency and per-IP limits answer 429.
5. A document that changes its redirect URIs takes effect after the cache ends, and existing tokens keep working.
6. `client.verified` is true only for a listed URL; a registered client with the same name is false. The consent page shows the three cases of §3.7 in all three languages, on a phone and a desktop width.
7. Dynamic registration tests pass unchanged.
8. Store code for the new write runs as the `deploybot_api` role in a test.
9. Live checks on the hosted service before the directory submission: Claude on the web and Claude Code each sign in with a metadata document and show as verified; Gemini CLI signs in through registration.

## 9. Tests and gates

Go unit and API tests for criteria 1 to 8, with a local HTTPS test server for documents and `safefetch` pointed at it through its test hook. Console tests for the consent page texts. Gates: the path-selected gates of AGENTS.md "Merging into dev" (`go`, `db`, `console`).

## 10. Docs to update with the code

`docs/contract-status.md` (one sentence for oauth-v1 v1.6), `api/docs/design.md`, `mcp/README.md` (how clients sign in), `console/docs/design.md` (consent page), `CHANGELOG.md`. Main Dev copies the amendment into the contract source and the frozen copies at release.

## 11. Rollback

Set `BOT_API_OAUTH_CLIENT_METADATA=off` and restart the API. Clients fall back to dynamic registration on their next sign-in. Grants made under a metadata client keep refreshing, because the client row stays. There is no migration to undo.

## 12. Questions for Joe

1. **Any metadata document, or a fixed list only?** Recommended: any, behind the fetch guard (§7, alternative 3 explains why a fixed list breaks other clients).
2. **The verified list** starts with Claude's document URLs only. Add others when you ask.
3. **The registration limit stays** at 10 per IP per hour for clients that still register.
