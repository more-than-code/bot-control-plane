package demo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/more-than-code/product-kit/server/agent"
)

// app is a whole demo app against the fake Deploybot, over HTTP on both sides.
type app struct {
	t      *testing.T
	web    http.Handler
	pool   *pool
	charts *chartHost
	bot    *fakeBot
	f      *fakeDeploybot
	human  error  // what the human check answers; nil passes
	asked  string // the action of the last human check
	logs   syncBuffer
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

var errNotHuman = errors.New("not human")

var fastTiming = timing{
	session: time.Minute, offer: time.Minute, lapse: time.Minute, cleanup: time.Second, status: 10 * time.Millisecond, logs: 10 * time.Millisecond, betweenActs: 0,
	sweep: time.Hour, retryFirst: 20 * time.Millisecond, retryMost: time.Second, slowPoll: 10 * time.Millisecond, slowMost: time.Second,
}

func newApp(t *testing.T, times timing, change func(*config)) *app {
	return newChatApp(t, times, chatParts{}, change)
}

func newChatApp(t *testing.T, times timing, parts chatParts, change func(*config)) *app {
	t.Helper()
	a := &app{t: t, f: newFakeDeploybot(t)}
	cfg := hosted(t, a.f)
	cfg.Proxies = []netip.Prefix{netip.MustParsePrefix("192.0.2.1/32")}
	if change != nil {
		change(&cfg)
	}
	a.bot = newFakeBot(cfg)
	a.f.bot = a.bot
	signedIn(t, a.f, cfg)
	log := slog.New(slog.NewTextHandler(&a.logs, nil))
	g, err := openGrant(cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	bot := newDeploybot(cfg, g)
	a.pool = newPool(cfg, bot, times, log)
	joined := make(chan struct{}, 1)
	human := func(_ context.Context, token, action string) (bool, error) {
		a.asked = action
		if a.human == errNotHuman {
			return false, nil
		}
		return token == "pass", a.human
	}
	chat, asks := parts.chats(t, cfg, human, log)
	runsOn := newMachine(bot, fastMachineTiming, a.pool.visited, log)
	a.charts = &chartHost{hostReader: bot}
	var view *console
	if cfg.Console {
		a.pool.project = bot.projectID
		view = newConsole(cfg, a.pool, g, consoleBuild, runsOn, newReadings(a.charts, readingsFor))
	}
	srv, err := newServer(cfg, a.pool, g, human, func() { joined <- struct{}{} }, chat, asks, view, runsOn, log)
	if err != nil {
		t.Fatal(err)
	}
	if parts.tools != nil {
		srv.tools = func(string) []agent.Tool { return parts.tools }
	}
	a.web = srv.handler()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); work(ctx, g, bot, a.pool, runsOn, joined, log) }()
	t.Cleanup(func() { cancel(); <-done })
	return a
}

func (a *app) until(what string, f func() bool) {
	a.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if f() {
			return
		}
	}
	a.t.Fatalf("never: %s\n%s", what, a.logs.String())
}

func (a *app) ready() {
	a.t.Helper()
	a.until("every seat is free", func() bool { _, free := a.pool.open(); return free })
}

// visitor is one browser at one address.
type visitor struct {
	a       *app
	address string
	cookie  string
	ask     string // the cookie of the page /ask
}

type reply struct {
	text   string
	status int
	header http.Header
	body   map[string]any
}

func (v *visitor) do(method, path, body string, change func(*http.Request)) reply {
	v.a.t.Helper()
	r := httptest.NewRequest(method, "https://demo.example.com"+path, strings.NewReader(body))
	r.RemoteAddr = "192.0.2.1:1234"
	r.Header.Set("X-Forwarded-For", v.address)
	if method == http.MethodPost {
		r.Header.Set("Origin", "https://demo.example.com")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set(csrfHeader, "1")
	}
	if v.cookie != "" {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: v.cookie})
	}
	if v.ask != "" {
		r.AddCookie(&http.Cookie{Name: askCookie, Value: v.ask})
	}
	if change != nil {
		change(r)
	}
	w := httptest.NewRecorder()
	v.a.web.ServeHTTP(w, r)
	out := reply{text: w.Body.String(), status: w.Code, header: w.Header(), body: map[string]any{}}
	_ = json.Unmarshal(w.Body.Bytes(), &out.body)
	for _, c := range w.Result().Cookies() {
		if c.Name == askCookie {
			v.ask = c.Value
		}
		if c.Name == sessionCookie {
			v.cookie = c.Value
			if c.MaxAge < 0 {
				v.cookie = ""
			}
		}
	}
	return out
}

