# Sign-up: tell the owner of an address that has an account, and limit robots

Rev 7, 2026-12-26: protected projects (api-v1 v1.103) added a new kind of email after rev 6 was approved. It gets 10 a day, taken from host problems, which now have 30. The coordinator session chose this split, not Joe; he is told and can change it. Nothing else in rev 6 changed.

Rev 8, 2026-12-26, after the security review of the code (PR 292): alarms about protected projects and passkeys may go out past their share (section "Every email Deploybot sends"). This bends D7, where no email leaves outside its share. It is the coordinator session's choice, not Joe's; he is told and can change it.

Rev 10, 2026-12-27, while building the captcha on Product Kit's release (server/v0.65.0, web/v0.72.0). Three things differ from rev 6, and none loosens a limit. The names are the kit's: three refusals in place of `captcha_required`, and the fields `human_check` and `human_token`. One network address is asked for the check after 5 sign-ups of its own, before the day is busy, so that it takes four networks and not two to make a day busy for others; the kit's design, which Joe approved on 2026-12-26, says it (Defect Drainer `DEF-20261226-sign-up-a-captcha-that-appears-only-when-q203`). And the threshold counts the requests without a token, so people who pass the check do not use up the places of those who come without one. The section "Captcha" and Acceptance 10 and 11 say it as built.

Rev 9, 2026-12-27, while building the page: the sentence of D8 needs its own code, because the page cannot tell a used-up day from a person's own limit. `POST /auth/register` and `POST /auth/verify/resend` answer `sign_ups_full` (429, with `Retry-After`) when the whole server's sign-ups are used up; it is part of api-v1 v1.107 (section "The captcha", contract). The person's own limits, and every limit on `POST /auth/forgot`, stay `rate_limited`, which the page words as "Too many tries. Try again in 14 hours." The sentence itself is as Joe approved it. In the same pull request, two texts that Joe found confusing on 2026-12-26: the "Forgot your password?" email for an account without a password says so and names its ways in (Defect Drainer i97b), and `/signin?error=sign_in_first` also carries `provider`, so the page can say which way in to add.

Rev 6, 2026-12-26, **approved by Joe** the same day by decision card: "Approve as written" on "Approve the finished email limits and captcha design, after its security review?" (daily shares 40, 10, 10 and 40; 10 sign-ups and 3 resets a day per network address; the captcha after 20 sign-ups or 5 resets). An earlier card approved rev 3, the email to a taken address and the 40 sign-ups a day. Defect Drainer `DEF-20261226-signing-up-with-an-address-that-has-an-a-8kdx` (requirement, P2). Tier 3 as a user-visible sign-in flow. api-v1 v1.107 for the captcha only (additive), no migration. The rest changes no body; a used-up limit answers `rate_limited`, as limits do today. Needs a Product Kit release first (`DEF-20261226-account-tell-the-owner-of-a-taken-addres-aagz`; the captcha is `DEF-20261226-sign-up-a-captcha-that-appears-only-when-q203`).

Asked by Joe, 2026-12-26, after signing up with the Gmail address he already uses with Google: "I should got a prompt saying this one is already used as Google sign in", and "Instead of just nothing get shouted out. User will be confused." On limits, the same day: "A robot cannot use it to burden the server. Or run out of the send the email", "this kind of defense should be baked into product kit", "and opt override by consumer projects".

## Problem

The sign-up page answers every address the same: "Check your email. If (address) is new here, we sent it a link." An address with an account gets no email, and "send again" sends none either. The person waits for something that never comes.

`docs/spec-email-sign-in.md` chose the silence so that a stranger cannot type addresses to find out who has an account. That reason stands for the page. It does not stand for the mailbox: only its owner reads it.

