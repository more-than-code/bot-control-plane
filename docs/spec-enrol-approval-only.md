# Add a host by approval only (console, docs, llms.txt)

Rev 1, 2026-12-05. Approved by Joe 2026-12-05 (decision card: "Approve: hide tokens now", D1 = a). Defect Drainer `DEF-20261205-make-approval-enrolment-the-only-way-to-37c3` (requirement). Tier 3: a user-visible flow. Reverses decision D1 of `docs/spec-host-enroll-approve.md` ("join tokens kept") for the console and the docs.

## Problem

The console's **Add a host** panel (org and project Hosts tabs) still leads with the join-token flow: a **Create join token** button and dialog, an enrol command with a hidden token prompt, "Needs bot-agent v0.2.7 or later", and only then, below step 6, the approval command (`install.sh enroll --approve`, bot-agent v0.2.22, live since server v0.2.55). Nobody self-hosts on the token flow, so it is noise, and it makes the simple path look like an afterthought.

## Decision for Joe

**D1. What happens to join tokens outside the console?**

- **(a) Recommended: hide now, remove later.** This change takes tokens out of the console, docs and llms.txt only. The API routes, `install.sh enroll` without `--approve` and the agent's `--join-token-stdin` stay, unshown, until a follow-up (filed in DD) removes them after this release has run a while. No contract version, no migration, no agent release, and an older bundle (before v0.2.22) can still be enrolled by hand if ever needed.
- (b) Remove everything now: API routes, store and table, the agent-protocol `enroll` frame, `install.sh` and `bot-agent init` token paths. One clean cut, but it is a contract removal in api-v1 and agent-protocol v1, a migration and an agent release, about three times the work and review, for code nobody calls.

## Changes (with D1 = a)

### Console (bot-control-plane)

1. **Add a host** shows one flow, run on the host (or over `ssh -t`):
   1. Download the latest bot-agent release and verify it (`sha256sum -c …`).
   2. Check, then install, with the policy flags (unchanged commands and copy buttons; "Needs bot-agent v0.2.7 or later" goes).
   3. Note on programs and hand-edited `runner.toml` (unchanged).
   4. Enrol: `sudo ./install.sh enroll --server '<agent_server_url>' --runner --approve`, plus the `ssh -t <host> "sudo <bundle dir>/install.sh enroll … --approve"` form. "It prints a link. Open it, on your phone or here, check the host, choose its organization and project access, and tap Approve host."
   5. The host appears in the list below.
   - One line at the top: "Needs bot-agent v0.2.22 or later (the latest release)."
   - **Copy instructions for your AI agent** moves from the token dialog into the panel. The text no longer says "stop before enrolment": the agent runs the `--approve` command itself and gives the person the `approve:` link, as the agent runbook already says.
2. Removed: the **Create join token** button and dialog (`JoinTokenResult.svelte`, the token dialog state and poller in `add-host.ts`), the `createToken` actions on the org and project pages, the org page's **Join tokens** tab (`TokensSection.svelte`) and its loader. A token created before the release expires within 7 days at most (the API's maximum), so no revoke list is needed.
3. Text that names join tokens as an admin-only thing (OAuth consent, device page, org members section) says "host enrolment" instead.
4. Tests: the token dialog tests go; `add-host-guide.test.ts` and `add-host-agent.test.ts` assert the single approval flow, the `ssh -t` form, the server URL from `/v1/me`, and that no page says "join token".
5. `CHANGELOG.md` (release bullet): "Add a host shows one flow: install, run `install.sh enroll --approve`, and approve the host from the link. Join tokens are gone from the console."

### MCP (bot-control-plane)

6. `list_orgs` description: "organizations, members, join tokens and host access are managed in the console" becomes "…members, host approval and host access…". No tool change.

### llms.txt (bot-control-plane `console/static/llms.txt` and deploybot-site `static/llms.txt`, kept identical)

7. The AI-agent bullet: the agent runs the download, checks, install and `enroll --approve`, gives the user the `approve:` link, and never approves the host itself. The join-token sentences and "Join tokens (one-time, for adding hosts)" in Teams go; Safety gains "Host approval (a new host waits for an org admin's tap)".

### bot-agent docs (no code)

8. `docs/enrol-agent.md`: approval is the only path; the "Token hand-over" section goes. If the bundle is older than v0.2.22, the agent downloads the latest release instead.
9. `docs/install.md`: "Enrol without a token" becomes the enrol section; the join-token prerequisite, prompt and token troubleshooting rows go (troubleshooting rows say "enrol again" instead of "with a new token").

### deploybot-site

10. Same llms.txt text, and the feature list's "Join tokens" item becomes "Host approval: approve a new host from a link". Merged only after the server release that ships the console change, because the site describes the latest release.

## Related

- DD `…-cfv3` (P2): any signed-in user who sees the approval code can approve the host into their own org. With approval the only path, this hardening matters more; recommend it ships in the same release.
- Follow-up DD item (filed on approval): remove join tokens from the API, store, agent protocol and installer (D1 option b, later).

## Contracts

No api-v1, agent-protocol or migration change. The join-token routes and `install_command` stay as they are (unused by the console). The console stops calling `POST`, `GET` and `DELETE /v1/orgs/{id}/join-tokens` (the project join-token routes already had no console caller).

## Rollout and rollback

One PR per repo: bot-control-plane (console, MCP text, llms.txt, spec), bot-agent (docs), deploybot-site (after the server release). Rollback is reverting the console PR; the API never lost the token routes.

## Gates

bot-control-plane: gofmt, build, vet, `go test ./...`, console `pnpm check` and `pnpm test`. bot-agent: docs only (the packaging tests still run). deploybot-site: `pnpm check`, `pnpm test` (llms.txt parity), `pnpm build`, `pnpm guard`.
