## What and why

<!-- One or two sentences. Link the Defect Drainer item, if any. -->

**Tier:** 1 / 2 / 3. For Tier 3: spec `docs/spec-….md`, approved by Joe on YYYY-MM-DD ("quote").
**Contract:** none / api-v1 v1.N / agent-protocol v1.N (next free number checked against open and merged PRs in both repos).
**Migration:** none / `00NN_….sql` (helpers that forget older migrations updated: yes / not needed).

## Gates

Gates the path map selects, on this branch with the latest `origin/dev` merged in (AGENTS.md "Merging into dev"); CI does not run on pull requests into `dev`. Paste the changed files' groups and the checks run and skipped from the output.

| Gate | Command | Result |
|---|---|---|
| Path-selected gates (`go`, `db`, `console`: run / skipped) | `bash scripts/gates.sh --changed` | |
| Migration up, down, up (a migration only) | see skill `deploybot-api-change` | run / not needed |

## Review

<!-- Who reviewed it: a fresh session per lens, or left for Main Dev. A /code-review in the authoring session is a self-check. -->

## Not done or not checked

<!-- Anything skipped, cancelled tests, follow-ups. -->
