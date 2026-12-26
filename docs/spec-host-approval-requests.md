# Approve several new hosts with one link (api-v1 v1.104, migration 0064)

Rev 2, 2026-12-26. **Approved by Joe on 2026-12-26** (decision card: "Approve as written", so D1 to D6 as recommended), after rev 2 passed its security review. Rev 2 answers the security review of rev 1 (comment on PR 277): a machine never waits longer than 60 minutes after it first asked, a second request is refused while one is pending, the page says which facts are the machine's own words and marks a machine unlike the others, and the fit with protected projects is spelled out. Defect Drainer `DEF-20261226-approve-several-new-hosts-with-one-link-09dq` (requirement). Tier 3: new api-v1 routes, a migration, two MCP tools and a new user-visible flow that gives machines a place in an organization. bot-control-plane only, plus one paragraph in bot-agent's `docs/enrol-agent.md`; the agent, the installer and the agent protocol do not change.

Direction from Joe, 2026-12-26, with four ARM64 machines waiting on four links: "I wonder this approval host can be consolidated in one link", then "this time I will approve one by one, but next time you will have the one link to approve several ... at one time."

## Problem

Since v1.70 a host is enrolled by approval: `install.sh enroll --approve` prints a link with a code, and an organization's owner or admin opens it, picks the organization and the project access, and taps **Approve host** (`docs/spec-host-enroll-approve.md`). One machine, one link, three choices.

When an agent prepares several machines, the person gets as many links and makes the same three choices on each page. On 2026-12-26 that was four links for four identical machines. The earlier item `DEF-20261218-host-approve-link-should-carry-org-proje-1aew` is the same complaint for one machine: the page opens with nothing chosen, though the agent knew the organization and the project.

A machine's request belongs to no organization until it is approved (v1.70 D4), so the console cannot simply list "your waiting machines": it does not know whose they are. Only the codes say which machines belong together, and the agent that ran the commands holds them.

## Goal

The agent makes **one host approval request** that names the codes its machines printed, the organization and, if wanted, one project with an access level. The API answers with one link. The person opens it on a phone, sees every machine with the facts the API recorded when the machine first connected, can untick any of them, and taps **Approve** once. The API then approves each ticked machine as that person, with the checks and audit rows of the existing approve route. The agent reads the outcome, with the new hosts' ids, through a second tool.

A request for one machine is allowed, which answers 1aew: the link opens with the organization and the project access already set.

The privileged-steps rule does not change. No MCP tool and no delegated session approves a host. The agent writes down a proposal, exactly as it does for setup (v1.76) and removal (v1.101) requests.

## The flow

```
agent                               API                                   the person's phone (console)
-----                               ---                                   ----------------------------
runs install.sh enroll --approve
on each machine, keeps each
"approve: …?code=BCDF-GHJK" line
request_host_approval{org, codes,
  grant?, reason?} ───────────────▶ checks the caller and each code,
                                    stores the request (id hashed),
                                    lets each machine wait up to 60 minutes
  ◀── request_id, url, expires_at, items
posts the link, with each
machine's name and code under it
                                                                          opens /enroll/<id>
                                    GET …/page: each machine as    ◀───── page lists the machines:
                                    it first connected                     "arm-1 · BCDF-GHJK · linux/arm64 ·
                                                                           from 20.5.1.9 · asked 4 minutes ago"
                                    POST …/approve {codes, grant} ◀────── Approve (one tap)
                                    approves each ticked machine
                                    as the person
machines collect their credentials
within 5 seconds, as today
get_host_approval_request ──▶
  ◀── state, each machine's result and host id
```

## Host approval request

A request belongs to one organization and to the person whose session made it.

| Field | Rule |
|---|---|
| `codes` | 1 to 20 enrol codes (D5), in the v1.70 format (`XXXX-XXXX`, case ignored, hyphen optional). No code twice. |
| `grant` | Optional `{"project_id", "level": "metrics"\|"deploy"}`, the same shape as the v1.70 approve body. The project must be in the organization. The level is always stated; there is no default. It applies to every machine in the request. |
| `reason` | Optional note from the agent, plain text, at most 200 characters, no line breaks (the v1.31 rule). |

