package account

import (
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
}

var noLimitWords = words{"No limit", "不限", "不限"}

// valueText is a limit's value as a person reads it: "US$2.50", "1,000".
func (r LimitRaise) valueText(language, value string) string {
	if ownerlimits.Unlimited(r.Key, value) {
		return noLimitWords.in(language)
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
