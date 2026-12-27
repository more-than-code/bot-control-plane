package account

import (
	"fmt"
	"html"
	"slices"
	"strings"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kit "github.com/more-than-code/product-kit/server/account"
	"github.com/more-than-code/product-kit/server/mail"
)

// mailText is one mail in one language (docs/spec-email-language.md). It never
// holds the name typed at sign-up: a stranger could have typed it.
type mailText struct {
	subject, body, button, ignore string
	// tip is a line of its own before ignore; "" for none.
	tip string
}

// linkMail is a mail with a link: the page it opens, and its text by language.
type linkMail struct {
	path string
	text map[string]mailText
}

var linkMails = map[kit.MailKind]linkMail{
	kit.MailVerify: {path: "/verify", text: map[string]mailText{
		store.LanguageEnglish: {
			subject: "Confirm your email for Deploybot",
			body:    "Open this link to confirm your email and choose a password. It works once, for 24 hours.",
			button:  "Confirm email",
			ignore:  "If you did not sign up for Deploybot, ignore this mail. Nobody can use the account without this link.",
		},
		store.LanguageSimplified: {
			subject: "确认你的 Deploybot 邮箱",
			body:    "打开此链接，确认邮箱并设置密码。链接只能使用一次，24 小时内有效。",
			button:  "确认邮箱",
			ignore:  "如果你没有注册 Deploybot，请忽略这封邮件。没有此链接，任何人都无法使用该账号。",
		},
		store.LanguageTraditional: {
			subject: "確認你的 Deploybot 電子郵件",
			body:    "打開此連結，確認電子郵件並設定密碼。連結只能使用一次，24 小時內有效。",
			button:  "確認電子郵件",
			ignore:  "如果你沒有註冊 Deploybot，請忽略這封郵件。沒有此連結，任何人都無法使用該帳號。",
		},
	}},
	kit.MailReset: {path: "/reset", text: map[string]mailText{
		store.LanguageEnglish: {
			subject: "Reset your Deploybot password",
			body:    "Open this link to choose a new password. It works once, for one hour, and signs you out everywhere.",
			button:  "Choose a new password",
			ignore:  "If you did not ask for this, ignore this mail. Your password stays as it is.",
		},
		store.LanguageSimplified: {
			subject: "重置你的 Deploybot 密码",
			body:    "打开此链接，设置新密码。链接只能使用一次，1 小时内有效。重置后，你在所有设备上都会退出登录。",
			button:  "设置新密码",
			ignore:  "如果这不是你本人的操作，请忽略这封邮件，你的密码不会改变。",
		},
		store.LanguageTraditional: {
			subject: "重設你的 Deploybot 密碼",
			body:    "打開此連結，設定新密碼。連結只能使用一次，1 小時內有效。重設後，你在所有裝置上都會登出。",
			button:  "設定新密碼",
			ignore:  "如果這不是你本人的操作，請忽略這封郵件，你的密碼不會改變。",
		},
	}},
	kit.MailAddEmail: {path: "/add-email", text: map[string]mailText{
		store.LanguageEnglish: {
			subject: "Add this email to your Deploybot account",
			body:    "Open this link to use this address as a second way to sign in to your Deploybot account, and to choose a password. It works once, for 24 hours, while you are signed in to that account.",
			button:  "Add this email",
			ignore:  "If you did not ask for this, ignore this mail. Nothing changes without this link.",
		},
		store.LanguageSimplified: {
			subject: "将此邮箱添加到你的 Deploybot 账号",
			body:    "打开此链接，将此邮箱作为登录你的 Deploybot 账号的第二种方式，并设置密码。链接只能使用一次，24 小时内有效，打开时需要已登录该账号。",
			button:  "添加此邮箱",
			ignore:  "如果这不是你本人的操作，请忽略这封邮件。没有此链接，不会有任何改变。",
		},
		store.LanguageTraditional: {
			subject: "將此電子郵件新增到你的 Deploybot 帳號",
			body:    "打開此連結，將此電子郵件作為登入你的 Deploybot 帳號的第二種方式，並設定密碼。連結只能使用一次，24 小時內有效，打開時需要已登入該帳號。",
			button:  "新增此電子郵件",
			ignore:  "如果這不是你本人的操作，請忽略這封郵件。沒有此連結，不會有任何改變。",
		},
	}},
}