A code can be listed only when its enrol request is `pending` and not expired. Any other code (unknown, expired, denied, approved or used elsewhere) refuses the whole request with `not_found`, "no machine is waiting with code <code>", and counts as a miss in the v1.70 limit of 20 misses per user per 10 minutes, one miss for each such code in the call. The agent then asks again without it, or runs the enrol command on that machine again. One exception keeps a repeated call harmless: a code already approved into this same organization is returned as `already`.

The create answer tells the agent nothing about a machine except its state. Hostname, address and the other facts stay console-only, as v1.70 has them (`delegatedDenyRead`).

**Machines stay as they were asked.** Each host is named after its hostname, with the usual `-2`, `-3` suffix among the organization's live hosts. Renaming happens on the host's page afterwards. Host policy is not touched; it stays in the root-owned `runner.toml` (v1.70).

**Waiting time (D3).** A machine's request lives 15 minutes (`BOT_API_ENROLL_REQUEST_TTL`). Preparing four machines one after another can use that up before the link is even posted. So creating the request moves the expiry of each listed machine to **60 minutes after that machine first asked** (its enrol request's `created_at`), when that is later than what it has, and never past it: a second request, or one from another account, cannot move it again, so a code cannot be kept alive. The request's own link expires with the last of its machines. Sixty minutes is the longest life the TTL setting already allows. The agent on the machine keeps asking every 5 seconds until the server says expired, so nothing changes there; `install.sh check` goes on printing the first expiry, which is then earlier than the real one.

Item states:

| State | Meaning |
|---|---|
| `waiting` | Listed, not yet decided. |
| `already` | Already approved into this organization through its own link. |
| `approved` | Approved by this request; the host appears when the machine next asks, within seconds. |
| `enrolled` | The host exists; the item carries `host_id` and `name`. |
| `skipped` | The person unticked it. Its own link still works until it expires. |
| `refused` | Not approved; carries `error_code` and `message`: expired, denied, or approved by someone else in the meantime. |

Request state: `pending`, `approved`, `declined`; `expired` is computed from `expires_at`. One Approve ends the request, as for removal requests. Each item stores the id of its enrol request beside the code and is approved by that id, so an item can never come to mean another machine. Decline ends the link and decides nothing about the machines: they stay pending under their own codes and expire on their own.

What Approve does for one ticked machine is what `POST /v1/enroll-requests/{code}/approve` does, called as the approver: the request must still be pending, the approver must be owner or admin of the organization, the grant's project must be in it. The machine then collects its credential, and that step checks again that the approver is still owner or admin (v1.70 A5). Machines are handled one by one; one refused machine does not hold back the others. Approve and Decline hold one in-process run guard per request, so two taps cannot run together.

## How the person can tell the machines are theirs

Approving gives a machine a place in the organization and, with a grant, makes it a target for a project's deploys and their secrets. The risk is a machine that is not the person's but looks as if it were.

What the page gives, for each machine:

1. **The code.** It is the one that machine printed in its `approve:` line. The agent's message lists each machine's name and code under the link, so the two lists can be compared, and anyone with a terminal on the machine can check it with `sudo install.sh check`.
2. **Two facts that are the API's own:** the address the machine connected from and when it first asked. The address is the one the person's cloud provider shows for that machine. The page puts these first in each row.
3. **What the machine said about itself** at its first connection: hostname, system and architecture, agent version. A later frame cannot change them (v1.70), but they are the machine's own words: a stranger's machine can call itself `arm-3`. The page labels them "as the machine reports".
4. **A mark on a machine unlike the others.** A row starts unticked, with one line saying why, when at least two other rows share an address group (the same address, IPv4 /24 or IPv6 /64) and it is outside that group, or when it asked more than 30 minutes before or after every other row. The person can tick it.
5. **The count, in the heading.** "Add 4 hosts to More Than Code": a fifth machine stands out.
6. **A name that is taken.** "A host named arm-1 already exists here; this one becomes arm-1-2", because a second machine with a known name is either a rebuild or a look-alike.
7. **One sentence above the button:** "Approve only machines you or your agent set up in the last hour. Check each address and name."

What it cannot give: when an agent ran the commands, the person did not see the terminals, so which codes belong together is the agent's word, and so is the list of names and codes under the link: a misled agent writes both. Swapping one code for a stranger's keeps the count. The design narrows that in three ways. The link opens only for the person whose own agent made it, so a link from a stranger cannot carry a chosen organization (unlike a pre-filled address would). The tool's description tells the agent to pass only codes from enrol commands it ran itself in this conversation, or that the person gave it. And the address and time in point 2 come from the API, not from the agent or the machine, which is what the mark in point 4 is built on.

