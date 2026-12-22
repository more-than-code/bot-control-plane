# Spec: the console in Chinese, Simplified and Traditional

Rev 2, 2026-12-22. DD 8kz5 (`DEF-20261222-console-in-simplified-chinese-sign-in-ad-8kz5`, a requirement). Joe, 2026-12-22: adopt Product Kit's shared translation in the console and build only Deploybot's own part ("the console supporting i18n now"). Rev 1 (Simplified only) approved by Joe on 2026-12-22 ("Approve as written"). Rev 2 adds Traditional Chinese, which he asked for the same day once Product Kit released web v0.33.0 ("Deploybot can add Traditional Chinese now"), with every language's entries kept in the product ("this entry should be maintained per product").

Tier 3: a user-visible flow. Console only: no api-v1 change, no migration, no agent or MCP change, so no contract number is claimed.

## 1. Goal

A person can switch the console to Simplified or Traditional Chinese and read every page of it in that language. English stays the default and reads exactly as it does today.

## 2. What exists today

Read on `dev` c130385 and in the kit's web v0.32.0 package.

- The console is on kit web v0.27.0 and has no translation code. `src/app.html` says `lang="en"`.
- The kit has what is needed since web v0.31.0, in its `i18n` entry: `createI18n` (text tables by language, English as the base, `{name}` values, `_one` and `_other` plurals, the choice saved in the browser, a language that downloads only when chosen, dates, numbers and sizes in the language, and `errorText` for API codes), the `LanguageSwitch` control, a Language row in `AccountMenu`, and a guard rule `i18n`. v0.32.0 is the newest and only changes the switch's look.
- The kit's own text (about 75 pieces such as "Cancel", "Rows per page", "Sign out") exists in English and Simplified Chinese. Any other language shows the kit's text in English, unless the product passes its own (`kit` in `createI18n`, web v0.33.0).
- Text to move, counted with the kit guard's own scan (`findUntranslated`) over the 119 Svelte files outside `ui/`: about 1,380 pieces in markup. On top of that, the 120 helper modules in `src/lib` hold roughly 670 sentence-like strings (toasts, table columns, error and status sentences); that figure is a text search and an estimate.

| Folder | Files | Pieces in markup |
|---|---|---|
| `src/routes/projects/[id]` | 55 | 710 |
| `src/routes/hosts/[id]` | 14 | 221 |
| `src/routes/orgs/[id]` | 8 | 149 |
| `src/lib/components` | 23 | 113 |
| the 17 small pages (sign-in, enrol, account, fill, consent and others) | 19 | 188 |

- Dates are fixed to New Zealand English in `src/lib/format.ts`, `time-zone.ts` and `notifications.ts`.
- The API answers `{code, msg, payload}` with an English `msg`. The console shows `msg` as it is in about 22 files and writes its own sentence for a code in others.

## 3. Decisions

