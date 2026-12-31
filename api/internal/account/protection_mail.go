package account

import (
	"strings"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/mail"
)

// ProtectionMailKind is what an email about protected projects, passkeys or a
// saved key or limit of the server says (api-v1 v1.103, docs/spec-protected-projects.md D10, D11 and D13).
type ProtectionMailKind int

const (
	// To the owners of a protected project.
	MailProtectionOn ProtectionMailKind = iota + 1
	MailProtectionOff
	MailProtectionOffHost
	MailUnlocked
	MailMemberPasskeyAdded
	MailMemberPasskeyRemoval
	// To the person whose passkeys they are.
	MailPasskeyAdded
	MailPasskeyRemoved
	MailPasskeyRemoval
	// To the server's owner, about the support agent's saved key
	// (docs/spec-server-keys-in-console.md, rev 3).
	MailSupportKeySaved
	MailSupportKeyCleared
	// To the same person, about limits (docs/spec-settings-sections.md, rev 3).
	MailLimitsRaised
	// To the same person, about the recovery key of the saved secrets
	// (docs/spec-keys-in-kms.md): a new one is in the host's file, or one was
	// confirmed.
	MailRecoveryKeyNew
	MailRecoveryKeyConfirmed
	// To an organization's owners and admins: a project's backups are off
	// (docs/spec-builtin-switch.md).
	MailDatabaseJobsOff
)

// ProtectionMail is one such email. The name an agent's connection gave
// itself and its reason are never in it: anyone can register any name.
type ProtectionMail struct {
	Kind ProtectionMailKind
	// Project is the project's name and Path the console page the link opens.
	Project, Path string
	// Person is the email address of the person it is about.
	Person string
	// At is when an unlock ends or a removal takes effect.
	At time.Time
	// Section is the part of Server settings whose limits, Raised, went up.
	Section string
	Raised  []LimitRaise
	// Fingerprint names a recovery key.
	Fingerprint string
}

// oneLine keeps a name typed by a person on one line of a mail.
func oneLine(v string) string { return strings.Join(strings.Fields(v), " ") }

