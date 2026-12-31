package account

import (
	"strconv"
	"strings"

	"github.com/more-than-code/bot-control-plane/api/internal/config"
	ownerlimits "github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/mail"
	"github.com/more-than-code/product-kit/server/settings"
)

// LimitRaise is a limit that a Save on Server settings raised: the values that
// counted before and after, as the settings write them.
type LimitRaise struct {
	Key      string
	Kind     settings.Kind
	From, To string
}

// words are a text by language: English, Simplified and Traditional Chinese.
type words [3]string

func (w words) in(language string) string {
	switch language {
	case store.LanguageSimplified:
		return w[1]
	case store.LanguageTraditional:
		return w[2]
	}
	return w[0]
}

// limitSections and limitNames are the console's words for the same things
// (srvsec_name_* and srvlimit_* in console/src/lib/i18n). A test holds that
// every limit an owner can raise has its name here.
var limitSections = map[string]words{
	config.SectionVisitorChats: {"Visitors' chats", "访客对话", "訪客對話"},
	config.SectionAssistant:    {"Assistant", "助手", "助理"},
	config.SectionEmail:        {"Email", "邮件", "電子郵件"},
	config.SectionReports:      {"Reports about Deploybot", "关于 Deploybot 的反馈", "關於 Deploybot 的意見回饋"},
	config.SectionServer:       {"Server and database", "服务器与数据库", "伺服器與資料庫"},
}

var limitNames = map[string]words{
	ownerlimits.VisitorDay:                {"Both chats together, a day", "两个对话合计，每天", "兩個對話合計，每天"},
	ownerlimits.AssistantDay:              {"Everyone together, a day", "所有人合计，每天", "所有人合計，每天"},
	ownerlimits.AssistantPersonDay:        {"One person, a day", "每人每天", "每人每天"},
	ownerlimits.AssistantPerson30Days:     {"One person, in 30 days", "每人每 30 天", "每人每 30 天"},
	ownerlimits.AssistantPersonMessages:   {"Messages of one person, a day", "每人每天的消息数", "每人每天的訊息數"},
	ownerlimits.AssistantPersonChanges:    {"Changes prepared for one person, a day", "每天为每人准备的更改数", "每天為每人準備的變更數"},
	ownerlimits.AssistantRunning:          {"Answers at the same time", "同时进行的回答数", "同時進行的回答數"},
	ownerlimits.MailHour:                  {"Account emails an hour", "每小时的账户邮件", "每小時的帳號電子郵件"},
	ownerlimits.MailDay:                   {"All emails a day", "每天的全部邮件", "每天的全部電子郵件"},
	ownerlimits.MailNoticesHour:           {"Notices an hour", "每小时的通知邮件", "每小時的通知郵件"},
	ownerlimits.MailNoticesPersonDay:      {"Notices to one person, a day", "每人每天的通知邮件", "每人每天的通知郵件"},
	ownerlimits.ReportsDay:                {"All reports, a day", "每天的全部反馈", "每天的全部意見回饋"},
	ownerlimits.ReportsPersonDay:          {"Reports of one person, a day", "每人每天的反馈", "每人每天的意見回饋"},
	ownerlimits.ReportsPersonDayAdditions: {"Additions of one person, a day", "每人每天的补充", "每人每天的補充"},
	ownerlimits.ReportAdditions:           {"Additions to one report", "每条反馈的补充", "每則意見回饋的補充"},
	ownerlimits.DatabaseManualRuns:        {"Backups by hand of one database, an hour", "每小时每个数据库的手动备份", "每小時每個資料庫的手動備份"},
	ownerlimits.DatabaseManualKeep:        {"Backups made by hand", "手动备份", "手動備份"},
	ownerlimits.DeployLinesKeep:           {"Log lines saved with a deploy", "部署时保存的日志行", "部署時保存的日誌行"},
	ownerlimits.SQLRuns:                   {"SQL runs on one database, an hour", "每小时每个数据库的 SQL 运行", "每小時每個資料庫的 SQL 執行"},
	ownerlimits.SQLRequests:               {"SQL requests for one person, an hour", "每小时每人的 SQL 请求", "每小時每人的 SQL 請求"},
	ownerlimits.CopyMinutes:               {"One copy of a volume", "一次数据卷复制", "一次磁碟區複製"},
	ownerlimits.CopyItems:                 {"Files in one copy of a volume", "一次数据卷复制的文件数", "一次磁碟區複製的檔案數"},
	ownerlimits.CopyReserve:               {"Free space a copy of a volume keeps, in percent", "数据卷复制保留的可用空间（百分比）", "磁碟區複製保留的可用空間（百分比）"},
	ownerlimits.AgentOrgs:                 {"Organizations an AI agent creates for one person, a day", "AI agent 每天为每人创建的组织", "AI agent 每天為每人建立的組織"},
	ownerlimits.AgentProjects:             {"Projects an AI agent creates for one person, an hour", "AI agent 每小时为每人创建的项目", "AI agent 每小時為每人建立的專案"},
	ownerlimits.Relays:                    {"Who may have an SSH relay", "谁可以使用 SSH 中继", "誰可以使用 SSH 中繼"},
}

// choiceWords are the console's words for a value that is picked from a list.
var choiceWords = map[string]words{
	ownerlimits.RelaysNobody:    {"Nobody", "任何人都不可以", "任何人都不可以"},
	ownerlimits.RelaysMe:        {"Only me", "仅限我", "僅限我"},
	ownerlimits.RelaysOrgOwners: {"Owners of every organization", "每个组织的所有者", "每個組織的擁有者"},
}

// lengthWords follow the number of a length of time, by its unit.
var lengthWords = map[string]words{
	"s": {" seconds", " 秒", " 秒"},
	"m": {" minutes", " 分钟", " 分鐘"},
	"h": {" hours", " 小时", " 小時"},
	"d": {" days", " 天", " 天"},
}

var noLimitWords = words{"No limit", "不限", "不限"}

// valueText is a limit's value as a person reads it: "US$2.50", "1,000",
// "30 days".
func (r LimitRaise) valueText(language, value string) string {
	if ownerlimits.Unlimited(r.Key, value) {
		return noLimitWords.in(language)
	}
	if r.Kind == settings.Duration {
		n, unit := ownerlimits.LengthParts(value)
		word := lengthWords[unit].in(language)
		if n == 1 {
			word = strings.TrimSuffix(word, "s")
		}
		return strconv.FormatInt(n, 10) + word
	}
	if r.Kind == settings.Choice {
		return choiceWords[value].in(language)
	}
	whole, part, _ := strings.Cut(value, ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if r.Kind != settings.USD {
		return whole
	}
	for len(part) < 2 {
		part += "0"
	}
	return "US$" + whole + "." + part
}

func (r LimitRaise) row(language string) mail.Row {
	name := strings.ToUpper(r.Key)
	if w, ok := limitNames[r.Key]; ok {
		name = w.in(language)
	}
	return mail.Row{Title: name, Text: r.valueText(language, r.From) + " → " + r.valueText(language, r.To)}
}
