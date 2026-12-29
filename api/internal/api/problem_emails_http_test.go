package api

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kit "github.com/more-than-code/product-kit/server/account"
	"github.com/more-than-code/product-kit/server/mail"
	"github.com/more-than-code/product-kit/server/mail/mailtest"
)

// Emails about host problems (api-v1 v1.95, docs/spec-host-problem-emails.md).

const mailOrigin = "https://console.example.com"

type mailScene struct {
	*resScene
	box *mailtest.Recorder
	log *bytes.Buffer
}

// newMailScene is one owner with the always-on host pi1 and a server that mails.
func newMailScene(t *testing.T) *mailScene {
	t.Helper()
	s := &mailScene{resScene: newResScene(t), box: &mailtest.Recorder{}, log: &bytes.Buffer{}}
	s.w.srv.Mail, s.w.srv.ConsoleOrigin = s.box, mailOrigin
	s.w.srv.Log = slog.New(slog.NewTextHandler(s.log, nil))
	touchAt(t, s.w, s.host, s.at, "")
	return s
}

// after moves the clock and sweeps without the host reporting.
func (s *mailScene) after(d time.Duration) {
	s.at = s.at.Add(d)
	s.set(s.at)
	sweepNow(context.Background(), s.w.srv)
}

func (s *mailScene) want(t *testing.T, n int, what string) {
	t.Helper()
	if got := len(s.box.Sent()); got != n {
		t.Fatalf("%s: %d emails, want %d (log %s)", what, got, n, s.log)
	}
}

func TestProblemEmailOffline(t *testing.T) {
	s := newMailScene(t)
	s.after(time.Hour) // opens the problem
	s.want(t, 0, "a problem just opened")
	s.after(time.Minute)
	s.want(t, 0, "one minute old")
	s.after(time.Minute)
	s.want(t, 1, "two minutes old")
	m, _ := s.box.Last()
	page := mailOrigin + "/hosts/" + s.host.ID.String()
	if m.To != "owner@ex.com" || m.Subject != "pi1 is offline" ||
		!strings.Contains(m.Text, "pi1 has not reported for 1 h.\nOpen pi1:\n"+page) || strings.Contains(m.Text, "主机") ||
		!strings.Contains(m.Text, mailOrigin+"/account/emails") || !strings.Contains(m.HTML, `href="`+page+`"`) || !strings.Contains(m.HTML, ">Open pi1</a>") {
		t.Fatalf("email %+v", m)
	}
	// Quiet while it stays open, also after a restart that lost the memory.
	s.after(time.Minute)
	s.w.srv.problemEmailRun.limits = lazyLimiter{}
	s.after(24 * time.Hour)
	s.want(t, 1, "still open")
	if log := s.log.String(); strings.Contains(log, "ex.com") || strings.Contains(log, "pi1") {
		t.Fatalf("the log names someone: %s", log)
	}
}

func TestProblemEmailComesBack(t *testing.T) {
	s := newMailScene(t)
	s.after(time.Hour)
	s.after(2 * time.Minute)
	s.want(t, 1, "first")
	// Back, then gone again an hour later: quiet until 6 h after the email.
	s.sweepAt(t, s.at.Add(time.Minute))
	s.want(t, 1, "no all-clear")
	s.after(time.Hour)
	s.after(time.Hour)
	s.want(t, 1, "again within 6 h")
	s.after(4 * time.Hour)
	s.want(t, 2, "still open after 6 h")
}

func TestProblemEmailResources(t *testing.T) {
	s := newMailScene(t)
	from, to := s.at, s.at.Add(30*time.Minute)
	later := to.Add(3 * time.Minute)
	for _, mk := range []func(time.Time) []store.Sample{memSample(4, 100), diskSample("/", 97), diskSample("/mnt/evil.example.com", 98), cpuSample(100)} {
		s.feed(t, s.host, from, later, mk)
	}
	s.sweepAt(t, to)
	s.sweepAt(t, later)
	if p, ok := s.problem(t, s.subject("cpu")); !ok || p.ResolvedAt != nil {
		t.Fatal("no open CPU problem to leave out")
	}
	s.want(t, 1, "one email for all")
	m, _ := s.box.Last()
	if m.Subject != "3 host problems" || !strings.Contains(m.Text, "pi1 is low on memory: 4 % available.") ||
		!strings.Contains(m.Text, "pi1: disk / is 97 % full.") || !strings.Contains(m.Text, "pi1: a disk is 98 % full.") ||
		strings.Contains(m.Text+m.HTML, "evil") || !strings.Contains(m.Text, "/hosts/"+s.host.ID.String()+"?range=1h\n") {
		t.Fatalf("email %+v", m)
	}
}

