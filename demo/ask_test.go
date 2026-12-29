package demo

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/product-kit/server/agent"
	"github.com/more-than-code/product-kit/server/guardrail"
	"github.com/more-than-code/product-kit/server/guardrail/guardrailtest"
	"github.com/more-than-code/product-kit/server/usage"
)

func (v *visitor) begin() reply {
	return v.do("POST", "/demo/ask/start", `{"turnstile":"pass"}`, nil)
}

func (v *visitor) question(text string) reply {
	raw, _ := json.Marshal(map[string]string{"turn_id": nextTurn(), "text": text})
	return v.do("POST", "/demo/ask", string(raw), nil)
}

// closed keeps the demo itself shut: /ask works without it.
func closed(c *config) { withChat(c); c.Open = false }

func newQuestions(t *testing.T, s *script) (*app, *visitor) {
	t.Helper()
	a := newChatApp(t, fastTiming, chatParts{ask: ask("yes"), model: s.model}, closed)
	return a, &visitor{a: a, address: "198.51.100.1"}
}

func TestAskKeepsTheGuardrailsRules(t *testing.T) {
	settings, err := askConfig(testConfig(), nil, nil, nil, quiet)
	if err != nil {
		t.Fatal(err)
	}
	rules := settings.Rules
	if len(rules.Tools) != 0 || rules.Spend.Day != 5_000_000 {
		t.Fatalf("%+v", rules)
	}
	rules.MessagesPerDay = testPerDay
	guardrailtest.Run(t, guardrailtest.Harness{
		Rules: rules,
		Chat: func(tb testing.TB, p guardrailtest.Parts) guardrailtest.Send {
			a := newChatApp(tb.(*testing.T), fastTiming, partsOf(p), closed)
			me := &visitor{a: a, address: "198.51.100.1"}
			want(tb.(*testing.T), me.begin(), 200, "")
			return func(text string) (int, string) {
				r := me.question(text)
				return r.status, r.text
			}
		},
	})
}

func TestAskNeedsThePersonCheckAndItsOwnConversation(t *testing.T) {
	s := &script{calls: []agent.Call{call("deploy", `{"version":"v1"}`)}}
	a, me := newQuestions(t, s)
	if r := me.do("GET", "/demo/state", "", nil); r.body["ask"] != true || r.body["open"] != false {
		t.Fatalf("%v", r.body)
	}
	want(t, me.question("Hello"), 401, "no_session")
	want(t, me.do("POST", "/demo/ask/start", `{"turnstile":"wrong"}`, nil), 403, "check_failed")
	want(t, me.do("POST", "/demo/ask/start", `{"turnstile":"pass","id":"x"}`, nil), 400, "bad_request")
	want(t, me.question("Hello"), 401, "no_session")
	if me.ask != "" || len(s.got) != 0 {
		t.Fatal("a conversation without the check")
	}
	want(t, me.begin(), 200, "")
	if a.asked != askAction {
		t.Errorf("the check was for %q", a.asked)
	}
	want(t, me.question("My name is Ada"), 200, "")
	want(t, me.question("What is a host?"), 200, "")
	if h := s.got[1].History; len(h) != 2 || h[0].Text != "My name is Ada" || len(s.tools) != 0 {
		t.Errorf("history %v, tools %v", h, s.tools)
	}
	if a.bot.called("deploy_entry") != 0 {
		t.Error("a question reached Deploybot")
	}

	// Another browser, another site and a visit's chat find nothing of it.
	other := &visitor{a: a, address: "198.51.100.2", ask: "made-up"}
	want(t, other.question("Hello"), 401, "no_session")
	want(t, me.do("POST", "/demo/chat", `{"turn_id":"`+nextTurn()+`","text":"Hello"}`, nil), 401, "no_session")
	want(t, me.do("POST", "/demo/ask/"+turnID(1)+"/stop", "", nil), 200, "")
	want(t, other.do("POST", "/demo/ask/"+turnID(1)+"/stop", "", nil), 401, "no_session")

	old := me.ask
	want(t, me.begin(), 200, "")
	want(t, me.question("Again"), 200, "")
	if h := s.got[2].History; len(h) != 0 || old == me.ask {
		t.Errorf("the new conversation starts with %v", h)
	}
	other.ask = old
	want(t, other.question("Hello"), 401, "no_session")
	if log := a.logs.String(); strings.Contains(log, "Ada") || strings.Contains(log, testChatKey) || strings.Contains(log, me.ask) {
		t.Error("the log holds a message or a secret")
	}
}

