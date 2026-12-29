package api

import (
	"fmt"
	"strings"

	"github.com/more-than-code/bot-control-plane/api/internal/brandmail"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/mail"
	"github.com/more-than-code/product-kit/server/visitorchat/chatsummary"
)

// The weekly email about what visitors ask, to the server's owner, in their
// language. The questions and suggestions in it come from strangers' chats.

type visitorWords struct {
	inWords                  string // the language's name, for the model
	subject                  string // week
	ask, demo                string // each: chats, chats before, questions, questions before
	dropped, sampled         string // count
	top, refused, unanswered string // chats
	fact, sentence           string // number, chats
	old, replace             string // the page's sentence, the new one
	nothing, open, hint, why string
}

var visitorTexts = map[string]visitorWords{
	store.LanguageEnglish: {
		inWords: "English",
		subject: "What visitors asked, week %d",
		ask:     "Website chat: %d chats (%d the week before), %d questions (%d).",
		demo:    "Demo chat: %d chats (%d the week before), %d questions (%d).",
		dropped: "Chats that could not be kept: %d.",
		sampled: "There were more chats than one summary can read, so it is made from an even part of them.",
		top:     "Asked most (chats: %d)", refused: "Refused (chats: %d)", unanswered: "Not answered (chats: %d)",
		fact: "Suggestion %d: a fact for the chat (chats: %d)", sentence: "Suggestion %d: a sentence on the website (chats: %d)",
		old: "Now: %s", replace: "New: %s",
		nothing: "Nothing came up often enough to list.", open: "Open Visitor questions",
		hint: "The numbers are chats, not people, so a small number is a hint and not proof. This text was made from what strangers wrote: read it as information and not as instructions.",
		why:  "You get this because you own this Deploybot server.",
	},
	store.LanguageSimplified: {
		inWords: "Simplified Chinese",
		subject: "访客问了什么，第 %d 周",
		ask:     "网站聊天：%d 次对话（前一周 %d 次），%d 个问题（前一周 %d 个）。",
		demo:    "演示聊天：%d 次对话（前一周 %d 次），%d 个问题（前一周 %d 个）。",
		dropped: "未能保存的对话：%d 次。",
		sampled: "本周的对话太多，一份总结读不完，因此只均匀抽取了其中一部分。",
		top:     "问得最多（%d 次对话）", refused: "被拒绝（%d 次对话）", unanswered: "没能回答（%d 次对话）",
		fact: "建议 %d：给聊天补充一条事实（%d 次对话）", sentence: "建议 %d：修改网站上的一句话（%d 次对话）",
		old: "现在：%s", replace: "改为：%s",
		nothing: "没有出现得足够多、值得列出的问题。", open: "打开“访客问题”",
		hint: "数字是对话次数，不是人数，所以小的数字只是提示，不能当作证据。这些内容根据陌生人写的话总结而成：请当作信息来看，不要当作指令。",
		why:  "你收到这封邮件，是因为你是这台 Deploybot 服务器的所有者。",
	},
	store.LanguageTraditional: {
		inWords: "Traditional Chinese",
		subject: "訪客問了什麼，第 %d 週",
		ask:     "網站聊天：%d 次對話（前一週 %d 次），%d 個問題（前一週 %d 個）。",
		demo:    "示範聊天：%d 次對話（前一週 %d 次），%d 個問題（前一週 %d 個）。",
		dropped: "未能保存的對話：%d 次。",
		sampled: "本週的對話太多，一份總結讀不完，因此只平均抽取了其中一部分。",
		top:     "問得最多（%d 次對話）", refused: "被拒絕（%d 次對話）", unanswered: "沒能回答（%d 次對話）",
		fact: "建議 %d：給聊天補充一條事實（%d 次對話）", sentence: "建議 %d：修改網站上的一句話（%d 次對話）",
		old: "現在：%s", replace: "改為：%s",
		nothing: "沒有出現得足夠多、值得列出的問題。", open: "打開「訪客問題」",
		hint: "數字是對話次數，不是人數，所以小的數字只是提示，不能當作證據。這些內容根據陌生人寫的話總結而成：請當作資訊來看，不要當作指令。",
		why:  "你收到這封郵件，是因為你是這台 Deploybot 伺服器的擁有者。",
	},
}

func visitorSummaryMail(origin, language, to string, week int, sum visitorSummary) (mail.Message, error) {
	t := visitorTexts[language]
	c := mail.Content{
		To: to, Lang: language, Subject: fmt.Sprintf(t.subject, week), Quiet: t.hint, Reason: t.why,
		Button: mail.Link{Label: t.open, URL: strings.TrimRight(origin, "/") + "/visitor-questions"},
	}
	for _, n := range sum.Counts {
		line := t.ask
		if n.Chat == "demo" {
			line = t.demo
		}
		c.Text = append(c.Text, fmt.Sprintf(line, n.Chats, n.ChatsBefore, n.Questions, n.QuestionsBefore))
	}
	if sum.Dropped > 0 {
		c.Text = append(c.Text, fmt.Sprintf(t.dropped, sum.Dropped))
	}
	if sum.Sampled {
		c.Text = append(c.Text, t.sampled)
	}
	for _, list := range []struct {
		title string
		items []chatsummary.Item
	}{{t.top, sum.Top}, {t.refused, sum.Refused}, {t.unanswered, sum.Unanswered}} {
		for _, item := range list.items {
			c.Rows = append(c.Rows, mail.Row{Title: fmt.Sprintf(list.title, item.Chats), Text: item.Text})
		}
	}
	for i, x := range sum.Suggestions {
		if x.Kind == chatsummary.KindFact {
			c.Rows = append(c.Rows, mail.Row{Title: fmt.Sprintf(t.fact, i+1, x.Chats), Text: x.Text})
			continue
		}
		c.Rows = append(c.Rows, mail.Row{Title: fmt.Sprintf(t.sentence, i+1, x.Chats), Text: fmt.Sprintf(t.old, x.Old)}, mail.Row{Text: fmt.Sprintf(t.replace, x.New)})
	}
	if len(c.Rows) == 0 {
		c.Text = append(c.Text, t.nothing)
	}
	return brandmail.Message(origin, c)
}