// message is the mail for what a flow of the kit returned. A link's token is
// in the URL's fragment, which a browser sends to no server and in no referrer.
func message(origin, language string, m kit.Mail) (*mail.Message, error) {
	language = store.EmailLanguage(language)
	origin = strings.TrimRight(origin, "/")
	if m.Ways != nil {
		var t mailText
		to := origin + "/signin"
		switch {
		case m.Kind == kit.MailAlreadyRegistered:
			t = takenText(language, *m.Ways)
		case m.Kind == kit.MailAddressTaken:
			t = fillWays(addTakenTexts[language], language, *m.Ways)
		case m.Kind == kit.MailReset && !m.Ways.Password:
			t, to = firstPasswordText(language, *m.Ways), origin+linkMails[m.Kind].path+"#"+m.Token
		}
		if t.subject != "" {
			msg := t.message(language, m.To, to)
			return &msg, nil
		}
	}
	l, ok := linkMails[m.Kind]
	if !ok {
		return nil, fmt.Errorf("account: no text for the mail kind %q", m.Kind)
	}
	msg := l.text[language].message(language, m.To, origin+l.path+"#"+m.Token)
	return &msg, nil
}

// firstPasswordTexts answer "Forgot your password?" for an account that has
// none (DD i97b). {ways} is how its owner signs in.
var firstPasswordTexts = map[string]mailText{
	store.LanguageEnglish: {
		subject: "Add a password to your Deploybot account",
		body:    "Your Deploybot account has no password yet. You sign in to it with {ways}. To use a password as well, open this link and choose one. It works once, for one hour, and signs you out everywhere.",
		button:  "Choose a password",
		ignore:  "If you do not need a password, or did not ask for this, ignore this mail. Nothing on your account has changed.",
	},
	store.LanguageSimplified: {
		subject: "为你的 Deploybot 账户添加密码",
		body:    "你的 Deploybot 账户还没有密码，登录方式是{ways}。如果也想用密码登录，请打开此链接设置密码。链接只能使用一次，1 小时内有效。设置后，你在所有设备上都会退出登录。",
		button:  "设置密码",
		ignore:  "如果你不需要密码，或者这不是你本人的操作，请忽略这封邮件。你的账户没有任何变化。",
	},
	store.LanguageTraditional: {
		subject: "為你的 Deploybot 帳號新增密碼",
		body:    "你的 Deploybot 帳號還沒有密碼，登入方式是{ways}。如果也想用密碼登入，請打開此連結設定密碼。連結只能使用一次，1 小時內有效。設定後，你在所有裝置上都會登出。",
		button:  "設定密碼",
		ignore:  "如果你不需要密碼，或者這不是你本人的操作，請忽略這封郵件。你的帳號沒有任何變動。",
	},
}

// firstPasswordText is the reset mail's text for an account without a
// password. One with no way in at all, a sign-up nobody confirmed, gets the
// usual text: there is no way to name.
func firstPasswordText(language string, w kit.Ways) mailText {
	if len(w.Providers) == 0 {
		return linkMails[kit.MailReset].text[language]
	}
	t := firstPasswordTexts[language]
	t.body = strings.ReplaceAll(t.body, "{ways}", waysText(language, w))
	return t
}

// takenTexts tell the owner of an address that has an account that someone
// signed up with it (docs/spec-signup-taken-address.md). {ways} is how they
// sign in.
var takenTexts = map[string]mailText{
	store.LanguageEnglish: {
		subject: "You already have a Deploybot account",
		body:    "Someone, probably you, tried to sign up for Deploybot with this address. It already has an account, and you sign in to it with {ways}.",
		button:  "Sign in",
		tip:     `To use a password as well, choose "Forgot your password?" on the sign-in page.`,
		ignore:  "If this was not you, there is nothing to do. Nothing on your account has changed.",
	},
	store.LanguageSimplified: {
		subject: "你已有 Deploybot 账户",
		body:    "有人（可能是你本人）用此邮箱注册 Deploybot。该邮箱已有账户，登录方式是{ways}。",
		button:  "登录",
		tip:     "如果也想用密码登录，请在登录页面选择“忘记密码？”。",
		ignore:  "如果不是你本人的操作，无需处理。你的账户没有任何变化。",
	},
	store.LanguageTraditional: {
		subject: "你已有 Deploybot 帳號",
		body:    "有人（可能是你本人）用這個電子郵件地址註冊 Deploybot。這個地址已有帳號，登入方式是{ways}。",
		button:  "登入",
		tip:     "如果也想用密碼登入，請在登入頁面選擇「忘記密碼？」。",
		ignore:  "如果不是你本人的操作，無需處理。你的帳號沒有任何變動。",
	},
}