func (v *visitor) join() reply {
	return v.do("POST", "/demo/session", `{"turnstile":"pass"}`, nil)
}

func (v *visitor) seat() map[string]any {
	s, _ := v.do("GET", "/demo/state", "", nil).body["seat"].(map[string]any)
	return s
}

func want(t *testing.T, r reply, status int, code string) {
	t.Helper()
	if got, _ := r.body["error"].(string); r.status != status || got != code {
		t.Fatalf("answer %d %v, want %d %q", r.status, r.body, status, code)
	}
}

func TestVisitorStoryOverHTTP(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	a.ready()
	me := &visitor{a: a, address: "198.51.100.1"}
	if s := me.do("GET", "/demo/state", "", nil); s.body["open"] != true || s.body["free"] != true || s.body["seat"] != nil || s.body["site_key"] != "site-key" {
		t.Fatalf("before a session: %v", s.body)
	}
	r := me.join()
	want(t, r, 200, "")
	if r.body["address"] != "https://s01.demo.example.com" || r.body["ends_at"] == nil {
		t.Fatalf("session: %v", r.body)
	}
	c := r.header.Get("Set-Cookie")
	for _, part := range []string{"__Host-demo_session=", "Path=/", "HttpOnly", "Secure", "SameSite=Strict", "Max-Age=60"} {
		if !strings.Contains(c, part) {
			t.Errorf("the cookie has no %s: %s", part, strings.Replace(c, me.cookie, "…", 1))
		}
	}
	if strings.Contains(c, "Domain") {
		t.Error("the cookie names a domain")
	}
	step := func(body, state, version string) {
		t.Helper()
		want(t, me.do("POST", "/demo/action", body, nil), 202, "")
		a.until(body, func() bool {
			s := me.seat()
			act, _ := s["action"].(map[string]any)
			v, _ := s["version"].(string)
			return act["state"] == state && v == version && s["checked_at"] != nil
		})
	}
	step(`{"action":"deploy","version":"v1"}`, "done", "v1")
	step(`{"action":"deploy","version":"v2"}`, "done", "v2")
	step(`{"action":"deploy","version":"broken"}`, "rolled_back", "v2")
	step(`{"action":"rollback"}`, "done", "v1")
	step(`{"action":"stop"}`, "done", "v1")
	a.until("stopped", func() bool { return me.seat()["container"] == "exited" })
	step(`{"action":"restart"}`, "done", "v1")
	a.until("logs", func() bool { l, _ := me.seat()["lines"].([]any); return len(l) == 1 && l[0] == "serving v1" })
	step(`{"action":"remove"}`, "done", "")
	want(t, me.do("POST", "/demo/action", `{"action":"stop"}`, nil), 409, "nothing_deployed")
	want(t, me.do("POST", "/demo/end", `{}`, nil), 200, "")
	if me.cookie != "" || me.seat() != nil {
		t.Fatal("the session outlived End")
	}
	// Only the tools demo/README.md names.
	allowed := []string{"list_projects", "list_services", "set_entry_image", "deploy_entry", "confirm", "entry_status", "entry_logs", "restart_entry", "rollback_entry", "stop_entry", "remove_entry", "list_hosts", "query_metrics", "host_disk_usage"}
	a.f.mu.Lock()
	defer a.f.mu.Unlock()
	for _, tool := range a.f.tools {
		if !slices.Contains(allowed, tool) {
			t.Errorf("the demo called %s", tool)
		}
	}
	if log := a.logs.String(); strings.Contains(log, "198.51.100") || strings.Contains(log, "access-") || strings.Contains(log, "refresh-") {
		t.Errorf("the log holds an address or a token:\n%s", log)
	}
}

func TestRoutesWithoutASession(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	a.ready()
	for _, cookie := range []string{"", "made-up", strings.Repeat("x", 600)} {
		v := &visitor{a: a, address: "198.51.100.1", cookie: cookie}
		want(t, v.do("POST", "/demo/action", `{"action":"stop"}`, nil), 401, "no_session")
		v.cookie = cookie
		want(t, v.do("POST", "/demo/end", `{}`, nil), 401, "no_session")
		v.cookie = cookie
		if v.seat() != nil {
			t.Fatal("a seat without a session")
		}
	}
	v := &visitor{a: a, address: "198.51.100.1"}
	if r := v.do("GET", "/demo/other", "", nil); r.status != 404 {
		t.Fatalf("an unknown route: %d", r.status)
	}
	if r := v.do("GET", "/demo/connect", "", nil); r.status != 404 {
		t.Fatalf("connect while signed in: %d", r.status)
	}
}