After approval the check goes on as today: `install.sh check` on the machine prints `enrolled: org <slug>` (agent-protocol v1.32), and the agent confirms that name with the person. A machine approved by mistake is removed on its page or through a removal request (v1.101). Until someone deploys to it, it should have received nothing; the build tests that granting access sends a new host no registry login, env value or file.

## API (v1.104)

| Method | Path | Session | Who | Body | Payload |
|---|---|---|---|---|---|
| POST | `/v1/orgs/{id}/host-approval-requests` | console or delegated (`delegatedHandler`) | owner or admin of the org | the fields above | `{"request_id","url","expires_at","items"}`, 201 |
| GET | `/v1/host-approval-requests/{request_id}` | console or delegated (`delegatedAllow`) | the person who made it | — | `HostApprovalRequest` |
| GET | `/v1/host-approval-requests/{request_id}/page` | console only (`delegatedDenyRead`) | the person who made it, still owner or admin of the org | — | `HostApprovalRequestPage` |
| POST | `/v1/host-approval-requests/{request_id}/approve` | console only (`delegatedDeny`) | same | `{"codes": [...], "grant": {...} \| null}` | `HostApprovalRequest` |
| POST | `/v1/host-approval-requests/{request_id}/decline` | console only (`delegatedDeny`) | same | — | `null` |

`HostApprovalRequest` = `{"state","org_id","grant","reason","created_at","expires_at","done_at","items":[{"code","state","host_id","name","error_code","message"}]}`. `host_id` and `name` are null until the item is `enrolled`.

`HostApprovalRequestPage` is `HostApprovalRequest` plus, per machine, the pending `EnrollRequest` facts of v1.70 (`hostname`, `os`, `arch`, `agent_version`, `always_on`, `remote_addr`, `created_at`, `expires_at`), `name_taken` (true when a live host of the organization has that hostname) and `can_run` with the reason when not. It also carries the organization's name and the projects of the organization, for the access box.

Rules:

- **Create** checks the caller (org owner or admin, else `forbidden`), the shapes, the grant's project and every code. When every code is `already`, nothing is stored and the answer is 200 with `"request_id": null`. Needs `BOT_API_CONSOLE_ORIGIN`, else `unavailable`. With `BOT_API_ENROLL_APPROVAL=off` all five routes answer `not_found`.
- **One open request per organization and user, and it is not replaced.** While one is pending, a second create for that organization is refused: `conflict`, "a host approval request for this organization is already waiting; approve or decline it first". Approve, Decline (also from the Requests page) or the expiry frees the slot. Setup and removal requests replace instead; here a replaced list would put other machines behind a link with the same heading and count, so a second agent connection of the same person must not be able to swap it. At most 20 open host approval requests per user (`store.MaxOpenRequests`).
- **Request id:** a 43-character token stored as its SHA-256 (`secret.NewToken`). An unknown id, someone else's request, or a requester who is no longer owner or admin all get `not_found`.
- **Approve** takes the ticked codes, which must all be items of the request (else `bad_request`), and the project access as the page has it (D2): the stored grant, another project of the same organization with a level, or `null` for none. Each machine is checked again at that moment. Items not named are `skipped`.
- **Passkey (D6):** none, as on the single approve page. When protected projects (v1.103, `docs/spec-protected-projects.md` D8) are built, a grant that names a protected project asks for the passkey here too, through the same guard as the single page. The check is made on the grant sent with Approve, not the stored one, because the person may pick another project on the page. Whichever of the two builds lands second places `…/approve` in the other's route test (v1.103's test walks every route that is not a GET).
- **CSRF:** approve and decline are ordinary console `/v1` writes under the v1.65 rule. Opening the link only reads.
- **Audit:** `host_approval.request.create` (org, request ref, codes, grant, `via` console or delegated), `host_approval.request.approve` (each code and its result), `host_approval.request.decline`. Each approved machine also writes its usual rows, `host.enroll_request.approve` and later `host.enroll`, with `"via":"host_approval_request"` and the request ref.
- **`GET /v1/me/requests`** lists the caller's pending host approval requests, kind `host_approval`.
- **Reading the outcome:** the GET reads each item's enrol request, so `approved` turns into `enrolled` with the host's id once the machine has collected its credential. Rows are removed 24 hours after the request ends or expires, the same time as the enrol requests they point to.