| # | Decision | From |
|---|---|---|
| D1 | The translation code is the kit's. The console adds its tables, its terms and its calls, and nothing that the kit's `i18n` entry holds. | Joe, 2026-12-22 |
| D2 | Two new languages: Simplified Chinese (`zh-CN`) and Traditional Chinese (`zh-TW`) in Taiwan's words, as on the site's `/zh-tw` pages, not a conversion of the Simplified. Deploybot keeps both texts, and the kit's phrases in Traditional. | Joe, rev 2 |
| D3 | Joe checks the Chinese wording and the terms. | Joe, DD note 2026-12-22 |
| D4 | The API does not change. A sentence the API writes (an error's `msg`, a problem's title, a deploy reason) shows in English in the Chinese console. | Joe, DD note 2026-12-22 |
| D5 | A first visit is in English, and the choice is kept per browser (the kit's `localStorage` key, here `deploybot_locale`), not on the account. Following the browser's language (`detect`) is turned on in the last PR, when no page is half translated. | this spec, approved |
| D6 | The whole console is planned here as nine PRs. The first five cover DD 8kz5 (sign-in, add a host, deploy, problem alerts); the other four each get their own DD item when they start. | this spec |

## 4. Design

### 4.1 Kit upgrade

`@more-than-code/product-kit-web` goes from 0.27.0 to 0.32.0 in a PR of its own, and to 0.33.0 in PR 2. The one breaking release in between is v0.28.0, a guard rule for `src/routes/**/settings/+page.svelte`; the console has no such page (Settings is a section of the project page), and the v0.32.0 guard run on today's source reports nothing. The lockfile is edited by hand as the last bumps were (pnpm 10.28 drops its `libc` lines otherwise).

### 4.2 Where the text lives

- `src/lib/i18n.ts` calls `createI18n` once and exports `i18n` and `t`: `key: 'deploybot_locale'`, `base` the English table, `locales` with a loader each for `zh-CN` and `zh-TW`, `kit: { 'zh-TW': () => import('./i18n/zh-TW/kit') }` for the kit's own phrases, `regions: { en: 'en-NZ' }`, `detect` off until PR 9.
- The tables are flat, as the kit requires. To keep parallel PRs out of each other's lines, each area has its own file and the language's table is their spread: `src/lib/i18n/en/shell.ts`, `en/hosts.ts`, `en/catalog.ts` and so on, joined in `en.ts`; `zh-CN/` and `zh-TW/` mirror it file for file. A key starts with its area: `hosts_add_title`, `catalog_deploy_confirm`.
- The root layout's `load` awaits `i18n.start()` before anything renders, so a person who chose Chinese never sees an English flash. The app is browser-only (`ssr = false`), which is the case the kit's `start()` is written for. The Chinese table is a separate chunk from the console's own origin, so the CSP does not change.
- The kit sets the page's `lang`. A block of server-written English inside a Chinese page (D4), log output and the What's new page carry `lang="en"`, so a screen reader reads them as English.

### 4.3 Rules for console code

These go into `console/docs/design.md` and one line of AGENTS.md in PR 2.

1. Every text a person reads comes from `t()`. A helper module in `src/lib` that builds a sentence imports `t` and returns the sentence; it does not return English for a page to show.
2. `t()` is called where the text is shown or inside a function or `$derived`. Never at a module's top level and never in a `load`, because that text would not change when the language does. The API client's own sentences ("The API is unavailable.") therefore travel in errors and page data in English, and the page translates them where it shows them (`messageText`).
3. A sentence with a value is one key with `{name}`; no sentence is glued from translated halves. A count uses the kit's `_one` and `_other` keys.
4. A PR that adds or changes an English text adds both Chinese texts in the same PR. The guard fails otherwise (4.6).
5. Not translated, in any language: product and tool names (Deploybot, GitHub, Google, Docker, systemd, MCP), commands, file names, config keys, anything in `<code>`, values the person typed (host, project and entry names), log lines, and the changelog shown on What's new.

### 4.4 Terms

`console/docs/i18n-terms.md` lists each product term with its one Chinese word in each script, and the Chinese UI text rules (the `quiet-ui-style-guide` skill's section: full-width punctuation, a space between Chinese and Latin text, no translated product names). Joe approves the list in PR 2, before any page text is written against it. Draft to correct:

| English | Chinese | English | Chinese |
|---|---|---|---|
| host | 主机 | deploy | 部署 |
| project | 项目 | roll back | 回滚 |
| organization | 组织 | service | 服务 |
| catalog entry | 目录条目 | env set | 环境变量集 |
| member | 成员 | secret | 密钥 |
| problem | 问题 | alert | 告警 |
| host policy | 主机策略 | join token | 加入令牌 |

### 4.5 Dates, numbers and API text

- `src/lib/format.ts` keeps its functions and their shapes (24-hour clock, the person's chosen time zone) and takes the language from `i18n`: English stays `en-NZ` and prints exactly as today, Chinese prints as `zh-CN` or `zh-TW`. "5 min ago" and "n/a" become keys. The two other `en-NZ` places go through `format.ts`.
- Errors: where the console already writes its own sentence for a code, that sentence becomes a key and is translated. Where it shows the API's `msg`, it still does, in English (D4). The kit's `errorText` is used for this: a key `error_<code>` when the console has one, else the `msg`.
- Mail, alerts sent outside the console, MCP answers and the changelog stay English.

### 4.6 How translations stay complete

- `tests/kit-guard.test.ts` passes `i18n: { base, locales, folders, words }` to `checkKitGuard`, and `kit` with the Traditional phrases. From then on the test run fails when a Chinese table lacks a key, when Traditional lacks one of the kit's phrases, when a translation names a value the English does not, and when English is typed into the markup of a listed folder. `folders` grows with each PR and is `['src']` after PR 9.
- The guard does not read `<script>` blocks or helper modules, so a toast or a column title typed there in English passes. Until the kit covers it, the reviewer of each PR checks the touched scripts and helpers by reading, and each PR's description lists the helper modules it converted. A Product Kit item is filed on approval of this spec for a guard check of script text and of keys nothing uses; no local checker is written (shared kit first).
- Each PR posts phone and desktop screenshots of its pages in Chinese. Joe's wording corrections come in as DD items and do not hold a merge; the terms list (4.4) does.

### 4.7 The switch

- Signed in: the kit's Language row in the account menu (`AccountMenu`'s `i18n` prop), above the theme.
- Signed out: the kit's `LanguageSwitch` on the sign-in page.
- It appears with PR 2. From then until PR 9 a person who picks a Chinese sees the pages not yet moved in English. Whether a release ships in between is Joe's call at release time; this spec covers no release.

## 5. Pull requests

All into `dev`, one after another unless marked. Each PR with visible change adds a `CHANGELOG.md` bullet.

| PR | Content | Size |
|---|---|---|
| 1 | Kit web 0.27.0 to 0.32.0. No visible change apart from the kit's own. | small |
| 2 | `src/lib/i18n.ts`, the tables, the terms list, the rules in the docs, `format.ts`, the guard rule; the shell (layout, header, account menu, bell, error page), sign-in and sign-out, and the shared `src/lib/components`. The switch appears. | about 130 pieces |
| 3 | Add a host: the add-host guide, `/enroll`, `/device`, the org's Hosts section. | about 80 |
| 4a | Deploy: the catalog section, deploy and run dialogs, readiness, the services table, flight status and logs on the project page. | about 250 |
| 4b | The catalog's editors: the image and program forms, clone, image versions, permissions, public addresses and health checks. | about 250 |
| 5 | Problem alerts: the host's alert section, bell rows, desktop notices. Closes DD 8kz5. | about 60 |
| 6 | The rest of the project page: env sets, files, members, registry and GitHub logins, settings. | about 360 |
| 7 | The rest of the host page. | about 200 |
| 8 | The rest of the organization page. | about 120 |
| 9 | The remaining small pages; `folders: ['src']`; `detect` on. | about 130 |

PRs 3 to 5 touch different folders and area files and can be built at the same time after PR 2; so can 6 to 8.

## 6. Running beside "Build email sign-in"

That work (`docs/spec-email-sign-in.md`) changes `/signin` and adds `/signup`, `/verify`, `/forgot` and `/reset`, and its console PR waits for a kit release of its own.

- Kit version: PR 1 here goes first. The email console PR bumps the kit from whatever `dev` has; two threads never bump the kit at once.
- If PR 2 here is in `dev` when the email pages are written, they are written with `t()` and all three languages from the start, in area files `en/auth.ts`, `zh-CN/auth.ts` and `zh-TW/auth.ts`, and their folders join the guard's list in that PR. This replaces the "pages are English" half of that spec's D6.
- If the email pages land first, they land in English and PR 2 here translates `/signin` as it then is; the four new pages are picked up by PR 9.
- `/signin` is the one file both touch. Whoever merges second merges `dev` in and resolves it; the file is 28 lines today.
- The mail itself stays as that spec's D6 says (English and Chinese in one message).

The same rule holds for any other thread: a page added to a folder the guard already lists needs every language, and the guard says so.

## 7. Acceptance

1. With nothing saved, every page reads as it does today, and dates print as today (`en-NZ`).
2. Choosing 简体中文 or 繁體中文 in the account menu or on the sign-in page changes the visible text at once, without a reload, and the choice survives a reload and a new sign-in in that browser.
3. After each PR, every page in the guard's folders shows no English other than what 4.3 rule 5 and D4 leave, on a phone (390 px) and a desktop, light and dark; long Chinese and English texts do not break the phone layouts of `spec-console-phone.md`.
4. Removing a key from a Chinese table, or typing English into a listed page, fails `pnpm test`.
5. A Chinese page with an API refusal shows the console's own sentence in Chinese where it has one, else the API's English sentence, marked `lang="en"`.
6. The page's `lang` follows the language.
7. After PR 9, `folders` is `['src']`, the `allow` list has no `i18n:` entry, and a browser set to Chinese with nothing saved opens the console in Chinese.

Gates for every PR: `pnpm check` and `pnpm test` in `console/`, and the Go gates the path map selects (the console is embedded in the server binary).

## 8. Not in this work

Languages other than these two; translating what the API writes (a later item if Joe asks, as the DD note says); saving the language on the account; mail, MCP answers and the changelog; the public site (DD a8fm, done separately).

## 9. Confirmed by Joe, 2026-12-22

1. Simplified Chinese first (D2 in rev 1); later the same day, Traditional too (rev 2).
2. English on a first visit until the last PR, then follow the browser's language (D5).
3. The whole console as nine PRs, the first five closing DD 8kz5 (D6).
4. The draft terms in 4.4; corrections can also come with PR 2.
