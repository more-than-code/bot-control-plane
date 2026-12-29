package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/agent"
	"github.com/more-than-code/product-kit/server/guardrail"
	"github.com/more-than-code/product-kit/server/mail"
	"github.com/more-than-code/product-kit/server/visitorchat"
)

const visitorBase = "/v1/visitor-chats"

// visitorWorld is a server with a key made by its owner.
type visitorWorld struct {
	*assistantWorld
	key string
	// say is the model's answer to the summary, asked what it was asked.
	say   func() (guardrail.Answer, error)
	asked []guardrail.Question
	sent  []mail.Message
	mail  error
}

func (v *visitorWorld) Send(_ context.Context, m mail.Message) error {
	if v.mail != nil {
		return v.mail
	}
	v.sent = append(v.sent, m)
	return nil
}

func (v *visitorWorld) step(t *testing.T, action string) string {
	t.Helper()
	return `{"credential":` + promptAnswer(t, v.world, v.reportWorld.tok, v.phone, action, "") + `}`
}

func newVisitorWorld(t *testing.T) *visitorWorld {
	t.Helper()
	v := &visitorWorld{}
	v.assistantWorld = newAssistantWorld(t, func(o *AssistantOptions) {
		o.ask = func(_ context.Context, q guardrail.Question) (guardrail.Answer, error) {
			v.asked = append(v.asked, q)
			return v.say()
		}
	})
	v.srv.Mail = v
	v.srv.sitePage = func(context.Context) string { return "Deploy your app. It needs one server." }
	got := v.call(t, v.reportWorld.tok, http.MethodPost, visitorBase+"/key", v.step(t, "make_visitor_key"), 201, "ok")
	v.key = got["key"].(string)
	return v
}

