package account

import (
	"strings"
	"time"

	"github.com/more-than-code/product-kit/server/mail"
)

// ProtectionMailKind is what an email about protected projects or passkeys
// says (api-v1 v1.103, docs/spec-protected-projects.md D10, D11 and D13).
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
}

// oneLine keeps a name typed by a person on one line of a mail.
func oneLine(v string) string { return strings.Join(strings.Fields(v), " ") }

// Message is the email to one person, in English and Simplified Chinese.
func (m ProtectionMail) Message(origin, to string) mail.Message {
	project, person := oneLine(m.Project), oneLine(m.Person)
	at, atZh := m.At.UTC().Format("2 Jan 2006 at 15:04 UTC"), m.At.UTC().Format("2006-01-02 15:04 UTC")
	path := m.Path
	t := mailText{enButton: "Open the project", zhButton: "打开项目"}
	const (
		look   = "If you did not expect this, open the project, check who can change it, and sign out everywhere if it was your account."
		lookZh = "如果这不在你的预期之内，请打开项目，检查谁可以更改它；如果是你的账号所为，请在所有设备上退出登录。"
	)
	t.enIgnore, t.zhIgnore = look, lookZh
	switch m.Kind {
	case MailProtectionOn:
		t.subject = project + " is now protected / " + project + " 已受保护"
		t.en = person + " turned on protection for the project " + project + ". Every change to it now needs a passkey."
		t.zh = person + " 为项目 " + project + " 开启了保护。现在，对它的每次更改都需要通行密钥。"
	case MailProtectionOff:
		t.subject = project + " is no longer protected / " + project + " 不再受保护"
		t.en = person + " turned off protection for the project " + project + ". Changes to it no longer need a passkey."
		t.zh = person + " 为项目 " + project + " 关闭了保护。对它的更改不再需要通行密钥。"
	case MailProtectionOffHost:
		t.subject = project + " is no longer protected / " + project + " 不再受保护"
		t.en = "Protection for the project " + project + " was turned off with a command on the server itself. Changes to it no longer need a passkey."
		t.zh = "有人在服务器上用命令关闭了项目 " + project + " 的保护。对它的更改不再需要通行密钥。"
		t.enIgnore = "If nobody you know did this, someone else can reach the server: check who has access to it, then turn protection on again."
		t.zhIgnore = "如果这不是你认识的人所为，说明有其他人可以访问服务器：请检查谁有访问权限，然后重新开启保护。"
	case MailUnlocked:
		t.subject = project + " is unlocked for an agent / " + project + " 已为代理解锁"
		t.en = person + " let an agent change the project " + project + " until " + at + "."
		t.zh = person + " 允许一个代理更改项目 " + project + "，截止 " + atZh + "。"
		t.enIgnore = "If you did not expect this, open the project and choose Lock now."
		t.zhIgnore = "如果这不在你的预期之内，请打开项目并选择“立即锁定”。"
	case MailMemberPasskeyAdded:
		t.subject = person + " added a first passkey / " + person + " 添加了第一个通行密钥"
		t.en = person + " can change " + project + ", which is protected, and has just added a first passkey. They can now confirm changes to it."
		t.zh = person + " 可以更改受保护的 " + project + "，并刚刚添加了第一个通行密钥，现在可以确认对它的更改。"
		t.enIgnore = "If you are not sure it was them, ask them, or remove them from the project."
		t.zhIgnore = "如果你不确定是否为本人操作，请向对方确认，或将其从项目中移除。"
	case MailMemberPasskeyRemoval:
		t.subject = person + " asked to remove all their passkeys / " + person + " 请求移除所有通行密钥"
		t.en = person + " can change " + project + ", which is protected, and asked to remove all their passkeys. This happens on " + at + ". After that, whoever is signed in as them can add a new one."
		t.zh = person + " 可以更改受保护的 " + project + "，并请求移除其所有通行密钥，将于 " + atZh + " 生效。之后，以该账号登录的任何人都可以添加新的通行密钥。"
		t.enIgnore = "Ask them if this was them. If it was not, they can cancel it in the console, or you can remove them from the project."
		t.zhIgnore = "请向对方确认是否为本人操作。如果不是，对方可以在控制台中取消，你也可以将其从项目中移除。"
	case MailPasskeyAdded, MailPasskeyRemoved, MailPasskeyRemoval:
		path = "/account/passkeys"
		t.enButton, t.zhButton = "See your passkeys", "查看通行密钥"
		t.enIgnore = "If this was you, there is nothing to do. If it was not, remove it on that page and sign out everywhere."
		t.zhIgnore = "如果这是你本人的操作，无需处理。如果不是，请在该页面移除它，并在所有设备上退出登录。"
		switch m.Kind {
		case MailPasskeyAdded:
			t.subject = "A passkey was added to your Deploybot account / 你的 Deploybot 账号添加了通行密钥"
			t.en = "A passkey was added to your Deploybot account."
			t.zh = "你的 Deploybot 账号添加了一个通行密钥。"
		case MailPasskeyRemoved:
			t.subject = "A passkey was removed from your Deploybot account / 你的 Deploybot 账号移除了通行密钥"
			t.en = "A passkey was removed from your Deploybot account."
			t.zh = "你的 Deploybot 账号移除了一个通行密钥。"
			t.enIgnore = "If this was you, there is nothing to do. If it was not, sign out everywhere on that page."
			t.zhIgnore = "如果这是你本人的操作，无需处理。如果不是，请在该页面选择在所有设备上退出登录。"
		case MailPasskeyRemoval:
			t.subject = "All your Deploybot passkeys will be removed / 你的所有 Deploybot 通行密钥将被移除"
			t.en = "Someone signed in to your Deploybot account asked to remove all your passkeys. This happens on " + at + "."
			t.zh = "有人登录你的 Deploybot 账号并请求移除你的所有通行密钥，将于 " + atZh + " 生效。"
			t.enIgnore = "If this was you, there is nothing to do. If it was not, cancel it on that page and sign out everywhere."
			t.zhIgnore = "如果这是你本人的操作，无需处理。如果不是，请在该页面取消，并在所有设备上退出登录。"
		}
	}
	return t.message(to, strings.TrimRight(origin, "/")+path)
}
