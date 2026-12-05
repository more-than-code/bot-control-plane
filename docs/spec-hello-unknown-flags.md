# Spec: the API ignores unknown hello.programs keys (agent-protocol v1.31)

Rev 1, 2026-12-05, approved by Joe 2026-12-05 (decision card). Implementation notes in §7. Defect Drainer DEF-20261205-api-should-ignore-unknown-hello-programs-yimp (requirement; Joe, 2026-12-05: "I think it should ignore it since it doesn't know about the contract"). Tier 3 (agent-protocol contract). Waits for Joe's approval before code.

## 1. Problem

`parsePrograms` (`api/internal/agentws/session.go`) decodes `hello.programs` with `DisallowUnknownFields`. One key the API does not know makes the whole object invalid, and the API stores the host's programs as disabled (`enabled: false`, no `run_as`): no deploys, no rollbacks, no `upgrade_agent`, no Docker health, no auto-action acks on that host.

So every new agent capability flag (`image_healthcheck_policy` in v1.28, `auto_action_lines` in v1.29) forces a release order: the API ships first, and the API can never be rolled back below the version that knows the flag while new agents connect. DD ll4r is the same trap found in the PR #72 spec.

The rest of the hello frame is already lenient: the frame is decoded with plain `json.Unmarshal`, so an unknown top-level key is ignored. Only `programs` is strict.

## 2. Change

1. **The API ignores unknown keys in `hello.programs`.** `parsePrograms` drops `DisallowUnknownFields`. A key the API does not know is not stored, not logged by value, and does not change the result. The API logs nothing per key (a hello arrives on every reconnect).
2. **Known keys keep every check they have today.** A known key with the wrong JSON type, a project slug that fails the grammar, more than 32 projects, a bad shared network, host file, image pattern or edge image still makes the object invalid and stored as disabled, exactly as now.
3. **`project_listed` stays refused.** It is computed by the API (api-v1 v1.23) and is not a hello field; a hello that sends it is still treated as invalid, as now. This is the one named key the API refuses on purpose.
4. **Contract text.** agent-protocol v1.31 adds: "The server ignores keys of `hello.programs` it does not know. A key it knows is still validated." The v1.28 item 3 sentence ("An API before api-v1 v1.63 refuses a programs object with this key, so the API is released first") stays as history; v1.31 adds that from this API on, a new flag needs no release order.

No api-v1 change: no route, no answer shape, no migration. The Host answer never carried unknown keys.

## 3. Why not the agent side too

The coordinator asked whether the agent should also ignore unknown server keys (`config`, `config_update`, task specs). Recommendation: **no change in bot-agent**.

- Config keys are already gated: the server sends a new `config` key only to an agent that advertised the matching `hello.programs` flag (v1.10 `docker_health`, v1.13 shared networks). That gate is what avoids an order problem there, and the server must keep it for every agent already installed, so an agent-side change would remove nothing.
- Task specs (`image_deploy`, `image_rollback`, `program_start`, helper wire) must stay strict. An agent that silently dropped an unknown spec key (a health policy, a log limit, a secret-key list) would deploy something other than what the person asked for. Refusing with `bad_spec` is the safe answer, and the server already gates spec keys on hello flags.

So the asymmetry is deliberate: capabilities the agent *advertises* are tolerant (unknown means "the API cannot use it yet"), instructions the server *sends* stay strict.

## 4. Rollout

- This helps only from the API release that ships it. APIs before it stay strict, so for any flag added before or alongside this change (v1.29 `auto_action_lines` in PR #72, v1.30 in PR #78) the old rule still holds: release the API first and do not roll the API back below that flag's version.
- Once the production API runs this version (and does not roll back below it), later agent flags need no order: an agent may be released and upgraded before the API that uses its new flag.
- No agent release is needed. No host step.
- Rollback: reverting this change only brings back the strict rule; nothing is stored differently.

## 5. Contract diff

| | Before (v1.3 to v1.30) | After (v1.31) |
|---|---|---|
| Unknown key in `hello.programs` | whole object invalid, stored as `enabled: false`, `run_as: []` | key ignored; the rest is parsed and stored |
| Known key, bad value | invalid, stored disabled | unchanged |
| `project_listed` in `hello.programs` | invalid | unchanged |
| Unknown top-level hello key | ignored | unchanged |
| Server → agent keys (`config`, specs) | agent refuses unknown keys; server gates on hello flags | unchanged |

## 6. Tests and acceptance

1. `parsePrograms` with a valid object plus an unknown key (`"future_flag": true`, and an unknown object value) returns the same `HostPrograms` as without it, `ok` true. Fails on today's code.
2. A known key with a wrong type, a bad slug, 33 projects and `project_listed` each still give `ok` false (existing tests keep passing).
3. A hub test: an agent hello whose programs carry an unknown key leaves the host with `enabled: true` and its `run_as`, and a deploy gate that reads a known flag still works.
4. `docs/contracts/` is not edited (frozen copies); the v1.31 section goes into `docs/contract-status.md` and the umbrella source at release, as usual. `CHANGELOG.md` gets one plain bullet.

Gates: gofmt, `go build ./...`, `go vet ./...`, `go test -count=1 ./api/internal/agentws/...` as a non-root user. No database change.

## 7. Implementation notes (code on this PR)

- Only **top-level** keys of `hello.programs` are dropped when unknown. The value of a known key keeps its strict shape, nested objects included: an unknown key inside `edge`, a `host_files` item (`content` is refused on purpose) or a `shared_networks` item still makes the object invalid, as today. This is item 2 ("known keys keep every check").
- Keys match exactly. Before, Go's decoder matched a known key case-insensitively (`Docker` counted as `docker`); now `Docker` is an unknown key and ignored. No agent sends such keys.
- The known keys are the JSON names of `store.HostPrograms`, so a new flag joins by adding its field there, as before.
- CHANGELOG: no bullet on this PR; the release thread writes the release's CHANGELOG section (the file has no unreleased section). The release notes should say "agent flags no longer need the API released first, from this version on".