func TestProblemEmailWho(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		change func(t *testing.T, s *mailScene)
		want   int
	}{
		"switch off": {func(t *testing.T, s *mailScene) {
			if err := s.w.mem.SetProblemEmails(ctx, s.owner.ID, false); err != nil {
				t.Fatal(err)
			}
		}, 0},
		"alerts off for the host": {func(t *testing.T, s *mailScene) {
			if err := s.w.mem.PutHostAlertSettings(ctx, s.host.ID, store.HostAlertSettings{}, s.owner.ID, s.at); err != nil {
				t.Fatal(err)
			}
		}, 0},
		"no mail settings":   {func(_ *testing.T, s *mailScene) { s.w.srv.Mail = nil }, 0},
		"no console address": {func(_ *testing.T, s *mailScene) { s.w.srv.ConsoleOrigin = "" }, 0},
		"an admin too, not a member": {func(t *testing.T, s *mailScene) {
			for email, role := range map[string]string{"admin@ex.com": "admin", "member@ex.com": "member"} {
				if _, err := seedOrgMember(ctx, s.w.mem, s.w.mem.PersonalOrg(s.owner.ID), s.w.user(email, role).ID, role, s.owner.ID, s.at); err != nil {
					t.Fatal(err)
				}
			}
		}, 2},
		// The Google account moved to another address: the old one is not theirs.
		"address changed at Google": {func(t *testing.T, s *mailScene) {
			if _, err := s.w.mem.RecordSignIn(ctx, s.owner.ID, kit.Identity{Provider: "google", Subject: "owner@ex.com", Email: "new@ex.com", EmailVerified: true, Name: "Owner"}, s.at); err != nil {
				t.Fatal(err)
			}
		}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := newMailScene(t)
			c.change(t, s)
			s.after(time.Hour)
			s.after(2 * time.Minute)
			s.want(t, c.want, name)
			for _, m := range s.box.Sent() {
				if m.To == "member@ex.com" {
					t.Fatal("a plain member was mailed")
				}
			}
		})
	}
}

func TestProblemEmailRetry(t *testing.T) {
	s := newMailScene(t)
	s.box.Err = &mail.StatusError{Status: 500}
	s.after(time.Hour)
	s.after(2 * time.Minute)
	tries := func() int {
		rows, err := s.w.mem.ListProblemEmails(context.Background(), []uuid.UUID{s.owner.ID})
		if err != nil || len(rows) != 1 || rows[0].SentAt != nil {
			t.Fatalf("rows %+v %v", rows, err)
		}
		return rows[0].Tries
	}
	if tries() != 1 || !strings.Contains(s.log.String(), "status=500") {
		t.Fatalf("first try: %d, log %s", tries(), s.log)
	}
	s.after(9 * time.Minute)
	if tries() != 1 {
		t.Fatal("tried again within 10 minutes")
	}
	s.after(time.Minute)
	s.after(10 * time.Minute)
	s.after(10 * time.Minute)
	if tries() != 3 {
		t.Fatalf("%d tries, want 3", tries())
	}
	s.box.Err = nil
	s.after(time.Hour)
	s.want(t, 0, "given up")
}

