# Tell the owner of an address that it already has an account

Rev 1, 2026-12-26. **Waits for Joe's approval; no code before it.** Defect Drainer `DEF-20261226-signing-up-with-an-address-that-has-an-a-8kdx` (requirement, P2). Tier 3 as a user-visible sign-in flow. No contract version, no migration: `POST /auth/register` and `POST /auth/verify/resend` keep their bodies and their `{}` answer. Needs a Product Kit release first (`DEF-20261226-account-tell-the-owner-of-a-taken-addres-aagz`).

Asked by Joe, 2026-12-26, after signing up with the Gmail address he already uses with Google: "I should got a prompt saying this one is already used as Google sign in", and "Instead of just nothing get shouted out. User will be confused."

## Problem

The sign-up page answers every address the same: "Check your email. If (address) is new here, we sent it a link." An address with an account gets no email, and "send again" sends none either. The person waits for something that never comes.

`docs/spec-email-sign-in.md` chose the silence so that a stranger cannot type addresses to find out who has an account. That reason stands for the page. It does not stand for the mailbox: only its owner reads it.

## What the person gets

The page, the same for every address:

> **Check your email**
> We're sending an email to joe@example.com. If the address is new here, it has a link to choose your password. If it already has an account, it says how to sign in.

The email to an address that has an account:

> **Subject:** You already have a Deploybot account
>
> Someone, probably you, tried to sign up for Deploybot with this address. It already has an account, and you sign in to it with Google.
>
> **[Sign in]**
>
> To use a password as well, choose "Forgot your password?" on the sign-in page.
>
> If this was not you, there is nothing to do. Nothing on your account has changed.

## Decisions

| # | Question | Recommendation |
|---|---|---|
| D1 | Say it on the page or by email | By email. On the page, anyone could type an address and learn that it has an account here, and that it uses Google. |
| D2 | What the email names | Every way in that the account has: Google, GitHub, a password. Not the name of the Google or GitHub account. |
| D3 | The link | The sign-in page, with no token. The email itself signs nobody in and changes nothing. |
| D4 | The password line | Only when the account has no password. "Forgot your password?" already sets a first one. |
| D5 | How often | At most 3 a day to one address, for sign-up and "send again" together. |

## Email text

`{ways}` is the list of ways in, joined for the language ("Google", "Google or GitHub", "Google or your password"). The language is the page's, as `docs/spec-email-language.md` (api-v1 v1.106) sends it.

| | English | 简体中文 | 繁體中文 |
|---|---|---|---|
| Subject | You already have a Deploybot account | 你已有 Deploybot 账户 | 你已有 Deploybot 帳號 |
| Body | Someone, probably you, tried to sign up for Deploybot with this address. It already has an account, and you sign in to it with {ways}. | 有人（可能是你本人）用此邮箱注册 Deploybot。该邮箱已有账户，登录方式是{ways}。 | 有人（可能是你本人）用這個電子郵件地址註冊 Deploybot。這個地址已有帳號，登入方式是{ways}。 |
| Button | Sign in | 登录 | 登入 |
| No password yet | To use a password as well, choose "Forgot your password?" on the sign-in page. | 如果也想用密码登录，请在登录页面选择“忘记密码？”。 | 如果也想用密碼登入，請在登入頁面選擇「忘記密碼？」。 |
| Ignore | If this was not you, there is nothing to do. Nothing on your account has changed. | 如果不是你本人的操作，无需处理。你的账户没有任何变化。 | 如果不是你本人的操作，無需處理。你的帳號沒有任何變動。 |

The email never holds the name typed at sign-up, since a stranger could have typed it.

## Who builds what

**Product Kit**: the rule that a taken address gets an email on sign-up and on resend, the ways in it reports, its limit per address, and the page's sentence in its languages. None of it is copied or patched here.

**Deploybot**, after adopting that release and after PR 282:

- `api/internal/account`: `Register` and `Resend` send the new kind of email in the way they send the others, after the answer. `mail.go` gains the text above.
- The kit's sentence in Traditional Chinese, in `console/src/lib/i18n/zh-TW/kit.ts`.
- `CHANGELOG.md`, `api/docs/design.md`, and the lines of `docs/spec-email-sign-in.md` that say a taken address gets no email.

The server and the page's sentence ship in the same release. The sentence alone would promise an email that does not come.

## Safety

- **Finding accounts.** The page, the answer and its status stay the same for every address, and the email goes out after the answer, so sending it adds nothing to the timing. The small timing difference `docs/spec-email-sign-in.md` accepts is unchanged.
- **Flooding an inbox.** Three limits hold together: 3 a day per address (D5), the existing 10 sign-ups a minute per caller, and the existing cap on account emails for the whole server (`BOT_API_MAIL_HOURLY_CAP`, 300 an hour). Past a limit nothing is sent and the page says the same.
- **Who gets no email.** As with every account email: a disabled account, and an account whose Google address has changed since, because the old mailbox may be someone else's by now. These people still see the page and no email; so does an address past its limit. The page keeps its "send again" and sign-in links.

## Alternatives not chosen

- **Say on the page that the address uses Google.** The quickest answer for the person, but it tells every stranger too.
- **Only change the page's sentence.** Clearer, but the person still has to guess whether they have an account.
- **Send a link that signs in.** An email nobody asked for should not open an account.

## Rollback

Deploy the older API. Nothing is stored.

## Acceptance

1. Signing up with an address that has a Google account sends one email that names Google and links to `/signin`; the answer equals that for a new address.
2. The email names exactly the account's ways in, for Google, GitHub, a password and each mix, and shows the password line only without a password.
3. "Send again" for such an address sends the same email, within the same limit.
4. The fourth email in a day to one address is not sent, and the answer does not change.
5. A disabled account and one with a changed Google address get no email.
6. The email holds one language, the page's, and neither a token nor the typed name.
7. A new address, and one that was never confirmed, still get the confirm link.