func TestWritesNeedThePagesOwnRequest(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	a.ready()
	me := &visitor{a: a, address: "198.51.100.1"}
	want(t, me.join(), 200, "")
	for name, change := range map[string]func(*http.Request){
		"no header":        func(r *http.Request) { r.Header.Del(csrfHeader) },
		"no origin":        func(r *http.Request) { r.Header.Del("Origin") },
		"a seat's address": func(r *http.Request) { r.Header.Set("Origin", "https://s02.demo.example.com") },
		"same site only":   func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") },
	} {
		for path, body := range map[string]string{"/demo/session": `{"turnstile":"pass"}`, "/demo/action": `{"action":"deploy","version":"v1"}`, "/demo/end": `{}`} {
			t.Run(name+path, func(t *testing.T) { want(t, me.do("POST", path, body, change), 403, "forbidden") })
		}
	}
	if s := me.seat(); s == nil || s["action"] != nil {
		t.Fatalf("a refused write changed the seat: %v", s)
	}
}

func TestOnlyTheListedActions(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	a.ready()
	me := &visitor{a: a, address: "198.51.100.1"}
	want(t, me.join(), 200, "")
	for _, body := range []string{
		``, `[]`, `{}`, `{"action":"run"}`, `{"action":"deploy"}`, `{"action":"deploy","version":"v3"}`, `{"action":"stop","version":"v1"}`,
		`{"action":"deploy","version":"v1","project":"demo-s02"}`, `{"action":"stop","seat":2}`, `{"action":"stop","host_id":"x"}`,
		`{"action":"deploy","version":"v1","image":"docker.io/library/busybox"}`, `{"action":"stop"} {"action":"remove"}`,
		`{"action":"` + strings.Repeat("x", maxBody) + `"}`,
	} {
		want(t, me.do("POST", "/demo/action", body, nil), 400, "bad_request")
	}
	if n := a.bot.called("demo-s02 deploy_entry") + a.bot.called("demo-s01 deploy_entry"); n != 0 {
		t.Fatalf("%d deploys from refused bodies", n)
	}
}

func TestAnotherVisitorsSeat(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	a.ready()
	one, two := &visitor{a: a, address: "198.51.100.1"}, &visitor{a: a, address: "198.51.100.2"}
	want(t, one.join(), 200, "")
	want(t, two.join(), 200, "")
	want(t, one.do("POST", "/demo/action", `{"action":"deploy","version":"v2"}`, nil), 202, "")
	a.until("deployed", func() bool { return one.seat()["version"] == "v2" })
	if s := two.seat(); s["address"] != "https://s02.demo.example.com" || s["version"] != nil {
		t.Fatalf("the second visitor sees %v", s)
	}
	want(t, two.do("POST", "/demo/end", `{}`, nil), 200, "")
	if one.seat()["version"] != "v2" {
		t.Fatal("the second visitor's End touched the first one's seat")
	}
}

func TestLimitsOfSessions(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	a.ready()
	me := &visitor{a: a, address: "198.51.100.1"}
	want(t, me.join(), 200, "")
	first := me.cookie
	want(t, me.join(), 200, "") // a second tab
	if me.cookie != first {
		t.Fatal("a second tab got a new session")
	}
	other := &visitor{a: a, address: "198.51.100.1"}
	want(t, other.join(), 409, "has_seat")
	want(t, me.do("POST", "/demo/end", `{}`, nil), 200, "")
	a.human = errNotHuman
	for range 10 { // failed checks cost nobody a session
		want(t, me.join(), 403, "check_failed")
	}
	a.human = errors.New("no answer")
	want(t, me.join(), 503, "unavailable")
	a.human = nil
	for range testConfig().VisitsDay - 1 {
		want(t, me.join(), 200, "")
		want(t, me.do("POST", "/demo/end", `{}`, nil), 200, "")
	}
	r := me.join()
	want(t, r, 429, "rate_limited")
	if r.header.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
	want(t, (&visitor{a: a, address: "198.51.100.9"}).join(), 200, "")
	// IPv6 counts by /64.
	want(t, (&visitor{a: a, address: "2001:db8::1"}).join(), 200, "")
	want(t, (&visitor{a: a, address: "2001:db8::2"}).join(), 409, "has_seat")
}

