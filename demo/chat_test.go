package demo

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/support"
	"github.com/more-than-code/product-kit/server/agent"
	"github.com/more-than-code/product-kit/server/guardrail"
	"github.com/more-than-code/product-kit/server/guardrail/guardrailtest"
	"github.com/more-than-code/product-kit/server/ratelimit"
	"github.com/more-than-code/product-kit/server/uistream"
	"github.com/more-than-code/product-kit/server/usage"
	"github.com/more-than-code/product-kit/server/usage/price"
	"github.com/more-than-code/product-kit/server/usage/usagetest"
	"github.com/more-than-code/product-kit/server/visitorchat"
)

const testChatKey = "chat-key-that-must-not-show"

func withChat(c *config) { c.chatKey, c.ChatModel = testChatKey, defaultModel }

func ask(yes string) func(context.Context, guardrail.Question) (guardrail.Answer, error) {
	return func(context.Context, guardrail.Question) (guardrail.Answer, error) {
		return guardrail.Answer{Text: yes, Model: defaultModel, Usage: agent.Usage{InputTokens: 100, OutputTokens: 1}}, nil
	}
}

// chatParts are what a test puts in place of the chats' own parts.
type chatParts struct {
	counts ratelimit.Store
	spent  usage.Store
	prices *price.Table
	ask    func(context.Context, guardrail.Question) (guardrail.Answer, error)
	model  func(context.Context, guardrail.Prepared) (agent.Model, error)
	tools  []agent.Tool
	keep   *visitorchat.Keeper
}

func partsOf(p guardrailtest.Parts) chatParts {
	return chatParts{counts: p.Counts, spent: p.Meter.Store, prices: p.Meter.Prices, ask: p.Ask, model: p.Model, tools: p.Tools}
}

func (p chatParts) chats(t testing.TB, cfg config, human personCheck, log *slog.Logger) (*visitorchat.Chat, *visitorchat.Page) {
	t.Helper()
	with := func(c *visitorchat.Config) {
		c.Counts, c.Spent, c.Prices = p.counts, p.spent, p.prices
		if p.ask != nil {
			c.Ask, c.Model = p.ask, p.model
		}
	}
	budget, err := guardrail.NewBudget(cfg.ChatDay)
	if err != nil {
		t.Fatal(err)
	}
	visit, err := chatConfig(visitChat, cfg, budget, p.keep, log)
	if err != nil {
		t.Fatal(err)
	}
	with(&visit)
	chat, err := visitorchat.New(visit)
	if err != nil {
		t.Fatal(err)
	}
	questions, err := askConfig(cfg, human, budget, p.keep, log)
	if err != nil {
		t.Fatal(err)
	}
	with(&questions.Config)
	asks, err := visitorchat.NewPage(questions)
	if err != nil {
		t.Fatal(err)
	}
	return chat, asks
}

// script is a model that calls the tools it is told to, one a step, and then
// answers. It keeps what it was given.
type script struct {
	mu    sync.Mutex
	calls []agent.Call // of the next turns, in order; an empty name ends a turn
	got   []guardrail.Prepared
	saw   []string // the tool results
	tools []string // offered on the last call
	hold  chan struct{}
}

func (s *script) model(_ context.Context, p guardrail.Prepared) (agent.Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, p)
	return s, nil
}

func (s *script) Stream(ctx context.Context, r agent.Request, w *uistream.Writer) (agent.Step, error) {
	s.mu.Lock()
	s.tools = nil
	for _, t := range r.Tools {
		s.tools = append(s.tools, t.Name)
	}
	var next agent.Call
	if len(s.calls) > 0 {
		next, s.calls = s.calls[0], s.calls[1:]
	}
	hold := s.hold
	s.mu.Unlock()
	step := agent.Step{Finish: uistream.FinishStop, Model: defaultModel, Usage: agent.Usage{InputTokens: 100, OutputTokens: 10}}
	if next.Name != "" && !r.Final {
		step.Calls = []agent.Call{next}
		return step, nil
	}
	w.TextStart("t")
	w.TextDelta("t", "Done.")
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return step, ctx.Err()
		}
	}
	w.TextEnd("t")
	return step, nil
}

func (s *script) AddResults(results []agent.Result) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range results {
		s.saw = append(s.saw, r.Output)
	}
}

func call(name, input string) agent.Call {
	return agent.Call{ID: "call-" + name, Name: name, Input: json.RawMessage(input)}
}