## Database (migration 0064)

`app.host_approval_requests`: `id_hash bytea primary key` (32 bytes), `user_id uuid` (cascade), `org_id uuid` (cascade), `grant_project_id uuid null`, `grant_level text null`, `reason text` (at most 200), `state text` (`pending`, `approved`, `declined`), `items jsonb` (code, enrol request id, state and each result), `created_at`, `expires_at`, `done_at` (set exactly when the row leaves `pending`). Indexes: the per-user open count `(user_id, expires_at) where state = 'pending'`, and the cleanup `(expires_at)`.

Explicit `deploybot_api` grants (SELECT, INSERT, DELETE, and UPDATE on `state`, `items`, `grant_project_id`, `grant_level` and `done_at` only), a `TestHostApprovalRequestsAsAPIRole` test that runs the store code as that role, memstore parity, the integration truncate list and the 0015 rollback helper, and a down file that drops the table. `app.enroll_requests` gets no new column; moving `expires_at` uses the UPDATE grant it already has.

## Console

New page `/enroll/[id]`, a stand-alone approve page like `/setup/[id]` and `/remove/[id]` (`docs/spec-approve-pages.md`), built for a phone first. The page `/enroll?code=` stays as it is.

- The kit's three lines (`ApprovalWho`): *Approving for* **{organization}**; *Who it affects* the chosen project, or "No project yet"; *You approve as* {role}, with "Signed in as" and the email.
- A heading "Add 4 hosts to {organization}". The organization is fixed by the request; for another one, the agent asks again.
- **Project access**, once for all machines: the box of the single page (none, or a project of this organization with Metrics or Deploy), set to what the agent proposed, with the line "Proposed by the agent" while it is unchanged (D2). With Deploy chosen, one line under the box: "This project's deploys, with their secrets, can go to these machines."
- One row per machine with a checkbox, ticked: the name it will get, its code, the address it connected from and "asked 4 minutes ago", then "as the machine reports": hostname, system and architecture, agent version. A taken name adds the line from the section above. A machine unlike the others (point 4 there) starts unticked with its reason: "Connected from a different network than the others" or "Asked 40 minutes before the others".
- A machine that cannot be approved now is unticked and disabled and says why in one line: "Expired: run the enrol command on it again", "Denied", "Approved by someone else", "Already added".
- When there is one, the agent's note under "Note from the agent", as plain text.
- The sentence "Approve only machines you or your agent set up in the last hour. Check each address and name."
- **Approve {n} hosts** and **Decline**. The number follows the ticks and the button is disabled at zero. After Approve the rows show their result in place and turn into links to the host pages as the machines arrive; the page checks every 5 seconds for two minutes, as the single page does.
- Expired, declined, used or unknown links show one plain sentence: ask the agent for a new link.
- The Requests page lists pending host approval requests.
- Text in English, Simplified and Traditional Chinese in the same pull request (`t()`, `console/docs/i18n-terms.md`).

Product Kit parts used, all already adopted and frozen here: `approval` (`ApprovalWho`), `card`, `checkbox`, `select`, `button`, `notice`, and on the server `token`. No new shared component and no kit change is expected, so no Product Kit item is filed. One thing changes that: `docs/spec-approval-effects.md` (PR 278, approved by Joe on 2026-12-26 and in `dev`) gives every approve page a shared look, built in Product Kit (`DEF-20261226-approve-pages-a-shared-visual-language-f-d26j`), and names this page as a user of it. The page uses those pieces as that spec says, once the kit release that carries them is adopted.

## MCP

Two tools, following `deploybot-mcp-tool`:

- **`request_host_approval`** `{org_id, codes, project_id?, level?, reason?}` → `POST /v1/orgs/{id}/host-approval-requests`. Result: the link alone on the first line, then `request_id`, `expires_at` and the codes with their states. The description says: it approves nothing; the person approves in the console; needs org owner or admin; pass only codes from `approve:` lines of enrol commands you ran in this conversation or that the user gave you; under the link, list each machine's name and code; check with `get_host_approval_request`; the note is shown to the person as plain text.
- **`get_host_approval_request`** `{request_id}` → the GET. Result: the state and each code's state, host id and name. Reads stored data; contacts no host.

