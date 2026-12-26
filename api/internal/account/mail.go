package account

import (
	"html"
	"strings"

	kit "github.com/more-than-code/product-kit/server/account"
	"github.com/more-than-code/product-kit/server/mail"
)

// mailText is one mail in English and Simplified Chinese (D6). It never
// holds the name typed at sign-up: a stranger could have typed it.
type mailText struct {
	path, subject          string
	en, enButton, enIgnore string
	zh, zhButton, zhIgnore string
}

var mailTexts = map[kit.MailKind]mailText{
	kit.MailVerify: {
		path:     "/verify",
		subject:  "Confirm your email for Deploybot / 确认你的 Deploybot 邮箱",
		en:       "Open this link to confirm your email and choose a password. It works once, for 24 hours.",
		enButton: "Confirm email",
		enIgnore: "If you did not sign up for Deploybot, ignore this mail. Nobody can use the account without this link.",
		zh:       "打开此链接，确认邮箱并设置密码。链接只能使用一次，24 小时内有效。",
		zhButton: "确认邮箱",
		zhIgnore: "如果你没有注册 Deploybot，请忽略这封邮件。没有此链接，任何人都无法使用该账号。",
	},
	kit.MailReset: {
		path:     "/reset",
		subject:  "Reset your Deploybot password / 重置你的 Deploybot 密码",
		en:       "Open this link to choose a new password. It works once, for one hour, and signs you out everywhere.",
		enButton: "Choose a new password",
		enIgnore: "If you did not ask for this, ignore this mail. Your password stays as it is.",
		zh:       "打开此链接，设置新密码。链接只能使用一次，1 小时内有效。重置后，你在所有设备上都会退出登录。",
		zhButton: "设置新密码",
		zhIgnore: "如果这不是你本人的操作，请忽略这封邮件，你的密码不会改变。",
	},
}

// message is the mail for a link. The token is in the URL's fragment, which
// a browser sends to no server and in no referrer.
func message(origin string, m kit.Mail) mail.Message {
	t := mailTexts[m.Kind]
	return t.message(m.To, strings.TrimRight(origin, "/")+t.path+"#"+m.Token)
}

func (t mailText) message(to, link string) mail.Message {
	href := html.EscapeString(link)
	part := func(lang, body, button, ignore string) string {
		return `<div lang="` + lang + `"><p>` + html.EscapeString(body) + `</p><p><a href="` + href + `">` + button + `</a></p><p>` + html.EscapeString(ignore) + `</p></div>`
	}
	return mail.Message{
		To:      to,
		Subject: t.subject,
		Text:    strings.Join([]string{t.en, link, t.enIgnore, "---", t.zh, link, t.zhIgnore}, "\n\n") + "\n",
		HTML: `<!doctype html><html><body>` + part("en", t.en, t.enButton, t.enIgnore) + `<hr>` +
			part("zh-Hans", t.zh, t.zhButton, t.zhIgnore) + `</body></html>`,
	}
}

// notice is a change to the ways to sign in that the owner is told about.
type notice int

const (
	noticeAdded notice = iota
	noticeRemoved
)

// ProviderName is a provider's name as people read it.
func ProviderName(provider string) string {
	switch provider {
	case "google":
		return "Google"
	case "github":
		return "GitHub"
	}
	return provider
}

// noticeMessage is the mail about a change (api-v1 v1.97, D6). It holds no
// token, and not the name of the account at the provider, which its owner chose.
func noticeMessage(origin, to string, n notice, provider string) mail.Message {
	p := ProviderName(provider)
	t := mailText{
		path:     "/account/sign-in",
		enButton: "See your sign-in methods",
		zhButton: "查看登录方式",
	}
	switch n {
	case noticeAdded:
		t.subject = p + " can now sign in to your Deploybot account / " + p + " 现在可以登录你的 Deploybot 账号"
		t.en = "A " + p + " account was added to your Deploybot account and can now sign in to it."
		t.enIgnore = "If this was you, there is nothing to do. If it was not, remove it on that page, reset your password if you have one, and sign out everywhere."
		t.zh = "一个 " + p + " 账号已添加到你的 Deploybot 账号，现在可以用它登录。"
		t.zhIgnore = "如果这是你本人的操作，无需处理。如果不是，请在该页面移除它；如果设有密码，请重置密码，并在所有设备上退出登录。"
	case noticeRemoved:
		t.subject = p + " can no longer sign in to your Deploybot account / " + p + " 已无法登录你的 Deploybot 账号"
		t.en = "The " + p + " account was removed from your Deploybot account. Every other session was signed out."
		t.enIgnore = "If this was you, there is nothing to do. If it was not, sign in another way, add it again on that page, reset your password if you have one, and sign out everywhere."
		t.zh = p + " 账号已从你的 Deploybot 账号中移除，其他会话均已退出登录。"
		t.zhIgnore = "如果这是你本人的操作，无需处理。如果不是，请用其他方式登录，在该页面重新添加它；如果设有密码，请重置密码，并在所有设备上退出登录。"
	}
	return t.message(to, strings.TrimRight(origin, "/")+t.path)
}
