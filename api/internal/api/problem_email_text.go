package api

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/product-kit/server/mail"
)

// The text of an email about host problems (api-v1 v1.95), in English and
// Simplified Chinese like the account mails. An org admin can add any user,
// so nothing a host or an org words freely goes in: only host names
// (store.ValidHostName: a-z, 0-9 and -), numbers, and plain disk paths.

// maxProblemLines is the most problems one email lists; it counts the rest.
const maxProblemLines = 50

// mailPathRe is a disk path an email may show. No dot: a mail app turns
// words with dots into links.
var mailPathRe = regexp.MustCompile(`^[A-Za-z0-9/_-]{1,64}$`)

// problemLine is one problem in an email: a short title for the subject and
// a sentence for the body, in both languages.
type problemLine struct {
	host             string
	path             string // the console page, never with the disk path in it
	enTitle, zhTitle string
	en, zh           string
}

// zhSpan is spanText in Chinese.
func zhSpan(d time.Duration) string {
	return strings.NewReplacer("min", "分钟", "h", "小时", "d", "天").Replace(spanText(d))
}

func offlineLine(id uuid.UUID, host string, quiet time.Duration) problemLine {
	return problemLine{
		host: host, path: "/hosts/" + id.String(),
		enTitle: host + " is offline", zhTitle: host + " 已离线",
		en: fmt.Sprintf("%s has not reported for %s.", host, spanText(quiet)),
		zh: fmt.Sprintf("%s 已有 %s没有上报数据。", host, zhSpan(quiet)),
	}
}

func memoryLine(id uuid.UUID, host string, available float64, known bool) problemLine {
	l := problemLine{
		host: host, path: hostResourceHref(id, ""),
		enTitle: host + " is low on memory", zhTitle: host + " 内存不足",
	}
	l.en, l.zh = l.enTitle+".", l.zhTitle+"。"
	if known {
		l.en = fmt.Sprintf("%s: %.0f %% available.", l.enTitle, available)
		l.zh = fmt.Sprintf("%s：可用 %.0f %%。", l.zhTitle, available)
	}
	return l
}

func diskLine(id uuid.UUID, host, path string, used float64, known bool) problemLine {
	en, zh := "a disk", "有磁盘"
	if mailPathRe.MatchString(path) {
		en, zh = "disk "+path, "磁盘 "+path+" "
	}
	l := problemLine{
		host: host, path: hostResourceHref(id, ""),
		enTitle: host + ": " + en + " is nearly full", zhTitle: host + "：" + zh + "快满了",
	}
	l.en, l.zh = l.enTitle+".", l.zhTitle+"。"
	if known {
		l.en = fmt.Sprintf("%s: %s is %.0f %% full.", host, en, used)
		l.zh = fmt.Sprintf("%s：%s已使用 %.0f %%。", host, zh, used)
	}
	return l
}

// problemMessage is the email about lines (at least one), without its To.
func problemMessage(origin string, lines []problemLine) mail.Message {
	origin = strings.TrimRight(origin, "/")
	subject := lines[0].enTitle + " / " + lines[0].zhTitle
	if len(lines) > 1 {
		subject = fmt.Sprintf("%d host problems / %d 个主机问题", len(lines), len(lines))
	}
	more := len(lines) - maxProblemLines
	if more > 0 {
		lines = lines[:maxProblemLines]
	}
	off := origin + "/account/emails"

	type language struct {
		lang, colon, open, more, why, turnOff string
		line                                  func(problemLine) string
	}
	var text []string
	var body strings.Builder
	link := func(href, label string) string {
		return `<a href="` + html.EscapeString(href) + `">` + html.EscapeString(label) + `</a>`
	}
	for i, l := range []language{
		{"en", ": ", "Open %s", "And %d more.", "You get this because you are an owner or admin of the organization that runs these hosts.", "Turn these emails off",
			func(p problemLine) string { return p.en }},
		{"zh-Hans", "：", "打开 %s", "另有 %d 个。", "你收到这封邮件，是因为你是这些主机所属组织的所有者或管理员。", "关闭这类邮件",
			func(p problemLine) string { return p.zh }},
	} {
		if i > 0 {
			text = append(text, "---")
			body.WriteString("<hr>")
		}
		body.WriteString(`<div lang="` + l.lang + `">`)
		for _, p := range lines {
			text = append(text, l.line(p)+"\n"+fmt.Sprintf(l.open, p.host)+l.colon+origin+p.path)
			body.WriteString("<p>" + html.EscapeString(l.line(p)) + "<br>" + link(origin+p.path, fmt.Sprintf(l.open, p.host)) + "</p>")
		}
		if more > 0 {
			text = append(text, fmt.Sprintf(l.more, more))
			body.WriteString("<p>" + fmt.Sprintf(l.more, more) + "</p>")
		}
		text = append(text, l.why, l.turnOff+l.colon+off)
		body.WriteString("<p>" + l.why + " " + link(off, l.turnOff) + "</p></div>")
	}
	return mail.Message{
		Subject: subject,
		Text:    strings.Join(text, "\n\n") + "\n",
		HTML:    "<!doctype html><html><body>" + body.String() + "</body></html>",
	}
}