The limits also have a hole. One caller may sign up 10 times a minute, one address may get 9 account emails an hour (sign-up, resend, reset), and the server sends at most 300 account emails an hour. Nothing counts a day. Resend's free plan allows 100 emails a day for everything together, so on that plan one robot uses them up in about 10 minutes, and the host problem emails stop with them.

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
| D6 | Limits against robots | Product Kit's, on by default, and each product can set its own numbers. |
| D7 | Deploybot's daily total | 100 emails of every kind, Resend's free allowance, in fixed shares: 40 sign-up, 10 password reset, 10 sign-in notices, 10 protected projects and passkeys, 30 host problems (section "Every email Deploybot sends"). No kind can use another's share. On a paid plan one setting raises them all. |
| D8 | When the day's sign-ups are used up | The page says "Too many sign-ups right now. Try again later." to everyone, whatever the address. Google and GitHub sign-in still work. |
| D9 | Captcha | Cloudflare Turnstile, only when sign-ups are busy: after 20 sign-up requests in a day, each further sign-up and "send again" must pass it. The password reset form does the same after 5 resets. Most people never see it. |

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

**Product Kit**: the rule that a taken address gets an email on sign-up and on resend, the ways in it reports, all the limits below, and the page's sentences in its languages. None of it is copied or patched here.

**Deploybot**, after adopting that release and after PR 282:

- `api/internal/account`: `Register` and `Resend` send the new kind of email in the way they send the others, after the answer. `mail.go` gains the text above.
- `api/internal/api/problem_emails.go` and the sign-in notices take their share like the account emails do.
- One new setting, `BOT_API_MAIL_DAILY_CAP` (default 100), the emails of every kind in a day; the shares and the captcha's threshold keep their proportions when it changes. The hourly limits stay, and whichever is reached first holds. The Server settings page shows it.
- The kit's sentences in Traditional Chinese, in `console/src/lib/i18n/zh-TW/kit.ts`.
- `CHANGELOG.md`, `api/docs/design.md`, and the lines of `docs/spec-email-sign-in.md` that say a taken address gets no email.

The server and the page's sentence ship in the same release. The sentence alone would promise an email that does not come.

## Safety

- **Finding accounts.** The page, the answer and its status stay the same for every address, and the email goes out after the answer, so sending it adds nothing to the timing. Reading the account's ways in, which only a taken address needs, happens in that same later step. The small timing difference `docs/spec-email-sign-in.md` accepts is unchanged.
- **Who gets no email.** As with every account email: a disabled account, and an account whose Google address has changed since, because the old mailbox may be someone else's by now. These people still see the page and no email; so does an address past its limit. The page keeps its "send again" and sign-in links.

## Limits

The new numbers are proposals to Product Kit; its release settles them.

| Counted per | Today | New |
|---|---|---|
| Email address | 3 sign-up, 3 resend and 3 reset emails an hour | Also 5 sign-up and resend emails a day, 3 "already has an account" emails a day, and 6 resets a day counted apart, so a stranger's sign-ups cannot use up a person's resets |
| Network address | 10 sign-ups and 10 "send again" requests a minute | Also 10 a day, sign-ups and "send again" counted together, so one address can neither switch the captcha on nor use up the day's 40. Resets: also 3 a day |
| Whole server | 300 account emails and 60 host problem emails an hour | Also a daily share for each kind, below |
| New accounts | No total | None is written once the day's 40 sign-ups are used up |

**What the day's totals count.** The totals that a caller can notice (sign-ups, resets, and the captcha's thresholds) count accepted requests, before the address is looked up. A new address, a taken one, a disabled account's, one without an account and one past its own limit each move the total by one, whether or not an email goes out. If they counted emails, someone could bring a total to one below its line, send one address, and read from the next answer whether it has an account. A request that a limit or the captcha refused does not count.

A limit on one email address stays silent, since an answer would say something about that address.

Everyone behind one shared network address (an office, a campus, a mobile carrier) shares its limits. Google and GitHub sign-in are not counted.

The counters stay in memory, as today, because the API is one process. A restart starts the day again, so on the day of a deploy more than 100 emails can go out, and Resend then refuses the rest, host problem emails included. That is accepted: a stranger cannot restart the server.

### Every email Deploybot sends

These are all of them, read in the code on 2026-12-26. Everything leaves through one sender, and a new kind of email must name its share.