Also:

- The MCP server instructions are at their 1500-rune cap; the sentence on links gains the tool's name only if it fits, else the tool descriptions carry it.
- The rule in `AGENTS.md` and the `deploybot-mcp-tool` skill gains the exception in words: a tool may *ask* for hosts to be approved through a host approval request; it never approves one.
- bot-agent `docs/enrol-agent.md`, step 6 (a paired docs-only pull request): with the Deploybot MCP server connected and the user an org owner or admin, call `request_host_approval` with the code or codes and give the user that one link in place of the `approve:` lines. Without it, the `approve:` link works as before.
- `mcp/docs/design.md` rows, `docs/contract-status.md`, both design docs, and `CHANGELOG.md`: "Adding several machines at once? Your agent can give you one link that lists them all, with the organization and project already chosen, and you approve them with one tap. MCP: `request_host_approval`."

## Security

| Threat | Answer |
|---|---|
| A misled agent lists a machine that is not the person's (a code planted in a page or a message it read) | The agent can only propose. The page shows each machine's code, the address and time the API recorded, what the machine reports about itself (labelled as such), the count and a taken name, and leaves a machine unlike the others unticked; the tool tells the agent which codes it may pass. Section "How the person can tell" says what remains the agent's word. |
| A stranger sends the person a link with the organization already chosen | Not possible with this link: it opens only in the requester's own signed-in console session, while they are owner or admin; everyone else gets `not_found`. The id is 256 bits and stored hashed. This is why the choices travel in a stored request and not in the address (see Alternatives). |
| Reading machines' facts over MCP | The create and read answers carry states only. Facts are on the console-only page route. |
| Code guessing through the new route | An unknown code is a miss in the v1.70 counter: 20 per user per 10 minutes, among about 2.6 × 10^10 codes. |
| A link that approves by itself, or CSRF | The GET only reads. Approve is a POST under the console CSRF rule and is refused to delegated sessions, so an agent cannot approve its own request. |
| The state changes between asking and approving | Approve checks every machine again; one approved or denied elsewhere is refused and the rest go on. The collect step checks the approver again (A5). |
| Longer waiting requests fill the cap of 200, or keep a leaked code alive | Anyone owns some organization, so "owner or admin" limits nobody here. The limit is the clock: a machine's expiry is never later than 60 minutes after it first asked, whoever lists it and however often. New requests stay limited per address (v1.70, v1.80). |
| A second agent connection of the same person swaps the list | A pending request is not replaced; the second create is refused with `conflict`. A stolen connection can still put one request into the person's Requests list; the page's checks above apply to it, and Decline removes it. |
| A grant for a sensitive project | The grant is shown and can be lowered or removed on the page. A protected project asks for the passkey once v1.103 is built. |
| The note misleads the person | Plain text, 200 characters, no links rendered, under "Note from the agent". |
| A stolen console session | Gains nothing new: it can already approve any code it knows on the single page. |

## Contract diff

- **Before:** a waiting machine is approved only through `POST /v1/enroll-requests/{user_code}/approve`, one at a time, console only; MCP offers nothing for it.
- **After (v1.104):** the five routes above, `HostApprovalRequest`, `HostApprovalRequestPage`, audit actions `host_approval.request.create`, `.approve`, `.decline`, the `via: host_approval_request` detail on `host.enroll_request.approve` and `host.enroll`, kind `host_approval` in `GET /v1/me/requests`. Creating a request can move a listed enrol request's `expires_at` to 60 minutes after that enrol request's `created_at`, never later. MCP tools `request_host_approval` and `get_host_approval_request`.
- **Unchanged:** the three `/v1/enroll-requests/{user_code}` routes, their delegated policy and answers; `EnrollRequest`; the limits on new enrol requests; agent-protocol; the installer and its output; `runner.toml`; setup and removal requests.

## Alternatives not chosen

- **Several codes in the plain link** (`/enroll?code=A&code=B`), with the organization and project as further parameters (the wording of 1aew). It needs no table and no tool. But anyone can write such an address for anyone, so a stranger's link would arrive with the victim's organization chosen and only the tap left; the agent cannot read the outcome; and the link is not on the Requests page. Offered to Joe as D1's other option.
- **`install.sh enroll --org <slug> --project <slug>`**, the machine saying where it wants to go. It needs a bot-agent release and an agent-protocol change, and a machine's own claim about its owner proves nothing.
- **A list of waiting machines on the Hosts page.** A request belongs to no organization until it is approved (v1.70 D4), so the list would show every admin every stranger's machine.
- **A host step in setup requests.** A setup request names hosts that exist; a waiting machine is not a host yet, and its 15-minute life does not fit a 24-hour link.

