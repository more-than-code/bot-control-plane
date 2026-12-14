# Readiness reports a host's project allowlist (api-v1 v1.72)

Rev 1, 2026-12-11. Approved by Joe 2026-12-14 ("Approve as written"), with amendment A below. DD `DEF-20261123-project-not-in-a-host-s-allowlist-check-8yg3` (P2). Tier 3: a readiness check in api-v1 and the MCP `check_readiness` and `host_policy_snippet` results. No migration, no agent-protocol change.

## Problem

A host's `runner.toml` has a `projects` allowlist. When the project's slug is not in it, a deploy, rollback or restart is refused by the API ("this host's allowlist does not include project <slug>", `unlistedReason`), and a job run is refused by the host (`policy_denied`). `deploy_entry` then tells the agent to run `check_readiness`, which has no check for the project allowlist: it answers ready, with `host_policy` ok or unknown. The agent deploys again and is refused again.

Reproduced 2026-12-01 on v0.2.52 (bot-ops-vm, `console_policy = true`): readiness `ready: true`, `host_policy` ok; the run was refused; `list_hosts` showed `programs.project_listed: false`.

The console's Policy tab already stages a project from a deep link (`policy.add_project=<slug>`, api-v1 v1.51 item 6), but MCP's `hostPolicyURL` never emits it, so the agent has no link to hand the person.

## Changes

### API (api-v1 v1.72)

1. Readiness (v1.29 item 7, and the from-spec form of v1.33 item 3) gains check `host_projects`, after `host_images` and before `host_policy`, only with `host_id`, for image and program entries. It reads the host's reported allowlist (hello `programs.projects`, the list `unlistedReason` already reads):
   - slug listed: `ok`, "<host> allows project <slug>", fix `none`.
   - list reported, slug missing: `missing`, "this host does not allow project <slug>; an org admin allows it on the host's Policy tab", fix `{"action":"allow_project","host_id","project":<slug>}`.
   - no list reported (older agent): `unknown`, "the host's project allowlist is checked at deploy", fix `none`.
2. `docs/contract-status.md`: one sentence for v1.72.

The project slug is not secret: the caller already reads it on the project. The host's whole list is not returned (v1.24 item 3 keeps it for org admins). `ready` is false when the check is `missing`, as for every check. Deploy refusals are unchanged.

### MCP

3. `check_readiness` keeps the `host_projects` check and the `allow_project` fix (with `host_id` and `project` checked against the UUID and slug patterns). Its `console_url` is the host's Policy tab with `policy.add_project=<slug>` staged. When `host_policy` is also `missing` for the same host, both fixes' `console_url` stage the image and the project together, so one Save allows both.
4. `next` for `allow_project`: "send an org owner or admin this link, which opens the page for it, to allow project <slug> on the host's Policy tab: <url>", then "If the host's root has not set console_policy = true, the host's root adds <slug> to projects in /etc/bot-agent/runner.toml" (for an image entry: "call host_policy_snippet … and show the person the snippet", which already writes both lines). Without a console origin, the sentence names the place instead of a link, as for the other fixes. The tool description lists `allow_project` among the person's fixes.
5. `host_policy_snippet`'s `console_url` stages the project as well as the image (the console drops a value already on the list, so this is harmless when the project is listed).
6. `CHANGELOG.md`, Unreleased: "check_readiness now says when a host's allowlist does not include the project, with a link that stages it on the host's Policy tab, instead of reporting ready."

## Not changed

- The API pre-check for job runs of image entries (the host refuses those; DD 22cv covers naming the cause).
- The console Policy tab, its deep link and the `host_policy` check.
- `list_hosts` (`project_listed` stays as it is).

## Tests

- API: readiness with `host_id` for a host whose list includes the slug (`ok`), lacks it (`missing`, `allow_project` fix with host and slug, `ready` false), and reports no list (`unknown`); a program entry gets the check too; the check order; the from-spec route.
- MCP: `projectFix` keeps `allow_project` with a valid slug and drops a bad one; `fixURL` stages `policy.add_project`; with `host_policy` and `host_projects` both missing, both links stage both; `nextStep` text with and without a link; `host_policy_snippet` link stages both.

## Rollback

Revert the commit: readiness loses one check, MCP loses one fix. Nothing is stored.

## Amendment A (2026-12-14, while building)

The console's readiness parser refuses the whole answer when it meets a check name it does not know, so without a console change every readiness view with a host would show an error. The console learns `host_projects` (label "Host projects") and `allow_project` (button "Allow on host", a link to the host's Policy tab with `policy.add_project=<slug>` staged; a member who is not an org owner or admin sees "Ask an org admin to allow project <slug> on the host's Policy tab."). The MCP `next` text drops the entry name, since the same text serves the from-spec check.
