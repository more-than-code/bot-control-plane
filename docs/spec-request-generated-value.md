# Spec: request_env_value can ask for a generated value

Status: rev 1, approved by Joe 2026-12-17 ("Go ahead", answering the coordinator's post asking him to approve spec PR 142). Fixes DD 3qbu (the fill page opens on "Type or paste" even for a webhook secret Deploybot should generate) and follows Joe's note on 3qbu (2026-11-25): the agent picks the kind, the page opens on Generate with that kind set, the person only saves (and copies when the value must also go elsewhere); with no kind, a safe default.
Tier 3 (api-v1 contract, migration, user-visible flow). Contract: api-v1 v1.78. Migration 0047. No agent-protocol change.

## 1. Change

1. **Create body.** `POST …/env-sets/{set}/value-requests` and `POST …/catalog/{entry}/value-requests` accept optional `"generate": {"kind": "password"|"hex"|"base64url", "length"?: 16-64}` (the same shape and limits as v1.27 item 1). `"generate": {}` means the default kind `hex` (64 hex characters, fits webhook and signing secrets). Without `generate`, today's behaviour.
2. **Stored.** Migration 0047 adds `generate_kind text NULL` and `generate_length int NULL` to `app.env_value_requests` (CHECK on the kind list and 16–64), with the explicit `deploybot_api` grant unchanged (table already granted) and a down that drops both columns.
3. **Read.** `GET /v1/value-requests/{id}` and the fill page's `GET /v1/value-requests/{id}/fill` add `"generate": {"kind","length"} | null`.
4. **Fill page.** When `generate` is set the page opens on Generate with that kind chosen; the kind selector moves under "Other kinds" (advanced). Save generates the value in the API as today. The existing show-once reveal after a generated save already lets the person copy it once into the other system (for example the GitHub webhook Secret field); its text gains "Copy it now if another system needs the same value." The person can still switch to Type or paste.
5. **MCP.** `request_env_value` takes optional `generate` (same shape). Description: use `generate` for secrets Deploybot can create (webhook secrets, signing keys, session secrets: `hex`, or `base64url` / `password` when the consumer says so); leave it out for values a third party issues (API keys). The summary says the page opens on Generate.

## 2. Contract diff (api-v1 v1.28 items 1–3)

- Create body before `{"key","reason"?}`; after `{"key","reason"?,"generate"?}`. Invalid kind or length → `bad_request` with v1.27's texts.
- ValueRequest object adds `generate` (null when not asked). Additive: old consoles ignore it and open on Type, old MCP never sends it.
- The value never passes through MCP, as before.

## 3. Tests

Store and db: the two columns round-trip; `TestValueRequestsAsAPIRole` covers the new columns; migration up, down, up. API: body validation, default kind, read shape. Console: page opens on Generate with the kind, the advanced selector, the reveal copy text. MCP: schema, body sent, description words.

## 4. Rollback

Migrate down drops the columns; the API before v1.78 ignores them. A request made with `generate` and filled after a rollback opens on Type, which is today's behaviour.

## Recommendation

Approve, with default kind `hex` (Joe asked for a safe default; 64 hex characters are accepted by every webhook and HMAC consumer we use).
