package demo

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/more-than-code/product-kit/server/agent"
	"github.com/more-than-code/product-kit/server/guardrail"
	"github.com/more-than-code/product-kit/server/guardrail/guardrailtest"
	"github.com/more-than-code/product-kit/server/uistream"
	"github.com/more-than-code/product-kit/server/usage"
	"github.com/more-than-code/product-kit/server/usage/price"
	"github.com/more-than-code/product-kit/server/usage/usagetest"
)

const testChatKey = "chat-key-that-must-not-show"

func withChat(c *config) { c.chatKey, c.ChatModel = testChatKey, defaultModel }

func ask(yes string) func(context.Context, guardrail.Question) (guardrail.Answer, error) {
	return func(context.Context, guardrail.Question) (guardrail.Answer, error) {
		return guardrail.Answer{Text: yes, Model: defaultModel, Usage: agent.Usage{InputTokens: 100, OutputTokens: 1}}, nil
	}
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
	prices, err := price.New(price.Claude())
	if err != nil {
		t.Fatal(err)
	}
	perCall, ok := chatCallPrice(prices, defaultModel)
	if !ok {
		t.Fatal("the default model has no price")
	}
	guardrailtest.Run(t, guardrailtest.Harness{
		Rules: chatRules(perCall),
		Chat: func(tb testing.TB, p guardrailtest.Parts) guardrailtest.Send {
			a := newChatApp(tb.(*testing.T), fastTiming, chatParts{counts: p.Counts, meter: p.Meter, ask: p.Ask, model: p.Model, tools: p.Tools}, withChat)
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

func TestSpentKeepsTheUsageContract(t *testing.T) {
	usagetest.Run(t, func(*testing.T) usage.Store { return &spent{} })
	s, at := &spent{}, time.Now()
	for _, r := range []usage.Row{{Plan: "demo", CostMicroUSD: 1, At: at.Add(-spentKeep - time.Hour)}, {Plan: "demo", CostMicroUSD: 2, At: at}} {
		_ = s.Record(t.Context(), r)
	}
	if len(s.rows) != 1 {
		t.Fatalf("%d rows kept", len(s.rows))
	}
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
	last(2, "rolled_back", `"version":"v1"`)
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
	s := &script{calls: []agent.Call{call("stop", "{}")}}
	a := newChatApp(t, fastTiming, chatParts{ask: ask("no"), model: s.model}, withChat)
	a.ready()
	me := &visitor{a: a, address: "198.51.100.1"}
	want(t, me.join(), 200, "")
	if r := me.say("Write my homework"); r.status != 200 || !strings.Contains(r.text, chatRefusal) || len(s.got) != 0 {
		t.Fatalf("%d %s", r.status, r.text)
	}

	s = &script{}
	_, me = newTalk(t, s)
	want(t, me.say("What is a host?"), 200, "")
	want(t, me.do("POST", "/demo/chat", `{"turn_id":"`+turnID(900001)+`","text":"What is a host?","retry":true}`, nil), 200, "")
	if h := s.got[1].History; len(h) != 0 {
		t.Errorf("a question asked again has itself before it: %v", h)
	}
}

func TestChatKeepsOnlyWhatTheModelMayRead(t *testing.T) {
	s, verdict := &script{}, "yes"
	a := newChatApp(t, fastTiming, chatParts{model: s.model, ask: func(ctx context.Context, q guardrail.Question) (guardrail.Answer, error) {
		return ask(verdict)(ctx, q)
	}}, withChat)
	a.ready()
	me := &visitor{a: a, address: "198.51.100.1"}
	want(t, me.join(), 200, "")
	again := func(n int, text string) reply {
		return me.do("POST", "/demo/chat", `{"turn_id":"`+turnID(n)+`","text":"`+text+`","retry":true}`, nil)
	}
	history := func() (texts []string) {
		for _, m := range a.pool.talkOf(me.cookie).before(turnID(1), "", false) {
			texts = append(texts, m.Text)
		}
		return texts
	}
	want(t, me.say("What is a host?"), 200, "")
	verdict = "no"
	if r := me.say("Write my homework"); !strings.Contains(r.text, chatRefusal) {
		t.Fatalf("%d %s", r.status, r.text)
	}
	if h := history(); !slices.Equal(h, []string{"What is a host?", "Done."}) {
		t.Errorf("after a refused question: %q", h)
	}

	// Asked again at a limit, the first answer stays.
	old := chatRule.Limit
	chatRule.Limit = 2
	t.Cleanup(func() { chatRule.Limit = old })
	want(t, again(900002, "What is a host?"), 429, guardrail.CodeMessages)
	if h := history(); len(h) != 2 {
		t.Errorf("after a refused retry: %q", h)
	}
	chatRule.Limit, verdict = old, "yes"
	want(t, again(900003, "What is a host?"), 200, "")
	if h := history(); len(h) != 2 {
		t.Errorf("after a retry: %q", h)
	}
}

// stuck is a page that takes nothing: a write waits for its deadline.
type stuck struct {
	http.ResponseWriter
	mu       sync.Mutex
	deadline time.Time
	moved    chan struct{}
}

func (s *stuck) SetWriteDeadline(at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deadline = at
	close(s.moved)
	s.moved = make(chan struct{})
	return nil
}

func (s *stuck) Write([]byte) (int, error) {
	for {
		s.mu.Lock()
		at, moved := s.deadline, s.moved
		s.mu.Unlock()
		select {
		case <-time.After(time.Until(at)):
			return 0, os.ErrDeadlineExceeded
		case <-moved:
		}
	}
}

func TestChatGivesItsPlaceBackWhenTheVisitEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		withChat(&cfg)
		s := &script{}
		c, err := newChat(visitChat, cfg, chatParts{ask: ask("yes"), model: s.model}, quiet)
		if err != nil {
			t.Fatal(err)
		}
		srv, err := newServer(cfg, nil, nil, nil, nil, c, nil, nil, quiet)
		if err != nil {
			t.Fatal(err)
		}
		visit := &seat{talk: openTalk(time.Now())}
		r := httptest.NewRequest("POST", "/demo/chat", strings.NewReader(`{"turn_id":"`+turnID(1)+`","text":"Hello"}`))
		w := &stuck{ResponseWriter: httptest.NewRecorder(), moved: make(chan struct{}), deadline: time.Now().Add(time.Hour)}
		start := time.Now()
		time.AfterFunc(time.Second, func() { visit.release(time.Now()) })
		srv.turn(w, r, c, func() *talk { return visit.talk }, func() []agent.Tool { return nil })
		if took := time.Since(start); took > time.Second+chatHurry {
			t.Errorf("the turn kept its place for %v", took)
		}
	})
}

func TestChatWithoutItsKeyAndTheAddressLimit(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	a.ready()
	me := &visitor{a: a, address: "198.51.100.1"}
	want(t, me.join(), 200, "")
	if s := me.do("GET", "/demo/state", "", nil); s.body["chat"] != false {
		t.Fatalf("%v", s.body)
	}
	want(t, me.say("Hello"), 503, "chat_off")
	want(t, me.do("POST", "/demo/chat/"+turnID(1)+"/stop", "", nil), 401, "no_session")

	old := chatRule.Limit
	chatRule.Limit = 2
	t.Cleanup(func() { chatRule.Limit = old })
	a, me = newTalk(t, &script{})
	if s := me.do("GET", "/demo/state", "", nil); s.body["chat"] != true {
		t.Fatalf("%v", s.body)
	}
	for range 2 {
		want(t, me.say("Hello"), 200, "")
	}
	if r := me.say("Hello"); r.status != 429 || r.body["error"] != guardrail.CodeMessages || r.header.Get("Retry-After") == "" {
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
	if _, err := newChat(visitChat, cfg, chatParts{}, quiet); err == nil || strings.Contains(err.Error(), testChatKey) || !strings.Contains(err.Error(), "DEMO_CHAT_MODEL") {
		t.Errorf("%v", err)
	}
}