// protectionTexts hold {project}, {person}, {at}, {section} and {fingerprint} where those go.
var protectionTexts = map[ProtectionMailKind]map[string]mailText{
	MailDatabaseJobsOff: {
		store.LanguageEnglish: {
			subject: "Backups are off for {project}",
			body:    "{person} turned off database jobs for the project {project}. From now on no backup, restore test, restore or move starts there. The kept backups stay.",
			button:  "Open Databases",
			ignore:  "If this was a mistake, open the project's Databases tab and turn them on again.",
		},
		store.LanguageSimplified: {
			subject: "{project} 的备份已关闭",
			body:    "{person} 为项目 {project} 关闭了数据库任务。从现在起，那里不再开始任何备份、恢复测试、恢复或迁移。已保留的备份不受影响。",
			button:  "打开数据库页",
			ignore:  "如果这是误操作，请到项目的“数据库”标签页重新开启。",
		},
		store.LanguageTraditional: {
			subject: "{project} 的備份已關閉",
			body:    "{person} 為專案 {project} 關閉了資料庫任務。從現在起，那裡不再開始任何備份、復原測試、復原或遷移。已保留的備份不受影響。",
			button:  "開啟資料庫頁",
			ignore:  "如果這是誤操作，請到專案的「資料庫」分頁重新開啟。",
		},
	},
	MailProtectionOn: {
		store.LanguageEnglish: {
			subject: "{project} is now protected",
			body:    "{person} turned on protection for the project {project}. Every change to it now needs a passkey.",
			button:  "Open the project",
			ignore:  "If you did not expect this, open the project, check who can change it, and sign out everywhere if it was your account.",
		},
		store.LanguageSimplified: {
			subject: "{project} 已受保护",
			body:    "{person} 为项目 {project} 开启了保护。现在，对它的每次更改都需要通行密钥。",
			button:  "打开项目",
			ignore:  "如果这不在你的预期之内，请打开项目，检查谁可以更改它；如果是你的账号所为，请在所有设备上退出登录。",
		},
		store.LanguageTraditional: {
			subject: "{project} 已受保護",
			body:    "{person} 為專案 {project} 開啟了保護。現在，對它的每次變更都需要通行金鑰。",
			button:  "打開專案",
			ignore:  "如果這不在你的預期之內，請打開專案，檢查誰可以變更它；如果是你的帳號所為，請在所有裝置上登出。",
		},
	},
	MailProtectionOff: {
		store.LanguageEnglish: {
			subject: "{project} is no longer protected",
			body:    "{person} turned off protection for the project {project}. Changes to it no longer need a passkey.",
			button:  "Open the project",
			ignore:  "If you did not expect this, open the project, check who can change it, and sign out everywhere if it was your account.",
		},
		store.LanguageSimplified: {
			subject: "{project} 不再受保护",
			body:    "{person} 为项目 {project} 关闭了保护。对它的更改不再需要通行密钥。",
			button:  "打开项目",
			ignore:  "如果这不在你的预期之内，请打开项目，检查谁可以更改它；如果是你的账号所为，请在所有设备上退出登录。",
		},
		store.LanguageTraditional: {
			subject: "{project} 不再受保護",
			body:    "{person} 為專案 {project} 關閉了保護。對它的變更不再需要通行金鑰。",
			button:  "打開專案",
			ignore:  "如果這不在你的預期之內，請打開專案，檢查誰可以變更它；如果是你的帳號所為，請在所有裝置上登出。",
		},
	},
	MailProtectionOffHost: {
		store.LanguageEnglish: {
			subject: "{project} is no longer protected",
			body:    "Protection for the project {project} was turned off with a command on the server itself. Changes to it no longer need a passkey.",
			button:  "Open the project",
			ignore:  "If nobody you know did this, someone else can reach the server: check who has access to it, then turn protection on again.",
		},
		store.LanguageSimplified: {
			subject: "{project} 不再受保护",
			body:    "有人在服务器上用命令关闭了项目 {project} 的保护。对它的更改不再需要通行密钥。",
			button:  "打开项目",
			ignore:  "如果这不是你认识的人所为，说明有其他人可以访问服务器：请检查谁有访问权限，然后重新开启保护。",
		},
		store.LanguageTraditional: {
			subject: "{project} 不再受保護",
			body:    "有人在伺服器上用指令關閉了專案 {project} 的保護。對它的變更不再需要通行金鑰。",
			button:  "打開專案",
			ignore:  "如果這不是你認識的人所為，表示有其他人可以存取伺服器：請檢查誰有存取權限，然後重新開啟保護。",
		},
	},
	MailUnlocked: {
		store.LanguageEnglish: {
			subject: "{project} is unlocked for an agent",
			body:    "{person} let an agent change the project {project} until {at}.",
			button:  "Open the project",
			ignore:  "If you did not expect this, open the project and choose Lock now.",
		},
		store.LanguageSimplified: {
			subject: "{project} 已为 AI agent 解锁",
			body:    "{person} 允许一个 AI agent 更改项目 {project}，截止 {at}。",
			button:  "打开项目",
			ignore:  "如果这不在你的预期之内，请打开项目并选择“立即锁定”。",
		},
		store.LanguageTraditional: {
			subject: "{project} 已為 AI agent 解鎖",
			body:    "{person} 允許一個 AI agent 變更專案 {project}，截止 {at}。",
			button:  "打開專案",
			ignore:  "如果這不在你的預期之內，請打開專案並選擇「立即鎖定」。",
		},
	},
	MailMemberPasskeyAdded: {
		store.LanguageEnglish: {
			subject: "{person} added a first passkey",
			body:    "{person} can change {project}, which is protected, and has just added a first passkey. They can now confirm changes to it.",
			button:  "Open the project",
			ignore:  "If you are not sure it was them, ask them, or remove them from the project.",
		},
		store.LanguageSimplified: {
			subject: "{person} 添加了第一个通行密钥",
			body:    "{person} 可以更改受保护的 {project}，并刚刚添加了第一个通行密钥，现在可以确认对它的更改。",
			button:  "打开项目",
			ignore:  "如果你不确定是否为本人操作，请向对方确认，或将其从项目中移除。",
		},
		store.LanguageTraditional: {
			subject: "{person} 新增了第一個通行金鑰",
			body:    "{person} 可以變更受保護的 {project}，並剛剛新增了第一個通行金鑰，現在可以確認對它的變更。",
			button:  "打開專案",
			ignore:  "如果你不確定是否為本人操作，請向對方確認，或將其從專案中移除。",
		},
	},
	MailMemberPasskeyRemoval: {
		store.LanguageEnglish: {
			subject: "{person} asked to remove all their passkeys",
			body:    "{person} can change {project}, which is protected, and asked to remove all their passkeys. This happens on {at}. After that, whoever is signed in as them can add a new one.",
			button:  "Open the project",
			ignore:  "Ask them if this was them. If it was not, they can cancel it in the console, or you can remove them from the project.",
		},
		store.LanguageSimplified: {
			subject: "{person} 请求移除所有通行密钥",
			body:    "{person} 可以更改受保护的 {project}，并请求移除其所有通行密钥，将于 {at} 生效。之后，以该账号登录的任何人都可以添加新的通行密钥。",
			button:  "打开项目",
			ignore:  "请向对方确认是否为本人操作。如果不是，对方可以在控制台中取消，你也可以将其从项目中移除。",
		},
		store.LanguageTraditional: {
			subject: "{person} 請求移除所有通行金鑰",
			body:    "{person} 可以變更受保護的 {project}，並請求移除其所有通行金鑰，將於 {at} 生效。之後，以該帳號登入的任何人都可以新增新的通行金鑰。",
			button:  "打開專案",
			ignore:  "請向對方確認是否為本人操作。如果不是，對方可以在主控台中取消，你也可以將其從專案中移除。",
		},
	},
	MailPasskeyAdded: {
		store.LanguageEnglish: {
			subject: "A passkey was added to your Deploybot account",
			body:    "A passkey was added to your Deploybot account.",
			button:  "See your passkeys",
			ignore:  "If this was you, there is nothing to do. If it was not, remove it on that page and sign out everywhere.",
		},
		store.LanguageSimplified: {
			subject: "你的 Deploybot 账号添加了通行密钥",
			body:    "你的 Deploybot 账号添加了一个通行密钥。",
			button:  "查看通行密钥",
			ignore:  "如果这是你本人的操作，无需处理。如果不是，请在该页面移除它，并在所有设备上退出登录。",
		},
		store.LanguageTraditional: {
			subject: "你的 Deploybot 帳號新增了通行金鑰",
			body:    "你的 Deploybot 帳號新增了一個通行金鑰。",
			button:  "檢視通行金鑰",
			ignore:  "如果這是你本人的操作，無需處理。如果不是，請在該頁面移除它，並在所有裝置上登出。",
		},
	},
	MailPasskeyRemoved: {
		store.LanguageEnglish: {
			subject: "A passkey was removed from your Deploybot account",
			body:    "A passkey was removed from your Deploybot account.",
			button:  "See your passkeys",
			ignore:  "If this was you, there is nothing to do. If it was not, sign out everywhere on that page.",
		},
		store.LanguageSimplified: {
			subject: "你的 Deploybot 账号移除了通行密钥",
			body:    "你的 Deploybot 账号移除了一个通行密钥。",
			button:  "查看通行密钥",
			ignore:  "如果这是你本人的操作，无需处理。如果不是，请在该页面选择在所有设备上退出登录。",
		},
		store.LanguageTraditional: {
			subject: "你的 Deploybot 帳號移除了通行金鑰",
			body:    "你的 Deploybot 帳號移除了一個通行金鑰。",
			button:  "檢視通行金鑰",
			ignore:  "如果這是你本人的操作，無需處理。如果不是，請在該頁面選擇在所有裝置上登出。",
		},
	},
	MailPasskeyRemoval: {
		store.LanguageEnglish: {
			subject: "All your Deploybot passkeys will be removed",
			body:    "Someone signed in to your Deploybot account asked to remove all your passkeys. This happens on {at}.",
			button:  "See your passkeys",
			ignore:  "If this was you, there is nothing to do. If it was not, cancel it on that page and sign out everywhere.",
		},
		store.LanguageSimplified: {
			subject: "你的所有 Deploybot 通行密钥将被移除",
			body:    "有人登录你的 Deploybot 账号并请求移除你的所有通行密钥，将于 {at} 生效。",
			button:  "查看通行密钥",
			ignore:  "如果这是你本人的操作，无需处理。如果不是，请在该页面取消，并在所有设备上退出登录。",
		},
		store.LanguageTraditional: {
			subject: "你的所有 Deploybot 通行金鑰將被移除",
			body:    "有人登入你的 Deploybot 帳號並請求移除你的所有通行金鑰，將於 {at} 生效。",
			button:  "檢視通行金鑰",
			ignore:  "如果這是你本人的操作，無需處理。如果不是，請在該頁面取消，並在所有裝置上登出。",
		},
	},
	MailSupportKeySaved: {
		store.LanguageEnglish: {
			subject: "The assistant's key was saved on your Deploybot server",
			body:    "A Claude API key for the assistant was saved in Server settings. The server uses it after its next restart. From then on, chats with the assistant go to the Claude account this key belongs to.",
			button:  "Open Server settings",
			ignore:  "If this was you, there is nothing to do. If it was not, clear the key on that page, remove passkeys you do not know and sign out everywhere.",
		},
		store.LanguageSimplified: {
			subject: "你的 Deploybot 服务器保存了助手的密钥",
			body:    "有人在服务器设置中为助手保存了一个 Claude API 密钥。服务器下次重启后开始使用。之后，与助手的对话会发送到这个密钥所属的 Claude 账号。",
			button:  "打开服务器设置",
			ignore:  "如果这是你本人的操作，无需处理。如果不是，请在该页面清除这个密钥，移除你不认识的通行密钥，并在所有设备上退出登录。",
		},
		store.LanguageTraditional: {
			subject: "你的 Deploybot 伺服器儲存了助理的金鑰",
			body:    "有人在伺服器設定中為助理儲存了一個 Claude API 金鑰。伺服器下次重新啟動後開始使用。之後，與助理的對話會傳送到這個金鑰所屬的 Claude 帳號。",
			button:  "打開伺服器設定",
			ignore:  "如果這是你本人的操作，無需處理。如果不是，請在該頁面清除這個金鑰，移除你不認識的通行金鑰，並在所有裝置上登出。",
		},
	},
	MailSupportKeyCleared: {
		store.LanguageEnglish: {
			subject: "The assistant's key was cleared on your Deploybot server",
			body:    "The Claude API key of the assistant was cleared in Server settings. The assistant goes off when the server restarts.",
			button:  "Open Server settings",
			ignore:  "If this was you, there is nothing to do. If it was not, remove passkeys you do not know and sign out everywhere.",
		},
		store.LanguageSimplified: {
			subject: "你的 Deploybot 服务器清除了助手的密钥",
			body:    "有人在服务器设置中清除了助手的 Claude API 密钥。服务器重启后，助手将关闭。",
			button:  "打开服务器设置",
			ignore:  "如果这是你本人的操作，无需处理。如果不是，请移除你不认识的通行密钥，并在所有设备上退出登录。",
		},
		store.LanguageTraditional: {
			subject: "你的 Deploybot 伺服器清除了助理的金鑰",
			body:    "有人在伺服器設定中清除了助理的 Claude API 金鑰。伺服器重新啟動後，助理將關閉。",
			button:  "打開伺服器設定",
			ignore:  "如果這是你本人的操作，無需處理。如果不是，請移除你不認識的通行金鑰，並在所有裝置上登出。",
		},
	},
	MailLimitsRaised: {
		store.LanguageEnglish: {
			subject: "Limits were raised on your Deploybot server",
			body:    "Someone signed in to your Deploybot account raised limits in Server settings, under {section}, and confirmed it with a passkey.",
			button:  "Open these limits",
			ignore:  "If this was you, there is nothing to do. If it was not, lower them on that page, remove passkeys you do not know and sign out everywhere.",
		},
		store.LanguageSimplified: {
			subject: "你的 Deploybot 服务器提高了上限",
			body:    "有人登录你的 Deploybot 账号，在服务器设置的“{section}”中提高了上限，并用通行密钥确认。",
			button:  "打开这些上限",
			ignore:  "如果这是你本人的操作，无需处理。如果不是，请在该页面调低上限，移除你不认识的通行密钥，并在所有设备上退出登录。",
		},
		store.LanguageTraditional: {
			subject: "你的 Deploybot 伺服器提高了上限",
			body:    "有人登入你的 Deploybot 帳號，在伺服器設定的「{section}」中提高了上限，並用通行金鑰確認。",
			button:  "打開這些上限",
			ignore:  "如果這是你本人的操作，無需處理。如果不是，請在該頁面調低上限，移除你不認識的通行金鑰，並在所有裝置上登出。",
		},
	},
	MailRecoveryKeyNew: {
		store.LanguageEnglish: {
			subject: "A new recovery key waits for you on your Deploybot server",
			body:    "A new recovery key was put in the settings file of your Deploybot server. It is not in use until you confirm it with a passkey. Its fingerprint is {fingerprint}. Compare it with the one you wrote down before you confirm. You get this email at each start of the server until you do.",
			button:  "Open Server settings",
			ignore:  "If this was not you, do not confirm it: someone else can change files on your server. If you confirmed this key before, someone put an older state back in the database. In both cases check who has access to the server.",
		},
		store.LanguageSimplified: {
			subject: "你的 Deploybot 服务器上有新的恢复密钥等待确认",
			body:    "你的 Deploybot 服务器的设置文件中放入了新的恢复密钥。在你用通行密钥确认之前，它不会被使用。它的指纹是 {fingerprint}。确认之前，请与你记下的指纹对比。在你确认之前，服务器每次启动都会发送这封邮件。",
			button:  "打开服务器设置",
			ignore:  "如果这不是你本人的操作，请不要确认：说明有其他人可以更改你服务器上的文件。如果你以前已经确认过这个密钥，说明有人把数据库恢复成了较早的状态。无论哪种情况，都请检查谁可以访问服务器。",
		},
		store.LanguageTraditional: {
			subject: "你的 Deploybot 伺服器上有新的復原金鑰等待確認",
			body:    "你的 Deploybot 伺服器的設定檔中放入了新的復原金鑰。在你用通行金鑰確認之前，它不會被使用。它的指紋是 {fingerprint}。確認之前，請與你記下的指紋比對。在你確認之前，伺服器每次啟動都會寄出這封郵件。",
			button:  "打開伺服器設定",
			ignore:  "如果這不是你本人的操作，請不要確認：表示有其他人可以變更你伺服器上的檔案。如果你以前已經確認過這個金鑰，表示有人把資料庫還原成了較早的狀態。無論哪種情況，都請檢查誰可以存取伺服器。",
		},
	},
	MailRecoveryKeyConfirmed: {
		store.LanguageEnglish: {
			subject: "A recovery key was confirmed on your Deploybot server",
			body:    "Someone signed in to your Deploybot account confirmed a recovery key with a passkey. Its fingerprint is {fingerprint}. Whoever has this key can open every secret saved on this server.",
			button:  "Open Server settings",
			ignore:  "If this was you, there is nothing to do. If it was not, someone else has your account and can change files on your server: remove passkeys you do not know, sign out everywhere and check who has access to the server.",
		},
		store.LanguageSimplified: {
			subject: "你的 Deploybot 服务器确认了恢复密钥",
			body:    "有人登录你的 Deploybot 账号，并用通行密钥确认了一个恢复密钥。它的指纹是 {fingerprint}。拥有这个密钥的人可以打开这台服务器上保存的所有机密。",
			button:  "打开服务器设置",
			ignore:  "如果这是你本人的操作，无需处理。如果不是，说明有其他人在使用你的账号，并且可以更改你服务器上的文件：请移除你不认识的通行密钥，在所有设备上退出登录，并检查谁可以访问服务器。",
		},
		store.LanguageTraditional: {
			subject: "你的 Deploybot 伺服器確認了復原金鑰",
			body:    "有人登入你的 Deploybot 帳號，並用通行金鑰確認了一個復原金鑰。它的指紋是 {fingerprint}。擁有這個金鑰的人可以打開這台伺服器上儲存的所有機密。",
			button:  "打開伺服器設定",
			ignore:  "如果這是你本人的操作，無需處理。如果不是，表示有其他人在使用你的帳號，並且可以變更你伺服器上的檔案：請移除你不認識的通行金鑰，在所有裝置上登出，並檢查誰可以存取伺服器。",
		},
	},
}

