package demo

import (
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/more-than-code/product-kit/server/agent"
	"github.com/more-than-code/product-kit/server/guardrail"
	"github.com/more-than-code/product-kit/server/guardrail/guardrailtest"
	"github.com/more-than-code/product-kit/server/usage"
	"github.com/more-than-code/product-kit/server/usage/price"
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
	prices, err := price.New(price.Claude())
	if err != nil {
		t.Fatal(err)
	}
	perCall, _ := chatCallPrice(prices, defaultModel)
	rules := askRules(perCall)
	if len(rules.Tools) != 0 || rules.MessagesPerConversation != 10 || rules.Spend.Day != 1_000_000 {
		t.Fatalf("%+v", rules)
	}
	guardrailtest.Run(t, guardrailtest.Harness{
		Rules: rules,
		Chat: func(tb testing.TB, p guardrailtest.Parts) guardrailtest.Send {
			a := newChatApp(tb.(*testing.T), fastTiming, chatParts{counts: p.Counts, meter: p.Meter, ask: p.Ask, model: p.Model, tools: p.Tools}, closed)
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

func TestAskLimitsOfOneAddress(t *testing.T) {
	_, me := newQuestions(t, &script{})
	for range 2 {
		want(t, me.begin(), 200, "")
		for range askMessages {
			want(t, me.question("Hello"), 200, "")
		}
	}
	want(t, me.begin(), 200, "")
	if r := me.question("Hello"); r.status != 429 || r.body["error"] != guardrail.CodeMessages || r.header.Get("Retry-After") == "" {
		t.Fatalf("message 21 of the day: %d %v", r.status, r.body)
	}
	for range 2 {
		want(t, me.begin(), 200, "")
	}
	if r := me.begin(); r.status != 429 || r.header.Get("Retry-After") == "" {
		t.Fatalf("conversation 6 of the day: %d %v", r.status, r.body)
	}
}

func TestAskAndTheDemosChatHaveTheirOwnBudgets(t *testing.T) {
	s, store := &script{}, &spent{}
	prices, err := price.New(price.Claude())
	if err != nil {
		t.Fatal(err)
	}
	a := newChatApp(t, fastTiming, chatParts{ask: ask("yes"), model: s.model, meter: &usage.Meter{Store: store, Prices: prices, Log: quiet}}, withChat)
	a.ready()
	me := &visitor{a: a, address: "198.51.100.1"}
	want(t, me.join(), 200, "")
	want(t, me.begin(), 200, "")
	if err := store.Record(t.Context(), usage.Row{Account: guardrail.VisitorAccount, Plan: "ask", CostMicroUSD: askDay, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	want(t, me.question("Hello"), 429, guardrail.CodeSpend)
	want(t, me.say("Hello"), 200, "")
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
	if got := r.header.Get("Content-Security-Policy"); r.status != 200 || got != askCSP || !strings.Contains(got, "frame-ancestors https://deploybot.dev") || r.header.Get("X-Frame-Options") != "" {
		t.Errorf("%d %v", r.status, r.header)
	}
	for _, path := range []string{"/", "/ask/", "/ask/x", "/ASK", "/asks", "/demo/state", "/health", "/%61sk/"} {
		h := me.do("GET", path, "", nil).header
		if h.Get("X-Frame-Options") != "DENY" || strings.Contains(h.Get("Content-Security-Policy"), "deploybot.dev") {
			t.Errorf("%s: %v", path, h)
		}
	}
}

func TestAskForgetsConversations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		withChat(&cfg)
		a, err := newAsks(cfg, chatParts{}, askLife, quiet)
		if err != nil {
			t.Fatal(err)
		}
		held := func() int {
			synctest.Wait()
			a.mu.Lock()
			defer a.mu.Unlock()
			return len(a.talks)
		}
		token := a.start("")
		time.Sleep(askLife - time.Second)
		if a.of(token) == nil {
			t.Fatal("gone too early")
		}
		time.Sleep(askLife - time.Second)
		if held() != 1 {
			t.Fatal("a message did not keep the conversation")
		}
		time.Sleep(2 * time.Second)
		if held() != 0 || a.of(token) != nil {
			t.Fatal("still held after its time")
		}

		first, second := a.start(""), ""
		for i := range askTalks - 1 {
			time.Sleep(time.Millisecond)
			if next := a.start(""); i == 0 {
				second = next
			}
		}
		a.of(first)
		a.start("")
		if held() != askTalks || a.of(first) == nil || a.of(second) != nil {
			t.Fatal("the quietest conversation should have made room")
		}
		time.Sleep(2 * askLife)
		if held() != 0 {
			t.Fatal("timers left over")
		}
	})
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
