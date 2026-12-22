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
	link := strings.TrimRight(origin, "/") + t.path + "#" + m.Token
	href := html.EscapeString(link)
	part := func(lang, body, button, ignore string) string {
		return `<div lang="` + lang + `"><p>` + body + `</p><p><a href="` + href + `">` + button + `</a></p><p>` + ignore + `</p></div>`
	}
	return mail.Message{
		To:      m.To,
		Subject: t.subject,
		Text:    strings.Join([]string{t.en, link, t.enIgnore, "---", t.zh, link, t.zhIgnore}, "\n\n") + "\n",
		HTML: `<!doctype html><html><body>` + part("en", t.en, t.enButton, t.enIgnore) + `<hr>` +
			part("zh-Hans", t.zh, t.zhButton, t.zhIgnore) + `</body></html>`,
	}
}
