# Write each email in the reader's own language (api-v1 v1.106, migration 0066)

Rev 1, 2026-12-26. **Approved by Joe on 2026-12-26** (voice, in the project chat, after the design was put to him with "Approve as written" recommended: "So go as suggested"). Defect Drainer `DEF-20261226-emails-say-everything-twice-in-english-a-ieoo` (requirement, P3). Tier 3: a migration, one new route, one optional field on three routes, and the text people see. bot-control-plane only; no agent-protocol change, no MCP change, nothing needed from Product Kit.

Asked by Joe, 2026-12-26, about the email "8 host problems / 8 个主机问题": "it's bilingual. Why? Why should we keep this bilingual?" On where the language comes from, he named two ways the same day: set on the email page, "or it's automatically get it got from the user, like the application language is selected", "since now we can select or can switch language from web console". This spec takes the second (D1, D5).

## Problem

Every email Deploybot sends holds the same text twice, in English and then in Simplified Chinese: confirm your email, reset your password, a sign-in method added or removed, host problems. The longer the email, the worse it is: eight offline hosts make sixteen entries.

It was written that way because the server does not know anyone's language. The console keeps the choice in the browser (`docs/spec-console-i18n.md` D5), and an email is written on the server. `docs/spec-email-sign-in.md` D6 chose both languages in one message, for sign-up from mainland China, and the host problem emails copied it. Someone who reads Traditional Chinese gets Simplified.

## What the person gets

One email, one language, in the subject and the body: English, Simplified Chinese or Traditional Chinese.

> **Subject:** us2 is offline

or

> **Subject:** us2 已离线

## Decisions

| # | Question | Recommendation |
|---|---|---|
| D1 | How the server learns the language | The console tells it. The first signed-in page saves the console's current language on the account when none is saved yet, and choosing a language in the menu saves the new one. Nobody has to set anything. |
| D2 | Two browsers in two languages | The last language chosen in the menu wins. Merely opening the console in another browser changes nothing, so a borrowed computer does not switch someone's emails. |
| D3 | Language not known yet | English. That is everyone who has not opened the console since this release; the next visit fixes it. An owner who never picked a language in the menu gets the one the console shows them, which follows their browser. |
| D4 | Confirm and reset emails | They use the language of the page the person is on, sent with the request, because a new account has nothing saved. The email's page already follows the browser. |
| D5 | A setting on the Email notifications page | No. The language menu is that setting. |

## API (api-v1 v1.106)

| Route | Change |
|---|---|
| `GET /v1/me` | Adds `language`: `"en"`, `"zh-CN"`, `"zh-TW"` or `null`. |
| `PUT /v1/me/language` | New. Body `{"language": "zh-CN"}`, one of the three, answers `200` with the same object; anything else is `bad_request`. The caller's own only. Console sessions only: refused to agent (MCP) sessions, like `PUT /v1/me/problem-emails`. |
| `POST /auth/register`, `/auth/verify/resend`, `/auth/forgot` | Take an optional `language`. Missing or unknown means English; it never refuses the request. |

Additive: no field or route is removed or changes meaning. The answers of the three `/auth` routes stay the same whatever the address, so they still do not tell whether an account exists.

## Migration 0066

`app.users` gains `language text`, null by default, with a check for the three values. `deploybot_api` already has select and update on the table. The down script drops the column; people's emails go back to English until a later up and their next visit.

## Server

- `api/internal/account/mail.go` and `api/internal/api/problem_email_text.go` write one language, chosen by the caller, and gain Traditional Chinese in Taiwan's words (`console/docs/i18n-terms.md`).
- The language is a closed set checked at the boundary, so no text from a request reaches an email.
- Host problem emails read the language with the recipients. The notice of a sign-in method added or removed reads it from the account.
- The kit's `account.Mail` needs no language: Deploybot writes the text after the kit returns the link, and knows the request then.

## Console

The root layout saves the language as D1 says, without waiting for it and without an error on screen if it fails; a first save that failed is tried again when the console next loads the account. Only a change made while signed in counts as a choice (D1): a language picked on the sign-in page is saved when the account has none yet. The register, resend and forgot calls in `$lib/account` send the current language. No new page or text.

## Risk

`docs/spec-email-sign-in.md` D6 also noted a report that Chinese text passes QQ's spam filters better. A person using the Chinese console still gets a Chinese email. Someone with a QQ address who uses the English console now gets English only.

## Alternatives not chosen

- **English only, now.** Smallest change, no migration, but a Chinese reader who signs up from mainland China gets an English email.
- **Keep both languages.** Every email stays twice as long for everyone.
- **The browser's `Accept-Language` header.** Works for sign-up, not for a host problem email, which no browser asks for; and it ignores the language chosen in the console.
- **Choose by the email address** (`qq.com`, `163.com`). A guess about a person that they could not correct.

## Rollout and rollback

One pull request: migration, server, console, `CHANGELOG.md`, `api/docs/design.md`, `docs/contract-status.md`, and D6 of the email sign-in spec marked as replaced. Deploy order as usual: migrate, then api. To roll back, deploy the older API; 0066 can stay.

The Privacy Policy on deploybot.dev should say that the account keeps the chosen language, in a deploybot-site pull request at the release.

## Acceptance

1. A host problem email to an account with `en`, `zh-CN` or `zh-TW` holds only that language, in subject, text and HTML; two admins of one organization each get their own.
2. An account with no language gets English.
3. The first signed-in page saves the language once; a second browser in another language does not change it; the language menu does.
4. Registering, resending and resetting from the Chinese page send a Chinese email; without `language`, or with an unknown one, English, and the answer is the same.
5. The sign-in method notices use the account's language.
6. `PUT /v1/me/language` refuses any other value and a delegated session, and changes only the caller.
7. The store code runs as `deploybot_api` in a test, and 0066 runs up, down and up again.
