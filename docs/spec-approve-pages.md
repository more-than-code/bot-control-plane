# Approve pages stand alone and say who the approval is for (Product Kit web/v0.52.0)

Rev 1, 2026-12-24. **Approved by Joe on 2026-12-24** (decision card in the project thread: "Approve, with a switch-account link", so D1 = a). Built in the same pull request. Defect Drainer `DEF-20261224-approve-pages-stand-alone-and-say-who-th-heyl` (requirement). Tier 3: a user-visible flow on seven console pages. Console only: no api-v1 change, no migration, no MCP change, no bot-agent change.

## Where this comes from

The Product Kit project asked every product to adopt its new approve page. It reports that Joe approved the design; the design document (<https://claude.ai/artifact/YMdA82EqESmtoYTmrK4X9j>) and the kit's README ("Approve pages") say the same, dated 2026-12-24. That is Product Kit's record. This repository has no message from Joe about it, so this spec asks for his approval of the Deploybot part.

## Problem

Seven pages ask a person for one decision. All seven are drawn inside the normal console frame. On these pages the header has no project to follow, so it shows the person's first organization by name, which may have nothing to do with the request. Only the setup page names its organization, and no page says in which role the person approves.

## What the person sees after this

1. **The page stands alone:** the Deploybot logo, the decision, and one line of links under it. No organization or project menu, bell, account menu or footer.
2. **Three lines stand above the buttons**, in this order: *Approving for*, *Who it affects*, *You approve as* (with "Signed in as" and the email address under it).
3. **Under the card:** "Back to projects", and "Not you@example.com? Sign out and use another account" (decision D1).

Nothing changes in what a request does, who may open it, how long it lasts, or what the API checks. No page gains or loses a confirm dialog.

## Decision for Joe

**D1. Wrong account.** The account menu goes, and the kit's design leaves this open: "they go back to the app and sign out there". The four request pages (setup, value, file, GitHub) answer "not found, sign in as that person" to the wrong account, so without a link that page tells the person to do something it gives no way to do.

- **a (recommended):** Deploybot adds the "Sign out and use another account" link itself, as described under "Wrong account or organization", and files the same link as a Product Kit item so that every product gets it. When the kit ships one, ours is replaced. AGENTS.md wants the owner's word for a local stand-in; choosing (a) gives it for this link.
- **b:** Wait for the kit to ship the link, and adopt v0.52.0 after that.
- **c:** Only "Back to projects". The person signs out from the account menu there and opens the original link again.

**Decided (Joe, 2026-12-24): a.** The Product Kit item is `DEF-20261224-approve-pages-a-sign-out-and-use-another-1bax`.

## The seven pages

All paths are under `console/src/routes/`. Today each has the full frame with the `HeaderNav` menus, the bell and the account menu.

| Page | Today | What changes besides the frame |
|---|---|---|
| Setup request `/setup/[id]` | Names the organization and host in a list, then the steps, Approve, Decline | Three lines; the Organization row goes while the request waits, because the first line says it, and shows once it is approved, when the lines are gone |
| Secret value `/fill/[id]` | Names the project, env set and key, then the value form | Three lines; the Project row goes |
| File `/fill-file/[id]` | Names the project and file, then the file form | Three lines; the Project row goes |
| GitHub registry login `/connect/[id]` | Names the project and ghcr.io, then Continue to GitHub, Decline | Three lines; the Project row goes. The return from GitHub lands on the same page |
| Device sign-in `/device` | One sentence, the code, Approve, Deny | Three lines above the buttons; the sentence stays |
| Host enrolment `/enroll` | Host facts, a form (organization, name, project access), Approve host, Deny | Three lines that follow the organization picked in the form |
| Agent consent `/oauth/consent` | The kit's `ConsentCard` with "Signed in as" | `who` replaces `actsAs`; the frame goes |

`/device` and `/enroll` without a code show only the code field. They are the same route, so they stand alone too, without the three lines. The lines also go once a request is decided, expired or not found, as on the kit's own card; the links under the card stay in every state. An unusable consent request already has the kit's Back to projects button, so only the account link stands under it. On `/enroll`, a person who administers no organization cannot approve, so that page shows its existing message without the lines.

### What the three lines say

`{role}` is explained in the next section. Words in braces come from the request.

| Page | Approving for | Who it affects | You approve as |
|---|---|---|---|
| Setup | **{organization}** · Organization | "Everyone in {project}, on {host}." Without a host: "Everyone in {project}." | {role} of the organization |
| Value | **{project}** · Project in {organization} | "The services in {project} that use env set {set}." For an entry's own set: "The entry {entry} in {project}." | {role} |
| File | **{project}** · Project in {organization} | "The services in {project} that use this file." | {role} |
| GitHub login | **{project}** · Project in {organization} | "Deploys of {project}: they pull private images with your GitHub login." | {role} |
| Device | **Your Deploybot account** | "You: {client} can act as you in every project you can open." | Yourself |
| Host enrolment | **{organization}** · Organization | "The owners and admins of {organization}, who manage this host." With project access: "The owners and admins of {organization}, who manage this host, and everyone in {project}." | {role} of the organization |
| Host enrolment, nothing picked yet | "No organization chosen yet" | "Choose the organization this host joins." | "Owner or admin of the organization you choose" |
| Agent consent | **Your Deploybot account** | "You: {app} can act as you in every project you can open." | Yourself |

The existing sentences on the device and consent pages stay under the lines: they say what the app cannot do (change organizations, members or host access, or approve a new host). A person with one organization to pick from still has it preselected on `/enroll`, so the "nothing picked" row is only for people with several. Approve stays disabled until one is picked, as today.

The product-wide form of the first line ("Not for More Than Code or any other organization") is not used: Deploybot has no approval for the whole product.

### Where the data comes from, and why no API change is needed

| Fact | Source today |
|---|---|
| Organization of a setup request | `org_id`, `org_name` in `GET /v1/setup-requests/{id}/page` |
| Project of a value, file or GitHub request | `project_id`, `project_name` in each request's page data |
| The project's organization name | `projects[].org_name` in `GET /v1/me` (api-v1 v1.37), found by the request's `project_id` |
| The host's organization | The person's pick, from `orgs[]` in `GET /v1/me` |
| Env set, entry, host, client and app names | Already in each page's data |
| The person's role | `orgs[].role`, `projects[].role` and `projects[].via` in `GET /v1/me` |
| Signed-in account | `user.email` in `GET /v1/me`, or `user.name` when there is no email |

The root layout already reads `/v1/me`. It drops `via` and `email` from the page data today, so `+layout.ts` passes them on.

The kit's rule is that the role comes from the API and is never worked out from what is selected in the app. This follows it: the role is looked up by the request's own organization or project id. One case needs care. An organization owner who is also a **viewer** member of a project gets `role: "viewer", via: "member"` from `/v1/me`, while the API lets them approve as the organization's owner. So the role line for a project is:

1. `via` is `member` and `role` is owner or admin: "Owner of {project}" or "Admin of {project}";
2. otherwise the role in the project's organization, when it is owner or admin: "Owner of {organization}";
3. otherwise (the role changed since the page loaded, or a row did not parse): "Owner or admin of {project}". This is true, because the API answers these pages only to an owner or admin.

This rule is one function with its own tests. It only words the line; the API still decides.

## Wrong account or organization

**Wrong organization.** Nothing on these pages follows the organization selected in the app, so there is nothing to switch. A setup, value, file or GitHub request is fixed to its organization or project when the agent makes it. If that is the wrong one, the first line now shows it: the person taps Decline and asks the agent again. On `/enroll` the person picks the organization in the form.

**Wrong account (D1 = a).** The link under the card, in every state including "not found":

1. ends the console session in this browser (`POST /auth/signout`, as Sign out does now) and clears this tab's saved state;
2. opens `/signin?next=<this page>`, keeping only the page's own `code` or `request` parameter. Google sign-in already asks for `select_account`, so it shows the account chooser rather than picking the last account;
3. returns to the same page as the new account.

If the sign-out call fails, the page says so and stays. Today's Sign out ignores that failure; here that would send the person round to the same page, still in the wrong account.

What the new account finds:

| Page | After switching |
|---|---|
| Setup, value, file, GitHub | Opens only for the person whose agent asked, as today |
| Device, enrolment, consent | Not tied to an account until decided, so it opens for the new one while it lasts: 10, 15 and 5 minutes from the start |

Limits: a typed value or file that was not saved is lost, and other tabs in the browser are signed out too. The consent page still passes by itself when the account has allowed the same app within 30 days (`remembered`), so a wrong account that is remembered never shows the page or the link; that is today's behaviour and does not change.

## What the kit upgrade brings (v0.49.1 to v0.52.0)

Checked against the published package, the tag's README and a trial install on a copy of `dev` at 363e281.

| Release | New | For Deploybot |
|---|---|---|
| v0.50.0 | `tip` on a `DataTable` column, `HelpTip`, `ColumnTips` | Not breaking. Not used in this work. 2 new kit texts |
| v0.51.0 | `ClampText`: long text in a table row cut to two lines | Not breaking. Not used in this work |
| v0.51.1 | `ClampText` width fix | Nothing to do |
| v0.52.0 | `who` required on `ApprovalCard` and `ConsentCard`; `ApprovalWho`; `AppShell` `bare`; guard rule `decision-page` | **Breaking.** This spec. 6 new kit texts |

The trial install fails in two places, and only there: `pnpm check` on `actsAs` in `/oauth/consent`, and tests (the kit guard and the consent page's language test). The guard names `/oauth/consent` and **eight** missing Traditional Chinese texts, not the six in Product Kit's message: v0.50.0 added two that we have not taken yet. Proposed for `zh-TW/kit.ts`:

| Key | English | Traditional Chinese |
|---|---|---|
| `about_column` | About {column} | 關於「{column}」 |
| `about_columns` | About the columns | 各欄說明 |
| `approval_affects` | Who it affects | 會影響誰 |
| `approval_as` | You approve as | 你的核准身分 |
| `approval_for` | Approving for | 核准對象 |
| `approval_not_for` | Not for {name} or any other organization. | 與 {name} 或任何其他組織無關。 |
| `note_optional` | Note (optional) | 備註（選填） |
| `project` | Project | 專案 |

The guard sees a page only when it shows `ApprovalCard`, `ConsentCard` or `ApprovalWho`. Today that is the consent page alone; the other six come under the rule once they show `ApprovalWho`.

## Build

One pull request into `dev`. The upgrade and the consent page cannot be split, and removing the frame from the other six before they name their organization or project would leave them saying less than today.

1. **Kit:** `console/package.json` and the lockfile to web v0.52.0. Edit the lockfile by hand (version, address, integrity, the package's own `version` line) and run `pnpm install --frozen-lockfile`; a plain install with pnpm 10.28 drops the `libc` lines.
2. **`$lib/bare-route.ts`:** `isBareRoute(route)`, the seven routes as the folders spell them (`/setup/[id]`). `+layout.svelte` calls it with `page.route.id` for `AppShell`'s `bare`; `tests/kit-guard.test.ts` passes it as `bareRoutes`. The logo in the bare header still links to `/projects`.
3. **`$lib/approval-who.ts`:** the three lines for each page and the role rule above.
4. **Pages:** consent passes `who` to `ConsentCard`. The other six keep their forms, actions, error handling and focus rules, and show the kit's `ApprovalWho` directly under the title, as the kit's cards do. They do not move to `ApprovalCard`: it has two callback buttons and no form, and these pages have fields, tick boxes, a retry after a failed step and a redirect to GitHub. The kit offers `ApprovalWho` for exactly this.
5. **Width:** `PageBody` in each page: `narrow` (448 px) for consent, device and GitHub login; `page` (768 px) for setup, value, file and enrolment, which hold forms, commands or file text.
6. **The links under the card:** one small component in all seven pages (D1).
7. **Texts:** English, Simplified and Traditional Chinese in the same pull request, words from `console/docs/i18n-terms.md`.
8. **Docs:** `console/docs/design.md` (code map, header, these pages), `AGENTS.md` (`approval` joins the frozen kit list) and an Unreleased bullet in `CHANGELOG.md`.

Not in this work: invitation pages (`/invite/[token]`; the design puts them in a later step), the sign-in pages, heading tips and `ClampText` in our tables, and prefilling the organization on `/enroll` (DD 1aew).

## Acceptance

1. None of the seven routes shows the organization or project menu, bell, account menu or footer; every other route shows them as before, also after moving from one kind to the other without a reload.
2. Each open request shows the three lines above its buttons with the words above, in all three languages.
3. The role line is right for a project owner, a project admin, an organization owner who is not a member, and an organization owner who is a viewer member.
4. On `/enroll` the lines follow the picked organization and project; with several organizations and none picked they say so and Approve is disabled.
5. From each page, in the open and the "not found" state, the account link signs out and comes back to the same request. A failed sign-out keeps the person on the page with a message.
6. Approve, Decline, Save, Continue to GitHub, Allow and Deny send what they send today.
7. The kit guard passes with no `decision-page` exception.
8. At 390 px wide: no sideways scroll, controls at least 44 px high, long organization, project and app names wrap.

## Tests and gates

- Unit: `isBareRoute` against every route folder; the role rule's cases; the lines per page; the return address keeps only `code` or `request`; a failed sign-out does not redirect.
- Render: the layout bare and not bare; each page open, decided and not found.
- Browser: the phone measuring script and screenshots of the seven pages, phone and desktop, light and dark, in the three languages.
- Gates: those the path map selects (`bash scripts/gates.sh console` for `console/` alone; the manifest and `CHANGELOG.md` are in group `all`, so every check runs).

## Risks and rollback

- **Fewer ways out.** A person who lands on one of these pages has only the links under the card and the logo. That is the point of the design.
- **A new approve page added later without `ApprovalWho`** is not caught by the guard. The design doc says so, and review checks it.
- **Rollback:** revert the pull request, or run the previous server image. No stored data, API or agent change is involved, and links already sent keep working in both versions.
- **Release:** ships with the next server release; nothing to run on a host.

## Alternatives not taken

- **Stay on v0.51.1.** Nothing breaks, but every later kit release is then out of reach.
- **Upgrade with a guard exception and keep the frame.** `who` is required on the consent card anyway, and the problem above stays on the other six pages.
- **Let the API send the three lines.** It would need a contract version for facts the console already has.