// TestDueProblems covers the rules between two tries to one person.
func TestDueProblems(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	user, id := uuid.New(), uuid.New()
	open := []hostProblem{{id: id, kind: "host_offline", subject: "host:a"}}
	row := func(problem uuid.UUID, tries int, tried time.Duration, sent *time.Time) []store.ProblemEmail {
		return []store.ProblemEmail{{UserID: user, Kind: "host_offline", Subject: "host:a", ProblemID: problem, Tries: tries, TriedAt: *ago(tried), SentAt: sent}}
	}
	for name, c := range map[string]struct {
		past []store.ProblemEmail
		want int // tries recorded, 0 = not due
	}{
		"never mailed":               {nil, 1},
		"mailed":                     {row(id, 1, 24*time.Hour, ago(24*time.Hour)), 0},
		"failed once":                {row(id, 1, 11*time.Minute, nil), 2},
		"failed three times":         {row(id, 3, 24*time.Hour, nil), 0},
		"back within 6 h":            {row(uuid.New(), 1, 5*time.Hour, ago(5*time.Hour)), 0},
		"back after 6 h":             {row(uuid.New(), 1, 6*time.Hour, ago(6*time.Hour)), 1},
		"back, the last one failed":  {row(uuid.New(), 3, time.Hour, nil), 1},
		"another one minutes before": {[]store.ProblemEmail{{UserID: user, Kind: "host_offline", Subject: "host:b", ProblemID: uuid.New(), Tries: 1, TriedAt: *ago(9 * time.Minute)}}, 0},
	} {
		due, records := dueProblems(user, open, c.past, now, (&Server{}).noticeLimits())
		got := 0
		if len(due) == 1 && len(records) == 1 && records[0].ProblemID == id && records[0].TriedAt.Equal(now) {
			got = records[0].Tries
		}
		if got != c.want || len(due) != len(records) {
			t.Errorf("%s: tries %d, want %d", name, got, c.want)
		}
	}
}

// The gap and the quiet time are settings.
func TestDueProblemsFollowsTheSettings(t *testing.T) {
	now, user := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC), uuid.New()
	open := []hostProblem{{id: uuid.New(), kind: "host_offline", subject: "host:a"}}
	sent := now.Add(-2 * time.Hour)
	past := []store.ProblemEmail{{UserID: user, Kind: "host_offline", Subject: "host:a", ProblemID: uuid.New(), Tries: 1, TriedAt: sent, SentAt: &sent}}
	for name, c := range map[string]struct {
		gap, quiet time.Duration
		due        int
	}{"both over": {time.Hour, time.Hour, 1}, "within the gap": {3 * time.Hour, time.Hour, 0}, "within the quiet time": {time.Hour, 3 * time.Hour, 0}} {
		if due, _ := dueProblems(user, open, past, now, NoticeLimits{ProblemGap: c.gap, ProblemQuiet: c.quiet}); len(due) != c.due {
			t.Errorf("%s: %d due, want %d", name, len(due), c.due)
		}
	}
}

func TestProblemEmailLimits(t *testing.T) {
	s := newMailScene(t)
	ctx, srv := context.Background(), s.w.srv
	setLimits(t, srv, map[string]string{limits.MailDay: "10000", limits.MailNoticesHour: "12", limits.MailNoticesPersonDay: "5"})
	one := uuid.New()
	for i := range srv.noticeLimits().PersonDay {
		if !srv.takeProblemEmail(ctx, one) {
			t.Fatalf("email %d refused", i+1)
		}
	}
	if srv.takeProblemEmail(ctx, one) {
		t.Fatal("over the person's day")
	}
	for range srv.noticeLimits().Hour - srv.noticeLimits().PersonDay {
		if !srv.takeProblemEmail(ctx, uuid.New()) {
			t.Fatal("refused below the server's hour")
		}
	}
	for range 3 {
		if srv.takeProblemEmail(ctx, uuid.New()) {
			t.Fatal("over the server's hour")
		}
	}
	if n := strings.Count(s.log.String(), "host problem emails stopped for this hour"); n != 1 {
		t.Fatalf("%d log lines, want 1", n)
	}
	s.set(s.at.Add(2 * time.Hour))
	if !srv.takeProblemEmail(ctx, uuid.New()) || srv.takeProblemEmail(ctx, one) {
		t.Fatal("two hours later the server may send again, that person not")
	}
}