func TestThirteenthVisitorAndTheHourlyTotal(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	a.ready()
	var all []*visitor
	for i := range seatCount {
		a.until("a free seat", func() bool { _, free := a.pool.open(); return free })
		v := &visitor{a: a, address: netip.AddrFrom4([4]byte{198, 51, 100, byte(i + 1)}).String()}
		want(t, v.join(), 200, "")
		all = append(all, v)
	}
	late := &visitor{a: a, address: "203.0.113.1"}
	if s := late.do("GET", "/demo/state", "", nil); s.body["open"] != true || s.body["free"] != false {
		t.Fatalf("state when full: %v", s.body)
	}
	want(t, late.join(), 202, "")
	want(t, late.do("POST", "/demo/end", `{}`, nil), 200, "")
	for i := range testConfig().VisitsHour - seatCount {
		v := all[i%seatCount]
		want(t, v.do("POST", "/demo/end", `{}`, nil), 200, "")
		a.until("a free seat", func() bool { _, free := a.pool.open(); return free })
		v.address = netip.AddrFrom4([4]byte{203, 0, 113, byte(i + 10)}).String()
		want(t, v.join(), 200, "")
	}
	want(t, all[0].do("POST", "/demo/end", `{}`, nil), 200, "")
	a.until("a free seat", func() bool { _, free := a.pool.open(); return free })
	want(t, (&visitor{a: a, address: "203.0.113.200"}).join(), 429, "rate_limited")
}

func TestRequestsPerAddress(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	me, other := &visitor{a: a, address: "198.51.100.1"}, &visitor{a: a, address: "198.51.100.2"}
	refused := 0
	for range 2*requestRule.Limit + 1 { // a window may turn meanwhile
		if r := me.do("GET", "/demo/state", "", nil); r.status == 429 {
			refused++
		}
	}
	if refused == 0 {
		t.Fatal("no request was refused")
	}
	if r := other.do("GET", "/demo/state", "", nil); r.status != 200 {
		t.Fatalf("another address: %d", r.status)
	}
	if r := me.do("GET", "/health", "", nil); r.status != 200 {
		t.Fatalf("health: %d", r.status)
	}
}

func TestClosedDemo(t *testing.T) {
	a := newApp(t, fastTiming, func(c *config) { c.Open = false })
	a.until("the sweep runs while closed", func() bool { return a.bot.called("demo-s12 set_entry_image v1") == 1 })
	v := &visitor{a: a, address: "198.51.100.1"}
	if s := v.do("GET", "/demo/state", "", nil); s.body["open"] != false {
		t.Fatalf("state: %v", s.body)
	}
	want(t, v.join(), 503, "closed")
}

func TestRevokedGrantClosesTheDemo(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	a.ready()
	a.f.mu.Lock()
	a.f.access, a.f.refresh = "", ""
	a.f.mu.Unlock()
	me := &visitor{a: a, address: "198.51.100.1"}
	want(t, me.join(), 200, "")
	want(t, me.do("POST", "/demo/action", `{"action":"deploy","version":"v1"}`, nil), 202, "")
	a.until("the line in the log", func() bool { return strings.Contains(a.logs.String(), "was revoked; the demo is closed") })
	if n := strings.Count(a.logs.String(), "was revoked"); n != 1 {
		t.Fatalf("%d lines", n)
	}
	r := me.do("GET", "/demo/connect", "", nil)
	if r.status != 303 || !strings.HasPrefix(r.header.Get("Location"), a.f.URL+"/oauth/authorize?") {
		t.Fatalf("connect after the revocation: %d", r.status)
	}
}

// Whoever finds the demo without a grant may sign in before the account loop
// has noticed the loss; that account must be checked like any other.
func TestAnotherAccountRightAfterTheGrantIsLost(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	a.ready()
	a.f.mu.Lock()
	a.f.access, a.f.refresh = "", ""
	a.f.slugs = []string{"someone-elses"}
	a.f.mu.Unlock()
	me := &visitor{a: a, address: "198.51.100.1"}
	want(t, me.join(), 200, "")
	a.until("the loss", func() bool { return strings.Contains(a.logs.String(), "was revoked") })

	r := me.do("GET", "/demo/connect", "", nil)
	to, err := url.Parse(r.header.Get("Location"))
	if r.status != 303 || err != nil {
		t.Fatalf("connect: %d %v", r.status, err)
	}
	value, _, _ := strings.Cut(strings.TrimPrefix(r.header.Get("Set-Cookie"), connectCookie+"="), ";")
	r = me.do("GET", "/demo/callback?code=good-code&state="+to.Query().Get("state"), "", func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: connectCookie, Value: value})
	})
	if r.status != 200 {
		t.Fatalf("callback: %d", r.status)
	}
	a.until("the other account to be signed out", func() bool {
		a.f.mu.Lock()
		defer a.f.mu.Unlock()
		return a.f.revoked
	})
	want(t, (&visitor{a: a, address: "198.51.100.2"}).join(), 503, "closed")
}