func (v *visitorWorld) hand(t *testing.T, key, method, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, v.http.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

func keptJSON(id, chat string, turns ...string) string {
	k := visitorchat.Kept{ID: fmt.Sprintf("%026s", id), Chat: chat, Language: "en"}
	for _, q := range turns {
		k.Turns = append(k.Turns, visitorchat.KeptTurn{Question: q, Answer: "An answer.", End: visitorchat.KeptAnswered})
	}
	raw, _ := json.Marshal(k)
	return string(raw)
}

func (v *visitorWorld) save(t *testing.T, body string, want int) {
	t.Helper()
	if status, raw := v.hand(t, v.key, http.MethodPost, visitorBase, body); status != want {
		t.Fatalf("%d %s, want %d", status, raw, want)
	}
}

func (v *visitorWorld) search(t *testing.T, body string) []any {
	t.Helper()
	return v.call(t, v.reportWorld.tok, http.MethodPost, visitorBase+"/search", body, 200, "ok")["items"].([]any)
}

func TestVisitorChatKey(t *testing.T) {
	v := newVisitorWorld(t)
	owner := v.reportWorld.tok
	if !strings.HasPrefix(v.key, "dbvc_") {
		t.Fatalf("key %q", v.key)
	}
	_, unknown := v.hand(t, "", http.MethodGet, "/v1/no-such-route", "")
	for name, key := range map[string]string{"none": "", "a session": owner, "another key": "dbvc_" + strings.Repeat("A", 43)} {
		for _, call := range [][2]string{{http.MethodGet, visitorBase + "/open"}, {http.MethodPost, visitorBase}} {
			if status, raw := v.hand(t, key, call[0], call[1], keptJSON("A", "ask", "Hi")); status != 404 || raw != unknown {
				t.Errorf("%s, %s %s: %d %s", name, call[0], call[1], status, raw)
			}
		}
	}
	// The key opens nothing else.
	for _, path := range []string{"/v1/me", visitorBase + "/key", visitorBase + "/summaries", "/v1/projects"} {
		if status, _ := v.hand(t, v.key, http.MethodGet, path, ""); status != 401 {
			t.Errorf("the key on %s: %d", path, status)
		}
	}
	if status, _ := v.hand(t, v.key, http.MethodGet, visitorBase+"/open", ""); status != 204 {
		t.Fatalf("open: %d", status)
	}
	// A new key ends the old one, and a removed one ends the keeping.
	old := v.key
	v.key = v.call(t, owner, http.MethodPost, visitorBase+"/key", v.step(t, "make_visitor_key"), 201, "ok")["key"].(string)
	if status, _ := v.hand(t, old, http.MethodGet, visitorBase+"/open", ""); status != 404 {
		t.Fatalf("the old key: %d", status)
	}
	if got := v.call(t, owner, http.MethodGet, visitorBase+"/key", "", 200, "ok"); got["made_at"] == nil || got["chats"] != 0.0 || got["last_day"] != nil || strings.Contains(fmt.Sprint(got), "dbvc_") {
		t.Fatalf("%v", got)
	}
	v.save(t, keptJSON("A", "ask", "Hi"), 204)
	v.call(t, owner, http.MethodDelete, visitorBase+"/key", `{}`, 400, "bad_request")
	v.call(t, owner, http.MethodDelete, visitorBase+"/key", v.step(t, "make_visitor_key"), 403, "forbidden") // another step's answer
	if status, _ := v.hand(t, owner, http.MethodDelete, visitorBase+"/key", v.step(t, "remove_visitor_key")); status != 204 {
		t.Fatalf("remove: %d", status)
	}
	v.save(t, keptJSON("B", "ask", "Hi"), 404)
	if got := v.call(t, owner, http.MethodGet, visitorBase+"/key", "", 200, "ok"); got["made_at"] != nil || got["chats"] != 1.0 || got["last_day"] == nil {
		t.Fatalf("%v", got)
	}
	if a, b := settingsAudits(v.world, audit.ActionVisitorKeyMake), settingsAudits(v.world, audit.ActionVisitorKeyRemove); a != 2 || b != 1 {
		t.Fatalf("audited %d and %d", a, b)
	}
}

func TestVisitorChatSave(t *testing.T) {
	v := newVisitorWorld(t)
	private := "My email is ana@corp.example, call +64 21 555 0199, server 203.0.113.9 or box.corp.example, password is hunter2xyz. See https://deploybot.dev/docs"
	v.save(t, keptJSON("A", "ask", private), 204)
	v.save(t, keptJSON("A", "ask", "Sent again"), 204)
	got := v.search(t, `{}`)
	if len(got) != 1 {
		t.Fatalf("%v", got)
	}
	chat := got[0].(map[string]any)
	text := fmt.Sprint(chat)
	for _, gone := range []string{"ana@", "555", "203.0.113.9", "corp.example", "hunter2"} {
		if strings.Contains(text, gone) {
			t.Errorf("%q was kept: %s", gone, text)
		}
	}
	if !strings.Contains(text, "deploybot.dev/docs") || chat["day"] != v.at.UTC().Format("2006-01-02") || len(chat) != 5 {
		t.Errorf("%s", text)
	}

	bad := map[string]string{
		"no id":        strings.Replace(keptJSON("B", "ask", "Hi"), `"id":"`+strings.Repeat("0", 25)+`B"`, `"id":""`, 1),
		"an odd id":    keptJSON("../x", "ask", "Hi"),
		"another chat": keptJSON("B", "console", "Hi"),
		"no question":  keptJSON("B", "ask"),
		"language":     strings.Replace(keptJSON("B", "ask", "Hi"), `"en"`, `"xx"`, 1),
		"an end":       strings.Replace(keptJSON("B", "ask", "Hi"), `"answered"`, `"x"`, 1),
		"a field":      strings.Replace(keptJSON("B", "ask", "Hi"), `{`, `{"ip":"1",`, 1),
		"dropped":      strings.Replace(keptJSON("B", "ask", "Hi"), `"dropped":0`, `"dropped":-1`, 1),
		"41 questions": keptJSON("B", "ask", slices.Repeat([]string{"Hi"}, 41)...),
		"over 64 KB":   keptJSON("B", "ask", strings.Repeat("word ", 14_000)),
		"over 512 KB":  keptJSON("B", "ask", strings.Repeat("word ", 110_000)),
	}
	for name, body := range bad {
		if status, raw := v.hand(t, v.key, http.MethodPost, visitorBase, body); status != 400 {
			t.Errorf("%s: %d %s", name, status, raw)
		}
	}
	if n := len(v.search(t, `{}`)); n != 1 {
		t.Fatalf("%d chats", n)
	}

	before := visitorLimits
	t.Cleanup(func() { visitorLimits = before })
	visitorLimits.PerDay = 1
	v.save(t, keptJSON("C", "ask", "Hi"), 409)
	if strings.Contains(v.log.String(), "Hi") {
		t.Error("a chat's text in the log")
	}
	limited := false
	for range visitorRule.Limit {
		status, _ := v.hand(t, v.key, http.MethodPost, visitorBase, "")
		limited = limited || status == 429
	}
	if !limited {
		t.Error("no rate limit")
	}
}

func TestVisitorChatsOwner(t *testing.T) {
	v := newVisitorWorld(t)
	owner, other := v.reportWorld.tok, v.token(v.member.ID)
	_, _, unknown := pkCall(t, v.world, other, http.MethodGet, "/v1/no-such-route", "")
	for _, call := range [][3]string{
		{http.MethodPost, visitorBase + "/search", `{}`}, {http.MethodDelete, visitorBase + "/" + strings.Repeat("A", 26), ""}, {http.MethodDelete, visitorBase, `{}`},
		{http.MethodGet, visitorBase + "/summaries", ""}, {http.MethodGet, visitorBase + "/key", ""}, {http.MethodPost, visitorBase + "/key", `{}`}, {http.MethodDelete, visitorBase + "/key", `{}`},
		{http.MethodPost, "/v1/me/passkey-prompt", `{"action":"make_visitor_key"}`}, {http.MethodPost, "/v1/me/passkey-prompt", `{"action":"remove_visitor_key"}`},
		{http.MethodPost, "/v1/me/passkey-prompt", `{"action":"delete_visitor_chats"}`},
	} {
		if status, _, raw := pkCall(t, v.world, other, call[0], call[1], call[2]); status != 404 || raw != unknown {
			t.Errorf("%s %s for another person: %d %s", call[0], call[1], status, raw)
		}
	}

	for i := range 21 {
		v.save(t, keptJSON(fmt.Sprintf("A%02d", i), "ask", "Is it free?"), 204)
	}
	v.save(t, keptJSON("B", "demo", "Roll back please"), 204)
	page := v.call(t, owner, http.MethodPost, visitorBase+"/search", `{"chat":"ask"}`, 200, "ok")
	if n := len(page["items"].([]any)); n != 20 || page["next_cursor"] == nil {
		t.Fatalf("%d %v", n, page["next_cursor"])
	}
	if rest := v.search(t, `{"chat":"ask","cursor":"`+page["next_cursor"].(string)+`"}`); len(rest) != 1 {
		t.Fatalf("%v", rest)
	}
	found := v.search(t, `{"words":"BACK roll","day":"`+v.at.UTC().Format("2006-01-02")+`"}`)
	if len(found) != 1 || found[0].(map[string]any)["chat"] != "demo" {
		t.Fatalf("%v", found)
	}
	for _, body := range []string{`{"chat":"x"}`, `{"day":"yesterday"}`, `{"cursor":"x"}`, `{"words":"a b c d e f g h i j k"}`, `{"words":"a\u0000"}`} {
		v.call(t, owner, http.MethodPost, visitorBase+"/search", body, 400, "bad_request")
	}

	id := found[0].(map[string]any)["id"].(string)
	if status, _ := v.hand(t, owner, http.MethodDelete, visitorBase+"/"+id, ""); status != 204 {
		t.Fatalf("delete: %d", status)
	}
	v.call(t, owner, http.MethodDelete, visitorBase+"/"+id, "", 404, "not_found")
	v.call(t, owner, http.MethodDelete, visitorBase+"/x", "", 404, "not_found")
	v.call(t, owner, http.MethodDelete, visitorBase, `{}`, 400, "bad_request")
	if n := len(v.search(t, `{"chat":"ask"}`)); n != 20 {
		t.Fatalf("%d left", n)
	}
	if status, _ := v.hand(t, owner, http.MethodDelete, visitorBase, v.step(t, "delete_visitor_chats")); status != 204 {
		t.Fatal("delete all")
	}
	if n := len(v.search(t, `{}`)); n != 0 {
		t.Fatalf("%d left", n)
	}
	if a, b := settingsAudits(v.world, audit.ActionVisitorChatDelete), settingsAudits(v.world, audit.ActionVisitorChatsDelete); a != 1 || b != 1 {
		t.Fatalf("audited %d and %d", a, b)
	}

	// 30 days after its day a chat is gone.
	v.save(t, keptJSON("C", "ask", "Hi"), 204)
	day := v.at.UTC().Truncate(24 * time.Hour)
	for i, want := range []int{1, 0} {
		v.at = day.AddDate(0, 0, 29+i)
		v.srv.SweepVisitorChats(t.Context())
		if n, _, _ := v.mem.VisitorChatTotals(t.Context()); n != want {
			t.Fatalf("%d after %d days", n, 29+i)
		}
	}
}

func TestVisitorWeek(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse("2006-01-02 15:04", s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	// 2026-12-27 is a Sunday.
	for now, want := range map[string]string{"2026-12-27 18:59": "2026-12-13", "2026-12-27 19:00": "2026-12-20", "2026-12-29 12:00": "2026-12-20", "2027-01-02 23:59": "2026-12-20"} {
		week, since := visitorWeekDue(at(now))
		if got := week.Format(dateLayout); got != want || at(now).Before(since) || since.Weekday() != time.Sunday || since.Hour() != 19 {
			t.Errorf("%s: %s since %s, want %s", now, got, since, want)
		}
	}
	if n := visitorWeekNumber(at("2026-12-20 00:00")); n != 52 {
		t.Errorf("week %d", n)
	}
}

func TestVisitorSummary(t *testing.T) {
	v := newVisitorWorld(t)
	owner := v.reportWorld.tok
	round := func() error { return v.srv.visitorSummaryRound(t.Context()) }
	summaries := func() []any {
		t.Helper()
		return v.call(t, owner, http.MethodGet, visitorBase+"/summaries", "", 200, "ok")["items"].([]any)
	}
	// newWorld's clock, set to a Sunday evening.
	week, since := visitorWeekDue(v.at)
	add := func(id, chat string, day int, turns ...string) {
		t.Helper()
		was := v.at
		v.at = week.AddDate(0, 0, day).Add(time.Hour)
		v.save(t, keptJSON(id, chat, turns...), 204)
		v.at = was
	}
	v.at = since
	v.say = func() (guardrail.Answer, error) { t.Fatal("asked without chats"); return guardrail.Answer{}, nil }
	if err := round(); err != nil || len(summaries()) != 0 || len(v.sent) != 0 {
		t.Fatalf("a week without chats: %v", err)
	}

	add("A", "ask", 0, "What does it cost?")
	add("B", "ask", 6, "Is it free of charge?", "And later?")
	add("C", "demo", 3, "Do that again")
	add("D", "demo", -1, "The week before")
	add("E", "ask", 7, "The week after")

	// A failure that cost nothing is tried again, an hour later.
	v.say = func() (guardrail.Answer, error) {
		return guardrail.Answer{}, errors.New("no answer: What does it cost?")
	}
	if err := round(); err == nil || len(summaries()) != 0 {
		t.Fatalf("%v", err)
	}
	asked := len(v.asked)
	if err := round(); err != nil || len(v.asked) != asked {
		t.Fatalf("tried again at once: %v", err)
	}
	v.at = v.at.Add(visitorSummaryRetry)
	v.say = func() (guardrail.Answer, error) {
		return guardrail.Answer{Model: visitorSummaryModel, Usage: agent.Usage{InputTokens: 1000, OutputTokens: 100}, Text: `{
"top":[{"text":"How much it costs","chats":[1,2]},{"text":"See evil.example.com","chats":[1]}],"refused":[],"unanswered":[{"text":"<b>Later</b> prices","chats":[2]}],
"suggestions":[{"kind":"fact","text":"Say what happens to prices","chats":[2]},{"kind":"sentence","old":"It needs one server.","new":"It needs one server of yours.","chats":[1]}]}`}, nil
	}
	v.mail = &mail.StatusError{Status: 503}
	if err := round(); err == nil {
		t.Fatal("the email's failure is not reported")
	}
	got := summaries()
	if len(got) != 1 || got[0].(map[string]any)["mailed_at"] != nil {
		t.Fatalf("%v", got)
	}
	sum := got[0].(map[string]any)
	result := sum["result"].(map[string]any)
	if sum["from"] != week.Format(dateLayout) || sum["to"] != week.AddDate(0, 0, 6).Format(dateLayout) || result["chats"] != 3.0 || result["sampled"] != false ||
		len(result["top"].([]any)) != 1 || result["refused"] == nil || len(result["suggestions"].([]any)) != 2 || result["left_out"].(float64) < 1 {
		t.Fatalf("%v", sum)
	}
	counts := fmt.Sprint(result["counts"])
	if counts != "[map[chat:ask chats:2 chats_before:0 questions:3 questions_before:0] map[chat:demo chats:1 chats_before:1 questions:1 questions_before:1]]" {
		t.Fatalf("%s", counts)
	}
	q := v.asked[len(v.asked)-1]
	if strings.Contains(q.Text, "The week") || !strings.Contains(q.Text, "It needs one server.") || !strings.Contains(q.Text, "Deploybot") {
		t.Fatalf("asked %s", q.Text)
	}

	// The email goes out later, once, and no second summary is made.
	asked = len(v.asked)
	v.mail, v.at = nil, v.at.Add(visitorSummaryRetry)
	for range 3 {
		if err := round(); err != nil {
			t.Fatal(err)
		}
	}
	if len(v.sent) != 1 || len(v.asked) != asked {
		t.Fatalf("%d emails, %d more calls", len(v.sent), len(v.asked)-asked)
	}
	m := v.sent[0]
	for _, want := range []string{"What visitors asked, week", "Website chat: 2 chats (0 the week before), 3 questions (0).", "Asked most (chats: 2)", "How much it costs", "Suggestion 2: a sentence on the website (chats: 1)", "New: It needs one server of yours.", "/visitor-questions"} {
		if !strings.Contains(m.Subject+"\n"+m.Text, want) {
			t.Errorf("no %q in\n%s", want, m.Text)
		}
	}
	if m.To != v.owner.Email || strings.Contains(m.HTML, "<b>Later") || strings.Contains(m.Text, "evil") {
		t.Errorf("to %s\n%s", m.To, m.HTML)
	}
	if n, err := v.mem.AIUsage().GroupSpentSince(t.Context(), "visitor-summary", time.Time{}); err != nil || n == 0 {
		t.Errorf("spent %d %v", n, err)
	}
	if n, _ := v.mem.AIUsage().GroupSpentSince(t.Context(), "support", time.Time{}); n != 0 {
		t.Errorf("%d of the signed-in people's budget", n)
	}
	if strings.Contains(v.log.String(), "cost") {
		t.Error("a chat's text in the log")
	}
}

// A call that was paid for is not made again, and the page says there is none.
func TestVisitorSummaryPaidFailure(t *testing.T) {
	v := newVisitorWorld(t)
	_, since := visitorWeekDue(v.at)
	v.at = since.Add(-20 * time.Hour)
	v.save(t, keptJSON("A", "ask", "What does it cost?"), 204)
	v.at = since
	v.say = func() (guardrail.Answer, error) {
		return guardrail.Answer{Text: "I will not", Usage: agent.Usage{InputTokens: 10, OutputTokens: 1}}, nil
	}
	if err := v.srv.visitorSummaryRound(t.Context()); err == nil || len(v.asked) != 2 {
		t.Fatalf("%v after %d calls", err, len(v.asked))
	}
	v.at = v.at.Add(2 * time.Hour)
	if err := v.srv.visitorSummaryRound(t.Context()); err != nil || len(v.asked) != 2 || len(v.sent) != 0 {
		t.Fatalf("%v after %d calls", err, len(v.asked))
	}
	got := v.call(t, v.reportWorld.tok, http.MethodGet, visitorBase+"/summaries", "", 200, "ok")["items"].([]any)
	if len(got) != 1 || got[0].(map[string]any)["result"] != nil {
		t.Fatalf("%v", got)
	}
	// Two days late is too late.
	v.at = since.Add(visitorSummaryWindow + time.Minute)
	if err := v.srv.visitorSummaryRound(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestVisitorSummaryMailLanguages(t *testing.T) {
	for _, language := range store.Languages {
		words := visitorTexts[language]
		if words.inWords == "" {
			t.Fatalf("no words in %s", language)
		}
		m, err := visitorSummaryMail("https://console.example.com", language, "a@ex.com", 1, visitorSummary{Counts: []visitorCount{{Chat: "ask"}, {Chat: "demo", Chats: 1}}, Dropped: 2, Sampled: true})
		if err != nil || strings.Contains(m.Subject+m.Text, "%!") || !strings.Contains(m.Text, words.nothing) || !strings.Contains(m.Text, words.sampled) {
			t.Errorf("%s: %v\n%s", language, err, m.Text)
		}
	}
}

func TestPageText(t *testing.T) {
	got := pageText(`<html><head><title>No</title><style>p{}</style></head><body><nav>Menu</nav><main class="x"><h1>Deploy
 <em>your</em> app</h1><script>no()</script><p>Free &amp; <a href="/x">open</a>.</p><!-- no --><svg><text>no</text></svg></main><footer>Foot</footer></body></html>`)
	if got != "Deploy your app\nFree & open." {
		t.Fatalf("%q", got)
	}
}