## Rollout and rollback

One server release with migration 0064 (migrate, then API; the console ships in the API). No agent release and no order to keep; the bot-agent docs paragraph merges after the server release. Rollback: roll the API back, then the down migration; only pending requests are lost, and hosts already approved stay.

Build: two pull requests into `dev`, in default-model threads: the API, store, migration and MCP tools, then the page; plus the docs-only bot-agent pull request.

## As built

Choices made while building, none of which changes D1 to D6:

- Approve is one database transaction with the request's row locked, which takes the place of the in-process run guard. A machine that can no longer be approved is refused inside it and does not hold back the others.
- The table has two more columns, `client_name` and `client_host`: the connection that asked, which the page names (the note of the security review on PR 277). Empty when the request was made from the console. The page payload has them as `asked_by {"name","host"}` or null.
- The page payload per item: `machine` (the v1.70 facts plus `new_name`, `name_taken`, `unlike` (`network`, `earlier`, `later`, `apart` or null) and `unlike_minutes`), `can_run`, `reason_code` and `reason`; at the top `org_name`, `projects` and `asked_by`. `machine` is null once the enrol request expired, was denied or went to another organization, as v1.70 shows no facts then.
- A create that names codes nobody waits with names all of them in one answer, one miss each.
- A machine that was approved but did not come back for its credential in time reads as `refused` with `expired`.
- `already` items carry no `host_id` or `name`.

## Tests

- API: route entries in `delegated_routes_test.go` (create and read allowed to delegated; page, approve and decline refused); authz (not an org admin, a project of another org, someone else's request, requester demoted before approving); shapes (no code, 21 codes, a code twice, a level without a project); an unknown, expired, denied or elsewhere-approved code refuses the request by name and counts as a miss; a code approved into this organization is `already`; one miss counted per unknown code; expiry moved to 60 minutes after the machine first asked, never shortened, and not moved again by a second request or another account's request; a second create while one is pending is refused and Decline frees the slot; an item is approved by its stored enrol request id; granting access sends a new host no registry login, env value or file; Approve approves the ticked machines with the page's grant, skips the others, refuses one that expired and still approves the rest; the machines then enrol through the real hub with the grant and the hostname rule; a second Approve changes nothing; Decline leaves the machines pending; the create and read answers hold no hostname or address; audit rows; CSRF on approve; `BOT_API_ENROLL_APPROVAL=off`.
- Store: both stores (parity), `TestHostApprovalRequestsAsAPIRole`, migration up, down, up.
- MCP: args validation, the API path called, the link first, result shape, description checks.
- Console: the page's states at phone width (pending with four machines, a taken name, a machine on another network and one that asked much earlier, both unticked, the Deploy line, a machine that cannot be approved, a changed project access, the results, expired), in the three languages, `pnpm check`, `pnpm test`, and the phone measuring script.
- Gates: the ones the path map selects (`go`, `db`, `console`).

## Decisions for Joe

- **D1. Who makes the one link?** Recommended: **the agent, over MCP, as a stored request** that only the person whose agent asked can open. The other option is a plain link with several codes and the choices in the address: smaller to build, but anyone could send you one with your organization already chosen.
- **D2. What can be changed on the page?** Recommended: **the project access** (another project, a lower level, or none), because 1aew asked that the pre-filled choice stay editable; **the organization is fixed**; machines can be unticked. The stricter option is the setup-request rule: nothing editable, only untick.
- **D3. How long does the link live?** Recommended: **each listed machine waits up to 60 minutes from when it first asked, and the link lives as long as its last machine**, so four machines prepared one after another do not expire before you open the link. The other option keeps each machine's 15 minutes.
- **D4. Who approves?** Recommended: **only the person whose agent asked**, an owner or admin of the organization (the setup and removal rule).
- **D5. How many machines in one request?** Recommended: **20**, all into one organization with one project access.
- **D6. A passkey at Approve?** Recommended: **no**, as on the single page today; it comes with protected projects (v1.103) when the grant names a protected project.
