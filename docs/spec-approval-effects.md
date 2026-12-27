# Approval pages say what an approval changes, writes and installs

Rev 3, 2026-12-26 (amendments A1 on the title and A2 on the story strip, below, both approved by Joe; before them, rev 1 plus the review's two corrections, F1 on names and F2 on what Low means; the approved design is unchanged). **Approved by Joe on 2026-12-26** (decision card in the project thread: "Approve as previewed", so D1 and D2 as recommended; D3 stays out of this work, as recommended). Defect Drainer `DEF-20261226-approval-pages-don-t-say-what-an-approva-bwaw` (requirement). Tier 3: a user-visible flow on every approval page. Console only: no api-v1 change, no migration, no agent change. One MCP tool description changes. The shared visual language is Product Kit's and is filed there.

Preview at phone width: today's page, the proposed page for a one-step and a four-step request, and the shared visual language with a glance test (the words hidden):

![Preview of the approval page](images/approval-effects-preview.png)

## Problem

On 2026-12-26 Joe opened four setup links. Each held one step, "Give it Deploy access to <host>", for the throwaway project "ARM64 test". The page was titled "Set up ARM64 test on <host>". He could not tell what he was approving:

- "It's a script. It's a what?" Is it a service, a catalog entry, a script, a container?
- "So what it will install? It'll change the policy file for the allow list, or it will do what? I cannot tell."
- "From wording it tells in some, but from understanding perception I can not tell."
- "Just tell me what will it install, what it will write, what it will change."

The true answer was short: one permission changes in Deploybot. Nothing is installed, nothing is written on the machine, and the policy file stays as it is. The page said none of it, because:

1. **The title names a goal, not the act.** "Set up X on host" reads like installing something. The act is in a small checkbox row further down.
2. **Nothing says what does not happen.** A page lists only the steps a request has. A person who wonders about the policy file finds no line about it and cannot tell "not touched" from "not mentioned".
3. **Facts and the agent's words look alike.** "Note from the agent" sits between the host line and the steps, in the same type as the facts.
4. **Nothing says what the approval leads to.** Deploy access by itself runs nothing, but it lets the project run containers on the host. Which ones, and who can start them, is not on the page.
5. **Nothing says how long it lasts** or where to undo it. "Expires" is the link's time, and reads like the permission's.

More sentences would not fix this. Joe's direction (2026-12-26, voice call):

- "Severity levels. And graphics, like icons, will tell people what it touches, what it is about."
- "Colour, icons, shapes." "This colour is like a language."
- "Without looking into the words, the text, people will grab the idea at the first glance."
- "This kind of language should be baked into the shared product kit. And every consumer product's approve page should adopt it."

So the answer is a small visual language, the same on every approval page of every product, with the words there to confirm it.

## The visual language

**Level: how serious.** Three levels. Each is a colour, a shape and a word together, so colour never carries the meaning alone:

| Level | Shape | Colour | Means |
|---|---|---|---|
| Low | Circle with a tick | Green | Only records change. It changes nothing on a machine and lets nobody run anything there. Undo any time. |
| Medium | Diamond with an exclamation mark | Amber | Gives someone power on a machine or over a secret, or writes on a machine. |
| High | Octagon with a cross | Red | Stops a service, replaces or deletes data, or cannot be undone. |

**Touches: what it is about.** A strip of five icons, always all five, always in this order: **Access** (key), **Host files** (page), **Programs** (a box with a play mark), **Secrets** (padlock), **Data** (database). A touched one is lit in the level's colour. The others are struck out, so "not touched" is as visible as "touched".

**Who sets them.** A fixed table in Deploybot's code, from the kind of each stored step (below). The agent that asks has no field for the level or the touches and cannot change them. A request takes the highest level of its steps and the union of their touches.

| Request or step | Touches | Level |
|---|---|---|
| Setup: create a project | Access | Low |
| Setup: Metrics access to a host | Access | Low |
| Setup: Deploy access to a host | Access | Medium |
| Setup: assign a domain name | Access | Medium |
| Setup: host policy lines | Access, Host files | Medium |
| Setup: turn on the host's edge, or allow it where its switch is on already (`docs/spec-setup-edge-on.md`) | Host files, Programs (with a policy line also Access) | Medium |
| Secret value, file | Secrets | Medium |
| GitHub login | Secrets | Medium |
| Copy of values | Secrets | Medium |
| Database backups | Programs, Data | Medium |
| Database restore | Programs, Data | High |
| Database move, rehearsal | Data | Medium |
| Database move, final | Programs, Data | High |
| Host removal | Access | High |
| New host | Access | Medium |
| App sign-in (device, consent) | Access | Medium |

Metrics access stays Low, as approved, although it lets the project's members and their agents read the host's charts and its process list with command lines, which can hold secrets. Low does not mean "nothing can be read" (the review asked for this wording, 2026-12-26; making it Medium would change the approved table and go back to Joe). Its rows say what can be read.

The ARM64 request is Medium, not Low: Deploy access lets a project run containers on a machine, and the page should say that honestly while showing that the approval itself installs nothing.

## What the person sees after this

Top to bottom (see the preview):

1. **A title that names the act.** A request with one step is titled by that step: "Let project “ARM64 test” deploy to host “arm64-ubuntu-24”". A request with several is titled by its changes (amendment A1).
2. **The level banner**, right under the title: the shape, the level, the kind of approval ("Medium · Permission", "High · Database restore") and one line that says why.
3. **The three lines** of who it is for (`ApprovalWho`), unchanged.
4. **"What it touches":** the strip of five icons, and one line that names the ones not touched.
5. **"What Approve does": four rows, always these four, always in this order, always all shown.**

   | Row | Says |
   |---|---|
   | Changes in Deploybot | What is stored or changed on the server: a permission, a project, a domain name, a secret value. With what is there now. |
   | Writes on the host | What changes on the machine's disk: lines in `/etc/bot-agent/runner.toml`, a file. Or **Nothing**. |
   | Installs or starts | What is downloaded, started, stopped or restarted on the machine by this approval. Or **Nothing**. |
   | Lasts | Until when, and where to undo it. Or that it cannot be undone. |

   A row whose answer is "Nothing" is still shown, greyed, with a dash. A row with a change has a filled marker and a count. The rows are the words behind the strip.
6. **The changes**, with checkboxes, only when there is more than one. Each row carries a small tag, "Deploybot" or "Host file", that says where it acts. A request with one step shows no checkbox: there is nothing to leave out, and Decline is the other choice.
7. **"After that, {project} can":** what the approval makes possible, from Deploybot's own records at that moment, marked "From Deploybot's records, read just now":
   - what Deploy (or Metrics) access lets the project do on the host;
   - who that is: the number of members, and the agents that act for them;
   - what is in the project's catalog now (entry names and images), with "Members can add more";
   - which images the host's policy allows, and whether it allows this project at all. When it does not: "This host does not allow {project} yet, so nothing can be deployed until an admin allows it on the Policy tab."
   - for a domain step, the names it can serve.

   A fact that cannot be read shows "Could not be read" in its row. A row is never left out silently.
8. **"What the agent says it is for":** the agent's note, set apart as a quotation with a rule down its side and the line "Written by the agent. Deploybot has not checked it." It comes after the facts. With no note, the section says "The agent gave no reason."
9. **"This link works until …"** next to the buttons, so it is not read as the permission's end.
10. **A button that names the act:** "Give Deploy access" for one step, "Approve 4 changes" for several (the removal page already does this with "Remove 3 hosts"). Decline is unchanged.

The long sentence above the buttons today ("Approve runs the ticked steps now, in this order, as you. Every step only adds…") goes: the rows say it. "Untick a change to leave it out" stays for a request with several.

Nothing changes in what a request does, who may open it, how long the link lasts, or what the API checks.

## Amendment A1: the title says what the ticked boxes do (2026-12-26)

After the approval Joe used today's page again and named the gap exactly: "The title just says the purpose of this approval. But the tick box is just for give access. So there is some understanding gaps." He read "Set up ARM64 test on …" as starting a test, and "ARM64 test" is only the project's name. Rev 2 already titles a one-step request by its act. This closes the rest:

1. **No title names a goal.** "Set up …" goes for requests with several steps too. The title is built from the ticked steps and from nothing else: one ticked step gives that step's sentence; several give the count, "4 changes for project “Tutored Ops” on host “bot-ops-vm”", and the level banner's line says which kinds.
2. **One source.** The title, the tick-box rows and the button come from one function over the ticked steps, so they cannot say different things. Unticking a step changes all three at once, with the banner and the strip. With nothing ticked the title says "Nothing to approve" and the button is disabled.
3. **A name carries its kind word.** In the title, the button and every row: "Let project “ARM64 test” deploy to host “arm64-ubuntu-24”", never "Let ARM64 test deploy …". With the fixed name style of rev 2, a project's name cannot be read as an action or a purpose.
4. **Purpose has one place:** "What the agent says it is for". Nothing else on the page speaks of what the approval is meant to achieve.

The preview's titles are updated. Acceptance, added: the title and the button change when a step is unticked and always match the ticked rows; no title starts with "Set up"; every project and host name in a title follows its kind word.

## Amendment A2: the whole story as a small flow (2026-12-26; Joe approved it as previewed, 21:48Z, under the heading "The whole story")

Joe, after A1: "Sometimes we also need a diagram, a flow diagram. When you tick this box, the permission is in place. And then the test would be running. This is the whole story." And: "When I give this access, the workflow will be unblocked, so it will run." Where it lives: "Baked into the Product Kit first, as the shell."

A strip of at most four steps under "What it touches" (see the preview). Each state has a shape and a word, never colour alone:

| Step | Word | Shows | Source | Look |
|---|---|---|---|---|
| 1 | Done | Who asked and when | The request | A tick |
| 2 | Waits for you | What Approve does, in two or three words, following the ticks ("1 permission", "4 changes") | The ticked steps | The filled one, in the page's primary colour |
| 3 | After you approve | What the approval makes possible ("The project can deploy here") | The fixed table, as "After that" | A lock, dimmed |
| 4 | The agent says, not checked | The agent's note, cut short, in quotation marks | `reason`: a claim | A lock, dimmed, **dashed outline, italic, set apart** |

- **The approval is the blocking step.** Everything after step 2 carries a lock, and one line under the strip says that nothing after it happens until Approve.
- **What Deploybot knows.** Everything Deploybot itself does on Approve (records, the policy file, a domain) is inside step 2. After an access approval Deploybot starts nothing: a deploy happens only when the agent or a person asks for one. So step 3 says what becomes possible, a fact, and step 4 is the agent's claim about what it will do, and says so.
- **Only the order.** The strip adds no fact: steps 1 to 3 repeat, in a few words, facts the page states below ("What Approve does", "After that"), and step 4 is the note. The detail stays in those sections.
- **Only where it helps.** It shows when the approval makes something possible later (step 3 exists) or the agent gave a note. A value, a file, a host removal or a restore, where Approve is the whole story, shows no strip. With no note there is no step 4.
- **After the answer the strip stays, with its state changed.** Approved: steps 2 and 3 are ticked ("You approved", "Now possible"); step 4 stays dashed, with "Deploybot starts nothing by itself". Declined or expired: step 2 shows a cross ("Declined", "Nothing changed") and step 3 "Not possible"; step 4 is gone.
- **Phone.** Wide pages show one row; at 390 px the steps run downwards, one per line, with the state word above each caption.
- **Product Kit first** (Joe): the kit piece `ApprovalStory`, optional, placed in `ApprovalCard` and `ConsentCard` after the touches. It takes a short list of steps (state, word, caption) from the product; Deploybot builds that list from the stored request. Kit item d26j.

Acceptance, added: step 2 follows the ticks; the claim step is dashed and never looks like steps 1 to 3, also in greyscale; a request with no later effect and no note shows no strip; the strip shows the right state after approve, decline and expiry; no sideways scroll at 390 px.

## Facts and claims

| On the page | Source | Trust |
|---|---|---|
| Level, touches, kind, title, the four rows, the changes | Written by the console from the stored request and the live state in `GET /v1/setup-requests/{id}/page` | Fact |
| "After that" | Read by the page with the person's own console session: the host's policy (`GET /v1/orgs/{id}/hosts/{host_id}/policy`), the project's catalog and members | Fact, at that moment |
| "What the agent says it is for" | `reason`, plain text, at most 200 characters, never a link | Claim |

**Names.** The agent writes no sentence on the page but the last section. It can choose names, though: a project's name (`create_project`, or a setup step that creates one), catalog entry names and images, env set, key, file and database names. The title and the button are built from them, so a project named "Read-only check" would give "Let Read-only check deploy to us1". So:

- A name is always shown as a name, in one fixed style (the kit's piece for it, or quotation marks), never as running words of a sentence, and is cut at a fixed length with the full name one tap away.
- Control and direction-changing characters in a name or in the note are refused by the parser or shown escaped.
- "After that" says when the project was created if that was in the last day ("created 6 minutes ago"), and "through an agent" where the page's data says so. If that needs a field the console cannot read today, the build says so and files it; the time alone is shown meanwhile.

What will really run after the approval is not something the server can promise, so the page does not promise it: it shows what the catalog holds now and what the host allows, and says members can add more.

`propose_setup`'s description gains one sentence asking agents to say in `reason` what they will run and when it goes away ("Runs one nginx container to test the install; the machine is deleted today"). It stays a claim.

## The other approval pages

All of them answer "who" since `docs/spec-approve-pages.md`, and several have a safety sentence that covers part of this. None answers the four questions in one place, and the note from the agent, where there is one, is not set apart. Each gets the level banner, the touches strip (both from the table above), the four rows and, where it has a note, the claim section. First wording; the build checks each line against the code before it ships:

| Page | Kind | Changes in Deploybot | Writes on the host | Installs or starts | Lasts |
|---|---|---|---|---|---|
| Setup `/setup/[id]` | Permission, or Setup with a count | The steps | Nothing, or lines in the policy file | Nothing; a policy step restarts the runner | Until removed, on Access, Policy, Domains |
| Value `/fill/[id]` | Secret value | One value in an env set, stored encrypted | Nothing now. Services get it at their next deploy | Nothing | Until replaced or deleted |
| File `/fill-file/[id]` | File | One project file | Nothing now. It reaches a host with the next deploy that uses it | Nothing | Until replaced or deleted |
| GitHub login `/connect/[id]` | GitHub login | A GitHub token that reads packages, for this project | Nothing now. Deploys use it to pull images | Nothing | Until disconnected here or revoked at GitHub |
| Copy `/copy/[id]` | Copy of values | {n} values copied into an env set | Nothing now | Nothing | The copies stay and do not follow the originals |
| Database backups `/database/[id]` | Database backups | The backup settings and schedule | Nothing kept: copies leave the host encrypted | The host runs the backup program on the schedule | Until the schedule is turned off |
| Restore `/restore/[id]` | Database restore | A restore run | **The database's data is replaced** | Stops the ticked services, runs the restore | Cannot be undone, except from the copy taken just before |
| Move `/move/[id]` | Database move | A move run | The target database takes the source's data | A final move stops the ticked services | A rehearsal changes nothing in use; a final move stays |
| Host removal `/remove/[id]` | Host removal | Deploybot forgets the hosts | Nothing | Nothing. Containers on a machine that still runs keep running | Cannot be undone; enrol the machine again |
| New host `/enroll`, `/enroll/[id]` | New host | The host joins the organization, with the project access chosen | The agent, already installed, saves its credential | Nothing new | Until the host is removed |
| Device `/device`, consent `/oauth/consent` | App sign-in | The app can act as you | Nothing | Nothing | Until revoked in Connected apps |

`/enroll/[id]` is the several-hosts page of `docs/spec-host-approval-requests.md` (PR 277, DD 09dq). It uses the same pieces: the banner "Medium · New hosts", the strip with Access lit, the four rows, and its "Note from the agent" as the claim section.

## What is Product Kit's and what is Deploybot's

Joe decided this on 2026-12-26: the language is Product Kit's, and every product's approve page adopts it. The approval frame is already the kit's (`approval`: `ApprovalWho`, `ApprovalCard`, `ConsentCard`, and the guard's decision-page rule). Filed there as `DEF-20261226-approve-pages-a-shared-visual-language-f-d26j`.

| Product Kit | Deploybot |
|---|---|
| `ApprovalLevel`: the banner; three levels, each a colour token, a shape and a word | Which level each kind of step gets, the kind word and the one line |
| `ApprovalTouches`: the strip, lit and struck-out states | Which icons each kind of step lights |
| `ApprovalEffects`: fixed rows with a headline, a detail and a "Nothing" state | The four rows and what each says for each request |
| `ApprovalClaim`: text set apart as someone's words, with who wrote it and that it is not checked | The note itself |
| Level colour tokens for light and dark, contrast checked; the icons and shapes | Nothing: no colour literal and no local copy here |
| Guard rule: a decision page shows the level and the touches | "After that": the reads and the sentences |
| The kit's own texts in three languages | Every Deploybot sentence in English, Simplified and Traditional Chinese |

The preview's colours, icons and shapes are a sketch; the kit's design settles them. Deploybot builds none of these pieces locally.

## Build

After approval, in another thread:

1. **Product Kit** ships the pieces, the tokens and the guard rule in a web release.
2. **PR 1, setup page:** adopt the kit release; level, touches, title, rows, tags, "After that", claim section, button label; `propose_setup` description; texts in three languages; `console/docs/design.md`; a `CHANGELOG.md` bullet.
3. **PR 2, the other pages:** level, touches, rows and claim section, from the tables above.

Notes for the build, from the review:

- A test ties the level and touches table to the API's list of step kinds, so a new kind cannot ship without both.
- When a step is unticked, the banner and the strip follow the ticked steps, and never show less than what is ticked.
- A policy step that turns the edge on: check what that starts on the host and say it under "Installs or starts".
- A domain step: check whether a name can come from another project, and say so under "Changes in Deploybot" if it can.

`$lib/approval-effects.ts` holds the level and touches table and one function per page that returns the rows from the request, with unit tests, as `$lib/approval-who.ts` does for the three lines.

## Contracts

- **api-v1, oauth-v1, agent-protocol:** unchanged. No new route, field or version. The page calls routes that exist, as the signed-in person, who is an owner or admin of the organization.
- **MCP:** `propose_setup`'s description gains one sentence. Arguments and result are unchanged.
- **Links already sent** keep working before and after.

## Security

- The agent's text stays plain text, never a link, and now stands apart from the facts and after them.
- Names are chosen by whoever made the thing, which may be the agent. They are shown only as names, cut at a length, with control and direction-changing characters refused or escaped ("Facts and claims").
- The page fails visibly: a fact that cannot be read says so. Approve is not disabled by that, because the four rows come from the request itself and are always there.
- No new data leaves the API: the extra reads are ones this person can already make in the console.
- The level and the touches come from a fixed table over the stored steps. Nothing the agent sends can lower a level or strike out an icon.
- A row never says "Nothing" by default, and an icon is never struck out by default. Each row's text comes from the steps the request holds; a step kind the page does not know makes the page fail closed, as today (`parseSetupRequest`).

## Acceptance

1. A setup request with only a Deploy `host_access` step shows the banner "Medium · Permission" with a diamond, the strip with only Access lit, a title that names the project, the level and the host, the rows "One permission", "Nothing", "Nothing", "Until someone removes it", no checkbox, and a button that names the act.
2. A request with a `host_policy` step shows the lines it adds under "Writes on the host", and that the runner restarts under "Installs or starts".
3. The banner, the five icons and all four rows show on every approval page, in the same order, in all three languages.
4. "After that" shows the catalog entries, the member count and the host's allowed images, or "Could not be read" per row. A project the host does not allow says so.
5. The agent's note appears only in the claim section. With no note the section says so.
6. Approve, Decline and every other button send what they send today.
7. The kit guard passes with no exception.
8. A project whose name is a misleading phrase ("Read-only check") still reads as a name in the title, the button and every row. A name with a direction-changing character shows escaped or the page fails closed.
9. A Metrics access request is Low and its rows say that members can read the host's charts and its process list with command lines.
10. The glance test: with every word hidden, the level's shape and colour and the lit icons still tell a restore from a permission. In greyscale the three shapes still differ.
11. At 390 px wide: no sideways scroll, controls at least 44 px high, long names wrap.

## Tests and gates

- Unit: the level and touches for each kind of step and each mix (the highest level wins); the rows for each step kind and each mix of steps; the kind and title; one function per other page; the "After that" sentences, including an unread fact and a project the host does not allow.
- Render: each page open, with and without a note.
- Browser: the phone measuring script and screenshots, phone and computer, light and dark, three languages.
- Gates: those the path map selects (`console` for `console/`; `CHANGELOG.md` and the manifest are in group `all`, so every check runs).

## As built

**Setup page (PR 1, Product Kit web v0.68.0).** Where it differs from the text above:

- The kit's shared words are used: "Written by the agent. Nobody has checked it.", "No reason was given.", "What the agent says, not checked".
- "2 additions to the policy file" instead of lines, because an addition goes into a list that is one line of `runner.toml`.
- A policy step says "Restarts bot-agent" under "Installs or starts", while the strip keeps Programs struck out, as the approved table has it. No program of a project starts or stops.
- Lines only the host's root can add count for the level and the strip, and the reason says that Approve does not write them.
- Step 3 of the story says "The project can deploy here" only when the host's policy was read and allows the project; otherwise it says what is missing.
- "Created through an agent" needs a field the console cannot read, so only the time since the project was made shows (first day only).
- More than 3 like steps are one line with their count, which opens to the list ("Let 12 projects deploy to host …", "Show all 12"), asked for after Joe opened a real link for 12 projects (2026-12-26). The rows fold only when all are alike: one with another level or domain, one that cannot run, or a name another project already has keeps the whole list open, and the warning about a wide image pattern is never folded. The policy lines, the per-project facts under "After that" and the links after Approve fold the same way. This replaces "nothing is folded away" of the first page for several projects.
- With steps of two kinds the story counts each: "12 permissions, 12 domain names". The level's reason counts the projects: "Gives 12 projects power on a machine".

**The other pages (PR 2).** `/fill`, `/fill-file`, `/connect`, `/copy`, `/database`, `/restore`, `/move`, `/remove`, `/enroll`, `/enroll/[id]`, `/device`, `/oauth/consent` and `/unlock/[id]`:

- Their level and touches are one fixed table, `ACTS` in `$lib/approval-pages`, with the levels of the table above. The rows are built there too.
- The story strip shows where an approval makes something possible later: connect, copy, database, `/enroll/[id]` and `/unlock/[id]`. It stays after the answer, in its new state. On the other pages nothing follows, or the act runs at once.
- A restore or a move that cannot start says so first, above the level, and has no approve button.
- The button names the act: "Copy 3 values", "Turn on backups", "Change the backups", "Allow sign-in". Where it already did (Save, Continue to GitHub, Remove 2 hosts) it is unchanged.
- Sentences that the rows now say were removed: the safety copy line, the warning about stopped services on a final move, and the paragraph on a device sign-in that waits.
- A host approval says "The agent's credential" under "Writes on the host", while the strip keeps Host files struck out, as the approved table has it: the agent, already installed, saves its own sign-in.
- A move rehearsal lights Programs as well as Data and stays Medium. The approved table names Data only, but the rehearsal runs its backup and restore in containers on the host, as a database backup does, and that row lights Programs. This is the build's choice, not Joe's.
- The unlock page of protected projects (api-v1 v1.103) is not in the approved table. It is Medium and touches Access: like Deploy access, it gives an agent power over the project, for 30 minutes, and changes nothing by itself. This is the build's choice, not Joe's. The rows replace the sentence that said what the app may do, the reason moved to the agent's note, and the code to compare stands right above the button.
- **Names (DD 44if).** Every project, organization and app name stands in quotation marks on every approve page, in titles, rows and the three lines. A double quotation mark inside a name, or a character that looks like one, shows as its code (`U+201D`), as hidden characters do, so a name cannot end the marks around it. Request pages read these names with `nameField`; names from the layout pass `visibleName` where a sentence uses them. Host, database, entry and env set names can hold no such character, so they stay as they are.

## Rollback

Revert the pull request or run the previous server image. No stored data, API or agent change is involved.

## Alternatives not chosen

- **More sentences on today's page.** Joe's point is that the words are there and he still cannot see it.
- **The API sends the rows.** It would need a contract version for facts the console already has or can read.
- **A structured plan from the agent** ("I will deploy these entries") shown as the answer to "what will it install". It is still a claim, and it would look like a fact. The catalog and the host's policy are facts.
- **Only the setup page.** The other pages would then answer the same questions in ten different places.

## Decisions for Joe

- **D1. The page as previewed:** the level banner, the five touch icons, a title that names the act, four fixed rows with "Nothing" shown, "After that", and the agent's words set apart at the end. Recommended: yes.
- **D2. The levels in the table above.** The one to look at: Deploy access is Medium, not Low. Recommended: as listed.
- **D3. Access that ends by itself.** "Lasts" is "until someone removes it", because host access has no end date today. A permission for a test that ends after a day would need a new field, a migration and a contract version. Recommended: **not in this work**; filed as its own requirement only if you want it.

Decided (Joe, 2026-12-26): D1 and D2 as previewed ("Approve as previewed"); D3 was not asked on the card and stays out of this work. The shared pieces are built in Product Kit and adopted here.