| Email | Limits today | Daily share | When the share is used up |
|---|---|---|---|
| Sign-up: confirm, "send again", "already has an account" | 3 an hour per address and kind | 40 | The page says "Too many sign-ups right now. Try again later." |
| Password reset | 3 an hour per address, 3 an hour per network address | 10; the captcha after 5 | The page answers "Too many tries. Try again in 14 hours." to everyone, whatever the address (rev 9) |
| Notice that a sign-in method was added or removed | Only the 300 an hour for account emails | 10, and 3 a day per person | A method cannot be added until the next day: "Too many changes right now. Try again tomorrow." A removal goes through without an email; the bell shows it |
| Protected projects and passkeys (api-v1 v1.103) | 20 a day per person, 60 an hour | 10; alarms also past it, below | The change stands without an email; the bell shows what it shows today |
| Host problems | 20 a day per person, 60 an hour | 30 | The problem waits for the next day's share if it is still open; the bell shows it at once |

**The notice is an alarm.** Someone with a stolen session could use up the notices first and then add their own way in unseen. So the notice's place in the share is taken before the method is added, and without one it is not added. A removal is never refused, because a person who throws an intruder out must not have to wait. A Google sign-in that joins an account by itself is not refused either: Google runs that mailbox, so whoever signs in already has it. It is mailed while the share lasts, and the bell always shows it.

**Alarms about protected projects.** One account can protect a project of its own and use up the 10 with emails to itself. That must not silence the warning someone else depends on: that all their passkeys will be removed, that a member asked for that, or that protection was turned off. So the first 2 of these a day to each person go out also when the share, the hour or the person's own limit is used up. They go only to an account's own current address. A total of their own holds many accounts back: 20 a day for the whole server (`BOT_API_MAIL_DAILY_CAP` / 5). So emails about protected projects stop at 30 a day, and all emails together at 120. The 20 come on top of the 100: on Resend's free plan the last of them are refused if every other share is used up on the same day. Silencing the alarms takes about 11 accounts, not one: 1 for the share and 10 for the 20. The bell still shows a pending removal, pinned, until it takes effect.

Each share that runs out is logged once a day. The shares are fixed on purpose: lending unused emails to another kind would let a robot take them before a real reset or alert needs them.

What this does not stop:

- **Several network addresses that pass the captcha** can still use up the day's 40 sign-ups or 10 resets. That form then waits until the next day (UTC); a person who has only a password and forgot it is locked out until then. The other emails and Google and GitHub sign-in go on. The cure is a higher `BOT_API_MAIL_DAILY_CAP`.
- **On a busy day, people who cannot load Turnstile** cannot sign up by email or reset a password until the next day. That can happen from mainland China. It takes four or more network addresses to make a day busy for sign-ups, and two for resets.
- **A few accounts that keep changing their sign-in methods** can use up the day's 10 notices. Nobody can then add a method until the next day, and a removal is seen only in the bell. Signing in is not affected.
- **People who let hosts of their own fail** can use up the 30 host problem emails: two of them, at 20 a day each. One person with a protected project of their own can use up its 10 the same way; the alarms still go out. Other organizations' problem emails then wait a day; the bell still shows them at once.

## Captcha

Product Kit builds it: the check on the server, the refusal, and the box on the sign-up and reset cards. It is off until a product sets its two keys; without them only the limits hold.

1. The first 20 sign-up requests of the day and the first 5 reset requests need no check, and of these at most 5 sign-ups and 3 resets come from one network address. After that, that form answers that a check is needed. Whether it is asked for depends only on these counts, never on the address typed, so it tells a stranger nothing.
2. The card then shows Turnstile, keeps what was typed, and sends again with its token. The server takes the limit per network address first, then checks the token with Cloudflare, then looks the address up. The call has a short timeout. It sends Cloudflare the token and no typed address, and logs only a status, never the token or the secret key.
3. A token is good when Cloudflare answers success for this site's host name and the form's own action, and the token was not used before.
4. If the check can't load or Cloudflare can't be reached, the request is refused, with a sentence that offers the other ways to sign in or trying again the next day.