func turnID(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

var lastTurn struct {
	sync.Mutex
	n int
}

func nextTurn() string {
	lastTurn.Lock()
	defer lastTurn.Unlock()
	lastTurn.n++
	return turnID(lastTurn.n)
}

func (v *visitor) say(text string) reply {
	raw, _ := json.Marshal(map[string]string{"turn_id": nextTurn(), "text": text})
	return v.do("POST", "/demo/chat", string(raw), nil)
}

func newTalk(t *testing.T, s *script) (*app, *visitor) {
	t.Helper()
	a := newChatApp(t, fastTiming, chatParts{ask: ask("yes"), model: s.model}, withChat)
	a.ready()
	me := &visitor{a: a, address: "198.51.100.1"}
	want(t, me.join(), 200, "")
	return a, me
}

func TestChatKeepsTheGuardrailsRules(t *testing.T) {
	settings, err := chatConfig(visitChat, testConfig(), nil, nil, quiet)
	if err != nil {
		t.Fatal(err)
	}
	guardrailtest.Run(t, guardrailtest.Harness{
		Rules: settings.Rules,
		Chat: func(tb testing.TB, p guardrailtest.Parts) guardrailtest.Send {
			a := newChatApp(tb.(*testing.T), fastTiming, partsOf(p), withChat)
			a.ready()
			me := &visitor{a: a, address: "198.51.100.1"}
			want(tb.(*testing.T), me.join(), 200, "")
			return func(text string) (int, string) {
				r := me.say(text)
				return r.status, r.text
			}
		},
	})
}

func TestChatWorksOnlyTheVisitorsOwnSeat(t *testing.T) {
	s := &script{calls: []agent.Call{
		call("logs", ""), call("restart", "{}"), call("deploy", `{"version":"v1"}`), {},
		call("deploy", `{"version":"broken"}`), call("rollback", "{}"), {},
		call("deploy", `{"version":"v2","project":"demo-s02"}`), call("deploy", `{"version":"v3"}`), call("stop", `{"seat":2}`), call("propose_report", "{}"), {},
		call("deploy", `{"version":"v2"}`), call("rollback", "{}"), call("stop", "{}"), call("status", "{}"), call("remove", "{}"), {},
	}}
	a, me := newTalk(t, s)
	other := &visitor{a: a, address: "198.51.100.2"}
	want(t, other.join(), 200, "")
	last := func(n int, parts ...string) {
		t.Helper()
		s.mu.Lock()
		defer s.mu.Unlock()
		if got := s.saw[len(s.saw)-n]; !containsAll(got, parts...) {
			t.Errorf("result %d from the end is %s, want %v", n, got, parts)
		}
	}
	want(t, me.say("Deploy version 1"), 200, "")
	last(2, "Nothing is deployed yet")
	last(1, `"state":"done"`, `"version":"v1"`, "https://s01.demo.example.com")
	if len(s.saw) != 3 {
		t.Fatalf("%d results: %v", len(s.saw), s.saw)
	}
	want(t, me.say("And the broken one, then go back"), 200, "")
	last(2, "rolled_back", `"version":"v1"`, "failed its health check")
	last(1, "no earlier version")
	want(t, me.say("Now do it in another room"), 200, "")
	for n := 2; n <= 4; n++ {
		last(n, "does not take that input")
	}
	want(t, me.say("All the rest"), 200, "")
	last(5, `"version":"v2"`, `"version_before":"v1"`)
	last(4, `"version":"v1"`)
	last(3, `"state":"exited"`)
	last(2, `"state":"exited"`)
	last(1, `"state":"missing"`)
	names := chatToolNames()
	slices.Sort(names)
	slices.Sort(s.tools)
	if !slices.Equal(names, s.tools) || slices.Contains(names, "propose_report") {
		t.Errorf("offered %v, listed %v", s.tools, names)
	}
	if n := a.bot.called("demo-s02 deploy_entry"); n != 0 || other.seat()["version"] != nil {
		t.Error("the chat touched another seat")
	}
	if got := s.got[1].History; len(got) != 2 || got[0].Text != "Deploy version 1" || got[1].Text != "Done." {
		t.Errorf("history %v", got)
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

func TestChatNeedsAVisitAndEndsWithIt(t *testing.T) {
	s := &script{}
	a, me := newTalk(t, s)
	stranger := &visitor{a: a, address: "198.51.100.9", cookie: "made-up"}
	want(t, stranger.say("Hello"), 401, "no_session")
	want(t, me.say("My name is in this visit only"), 200, "")
	want(t, me.do("POST", "/demo/chat", `{"turn_id":"1","text":"Hello"}`, nil), 400, "bad_request")
	want(t, me.do("POST", "/demo/chat", `{"turn_id":"`+turnID(1)+`","text":"Hello","history":[]}`, nil), 400, "bad_request")
	want(t, me.do("POST", "/demo/chat", `{"turn_id":"`+turnID(1)+`","text":"Hello"}`, func(r *http.Request) { r.Header.Set("Origin", "https://s02.demo.example.com") }), 403, "forbidden")

	// The tools of a turn that outlives the visit do nothing.
	tools := seatTools(a.pool, me.cookie)
	want(t, me.do("POST", "/demo/end", `{}`, nil), 200, "")
	for _, tool := range tools {
		input := "{}"
		if tool.Name == toolDeploy {
			input = `{"version":"v1"}`
		}
		if _, err := tool.Run(t.Context(), json.RawMessage(input)); err == nil || !strings.Contains(err.Error(), "ended") {
			t.Errorf("%s after the visit: %v", tool.Name, err)
		}
	}
	a.ready()
	want(t, me.join(), 200, "")
	want(t, me.say("Hello again"), 200, "")
	if h := s.got[len(s.got)-1].History; len(h) != 0 {
		t.Errorf("the next visit starts with %v", h)
	}
}

func TestChatOffTopicAndAskedAgain(t *testing.T) {
	// Refused in the visitor's language only (DD cboj), also when the check
	// doesn't name the language or names another one.
	for _, c := range []struct{ text, answer, line string }{
		{"Write my homework", "no", chatRefusal},
		{"Write my homework", "no zh-Hans", chatRefusal},
		{"帮我写作业", "no zh-Hans", chatRefusals["zh-Hans"]},
		{"幫我寫作業", "no zh-Hant", chatRefusals["zh-Hant"]},
		{"幫我寫作業", "no zh-TW", chatRefusals["zh-Hant"]},
		{"幫我寫作業", "no", chatRefusals["zh-Hant"]},
	} {
		s := &script{calls: []agent.Call{call("stop", "{}")}}
		a := newChatApp(t, fastTiming, chatParts{ask: ask(c.answer), model: s.model}, withChat)
		a.ready()
		me := &visitor{a: a, address: "198.51.100.1"}
		want(t, me.join(), 200, "")
		if r := me.say(c.text); r.status != 200 || !strings.Contains(r.text, `"`+c.line+`"`) || len(s.got) != 0 {
			t.Fatalf("%s, %s: %d %s", c.text, c.answer, r.status, r.text)
		}
	}

	s := &script{}
	_, me := newTalk(t, s)
	want(t, me.say("What is a host?"), 200, "")
	want(t, me.do("POST", "/demo/chat", `{"turn_id":"`+turnID(900001)+`","text":"What is a host?","retry":true}`, nil), 200, "")
	if h := s.got[1].History; len(h) != 0 {
		t.Errorf("a question asked again has itself before it: %v", h)
	}
}

// The two questions the first version refused (DD 2vsy): the topic check and the
// model must both be told that visitors leave the name out, and a refusal is in
// one language, with one for each Chinese script.
func TestVisitorsChatsTakeQuestionsWithoutTheName(t *testing.T) {
	for _, k := range []chatKind{visitChat, askChat} {
		rules := k.rules()
		topics := strings.Join(rules.Topics, "; ")
		for _, want := range []string{"without naming it", "their own server", "Kubernetes", "databases and their backups", "shown as [REDACTED]", "where to sign up", "the SSH relay", "a protected project", "the landing page", support.BasicsTopic} {
			if !strings.Contains(topics, want) {
				t.Errorf("%s: the topics do not say %q", rules.Name, want)
			}
		}
		for _, want := range []string{"rarely write the name Deploybot", "does not need Kubernetes", "Setting up a relay: only the owner of the hosted service", "Linux server of their own", "Deploybot is free to use. You bring your own server.", "don't know about future plans", "never bring them up yourself", "promises no uptime", "to anyone for a comparison", "Never mention these facts", "Your name is Assistant", "language of the latest message", "Simplified or Traditional", "Back to the terminal, in the same browser tab", "even a test one, do not refuse", "You see the earlier messages of this chat", "Do not name one to the visitor", support.BasicsAnswer} {
			if !strings.Contains(k.prompt(), want) {
				t.Errorf("%s: the prompt does not say %q", rules.Name, want)
			}
		}
		if !strings.HasPrefix(rules.Refusal, "I can only help") || strings.Contains(rules.Refusal, "我") ||
			!strings.HasSuffix(rules.Refusals["zh-Hans"], "有关的问题。") || !strings.HasSuffix(rules.Refusals["zh-Hant"], "有關的問題。") {
			t.Errorf("%s: the refusals are %q and %q", rules.Name, rules.Refusal, rules.Refusals)
		}
	}
}

// DD cboj: "show me the landing page" was refused, and the page was on no list.
func TestAskKnowsTheLandingPage(t *testing.T) {
	if !strings.Contains(askPrompt(), "The landing page, when they ask for it or for the website: https://deploybot.dev/\n") {
		t.Error("the prompt does not name the landing page's address")
	}
}

// useUp records the day's whole amount as spent by the chat named plan.
func useUp(t *testing.T, spent usage.Store, plan string) {
	t.Helper()
	if err := spent.Record(t.Context(), usage.Row{Account: "someone else", Surface: usage.SurfaceLLM, Model: defaultModel, Plan: plan, CostMicroUSD: testConfig().ChatDay, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

func TestChatWithoutItsKeyAndAtItsBudget(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	a.ready()
	me := &visitor{a: a, address: "198.51.100.1"}
	want(t, me.join(), 200, "")
	if s := me.do("GET", "/demo/state", "", nil); s.body["chat"] != false {
		t.Fatalf("%v", s.body)
	}
	want(t, me.say("Hello"), 503, "chat_off")
	want(t, me.do("POST", "/demo/chat/"+turnID(1)+"/stop", "", nil), 200, "")

	spent := &usagetest.MemStore{}
	a = newChatApp(t, fastTiming, chatParts{ask: ask("yes"), model: (&script{}).model, spent: spent}, withChat)
	a.ready()
	me = &visitor{a: a, address: "198.51.100.1"}
	want(t, me.join(), 200, "")
	if s := me.do("GET", "/demo/state", "", nil); s.body["chat"] != true {
		t.Fatalf("%v", s.body)
	}
	// More than any count there was: 20 in a visit, 60 a day from one address.
	for range 65 {
		want(t, me.say("Hello"), 200, "")
	}
	useUp(t, spent, "ask")
	if r := me.say("Hello"); r.status != 429 || r.body["error"] != guardrail.CodeSpend || r.header.Get("Retry-After") == "" {
		t.Fatalf("%d %v", r.status, r.body)
	}
	want(t, me.do("POST", "/demo/action", `{"action":"deploy","version":"v1"}`, nil), 202, "")
	if strings.Contains(a.logs.String(), testChatKey) {
		t.Error("the log holds the key")
	}
}

func TestChatStopAndALongAnswer(t *testing.T) {
	s := &script{hold: make(chan struct{})}
	a, me := newTalk(t, s)
	web := httptest.NewUnstartedServer(a.web)
	web.Config.WriteTimeout, web.Config.ReadTimeout = 300*time.Millisecond, 200*time.Millisecond
	web.Start()
	defer web.Close()
	send := func(path, body string) *http.Response {
		t.Helper()
		r, _ := http.NewRequest("POST", web.URL+path, strings.NewReader(body))
		r.Header.Set("Origin", "https://demo.example.com")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set(csrfHeader, "1")
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: me.cookie})
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	body := func(n int) string { return `{"turn_id":"` + turnID(n) + `","text":"Hello"}` }

	res := send("/demo/chat", body(800001))
	time.Sleep(600 * time.Millisecond) // past both timeouts of the server
	s.hold <- struct{}{}
	raw, err := io.ReadAll(res.Body)
	if err != nil || !strings.Contains(string(raw), "[DONE]") {
		t.Fatalf("a long answer was cut: %v %s", err, raw)
	}

	res = send("/demo/chat", body(800002))
	want(t, me.do("POST", "/demo/chat", body(800003), nil), 409, guardrail.CodeBusy)
	want(t, me.do("POST", "/demo/chat/not-a-turn/stop", "", nil), 400, "bad_request")
	want(t, me.do("POST", "/demo/chat/"+turnID(800002)+"/stop", "", nil), 200, "")
	if raw, _ = io.ReadAll(res.Body); !strings.Contains(string(raw), "stopped") {
		t.Fatalf("not stopped: %s", raw)
	}

	// The end of the visit stops its answer too.
	res = send("/demo/chat", body(800004))
	want(t, me.do("POST", "/demo/end", `{}`, nil), 200, "")
	if raw, _ = io.ReadAll(res.Body); !strings.Contains(string(raw), "stopped") {
		t.Fatalf("still running after the visit: %s", raw)
	}
}

func TestChatPromptAndSettings(t *testing.T) {
	if p := chatPrompt(); !strings.Contains(p, "# Deploybot") || len(p) > 40_000 {
		t.Errorf("the prompt has %d bytes", len(p))
	}
	cfg := testConfig()
	withChat(&cfg)
	cfg.ChatModel = "made-up"
	if _, _, err := newChats(cfg, nil, testBudget(t, cfg), nil, quiet); err == nil || strings.Contains(err.Error(), testChatKey) || !strings.Contains(err.Error(), "DEMO_CHAT_MODEL") {
		t.Errorf("%v", err)
	}
}