// Past the day's share a problem waits, and is mailed the next day if it is
// still open (docs/spec-signup-taken-address.md, acceptance 14).
func TestProblemEmailDayShare(t *testing.T) {
	s := newMailScene(t)
	ctx, srv := context.Background(), s.w.srv
	s.after(time.Hour)
	for i := range 30 {
		if !srv.takeProblemEmail(ctx, uuid.New()) {
			t.Fatalf("email %d of the day refused", i+1)
		}
	}
	for range 3 {
		s.after(2 * time.Minute)
	}
	s.want(t, 0, "over the day's share")
	if n := strings.Count(s.log.String(), "host problem emails stopped for today"); n != 1 {
		t.Fatalf("%d log lines, want 1", n)
	}
	s.after(24 * time.Hour)
	s.want(t, 1, "the next day")
}

func TestProblemMessageLong(t *testing.T) {
	words := problemTexts["en"]
	var lines []problemLine
	for range maxProblemLines + 5 {
		lines = append(lines, words.offlineLine(uuid.New(), "pi1", time.Hour))
	}
	m, err := problemMessage(mailOrigin+"/", "", "a@example.com", lines)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.HTML) > 100_000 { // Gmail cuts a longer email off
		t.Fatalf("%d bytes of HTML", len(m.HTML))
	}
	if m.Subject != "55 host problems" || strings.Count(m.Text, "pi1 has not reported") != maxProblemLines ||
		!strings.Contains(m.Text, "And 5 more.") || strings.Contains(m.Text, "com//") {
		t.Fatalf("email %s\n%s", m.Subject, m.Text)
	}
}

// Two admins of one org each get the email in their own language only.
func TestProblemEmailLanguage(t *testing.T) {
	ctx := context.Background()
	s := newMailScene(t)
	for email, language := range map[string]string{"cn@ex.com": "zh-CN", "tw@ex.com": "zh-TW"} {
		u := s.w.user(email, "admin")
		if _, err := seedOrgMember(ctx, s.w.mem, s.w.mem.PersonalOrg(s.owner.ID), u.ID, "admin", s.owner.ID, s.at); err != nil {
			t.Fatal(err)
		}
		if err := s.w.mem.SetUserLanguage(ctx, u.ID, language); err != nil {
			t.Fatal(err)
		}
	}
	s.after(time.Hour)
	s.after(2 * time.Minute)
	s.want(t, 3, "one each")
	want := map[string][3]string{
		"owner@ex.com": {"pi1 is offline", "pi1 has not reported for 1 h.\nOpen pi1:\n", "en"},
		"cn@ex.com":    {"pi1 已离线", "pi1 已有 1 小时没有上报数据。\n打开 pi1：\n", "zh-CN"},
		"tw@ex.com":    {"pi1 已離線", "pi1 已有 1 小時沒有回報資料。\n打開 pi1：\n", "zh-TW"},
	}
	for _, m := range s.box.Sent() {
		w := want[m.To]
		if m.Subject != w[0] || !strings.HasPrefix(m.Text, w[1]+mailOrigin) || !strings.Contains(m.HTML, `<html lang="`+w[2]+`">`) ||
			strings.Count(m.Text, "/hosts/") != 1 || strings.Count(m.HTML, "/account/emails") != 1 {
			t.Errorf("%s: %q\n%s\n%s", m.To, m.Subject, m.Text, m.HTML)
		}
	}
}