Deploybot's part: `BOT_API_TURNSTILE_SITE_KEY` and `BOT_API_TURNSTILE_SECRET_KEY` (or `_FILE`), both or neither; `challenges.cloudflare.com` in the console's content security policy; and the Privacy Policy on deploybot.dev naming Turnstile, in a deploybot-site pull request before the keys are set. Turnstile's script loads only when the check is shown. Joe creates the widget in Cloudflare and puts the keys on us1, never through a chat; the steps are in `api/README.md`, "Email sign-in". The page and the server are one image, so both keys go in together. The check has not met the real Cloudflare yet: right after the keys are set, six sign-ups from one network show the box and prove it, and without a pass both keys come out again.

Contract, api-v1 v1.107, additive:

| Route | Before | After |
|---|---|---|
| `GET /auth/methods` | `{"google","github","email"}` | Adds `human_check`: `{"site_key"}`, or `null` when off |
| `POST /auth/register`, `POST /auth/verify/resend`, `POST /auth/forgot` | `{}`, or `bad_request`, `rate_limited` | Take an optional `human_token`. New refusals: `human_check_needed` (403) without a token on a busy day, `human_check_failed` (403) for a token that is not good, `human_check_unavailable` (503) when Cloudflare cannot be asked |

`POST /auth/register` and `POST /auth/verify/resend` also gain the refusal `sign_ups_full` (429, `Retry-After`) in place of `rate_limited` when the whole server's sign-ups are used up (rev 9). It ships before the captcha.

An older console on a newer server shows the refusal as a plain error on a busy day; both ship in one image.

The limits and the email do not wait for the captcha: they ship first if its kit release comes later.

## Alternatives not chosen

- **A captcha on every sign-up.** The strongest barrier, but every email sign-up would then depend on Cloudflare's check, which can be slow from mainland China. Cloudflare's version for China is Enterprise only, and email sign-in exists mostly for people there.
- **Say on the page that the address uses Google.** The quickest answer for the person, but it tells every stranger too.
- **Only change the page's sentence.** Clearer, but the person still has to guess whether they have an account.
- **Send a link that signs in.** An email nobody asked for should not open an account.

## Rollback

Deploy the older API. Nothing is stored.

## Acceptance

1. Signing up with an address that has a Google account sends one email that names Google and links to `/signin`; the answer equals that for a new address.
2. The email names exactly the account's ways in, for Google, GitHub, a password and each mix, and shows the password line only without a password.
3. "Send again" for such an address sends the same email, within the same limit.
4. The fourth such email in a day to one address is not sent, and the answer does not change.
5. A disabled account and one with a changed Google address get no email.
6. The email holds one language, the page's, and neither a token nor the typed name.
7. A new address, and one that was never confirmed, still get the confirm link.
8. When the day's sign-ups are used up, a new and a taken address get the same refusal, no account is written, and a reset email and a host problem email still go out. A request for a new address, a taken one, a disabled account's and one past its own limit each move the count by one.
9. `BOT_API_MAIL_DAILY_CAP` changes the total and the shares in proportion; without it, 100 holds.
10. With the keys set, the 20th sign-up request of a day needs no check and the 21st is refused with `human_check_needed`, the same for a new and a taken address; a valid token passes, a missing, forged or used one, one for another host name and one for another form do not. The 6th reset request behaves the same, and so does the 6th sign-up request from one network address.
11. Without the keys nothing asks for a check. With only one of them the server refuses to start.
12. The page loads nothing from Cloudflare until the check is needed.
13. Each kind of email stops at its own share while the others still go out. A test fails when code sends an email without naming a share.
14. A reset past its share gets the same refusal for an address with and without an account, and a request for either moves the count by one. A host problem past its share is mailed the next day if it is still open.
15. The 11th sign-up request and the 4th reset request in a day from one network address are refused, before any call to Cloudflare.
16. With the notices used up, or a person's own 3, adding a sign-in method is refused and nothing changes; removing one works and the bell shows it.