// addTakenTexts tell the same owner that someone tried to add the address to
// another account (docs/spec-second-sign-in-email.md).
var addTakenTexts = map[string]mailText{
	store.LanguageEnglish: {
		subject: "This address already has a Deploybot account",
		body:    "Someone, probably you, tried to add this address to another Deploybot account as a second way to sign in. It was not added: this address has an account of its own, and two accounts cannot be joined. You sign in to it with {ways}.",
		button:  "Sign in",
		ignore:  "If this was not you, there is nothing to do. Nothing on your account has changed.",
	},
	store.LanguageSimplified: {
		subject: "此邮箱已有 Deploybot 账号",
		body:    "有人（可能是你本人）想把此邮箱添加到另一个 Deploybot 账号，作为第二种登录方式。它没有被添加：此邮箱已有自己的账号，两个账号无法合并。它的登录方式是{ways}。",
		button:  "登录",
		ignore:  "如果不是你本人的操作，无需处理。你的账号没有任何变化。",
	},
	store.LanguageTraditional: {
		subject: "這個電子郵件地址已有 Deploybot 帳號",
		body:    "有人（可能是你本人）想把這個電子郵件地址新增到另一個 Deploybot 帳號，作為第二種登入方式。它沒有被新增：這個地址已有自己的帳號，兩個帳號無法合併。它的登入方式是{ways}。",
		button:  "登入",
		ignore:  "如果不是你本人的操作，無需處理。你的帳號沒有任何變動。",
	},
}

func fillWays(t mailText, language string, w kit.Ways) mailText {
	t.body = strings.ReplaceAll(t.body, "{ways}", waysText(language, w))
	return t
}

func takenText(language string, w kit.Ways) mailText {
	t := fillWays(takenTexts[language], language, w)
	if w.Password {
		t.tip = ""
	}
	return t
}

// providerRank puts Google first, as every sign-in page does.
func providerRank(provider string) int {
	if provider == "google" {
		return 0
	}
	return 1
}

// waysText lists the ways in as they stand in the sentence: "Google, GitHub or
// your password". An account always has one: the last cannot be removed.
func waysText(language string, w kit.Ways) string {
	comma, or, password := ", ", " or ", "your password"
	switch language {
	case store.LanguageSimplified:
		comma, or, password = "、", " 或", "密码"
	case store.LanguageTraditional:
		comma, or, password = "、", " 或", "密碼"
	}
	providers := slices.Clone(w.Providers)
	slices.SortStableFunc(providers, func(a, b string) int { return providerRank(a) - providerRank(b) })
	var ways []string
	for _, p := range providers {
		name := ProviderName(p)
		if language != store.LanguageEnglish {
			name = " " + name // Chinese text sets a space before a Latin word
		}
		ways = append(ways, name)
	}
	if w.Password {
		ways = append(ways, password)
	}
	if len(ways) < 2 {
		return strings.Join(ways, "")
	}
	last := len(ways) - 1
	for i := 1; i < last; i++ {
		ways[i] = strings.TrimSpace(ways[i])
	}
	return strings.Join(ways[:last], comma) + or + ways[last]
}

func (t mailText) message(language, to, link string) mail.Message {
	last := []string{t.ignore}
	if t.tip != "" {
		last = []string{t.tip, t.ignore}
	}
	htmlLast := ""
	for _, line := range last {
		htmlLast += "<p>" + html.EscapeString(line) + "</p>"
	}
	return mail.Message{
		To:      to,
		Subject: t.subject,
		Text:    strings.Join(append([]string{t.body, link}, last...), "\n\n") + "\n",
		HTML: `<!doctype html><html lang="` + language + `"><body><p>` + html.EscapeString(t.body) + `</p><p><a href="` + html.EscapeString(link) + `">` +
			t.button + `</a></p>` + htmlLast + `</body></html>`,
	}
}

// notice is a change to the ways to sign in that the owner is told about.
type notice int

