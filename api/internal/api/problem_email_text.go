package api

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/mail"
)

// The text of an email about host problems (api-v1 v1.95), in the person's
// language (v1.106). An org admin can add any user, so nothing a host or an
// org words freely goes in: only host names (store.ValidHostName: a-z, 0-9
// and -), numbers, and plain disk paths.

// maxProblemLines is the most problems one email lists; it counts the rest.
const maxProblemLines = 50

// mailPathRe is a disk path an email may show. No dot: a mail app turns
// words with dots into links.
var mailPathRe = regexp.MustCompile(`^[A-Za-z0-9/_-]{1,64}$`)

// problemWords is the text in one language. The formats take, in order, the
// host's name (or the count) and what the name of the field says.
type problemWords struct {
	units                             *strings.Replacer // of spanText
	colon, stop                       string
	offline, offlineFor               string // title; host, time
	lowMemory, memoryLeft             string // title; title, percent
	aDisk, disk, diskFull, diskUsed   string // an odd path; path; title: host, disk; host, disk, percent
	subject, open, more, why, turnOff string
}

var problemTexts = map[string]problemWords{
	store.LanguageEnglish: {
		units: strings.NewReplacer(), colon: ": ", stop: ".",
		offline: "%s is offline", offlineFor: "%s has not reported for %s.",
		lowMemory: "%s is low on memory", memoryLeft: "%s: %.0f %% available.",
		aDisk: "a disk", disk: "disk %s", diskFull: "%s: %s is nearly full", diskUsed: "%s: %s is %.0f %% full.",
		subject: "%d host problems", open: "Open %s", more: "And %d more.",
		why:     "You get this because you are an owner or admin of the organization that runs these hosts.",
		turnOff: "Turn these emails off",
	},
	store.LanguageSimplified: {
		units: strings.NewReplacer("min", "分钟", "h", "小时", "d", "天"), colon: "：", stop: "。",
		offline: "%s 已离线", offlineFor: "%s 已有 %s没有上报数据。",
		lowMemory: "%s 内存不足", memoryLeft: "%s：可用 %.0f %%。",
		aDisk: "有磁盘", disk: "磁盘 %s ", diskFull: "%s：%s快满了", diskUsed: "%s：%s已使用 %.0f %%。",
		subject: "%d 个主机问题", open: "打开 %s", more: "另有 %d 个。",
		why:     "你收到这封邮件，是因为你是这些主机所属组织的所有者或管理员。",
		turnOff: "关闭这类邮件",
	},
	store.LanguageTraditional: {
		units: strings.NewReplacer("min", "分鐘", "h", "小時", "d", "天"), colon: "：", stop: "。",
		offline: "%s 已離線", offlineFor: "%s 已有 %s沒有回報資料。",
		lowMemory: "%s 記憶體不足", memoryLeft: "%s：可用 %.0f %%。",
		aDisk: "有磁碟", disk: "磁碟 %s ", diskFull: "%s：%s快滿了", diskUsed: "%s：%s已使用 %.0f %%。",
		subject: "%d 個主機問題", open: "打開 %s", more: "另有 %d 個。",
		why:     "你收到這封郵件，是因為你是這些主機所屬組織的擁有者或管理員。",
		turnOff: "關閉這類郵件",
	},
}

// problemLine is one problem in an email: a short title for the subject and
// a sentence for the body.
type problemLine struct {
	host        string
	path        string // the console page, never with the disk path in it
	title, text string
}

func (t problemWords) offlineLine(id uuid.UUID, host string, quiet time.Duration) problemLine {
	return problemLine{
		host: host, path: "/hosts/" + id.String(),
		title: fmt.Sprintf(t.offline, host),
		text:  fmt.Sprintf(t.offlineFor, host, t.units.Replace(spanText(quiet))),
	}
}

func (t problemWords) memoryLine(id uuid.UUID, host string, available float64, known bool) problemLine {
	l := problemLine{host: host, path: hostResourceHref(id, ""), title: fmt.Sprintf(t.lowMemory, host)}
	l.text = l.title + t.stop
	if known {
		l.text = fmt.Sprintf(t.memoryLeft, l.title, available)
	}
	return l
}

func (t problemWords) diskLine(id uuid.UUID, host, path string, used float64, known bool) problemLine {
	disk := t.aDisk
	if mailPathRe.MatchString(path) {
		disk = fmt.Sprintf(t.disk, path)
	}
	l := problemLine{host: host, path: hostResourceHref(id, ""), title: fmt.Sprintf(t.diskFull, host, disk)}
	l.text = l.title + t.stop
	if known {
		l.text = fmt.Sprintf(t.diskUsed, host, disk, used)
	}
	return l
}

// problemMessage is the email in language about lines (at least one, made
// with the same language's words), without its To.
func problemMessage(origin, language string, lines []problemLine) mail.Message {
	language = store.EmailLanguage(language)
	t := problemTexts[language]
	origin = strings.TrimRight(origin, "/")
	subject := lines[0].title
	if len(lines) > 1 {
		subject = fmt.Sprintf(t.subject, len(lines))
	}
	more := len(lines) - maxProblemLines
	if more > 0 {
		lines = lines[:maxProblemLines]
	}
	off := origin + "/account/emails"

	var text []string
	var body strings.Builder
	link := func(href, label string) string {
		return `<a href="` + html.EscapeString(href) + `">` + html.EscapeString(label) + `</a>`
	}
	for _, p := range lines {
		open := fmt.Sprintf(t.open, p.host)
		text = append(text, p.text+"\n"+open+t.colon+origin+p.path)
		body.WriteString("<p>" + html.EscapeString(p.text) + "<br>" + link(origin+p.path, open) + "</p>")
	}
	if more > 0 {
		text = append(text, fmt.Sprintf(t.more, more))
		body.WriteString("<p>" + fmt.Sprintf(t.more, more) + "</p>")
	}
	text = append(text, t.why, t.turnOff+t.colon+off)
	body.WriteString("<p>" + t.why + " " + link(off, t.turnOff) + "</p>")
	return mail.Message{
		Subject: subject,
		Text:    strings.Join(text, "\n\n") + "\n",
		HTML:    `<!doctype html><html lang="` + language + `"><body>` + body.String() + "</body></html>",
	}
}