func TestConnectNeedsItsOwnBrowser(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	a.ready()
	g := a.newGrantless()
	v := &visitor{a: g, address: "198.51.100.1"}
	r := v.do("GET", "/demo/connect", "", nil)
	set := r.header.Get("Set-Cookie")
	if r.status != 303 || !strings.HasPrefix(set, connectCookie+"=") || !strings.Contains(set, "SameSite=Lax") {
		t.Fatalf("connect: %d %s", r.status, set)
	}
	to, _ := url.Parse(r.header.Get("Location"))
	state := to.Query().Get("state")
	value, _, _ := strings.Cut(strings.TrimPrefix(set, connectCookie+"="), ";")
	with := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: connectCookie, Value: value}) }
	if r := v.do("GET", "/demo/callback?code=good-code&state="+state, "", nil); r.status != 400 {
		t.Fatalf("without the cookie: %d", r.status)
	}
	if r := v.do("GET", "/demo/callback?code=good-code&state=other", "", with); r.status != 400 {
		t.Fatalf("another state: %d", r.status)
	}
	if r := v.do("GET", "/demo/callback?error=access_denied&state="+state, "", with); r.status != 400 {
		t.Fatalf("denied: %d", r.status)
	}
	if r := v.do("GET", "/demo/callback?code=good-code&state="+state, "", with); r.status != 200 {
		t.Fatalf("the sign-in: %d", r.status)
	}
}

// newGrantless is a second app at the same Deploybot that nobody signed in.
func (a *app) newGrantless() *app {
	cfg := hosted(a.t, a.f)
	cfg.Proxies = a.pool.cfg.Proxies
	g, err := openGrant(cfg, quiet)
	if err != nil {
		a.t.Fatal(err)
	}
	chat, asks, err := newChats(cfg, nil, testBudget(a.t, cfg), nil, quiet)
	if err != nil {
		a.t.Fatal(err)
	}
	srv, err := newServer(cfg, newPool(cfg, newDeploybot(cfg, g), fastTiming, quiet), g, nil, func() {}, chat, asks, nil, newMachine(nil, fastMachineTiming, nil, quiet), quiet)
	if err != nil {
		a.t.Fatal(err)
	}
	return &app{t: a.t, web: srv.handler()}
}

func TestHeaders(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	v := &visitor{a: a, address: "198.51.100.1"}
	page := v.do("GET", "/", "", nil)
	if page.status != 200 || page.header.Get("Content-Security-Policy") != headerCSP || page.header.Get("X-Frame-Options") != "DENY" || page.header.Get("Referrer-Policy") != "same-origin" {
		t.Fatalf("page: %d %v", page.status, page.header)
	}
	if got := v.do("GET", "/demo/state", "", nil).header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("state is cached: %q", got)
	}
}

func TestHumanCheck(t *testing.T) {
	var answer string
	status := http.StatusOK
	var sent url.Values
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		sent = r.PostForm
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer cf.Close()
	check := newTurnstile(testConfig())
	check.url = cf.URL
	for _, tt := range []struct {
		name, answer string
		status       int
		ok, err      bool
	}{
		{"pass", `{"success":true,"hostname":"demo.example.com","action":"demo"}`, 200, true, false},
		{"fail", `{"success":false,"error-codes":["timeout-or-duplicate"]}`, 200, false, false},
		{"another site's pass", `{"success":true,"hostname":"other.example.com","action":"demo"}`, 200, false, false},
		{"another widget's pass", `{"success":true,"hostname":"demo.example.com","action":"login"}`, 200, false, false},
		{"not JSON", `<html>`, 200, false, true},
		{"trouble", `{"success":true,"hostname":"demo.example.com","action":"demo"}`, 500, false, true},
	} {
		answer, status = tt.answer, tt.status
		ok, err := check.human(context.Background(), "token", turnstileAction)
		if ok != tt.ok || (err != nil) != tt.err {
			t.Errorf("%s: %v %v", tt.name, ok, err)
		}
	}
	if sent.Get("secret") != "turnstile-test" || sent.Get("response") != "token" || len(sent) != 2 {
		t.Errorf("sent %v", sent)
	}
	sent = nil
	if ok, err := check.human(context.Background(), strings.Repeat("x", maxHumanToken+1), turnstileAction); ok || err != nil || sent != nil {
		t.Error("a token that is too long was asked about")
	}
}
