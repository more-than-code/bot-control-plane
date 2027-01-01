# The console's assistant asks for the bigger jobs (api-v1 v1.157, migration 0094)

Rev 3, 2026-12-31, after the independent security review (passed with rev 3's three changes). The design was approved by Joe on 2026-12-31 (project chat, "go ahead as suggested", to the document "What the assistant may do next"). Nothing in it changes what Joe approved. Defect Drainer `DEF-20261231-the-console-s-assistant-can-t-help-carry-k2sv` (requirement). Tier 3: a contract version, a migration and a user-visible flow. bot-control-plane only; no agent-protocol change. Builds on `spec-deploy-agent.md` and is built after its step 3.

## Problem

The assistant can prepare a deploy, but for a database backup, a new project or a copy of an app's files it can only name a page. The person's own AI agent can already ask for each of these with one link.

## What the person gets

- "Set up daily backups for the shop database": the assistant answers in a sentence and shows a card with one button, **Review**. It opens the approval page that exists today. The person reads and approves there, with a passkey wherever that page asks for one.
- "Back it up now": a card with **Confirm**, as for a deploy.
- "Never mind": a card with Confirm that takes the open request back.
- The approval page says that the assistant in Deploybot asked.

## The rule

The assistant changes nothing. For these jobs it makes the same request an AI agent makes, through the same route and checks. Only the person's console session can approve one, on its page. No approval page, approve route or check changes, except the line that says who asked.

## Decisions

| # | Question | Decision |
|---|---|---|
| R1 | How a request is made | The tool goes through the one dispatch function (`spec-deploy-agent.md`, "The assistant's principal") to the create route of the request. All five are open to an AI agent today, and their approve and decline routes refuse the assistant as they refuse an AI agent. |
| R2 | The one-time id | The tool drops it from the route's answer and returns only the action; what the model gets is the fixed sentence "The card is on the person's screen. Nothing has changed." The action keeps the id's hash. The card opens the page by the request's **handle** (`h-` and the hash, api-v1 v1.33 item 8), which works only on the console's routes and only for the signed-in person who owns the request. |
| R3 | One at a time | One card waits in a chat, as today. A new card ends the older one, and when that was a request nobody answered, the request is taken back too. The chat's open request is found by the request's own state, not by its card's. |
| R3a | How a request is taken back | One function takes the run guards of setups and removals and then withdraws, as `POST /v1/requests/{id}/withdraw` does today. That route, a new card, Cancel and a confirmed take-back all use it, outside the transaction that stores an action. An approval that is running wins: the request and its card stay, and no new card is made. When some steps of a setup already ran, the answer names them and does not say that nothing was changed. |
| R4 | Taking back | The tool takes no id. It is for the open request of this chat, so the assistant cannot take back a request of the person's AI agent or of another chat. Those are declined on their page. The request and its card stay as they are until the Confirm; cancelling the take-back leaves them. |
| R5 | Turns the person did not type | A follow-up turn cannot use any tool of this spec. While a request of the chat is open, it cannot make any card at all, the older kinds included. It says what happened and what comes next, and waits for the person. |
| R6 | The model's words on a page | The reason is always empty; the page says who asked instead. A name the person wants for a new project, database or volume, and a domain's pattern, do come through the model. They follow the character rule of a request's reason (no control, invisible or direction-changing characters) besides their own rule, and card and page show each in a row of its own, as text. |
| R7 | Host rules | The setup tool has no field for a host's policy or its edge. When a project needs one, the assistant says so and opens the host's page. |
| R8 | Codes of waiting servers | A code counts only when the person typed it in this chat. Typed means: a message with the role `user` that is not a follow-up's note, or the text of the present turn when the person typed it. Whole words are compared, after the code is brought to its normal form. The check comes before the route, so a refused code is no miss for the person. Text that the person pasted counts as typed; the approval page is the check for it. |
| R9 | Database addresses | Setting up backups needs the name of the setting that holds the database's address. The assistant does not read those names. The person types it (`set.KEY`, the whole name, checked as in R8), or the assistant opens the Databases page, where the form offers them. A value that looks like an address is never passed on. The login for reading only is not in the tool. |
| R9a | A database that exists | The tool changes only the settings it names. The server starts from the stored ones, as `prepare_image_version` does, and checks that nothing else differs. The card then says "change", lists every changed field with old and new, and is one level higher when less is kept. |
| R9b | What the page has ticked | The tools for a restore, a final move and a final copy do not take the list of services to stop. The page proposes them, as it does without a list. |
| R10 | Switch and limits | The switch "The assistant may prepare changes" and the daily limit of prepared changes cover these too. No new setting. The limits of the request types themselves stay. |
| R11 | Never | Secret values, files, logins, members, host rules, SQL and SSH commands, unlocks, turning protection on or off, the backup storage's key. |

## Tools

| Tool | Route | Page or card |
|---|---|---|
| `request_setup`: a new or existing project, access of hosts to it, a domain | `POST /v1/orgs/{id}/setup-requests` | Review, `/setup/` |
| `request_database_setup`, `request_database_restore`, `request_database_move` | `POST /v1/projects/{id}/database-requests` | Review, `/database/`, `/restore/`, `/move/` |
| `request_volume_copy` | `POST /v1/projects/{id}/volume-copy-requests` | Review, `/copy-volume/` |
| `request_host_approval` | `POST /v1/orgs/{id}/host-approval-requests` | Review, `/enroll/` |
| `request_host_removal` | `POST /v1/orgs/{id}/removal-requests` | Review, `/remove/` |
| `prepare_backup` | `POST /v1/projects/{id}/databases/{name}/backup` | Confirm |
| `prepare_take_back` | the store's withdrawal | Confirm |

New reads: `list_databases` (name, host, schedule, state of the last run, what is missing), `list_database_backups` (id, time, size, kind, tested or not) and `list_org_domains` (id, name, verified or not, its project), each from the route an AI agent reads and with only these fields. `get_entry` also gives the names of the entry's volumes, never their paths.

When a create route answers that everything asked for is already true, there is no card and the assistant says so. A refusal is told in words, as for a plan.

## The action

`app.assistant_actions` holds one of three things: a plan (today), a request, or a direct step (backup, taking back).

- **Request.** The row is stored in a new state, `open`, and what people see follows the request: approved is `done`, declined is `cancelled`, taken back is `withdrawn`, past its time is expired. It is read from the request each time the action is read, so it is right when the person approved in another tab. When the request's row is gone, the action has ended. `expires_at` is the request's own. Approved means that the person said yes and the page's work began; how a restore or a copy goes on is on its page, and `outcome` for a request is always `approved`.
- **Direct step.** Nothing is stored in a plan table, because these routes have none. Its row is stored as `open` too, for five minutes as a plan's, and for a take-back at most until the request's own end. The action holds the project, the database's name and its id, or the hash of the request to take back. Confirm runs exactly one of two functions, chosen by the action's kind, never a stored route. The backup runs as the person's own session through its normal route, which checks role, state and hourly limit again; it is refused as `changed` when the name now belongs to another database. `backup` and `take_back` stand in one list of kinds that skip the guard of protected projects at Confirm, as their routes do today; every other kind, also a later one, is guarded, and the card's `passkey` reads the same list. The action ends as `queued`; the assistant reads the list to say how it went.
- **The order.** First the new request or plan is made, then the chat's older request is taken back, then the action is stored; the store refuses it when the chat has another open request. When a later step fails, the new request is taken back at once. A person has one open host approval in an organization: while one is open, the assistant says that it has to be answered or taken back first.
- **Confirm** on a request's action answers `conflict` and changes nothing. **Cancel** on it takes the request back. Turning protection on leaves the new forms as they are.

After Review, the open chat asks for the action's state when the page gets the focus back, and as it does today for a running deploy. When it ended with an approval, the follow-up turn of today runs under R5. Its note for `approved` is a fixed sentence: the person approved it, perhaps not every part, so look before saying what was done. For servers it gives only their number. A request that the assistant took back has a text of its own on its page ("The console's assistant took this request back").

Deleting a chat leaves an open request as it is. It ends by itself, and is under Requests until then.

## The card

Title, level and what it touches come from the console's table by kind, in three languages. The rows are built by the server from the stored request, never from the model's input: organization, project, hosts, the access they get and its level, the domain, database, which backup, "from" and "to" (with the slug when it is another project's), rehearsal or final, and the project that new servers may serve. The approval page stays the place that shows everything. Restore, a final move, a final copy and removing servers are at the highest level.

Review is a link to the page in a new tab, so the chat stays. It never has the focus by default.

Product Kit: the chat's action card needs a form with one link button in place of Confirm and Cancel, and the state "waiting for your answer on its page". Filed there; the console part waits for that release.

## API (api-v1 v1.157)

| Place | Before | After |
|---|---|---|
| A chat's action | `project_id` and `project` always set; `kind` one of the plans | `kind` also `setup`, `database_setup`, `database_restore`, `database_move`, `volume_copy`, `host_approval`, `host_removal`, `backup`, `take_back`; `project_id` null and `project` empty where there is none; `org`; `review`, the page's path, or null |
| `outcome` | as today | also `approved`, `queued` |
| `POST /v1/assistant/actions/{id}/confirm` | runs the plan | also a direct step; `conflict` for a request |
| `POST /v1/assistant/actions/{id}/cancel` | ends the card | for a request, takes it back too |
| `GET …/page` of the five request types | | `via`: `mcp`, `assistant`, `console` (the person asked on a page), or null when it is not known; then the page has no line. `asked_by` of the host approval page stays as it is, null for the assistant, and the page then shows the assistant's line and not the person's name |

All additions. An open console of an older version shows no card for a kind it does not know. No new route, so no new entry in the lists of delegated and protected routes.

## Data (migration 0094)

- `assistant_actions`: `plan_table` also takes `request` and `step`. For a request, and for taking one back, `plan_hash` is the request's hash. New columns `org_id`, `org_name`, `request_type` and `database_id`, each null or empty for a plan. `state` also takes `open`, for the two new forms only. `project_id` stays required, with the zero id where there is no project; the API answers that as null. So an older version still reads every row.
- `via` (`mcp`, `assistant` or `console`; null for rows from before), written by the create route from the session, on `setup_requests`, `database_requests`, `volume_copy_requests`, `removal_requests` and `host_approval_requests`.
- Explicit grants for `deploybot_api`, with a test as that role.
- Down: deletes the new kinds of action, drops the columns, restores the check. An open request stays valid. It joins the down-and-forget helpers.

## Acceptance

1. Each request tool makes one request and one card. Nothing else changes until the person approves on the page. The page says that the assistant in Deploybot asked, and shows no reason.
2. Neither the one-time id nor the handle is in anything sent to the model. The id is not stored, logged or sent to the browser.
3. A test walks every tool: none reaches an approve route, and each approve route refuses the assistant.
4. A viewer gets a refusal in words and no request. So does a project admin who asks for something only the organization's admins may do.
5. A code or a setting's name that the person did not type in this chat is refused before the route runs and counts no miss, also when a log line, a tool result or the assistant's own answer holds it.
6. In a follow-up turn no tool of this spec works. With an open request in the chat, a follow-up after a deploy cannot prepare a restart either, and the request stays open.
7. A second card takes back the first request. Approve and take-back at once: one counts, and both screens say which. Tested for a database request, and for a setup and a removal held between two of their steps, through each of the three ways of R3a.
8. Taking back cannot touch a request made by an AI agent or in another chat.
9. A backup starts once for two presses, only on Confirm, and not when the database was replaced under the same name.
10. With the switch off, open cards cannot be confirmed and no request can be made. A request already open can still be answered on its page.
11. Confirm of a request's action is refused. On a protected project only `backup` and `take_back` go through without the passkey.
11a. Changing one setting of a database's backups leaves every other as stored, also when the assistant leaves them out.
11b. The previous version's store statements run over rows of both new forms: reading, cancelling and preparing in that chat work.
12. Migration up, down and up. Card and page lines in three languages, on a phone, in light and dark.

## Build order

1. Server: migration, the store, the reads, the tools, the rules of the prompt, `assistant_parity_test.go`, `support/llms.txt`, the changelog. One PR.
2. Console: the card's new form from Product Kit, the line on the five pages. One PR, in the same release.
3. A trial by the owner on a test project before a release opens it, because the switch may already stand on Everyone. The release that carries this names it on its card for Joe.

## Rollback

Turn the switch off, or go back a version. The migration can stay: an older version acts only on rows in the state `waiting`, and the new forms are never stored in it. It does not take them back or confirm them, and an older console shows no card for a kind or state it does not know. Requests that are open can still be answered on their pages.
