# Spec: use Product Kit's shared path gate in all three repos

Status: approved by Joe 2026-12-22 ("Approve, drop the repeat"): the change in section 2, with option A of section 5.
Pin moved from v0.3.0 to v0.3.1 on 2026-12-22 (Joe approved; DD DEF-20261222-move-the-shared-path-gate-pin-to-actions-q3en). v0.3.1 only makes a run that did nothing fail instead of exiting 0. Sections 2 (site) and 4 describe the first switch, to v0.3.0.
DD item: DEF-20261222-switch-the-path-gates-to-product-kit-s-a-0jeg.
Tier 3: changes `.github/workflows/` in bot-control-plane, bot-agent and deploybot-site. No API, agent-protocol, migration, console or host change.
Source: Joe's yes on 2026-12-22 to asking every product to switch, and the per-product drafts in product-kit PR 100.

## 1. Today

| Repo | Who picks the checks | Who runs them before a merge |
|---|---|---|
| bot-control-plane, bot-agent | the repo's own Go classifier, `scripts/pathgates` (the same `main.go` in both) | `scripts/gates.sh --changed` |
| deploybot-site | `actions/path-gates` v0.1.1 in CI | matching files to groups by hand (AGENTS.md) |

The Go classifier reads the path map from the working tree, so a branch that edits the map is judged by its own edit. The kit reads the map from the base branch.

## 2. Change

One pull request per repo. Every use of the action is pinned to:

`more-than-code/product-kit/actions/path-gates@5c255d23fa626036ecba07e33f319cd89ae525aa # actions/path-gates/v0.3.1`

### bot-control-plane (into `dev`)

1. `checks.yml`: a coverage step (`coverage: 'true'`) and a decision step from the kit action replace `go run ./scripts/pathgates`. The job still passes the checks that are left to one `scripts/gates.sh <checks>` call. The job name and runner stay; the `push: main` trigger goes (section 5).
2. `.github/path-gates.json` gains `commands`. The groups do not change.

   | Check | Command |
   |---|---|
   | `go` | `env -u DEPLOYBOT_TEST_DATABASE_URL -u DEPLOYBOT_TEST_API_DATABASE_URL bash scripts/gates.sh go` |
   | `db` | `bash scripts/gates.sh db` |
   | `console` | `bash scripts/gates.sh console` |

   These are the commands CI runs, because both call `scripts/gates.sh`. `go` drops the database variables so the database suite runs once, under `db`, which still fails on any skipped test.
3. `scripts/gates.sh` loses `--changed`. The named checks stay.
4. `scripts/pathgates/` goes. The two tests that prove the map against this repo's code move to `scripts/path-map.test.mjs`, run by `gates.sh go`: no file the db tests are built from may skip `db`, and no file the console tests read outside `console/` may skip `console`. The test downloads the kit's file at the commit `checks.yml` pins and calls its `classify`, so the repo keeps no copy of the classifier.
5. AGENTS.md "Merging into dev": the kit's commands replace `scripts/gates.sh --changed`. The policy stays: CI only on release pull requests, a separate reviewer merges, never rebase.

   ```bash
   git fetch origin dev && git merge origin/dev
   pin=$(grep -rhoE 'actions/path-gates@[0-9a-f]{40}' .github/workflows | head -n1 | cut -d@ -f2)
   gates=$(cd "$(mktemp -d)" && pwd -P)/path-gates.mjs
   curl -fsSL "https://raw.githubusercontent.com/more-than-code/product-kit/$pin/actions/path-gates/index.mjs" -o "$gates"
   node "$gates" run
   ```

   The pull request template and the two skills that name `--changed` follow.

### bot-agent (into `dev`)

The same five steps. Commands: `bash scripts/gates.sh go`, `race` and `cross`. PR 100 has no draft for this repo, so these come from its `checks.yml`. The one test that proves its map stays: no file the root helper is built from may skip `cross`. The helper, installer and `runner.toml` are not touched.

### deploybot-site (into `main`)

1. `ci.yml`: both uses of the action move from v0.1.1 to v0.3.0. Nothing else in the workflow changes.
2. The map gains `commands`, each starting with `pnpm install --frozen-lockfile`: `check` is `pnpm check`, `test` is `pnpm test`, `build` is `pnpm build` then `pnpm guard`.
3. AGENTS.md: the same commands as above against `origin/main` (`node "$gates" run origin/main`) replace the matching by hand.

This repo has no `dev`, so the merge deploys the site (with no visible change) and needs Joe's own yes.

## 3. What behaves differently

- **A changed gate command stops the run.** If a branch changes, adds or removes a command in the map, `run` prints both versions and runs nothing until someone reads them and adds `--accept-commands`. These three pull requests each need that once. An edit inside `scripts/gates.sh` is not caught this way; it is ordinary code under review.
- **A branch without the latest base is refused**, where `--changed` ran anyway.
- **The map comes from the base branch.** `main` in the two Go repos has no map yet, so their first release pull request runs every check.
- **Node is needed** to run the gates in bot-agent too. Cloud sessions and GitHub's runners have it.
- **Dropped tests:** the Go tests of the classifier itself and of sample decisions. The kit tests its own classifier, and its coverage check replaces the tests for files in no group, files in groups that disagree, and globs that match nothing.

**No saving on Deploybot's release runs.** Every server release changes `CHANGELOG.md` and every agent release changes `internal/agent/protocol`, and both sit in groups that skip nothing. So each release pull request runs every check, before and after this change. That is right for a release. The saving is in the pull requests before it, and in section 5.

## 4. Checked before writing this

In scratch copies of `dev` (site: `main`) with the pinned v0.3.0 file, on 2026-12-22:

- All three maps pass the v0.3.0 coverage check.
- With the commands added, `run` refuses the first pull request without the flag, and skips every check for a docs-only change.
- Using the kit's `classify`, none of the 567 files behind the db tests skips `db`, and none of the 140 files behind the root helper skips `cross`. Moving one helper package into the wrong group is caught (17 files reported).

Not run yet: the check commands themselves through `run`, and the changed workflows on GitHub.

## 5. The repeated run after a release merge (decided: A)

When a release merges into `main` in the two Go repos, `checks.yml` runs every check on the push. `release.yml` runs the release gates on the same commit, and the release pull request has just run `checks.yml` on the same content.

- **A (chosen): drop `push: main` from `checks.yml` in both Go repos.** Pull requests into `main` and manual runs stay, and `release.yml` is untouched. What is lost: a commit pushed straight to `main` without a pull request or a new version would run no checks.
- **B: keep it,** as decided on 2026-12-21.

## 6. Acceptance

1. No `scripts/pathgates` and no `--changed` left in either Go repo; every pin is the v0.3.1 commit.
2. In each repo `node "$gates" run --accept-commands` passes on the branch with the latest base merged in, as a non-root user, with the database set for bot-control-plane.
3. Breaking the map on purpose makes the map test fail in both Go repos.
4. `checks.yml` is not on `main` in the Go repos yet, so GitHub cannot run it before the next release pull request, which is its first real proof. Until then: `actionlint` passes and each step's script is run locally with the action's outputs for a pull request, a push and an error. The site's pull request runs its own CI.
5. A separate reviewer thread reviews each PR. After the merge, the "Reviewer gate" line in the Project instructions needs the new command (Joe's edit, or his yes to it).

## 7. Rollback

Revert the pull request in the repo concerned. Nothing is stored or deployed, and the repos do not depend on each other's change.