func TestAskHasNoLimitOnMessages(t *testing.T) {
	_, me := newQuestions(t, &script{})
	for range 7 {
		want(t, me.begin(), 200, "")
		for range 12 {
			want(t, me.question("Hello"), 200, "")
		}
	}
}

func TestBothChatsShareTheDaysBudget(t *testing.T) {
	s, spent := &script{}, &chatSpend{}
	a := newChatApp(t, fastTiming, chatParts{ask: ask("yes"), model: s.model, spent: spent}, withChat)
	a.ready()
	me := &visitor{a: a, address: "198.51.100.1"}
	want(t, me.join(), 200, "")
	want(t, me.begin(), 200, "")
	want(t, me.question("Hello"), 200, "")
	one := spent.micro
	want(t, me.say("Hello"), 200, "")
	if one <= 0 || spent.micro <= one {
		t.Fatalf("spent %d, then %d", one, spent.micro)
	}
	spent.micro = chatDayDefault
	want(t, me.question("Hello"), 429, guardrail.CodeSpend)
	want(t, me.say("Hello"), 429, guardrail.CodeSpend)
}

func TestChatSpendCountsOneDay(t *testing.T) {
	s, noon := &chatSpend{}, time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	add := func(at time.Time, plan string, micro int64) {
		_ = s.Record(t.Context(), usage.Row{Plan: plan, CostMicroUSD: micro, At: at})
	}
	spent := func(at time.Time) int64 {
		n, _ := s.GroupSpentSince(t.Context(), "ask", usage.Day(at).From)
		return n
	}
	add(noon, "ask", 3)
	add(noon, "demo", 4)
	if n := spent(noon); n != 7 {
		t.Errorf("both chats: %d", n)
	}
	next := noon.Add(24 * time.Hour)
	if n := spent(next); n != 0 {
		t.Errorf("a new day starts at %d", n)
	}
	add(next, "ask", 5)
	add(noon, "ask", 100) // A call of the day before that ended late.
	if n := spent(next); n != 5 {
		t.Errorf("the next day: %d", n)
	}
}

func TestAskOffAndWithoutTheKey(t *testing.T) {
	off := newApp(t, fastTiming, func(c *config) { withChat(c); c.AskOff = true })
	for _, a := range []*app{off, newApp(t, fastTiming, nil)} {
		me := &visitor{a: a, address: "198.51.100.1"}
		if r := me.do("GET", "/demo/state", "", nil); r.body["ask"] != false {
			t.Fatalf("%v", r.body)
		}
		want(t, me.begin(), 503, "chat_off")
		want(t, me.question("Hello"), 503, "chat_off")
		want(t, me.do("POST", "/demo/ask/"+turnID(1)+"/stop", "", nil), 401, "no_session")
	}
}

func TestOnlyAskCanBeFramedAndOnlyByTheSite(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	me := &visitor{a: a, address: "198.51.100.1"}
	r := me.do("GET", "/ask?lang=zh-CN", "", nil)
	if got := r.header.Values("Content-Security-Policy"); r.status != 200 || !slices.Equal(got, []string{"frame-ancestors https://deploybot.dev", "base-uri 'self'; object-src 'none'"}) || r.header.Get("X-Frame-Options") != "" {
		t.Errorf("%d %v", r.status, r.header)
	}
	for _, path := range []string{"/", "/ask/", "/ask/x", "/ASK", "/asks", "/demo/state", "/health", "/%61sk/"} {
		h := me.do("GET", path, "", nil).header
		if h.Get("X-Frame-Options") != "DENY" || strings.Contains(h.Get("Content-Security-Policy"), "deploybot.dev") {
			t.Errorf("%s: %v", path, h)
		}
	}
}

// The header has no button named Help; the page is an entry of the account menu (DD gf7o).
func TestAskNamesTheHelpPageAsTheConsoleDoes(t *testing.T) {
	if !strings.Contains(askInstructions, "Help and feedback in the account menu of the console") || strings.Contains(askInstructions, "under Help in the console") {
		t.Fatal("the instructions must name Help and feedback in the account menu, not a Help button")
	}
}

func TestAskPromptAndSetting(t *testing.T) {
	if p := askPrompt(); !strings.Contains(p, "# Deploybot") || len(p) > 40_000 {
		t.Errorf("the prompt has %d bytes", len(p))
	}
	for value, off := range map[string]bool{"": false, "on": false, "off": true} {
		env := goodEnv()
		env["DEMO_ASK"] = value
		if cfg, err := configFrom(func(k string) string { return env[k] }); err != nil || cfg.AskOff != off {
			t.Errorf("%q: %v %v", value, cfg.AskOff, err)
		}
	}
}