// Message is the email to one person, in language.
func (m ProtectionMail) Message(origin, language, to string) (mail.Message, error) {
	language = store.EmailLanguage(language)
	layout := "2006-01-02 15:04 UTC"
	if language == store.LanguageEnglish {
		layout = "2 Jan 2006 at 15:04 UTC"
	}
	path := m.Path
	switch m.Kind {
	case MailPasskeyAdded, MailPasskeyRemoved, MailPasskeyRemoval:
		path = "/account/passkeys"
	case MailSupportKeySaved, MailSupportKeyCleared:
		path = "/server-settings"
	case MailRecoveryKeyNew, MailRecoveryKeyConfirmed:
		path = "/server-settings#recovery-key"
	case MailLimitsRaised:
		path = "/server-settings/" + m.Section
	}
	// One pass, so a name that holds a placeholder stays a name.
	fill := strings.NewReplacer("{project}", oneLine(m.Project), "{person}", oneLine(m.Person), "{at}", m.At.UTC().Format(layout),
		"{section}", limitSections[m.Section].in(language), "{fingerprint}", m.Fingerprint)
	t := protectionTexts[m.Kind][language]
	t.subject, t.body = fill.Replace(t.subject), fill.Replace(t.body)
	for _, r := range m.Raised {
		t.rows = append(t.rows, r.row(language))
	}
	return t.message(origin, language, to, strings.TrimRight(origin, "/")+path)
}