// Every text in every language, with its values in place.
func TestProblemTexts(t *testing.T) {
	id := uuid.New()
	for language, want := range map[string][]string{
		"en":    {"h is low on memory.", "h is low on memory: 4 % available.", "h: a disk is nearly full.", "h: disk /data is 97 % full.", "3 host problems"},
		"zh-CN": {"h 内存不足。", "h 内存不足：可用 4 %。", "h：有磁盘快满了。", "h：磁盘 /data 已使用 97 %。", "3 个主机问题"},
		"zh-TW": {"h 記憶體不足。", "h 記憶體不足：可用 4 %。", "h：有磁碟快滿了。", "h：磁碟 /data 已使用 97 %。", "3 個主機問題"},
	} {
		w := problemTexts[language]
		lines := []problemLine{w.memoryLine(id, "h", 0, false), w.memoryLine(id, "h", 4, true), w.diskLine(id, "h", "/a.b", 0, false), w.diskLine(id, "h", "/data", 97, true)}
		for i, l := range lines {
			if l.text != want[i] {
				t.Errorf("%s: %q, want %q", language, l.text, want[i])
			}
		}
		m, err := problemMessage(mailOrigin, language, "a@example.com", lines[:3])
		if err != nil {
			t.Fatal(err)
		}
		// A text that only repeats its title is left out.
		if strings.Contains(m.Text, want[0]) || !strings.Contains(m.Text, lines[0].title+"\n") {
			t.Errorf("%s: %s", language, m.Text)
		}
		if m.Subject != want[4] || strings.Contains(m.Subject+m.Text+m.HTML, "%!") {
			t.Errorf("%s: %q\n%s", language, m.Subject, m.Text)
		}
	}
}

func TestLanguagePut(t *testing.T) {
	s := newMailScene(t)
	token := s.w.token(s.owner.ID)
	me := func() any {
		t.Helper()
		code, env := s.w.do(token, http.MethodGet, "/v1/me", "")
		got, ok := payloadMap(env)["language"]
		if code != http.StatusOK || !ok {
			t.Fatalf("me %d %v", code, env.Payload)
		}
		return got
	}
	if got := me(); got != nil {
		t.Fatalf("not saved yet: %v", got)
	}
	code, env := s.w.do(token, http.MethodPut, "/v1/me/language", `{"language":"zh-TW"}`)
	if got := payloadMap(env); code != http.StatusOK || got["language"] != "zh-TW" || len(got) != 1 {
		t.Fatalf("put %d %v", code, got)
	}
	for _, body := range []string{`{}`, `{"language":null}`, `{"language":""}`, `{"language":"zh"}`, `{"language":"en","user":"x"}`} {
		if code, _ := s.w.do(token, http.MethodPut, "/v1/me/language", body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, code)
		}
	}
	if code, _ := s.w.do("", http.MethodPut, "/v1/me/language", `{"language":"en"}`); code != http.StatusUnauthorized {
		t.Fatalf("signed out %d", code)
	}
	if got := me(); got != "zh-TW" {
		t.Fatalf("after %v", got)
	}
}

func TestProblemEmailsSwitch(t *testing.T) {
	s := newMailScene(t)
	token := s.w.token(s.owner.ID)
	me := func() map[string]any {
		t.Helper()
		code, env := s.w.do(token, http.MethodGet, "/v1/me", "")
		if code != http.StatusOK {
			t.Fatalf("me %d", code)
		}
		got, _ := payloadMap(env)["problem_emails"].(map[string]any)
		return got
	}
	if got := me(); got["available"] != true || got["on"] != true || len(got) != 2 {
		t.Fatalf("default %v", got)
	}
	code, env := s.w.do(token, http.MethodPut, "/v1/me/problem-emails", `{"on":false}`)
	if got := payloadMap(env); code != http.StatusOK || got["on"] != false || got["available"] != true {
		t.Fatalf("put %d %v", code, got)
	}
	if got := me(); got["on"] != false {
		t.Fatalf("after %v", got)
	}
	for _, body := range []string{`{}`, `{"on":null}`, `{"on":"no"}`, `{"on":true,"email":"x@ex.com"}`} {
		if code, _ := s.w.do(token, http.MethodPut, "/v1/me/problem-emails", body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, code)
		}
	}
	if code, _ := s.w.do("", http.MethodPut, "/v1/me/problem-emails", `{"on":true}`); code != http.StatusUnauthorized {
		t.Fatalf("signed out %d", code)
	}
	s.w.srv.Mail = nil
	if got := me(); got["available"] != false || got["on"] != false {
		t.Fatalf("no mail settings %v", got)
	}
}

func payloadMap(env envelope) map[string]any {
	m, _ := env.Payload.(map[string]any)
	return m
}