const (
	noticeAdded notice = iota
	noticeRemoved
	// About a second email (api-v1 v1.112). None names the address, which
	// may be one a stranger chose.
	noticeEmailAsked
	noticeEmailAdded
	noticeEmailRemoved
	noticeEmailReset // the password was reset through it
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

// noticeTexts hold {provider} where the provider's name goes.
var noticeTexts = map[notice]map[string]mailText{
	noticeAdded: {
		store.LanguageEnglish: {
			subject: "{provider} can now sign in to your Deploybot account",
			body:    "A {provider} account was added to your Deploybot account and can now sign in to it.",
			button:  "See your sign-in methods",
			ignore:  "If this was you, there is nothing to do. If it was not, remove it on that page, reset your password if you have one, and sign out everywhere.",
		},
		store.LanguageSimplified: {
			subject: "{provider} 现在可以登录你的 Deploybot 账号",
			body:    "一个 {provider} 账号已添加到你的 Deploybot 账号，现在可以用它登录。",
			button:  "查看登录方式",
			ignore:  "如果这是你本人的操作，无需处理。如果不是，请在该页面移除它；如果设有密码，请重置密码，并在所有设备上退出登录。",
		},
		store.LanguageTraditional: {
			subject: "{provider} 現在可以登入你的 Deploybot 帳號",
			body:    "一個 {provider} 帳號已新增到你的 Deploybot 帳號，現在可以用它登入。",
			button:  "檢視登入方式",
			ignore:  "如果這是你本人的操作，無需處理。如果不是，請在該頁面移除它；如果設有密碼，請重設密碼，並在所有裝置上登出。",
		},
	},
	noticeRemoved: {
		store.LanguageEnglish: {
			subject: "{provider} can no longer sign in to your Deploybot account",
			body:    "The {provider} account was removed from your Deploybot account. Every other session was signed out.",
			button:  "See your sign-in methods",
			ignore:  "If this was you, there is nothing to do. If it was not, sign in another way, add it again on that page, reset your password if you have one, and sign out everywhere.",
		},
		store.LanguageSimplified: {
			subject: "{provider} 已无法登录你的 Deploybot 账号",
			body:    "{provider} 账号已从你的 Deploybot 账号中移除，其他会话均已退出登录。",
			button:  "查看登录方式",
			ignore:  "如果这是你本人的操作，无需处理。如果不是，请用其他方式登录，在该页面重新添加它；如果设有密码，请重置密码，并在所有设备上退出登录。",
		},
		store.LanguageTraditional: {
			subject: "{provider} 已無法登入你的 Deploybot 帳號",
			body:    "{provider} 帳號已從你的 Deploybot 帳號中移除，其他工作階段均已登出。",
			button:  "檢視登入方式",
			ignore:  "如果這是你本人的操作，無需處理。如果不是，請用其他方式登入，在該頁面重新新增它；如果設有密碼，請重設密碼，並在所有裝置上登出。",
		},
	},
	noticeEmailAsked: {
		store.LanguageEnglish: {
			subject: "A second email was requested for your Deploybot account",
			body:    "Someone signed in to your Deploybot account asked to add a second email address with a password. Nothing has changed yet. It is added only if the link sent to that address is opened while signed in to your account.",
			button:  "See your sign-in methods",
			ignore:  "If this was you, there is nothing to do. If it was not, someone else is signed in to your account: sign out everywhere, which also cancels this request, then check your sign-in methods.",
		},
		store.LanguageSimplified: {
			subject: "有人请求为你的 Deploybot 账号添加第二个邮箱",
			body:    "有人登录你的 Deploybot 账号，并请求添加带密码的第二个邮箱。目前没有任何改变。只有在已登录你的账号时打开发送到该邮箱的链接，才会添加它。",
			button:  "查看登录方式",
			ignore:  "如果这是你本人的操作，无需处理。如果不是，说明有其他人登录了你的账号：请在所有设备上退出登录（这也会取消此请求），然后检查你的登录方式。",
		},
		store.LanguageTraditional: {
			subject: "有人請求為你的 Deploybot 帳號新增第二個電子郵件",
			body:    "有人登入你的 Deploybot 帳號，並請求新增帶密碼的第二個電子郵件。目前沒有任何改變。只有在已登入你的帳號時打開傳送到該地址的連結，才會新增它。",
			button:  "檢視登入方式",
			ignore:  "如果這是你本人的操作，無需處理。如果不是，表示有其他人登入了你的帳號：請在所有裝置上登出（這也會取消此請求），然後檢查你的登入方式。",
		},
	},
	noticeEmailAdded: {
		store.LanguageEnglish: {
			subject: "A second email can now sign in to your Deploybot account",
			body:    "A second email address and a password were added to your Deploybot account. Your other devices and connected apps were signed out.",
			button:  "See your sign-in methods",
			ignore:  `If this was you, there is nothing to do. If it was not, remove the second email on that page, then choose "Forgot your password?" on the sign-in page with your own address to set a new password. Removing the address alone is not enough: the password would still work.`,
		},
		store.LanguageSimplified: {
			subject: "第二个邮箱现在可以登录你的 Deploybot 账号",
			body:    "你的 Deploybot 账号已添加第二个邮箱和密码。你的其他设备和已连接的应用均已退出登录。",
			button:  "查看登录方式",
			ignore:  "如果这是你本人的操作，无需处理。如果不是，请在该页面移除第二个邮箱，然后在登录页面选择“忘记密码？”，用你自己的邮箱设置新密码。只移除邮箱还不够：该密码仍然有效。",
		},
		store.LanguageTraditional: {
			subject: "第二個電子郵件現在可以登入你的 Deploybot 帳號",
			body:    "你的 Deploybot 帳號已新增第二個電子郵件和密碼。你的其他裝置和已連接的應用程式均已登出。",
			button:  "檢視登入方式",
			ignore:  "如果這是你本人的操作，無需處理。如果不是，請在該頁面移除第二個電子郵件，然後在登入頁面選擇「忘記密碼？」，用你自己的電子郵件設定新密碼。只移除電子郵件還不夠：該密碼仍然有效。",
		},
	},
	noticeEmailRemoved: {
		store.LanguageEnglish: {
			subject: "Your second email can no longer sign in to your Deploybot account",
			body:    "The second email address was removed from your Deploybot account. Every other session was signed out. The password stays, and works with your own address.",
			button:  "See your sign-in methods",
			ignore:  `If this was you, there is nothing to do. If it was not, choose "Forgot your password?" on the sign-in page to set a new password: that also signs you out everywhere.`,
		},
		store.LanguageSimplified: {
			subject: "第二个邮箱已无法登录你的 Deploybot 账号",
			body:    "第二个邮箱已从你的 Deploybot 账号中移除，其他会话均已退出登录。密码保留，可与你自己的邮箱一起使用。",
			button:  "查看登录方式",
			ignore:  "如果这是你本人的操作，无需处理。如果不是，请在登录页面选择“忘记密码？”，设置新密码：这也会让你在所有设备上退出登录。",
		},
		store.LanguageTraditional: {
			subject: "第二個電子郵件已無法登入你的 Deploybot 帳號",
			body:    "第二個電子郵件已從你的 Deploybot 帳號中移除，其他工作階段均已登出。密碼保留，可與你自己的電子郵件一起使用。",
			button:  "檢視登入方式",
			ignore:  "如果這是你本人的操作，無需處理。如果不是，請在登入頁面選擇「忘記密碼？」，設定新密碼：這也會讓你在所有裝置上登出。",
		},
	},
	noticeEmailReset: {
		store.LanguageEnglish: {
			subject: "Your Deploybot password was reset with your second email",
			body:    "The password of your Deploybot account was reset with a link sent to your second email address. You were signed out everywhere.",
			button:  "Sign in",
			ignore:  `If this was you, there is nothing to do. If it was not, someone else reads that mailbox: choose "Forgot your password?" with this address to set a new password, then remove the second email on Sign-in methods.`,
		},
		store.LanguageSimplified: {
			subject: "你的 Deploybot 密码已通过第二个邮箱重置",
			body:    "你的 Deploybot 账号的密码已通过发送到第二个邮箱的链接重置。你在所有设备上都已退出登录。",
			button:  "登录",
			ignore:  "如果这是你本人的操作，无需处理。如果不是，说明有其他人能读取那个邮箱：请选择“忘记密码？”，用此邮箱设置新密码，然后在“登录方式”页面移除第二个邮箱。",
		},
		store.LanguageTraditional: {
			subject: "你的 Deploybot 密碼已透過第二個電子郵件重設",
			body:    "你的 Deploybot 帳號的密碼已透過傳送到第二個電子郵件的連結重設。你在所有裝置上都已登出。",
			button:  "登入",
			ignore:  "如果這是你本人的操作，無需處理。如果不是，表示有其他人能讀取那個信箱：請選擇「忘記密碼？」，用這個電子郵件設定新密碼，然後在「登入方式」頁面移除第二個電子郵件。",
		},
	},
}

// noticeMessage is the mail about a change (api-v1 v1.97, D6). It holds no
// token, and not the name of the account at the provider, which its owner chose.
func noticeMessage(origin, language, to string, n notice, provider string) mail.Message {
	language = store.EmailLanguage(language)
	t := noticeTexts[n][language]
	name := strings.NewReplacer("{provider}", ProviderName(provider))
	t.subject, t.body = name.Replace(t.subject), name.Replace(t.body)
	page := "/account/sign-in"
	if n == noticeEmailReset {
		page = "/signin"
	}
	return t.message(language, to, strings.TrimRight(origin, "/")+page)
}
