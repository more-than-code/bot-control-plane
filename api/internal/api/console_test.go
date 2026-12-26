package api

// api-v1 v1.65: the console served by the API (docs/spec-console-embedded.md).

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/auth/googletest"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/consoleui"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/internal/testuser"
)

const (
	testConsoleOrigin = "https://console.example.test"
	testConsoleHost   = "console.example.test"
	testAPIHost       = "api.example.test"
)

type consoleKit struct {
	t   *testing.T
	mem *memstore.Mem
	srv *Server
	h   http.Handler
	now time.Time
}

func newConsoleKit(t *testing.T, embed bool) *consoleKit {
	t.Helper()
	mem := memstore.New()
	k := &consoleKit{t: t, mem: mem, now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	clk := func() time.Time { return k.now }
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.Config{
		GoogleClientID:     "dummy-google-client-id",
		GoogleClientSecret: "dummy-google-client-secret",
		GoogleIssuer:       "https://accounts.google.com",
		OAuthRedirectURIs:  []string{testConsoleOrigin + "/auth/google/callback"},
		ConsoleOrigin:      testConsoleOrigin,
		AgentWSURL:         "ws://127.0.0.1/agent/v1/ws",
	}
	k.srv = &Server{
		Store:         mem,
		Auth:          auth.New(mem, cfg, clk),
		Audit:         audit.Writer{Store: mem, Log: log, Now: clk},
		AgentWSURL:    cfg.AgentWSURL,
		ConsoleOrigin: testConsoleOrigin + "/",
		ConsoleEmbed:  embed,
		ConsoleFiles: fstest.MapFS{
			"200.html":                    {Data: []byte("<!doctype html><title>Deploybot</title>")},
			"_app/immutable/entry.abc.js": {Data: []byte("export{}")},
			"favicon.png":                 {Data: []byte("png")},
			".gitignore":                  {Data: []byte("secret-ish")},
			"_app/.hidden":                {Data: []byte("hidden")},
		},
		Log: log,
		Now: clk,
	}
	k.h = k.srv.Handler()
	return k
}

func (k *consoleKit) session(kind string) (store.User, string) {
	k.t.Helper()
	u, err := testuser.Google(context.Background(), k.mem, testuser.Person{
		Subject: uuid.NewString(), Email: uuid.NewString() + "@example.test", Name: "Test", At: k.now,
	})
	if err != nil {
		k.t.Fatal(err)
	}
	plain, hash, err := secret.NewToken()
	if err != nil {
		k.t.Fatal(err)
	}
	if _, err := k.mem.CreateSession(context.Background(), u.ID, hash, kind, k.now.Add(time.Hour), k.now); err != nil {
		k.t.Fatal(err)
	}
	return u, plain
}

type reqOpt func(*http.Request)

func onHost(host string) reqOpt { return func(r *http.Request) { r.Host = host } }
func withCookie(name, v string) reqOpt {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: name, Value: v}) }
}
func withHeader(k, v string) reqOpt { return func(r *http.Request) { r.Header.Set(k, v) } }

// csrfOK sets the three things a console fetch sends.
func csrfOK() reqOpt {
	return func(r *http.Request) {
		r.Header.Set(ConsoleCSRFHeader, "1")
		r.Header.Set("Origin", testConsoleOrigin)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
	}
}

func (k *consoleKit) do(method, target, body string, opts ...reqOpt) *httptest.ResponseRecorder {
	k.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rd)
	req.Host = testConsoleHost
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, o := range opts {
		o(req)
	}
	rec := httptest.NewRecorder()
	k.h.ServeHTTP(rec, req)
	return rec
}

func cookieFrom(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestConsoleCookieSession(t *testing.T) {
	k := newConsoleKit(t, true)
	_, tok := k.session(store.KindConsole)

	if rec := k.do("GET", "/v1/me", "", withCookie(sessionCookie, tok)); rec.Code != http.StatusOK {
		t.Fatalf("cookie on the console host: %d %s", rec.Code, rec.Body.String())
	}
	// Another host never reads the cookie.
	if rec := k.do("GET", "/v1/me", "", onHost(testAPIHost), withCookie(sessionCookie, tok)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("cookie on the API host: %d", rec.Code)
	}
	// A header wins over the cookie, even a bad one.
	if rec := k.do("GET", "/v1/me", "", withCookie(sessionCookie, tok), withHeader("Authorization", "Bearer nope-nope-nope-nope")); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad header with a good cookie: %d", rec.Code)
	}
	// The bearer still works on the console host.
	if rec := k.do("GET", "/v1/me", "", withHeader("Authorization", "Bearer "+tok)); rec.Code != http.StatusOK {
		t.Fatalf("bearer on the console host: %d", rec.Code)
	}
	// A cookie holding a delegated (MCP) token is not a console session.
	_, delegated := k.session(store.KindDelegated)
	if rec := k.do("GET", "/v1/me", "", withCookie(sessionCookie, delegated)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("delegated token in the cookie: %d", rec.Code)
	}
	// Embed off: no cookie sessions anywhere.
	off := newConsoleKit(t, false)
	_, offTok := off.session(store.KindConsole)
	if rec := off.do("GET", "/v1/me", "", withCookie(sessionCookie, offTok)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("embed off: %d", rec.Code)
	}
}

func TestConsoleCSRF(t *testing.T) {
	k := newConsoleKit(t, true)
	user, tok := k.session(store.KindConsole)
	const target = "/v1/me/notifications/read"
	const body = `{"all":true}`
	cases := map[string][]reqOpt{
		"no header":       {withHeader("Origin", testConsoleOrigin), withHeader("Sec-Fetch-Site", "same-origin")},
		"header 0":        {withHeader(ConsoleCSRFHeader, "0"), withHeader("Origin", testConsoleOrigin)},
		"no origin":       {withHeader(ConsoleCSRFHeader, "1")},
		"null origin":     {withHeader(ConsoleCSRFHeader, "1"), withHeader("Origin", "null")},
		"other origin":    {withHeader(ConsoleCSRFHeader, "1"), withHeader("Origin", "https://evil.example")},
		"api origin":      {withHeader(ConsoleCSRFHeader, "1"), withHeader("Origin", "https://"+testAPIHost)},
		"cross-site":      {csrfOK(), withHeader("Sec-Fetch-Site", "cross-site")},
		"same-site":       {csrfOK(), withHeader("Sec-Fetch-Site", "same-site")},
		"user navigation": {csrfOK(), withHeader("Sec-Fetch-Site", "none")},
	}
	for name, opts := range cases {
		opts = append(opts, withCookie(sessionCookie, tok))
		rec := k.do("POST", target, body, opts...)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	rows := 0
	for _, row := range k.mem.AllAudits() {
		if row.Action != audit.ActionConsoleCSRFDenied {
			continue
		}
		rows++
		var detail map[string]any
		_ = json.Unmarshal(row.Detail, &detail)
		if row.Decision != audit.DecisionDenied || row.Via != audit.ViaConsole || row.ActorUserID == nil || *row.ActorUserID != user.ID ||
			detail["route"] != "POST "+target {
			t.Fatalf("audit row: %+v", row)
		}
	}
	if rows != len(cases) {
		t.Fatalf("audit rows: %d, want %d", rows, len(cases))
	}
	// A refused write changed nothing and the right one goes through.
	if rec := k.do("POST", target, body, csrfOK(), withCookie(sessionCookie, tok)); rec.Code != http.StatusOK {
		t.Fatalf("allowed write: %d %s", rec.Code, rec.Body.String())
	}
	// Without Sec-Fetch-Site (older browsers) header and Origin suffice.
	if rec := k.do("POST", target, body, withHeader(ConsoleCSRFHeader, "1"), withHeader("Origin", "HTTPS://Console.Example.Test"), withCookie(sessionCookie, tok)); rec.Code != http.StatusOK {
		t.Fatalf("no Sec-Fetch-Site: %d %s", rec.Code, rec.Body.String())
	}
	// Reads need no CSRF header.
	if rec := k.do("GET", "/v1/me/notifications", "", withCookie(sessionCookie, tok)); rec.Code != http.StatusOK {
		t.Fatalf("cookie read: %d", rec.Code)
	}
	// A bearer write is not a cookie write: no CSRF rule.
	if rec := k.do("POST", target, body, withHeader("Authorization", "Bearer "+tok)); rec.Code != http.StatusOK {
		t.Fatalf("bearer write: %d %s", rec.Code, rec.Body.String())
	}
}

// withGoogle puts a fake Google behind the kit's sign-in.
func (k *consoleKit) withGoogle() *googletest.Google {
	k.t.Helper()
	clk := func() time.Time { return k.now }
	g := googletest.New(k.t, clk)
	accounts := k.srv.Auth.Accounts()
	k.srv.Auth = auth.New(k.mem, config.Config{
		GoogleClientID: googletest.ClientID, GoogleClientSecret: "dummy-google-client-secret", GoogleIssuer: g.URL,
		ConsoleOrigin: testConsoleOrigin, OAuthRedirectURIs: []string{testConsoleOrigin + "/auth/google/callback"},
	}, clk)
	k.srv.Auth.SetHTTPClient(g.Client())
	k.srv.Auth.SetAccounts(accounts)
	k.h = k.srv.Handler()
	return g
}

// toGoogle starts a sign-in and returns Google's URL and the state cookie.
func (k *consoleKit) toGoogle(body string) (string, reqOpt) {
	k.t.Helper()
	rec := k.do("POST", "/auth/signin", body, csrfOK())
	var env struct {
		Payload map[string]string `json:"payload"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || rec.Code != 200 || len(env.Payload) != 1 || env.Payload["authorize_url"] == "" {
		k.t.Fatalf("signin: %d %s", rec.Code, rec.Body)
	}
	return env.Payload["authorize_url"], stateCookie(k.t, rec)
}

func stateCookie(t *testing.T, rec *httptest.ResponseRecorder) reqOpt {
	t.Helper()
	return stateCookieOf(t, rec, googleCookie)
}

func stateCookieOf(t *testing.T, rec *httptest.ResponseRecorder, name string) reqOpt {
	t.Helper()
	c := cookieFrom(rec, name)
	if c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge != 600 {
		t.Fatalf("state cookie %+v", c)
	}
	return withCookie(c.Name, c.Value)
}

const (
	googleCookie = "__Host-bot_google"
	callbackPath = "/auth/google/callback?"
)

func TestConsoleSignIn(t *testing.T) {
	k := newConsoleKit(t, true)
	g := k.withGoogle()
	if rec := k.do("POST", "/auth/signin", `{"next":"/hosts"}`); rec.Code != http.StatusForbidden || cookieFrom(rec, googleCookie) != nil {
		t.Fatalf("no CSRF header: %d", rec.Code)
	}
	// An anonymous refusal writes no audit row (review of #59).
	if n := countAction(k.mem.AllAudits(), audit.ActionConsoleCSRFDenied); n != 0 {
		t.Fatalf("anonymous refusal audited: %d", n)
	}
	// An unsafe next becomes /projects, and an empty body is fine.
	for body, want := range map[string]string{
		`{"next":"/hosts?x=1"}`:                 "/hosts?x=1",
		`{"next":"//evil.example"}`:             defaultNext,
		`{"next":"/hosts","provider":"google"}`: "/hosts",
		"":                                      defaultNext,
	} {
		to, cookie := k.toGoogle(body)
		rec := k.do("GET", callbackPath+g.Approve(to, googletest.Person{Subject: "g-1", Email: "ann@example.test"}), "", cookie)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
			t.Fatalf("%s: %d %q", body, rec.Code, rec.Header().Get("Location"))
		}
	}
	if rec := k.do("POST", "/auth/signin", `{"provider":"gitlab"}`, csrfOK()); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown provider: %d", rec.Code)
	}
	if rec := k.do("POST", "/auth/signin", `{"provider":"github"}`, csrfOK()); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("a provider that is off: %d", rec.Code)
	}
	// A start failure is a fixed message.
	g.Close()
	k.srv.Auth = auth.New(k.mem, config.Config{}, k.srv.Now)
	if rec := k.do("POST", "/auth/signin", "", csrfOK()); rec.Code != http.StatusServiceUnavailable || cookieFrom(rec, googleCookie) != nil {
		t.Fatalf("start failure: %d", rec.Code)
	}
}

func TestConsoleGoogleCallback(t *testing.T) {
	k := newConsoleKit(t, true)
	g := k.withGoogle()
	ann := googletest.Person{Subject: "g-1", Email: "ann@example.test"}
	refused := func(name string, rec *httptest.ResponseRecorder, status int) {
		t.Helper()
		if rec.Code != status || cookieFrom(rec, sessionCookie) != nil {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	to, cookie := k.toGoogle(`{"next":"/hosts?tab=a"}`)
	_, other := k.toGoogle("")
	query := g.Approve(to, ann)
	refused("no cookie", k.do("GET", callbackPath+query, ""), 400)
	refused("wrong state", k.do("GET", callbackPath+query, "", other), 400)
	refused("broken value", k.do("GET", callbackPath+query, "", withCookie(googleCookie, "x")), 400)
	refused("declined", k.do("GET", callbackPath+"error=access_denied&"+query, "", cookie), 400)
	if n := len(k.mem.AllAudits()); n != 0 {
		t.Fatalf("%d audit rows before anyone signed in", n)
	}

	rec := k.do("GET", callbackPath+query, "", cookie)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/hosts?tab=a" {
		t.Fatalf("success: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	sc := cookieFrom(rec, sessionCookie)
	if sc == nil || sc.Value == "" || !sc.HttpOnly || !sc.Secure || sc.SameSite != http.SameSiteLaxMode || sc.MaxAge != sessionMaxAge || sc.Path != "/" {
		t.Fatalf("session cookie %+v", sc)
	}
	if rec := k.do("GET", "/v1/me", "", withCookie(sessionCookie, sc.Value)); rec.Code != 200 {
		t.Fatalf("me %d", rec.Code)
	}
	if oc := cookieFrom(rec, googleCookie); oc == nil || oc.MaxAge >= 0 {
		t.Fatalf("state cookie not cleared: %+v", oc)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("callback is cacheable")
	}
	if n := countAction(k.mem.AllAudits(), audit.ActionSignIn); n != 1 {
		t.Fatalf("sign_in audits: %d", n)
	}
	refused("the same code again", k.do("GET", callbackPath+query, "", cookie), 503)

	to, cookie = k.toGoogle("")
	rec = k.do("GET", callbackPath+g.Approve(to, googletest.Person{Subject: "g-2", Email: "bob@example.test", Unverified: true}), "", cookie)
	refused("unverified", rec, 303)
	if to := rec.Header().Get("Location"); to != "/signin?error=identity_unverified" {
		t.Fatalf("unverified goes to %q", to)
	}
}

func TestConsoleSignOut(t *testing.T) {
	k := newConsoleKit(t, true)
	_, tok := k.session(store.KindConsole)
	if rec := k.do("POST", "/auth/signout", "", withCookie(sessionCookie, tok)); rec.Code != http.StatusForbidden {
		t.Fatalf("no CSRF header: %d", rec.Code)
	}
	if rec := k.do("GET", "/v1/me", "", withCookie(sessionCookie, tok)); rec.Code != http.StatusOK {
		t.Fatal("refused sign-out ended the session")
	}
	rec := k.do("POST", "/auth/signout", "", csrfOK(), withCookie(sessionCookie, tok))
	if rec.Code != http.StatusOK {
		t.Fatalf("signout: %d %s", rec.Code, rec.Body.String())
	}
	if c := cookieFrom(rec, sessionCookie); c == nil || c.MaxAge >= 0 || c.Value != "" {
		t.Fatalf("cookie not cleared: %+v", c)
	}
	if rec := k.do("GET", "/v1/me", "", withCookie(sessionCookie, tok)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("session still live: %d", rec.Code)
	}
	// A dead or missing cookie still clears.
	for _, opts := range [][]reqOpt{{csrfOK(), withCookie(sessionCookie, tok)}, {csrfOK()}} {
		if rec := k.do("POST", "/auth/signout", "", opts...); rec.Code != http.StatusOK || cookieFrom(rec, sessionCookie) == nil {
			t.Fatalf("dead cookie: %d", rec.Code)
		}
	}
}

func TestConsoleFiles(t *testing.T) {
	k := newConsoleKit(t, true)
	page := func(rec *httptest.ResponseRecorder, what string) {
		t.Helper()
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<title>Deploybot</title>") {
			t.Fatalf("%s: %d %s", what, rec.Code, rec.Body.String())
		}
		h := rec.Header()
		if h.Get("Cache-Control") != "no-store" || h.Get("Content-Type") != "text/html; charset=utf-8" ||
			!strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Fatalf("%s headers: %v", what, h)
		}
	}
	for _, p := range []string{"/", "/projects", "/projects/abc?tab=settings", "/signin", "/.gitignore", "/_app", "/oauth/consent?request=abc"} {
		rec := k.do("GET", p, "")
		page(rec, p)
		if strings.Contains(rec.Body.String(), "secret-ish") {
			t.Fatalf("%s served a dot file", p)
		}
		h := rec.Header()
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" || h.Get("Referrer-Policy") != "same-origin" {
			t.Fatalf("%s security headers: %v", p, h)
		}
	}
	// The mux cleans dot segments with a redirect on the same site.
	if rec := k.do("GET", "/../../etc/passwd", ""); rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != "/etc/passwd" {
		t.Fatalf("dot segments: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec := k.do("GET", "/_app/immutable/entry.abc.js", "")
	if rec.Code != http.StatusOK || rec.Body.String() != "export{}" ||
		rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		rec.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("immutable file: %d %v", rec.Code, rec.Header())
	}
	rec = k.do("GET", "/favicon.png", "")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("root file: %d %v", rec.Code, rec.Header())
	}
	for _, p := range []string{"/_app/immutable/missing.js", "/_app/.hidden", "/_app/version.json"} {
		if rec := k.do("GET", p, ""); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d", p, rec.Code)
		}
	}
	if rec := k.do("HEAD", "/projects", ""); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD: %d", rec.Code)
	}
	if rec := k.do("POST", "/projects", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST page: %d", rec.Code)
	}
	// The API host is unchanged: no console there.
	if rec := k.do("GET", "/projects", "", onHost(testAPIHost)); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "Deploybot</title>") {
		t.Fatalf("API host: %d", rec.Code)
	}
	if rec := k.do("GET", "/health", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok"`) {
		t.Fatalf("health on the console host: %d", rec.Code)
	}
	// The rest of /oauth/ on the console host is the API, never the page.
	for _, p := range []string{"/oauth/authorize", "/oauth/consent/x", "/oauth/nope"} {
		if rec := k.do("GET", p, ""); strings.Contains(rec.Body.String(), "<title>Deploybot</title>") {
			t.Fatalf("%s fell through to the page: %d", p, rec.Code)
		}
	}
	if rec := k.do("POST", "/oauth/consent", ""); strings.Contains(rec.Body.String(), "<title>Deploybot</title>") {
		t.Fatalf("POST /oauth/consent served the page: %d", rec.Code)
	}
	// /v1 on the console host is the API, never the page.
	if rec := k.do("GET", "/v1/nope", ""); rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "<title>") {
		t.Fatalf("/v1 fell through to the page: %d", rec.Code)
	}
}

// The embedded files are the placeholder in git, or the console build after
// scripts/build-console-embed.sh (a release build).
func TestConsoleEmbeddedPlaceholder(t *testing.T) {
	k := newConsoleKit(t, true)
	k.srv.ConsoleFiles = consoleui.Files()
	rec := k.do("GET", "/projects", "")
	if _, err := fs.Stat(consoleui.Files(), "200.html"); err == nil {
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "/_app/immutable/") {
			t.Fatalf("console build: %d %s", rec.Code, rec.Body.String())
		}
		return
	}
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "not built into this binary") {
		t.Fatalf("placeholder: %d %s", rec.Code, rec.Body.String())
	}
}

func TestSafeNext(t *testing.T) {
	const invite = "abcdefghijABCDEFGHIJ0123456789_-abcdefghijk"
	if len(invite) != 43 {
		t.Fatal("invite fixture length")
	}
	good := map[string]string{
		"/services?host=pi1":         "/services?host=pi1",
		"/foo/../../etc":             "/etc",
		"/@evil.com":                 "/@evil.com",
		"/account/apps":              "/account/apps",
		"/invite/" + invite:          "/invite/" + invite,
		"/connect/abc":               "/connect/abc",
		"/oauth/consent?request=abc": "/oauth/consent?request=abc",
		"/hosts#frag":                "/hosts",
	}
	for in, want := range good {
		if got := safeNext(in); got != want {
			t.Fatalf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
	for _, hostile := range []string{
		"//evil.com", `/\evil.com`, `/\/evil.com`, "/%2f%2fevil.com", "/%252f%252fevil.com", "https://evil.com",
		"javascript:alert(1)", "/\t/evil", "/signin", "/signin?next=/", "/signout", "/auth/google/callback",
		"", "/invite/" + invite[:42], "/invite/" + invite + "a", "/invite/" + invite + "?next=/projects",
		"/invite/" + invite + "#fragment", "/invite/" + invite + "/extra", "/invite/" + invite[:42] + "+",
		"//evil.com/invite/" + invite, "/%zz", strings.Repeat("/a", 1025),
	} {
		if got := safeNext(hostile); got != defaultNext {
			t.Fatalf("safeNext(%q) = %q", hostile, got)
		}
	}
}

// DD tb70: a setup request's approve and decline take the console's CSRF
// check like every cookie write; without it the route never runs.
func TestConsoleCSRFSetupRequest(t *testing.T) {
	k := newConsoleKit(t, true)
	_, tok := k.session(store.KindConsole)
	id := strings.Repeat("A", 43)
	for _, action := range []string{"approve", "decline"} {
		target := "/v1/setup-requests/" + id + "/" + action
		if rec := k.do("POST", target, `{"steps":[]}`, withHeader("Origin", testConsoleOrigin), withCookie(sessionCookie, tok)); rec.Code != http.StatusForbidden {
			t.Fatalf("%s without the header: %d %s", action, rec.Code, rec.Body.String())
		}
		// With it, the route runs (and finds no such request).
		if rec := k.do("POST", target, `{"steps":[]}`, csrfOK(), withCookie(sessionCookie, tok)); rec.Code != http.StatusNotFound {
			t.Fatalf("%s with the header: %d %s", action, rec.Code, rec.Body.String())
		}
	}
}

// So do a removal request's (api-v1 v1.101).
func TestConsoleCSRFRemovalRequest(t *testing.T) {
	k := newConsoleKit(t, true)
	_, tok := k.session(store.KindConsole)
	for _, action := range []string{"approve", "decline"} {
		target := "/v1/removal-requests/" + strings.Repeat("A", 43) + "/" + action
		if rec := k.do("POST", target, `{"items":[]}`, withHeader("Origin", testConsoleOrigin), withCookie(sessionCookie, tok)); rec.Code != http.StatusForbidden {
			t.Fatalf("%s without the header: %d %s", action, rec.Code, rec.Body.String())
		}
		if rec := k.do("POST", target, `{"items":[]}`, csrfOK(), withCookie(sessionCookie, tok)); rec.Code != http.StatusNotFound {
			t.Fatalf("%s with the header: %d %s", action, rec.Code, rec.Body.String())
		}
	}
}

// So do a host approval request's (api-v1 v1.104).
func TestConsoleCSRFHostApproval(t *testing.T) {
	k := newConsoleKit(t, true)
	k.srv.EnrollApproval = true
	_, tok := k.session(store.KindConsole)
	for _, action := range []string{"approve", "decline"} {
		target := "/v1/host-approval-requests/" + strings.Repeat("A", 43) + "/" + action
		if rec := k.do("POST", target, `{"codes":["BCDF-GHJK"]}`, withHeader("Origin", testConsoleOrigin), withCookie(sessionCookie, tok)); rec.Code != http.StatusForbidden {
			t.Fatalf("%s without the header: %d %s", action, rec.Code, rec.Body.String())
		}
		if rec := k.do("POST", target, `{"codes":["BCDF-GHJK"]}`, csrfOK(), withCookie(sessionCookie, tok)); rec.Code != http.StatusNotFound {
			t.Fatalf("%s with the header: %d %s", action, rec.Code, rec.Body.String())
		}
	}
}

// A copy request's Approve and Decline are cookie writes under the CSRF rule
// (api-v1 v1.90 rule 7).
func TestConsoleCSRFCopyRequest(t *testing.T) {
	k := newConsoleKit(t, true)
	_, tok := k.session(store.KindConsole)
	for _, action := range []string{"approve", "decline"} {
		target := "/v1/copy-requests/" + strings.Repeat("A", 43) + "/" + action
		if rec := k.do("POST", target, `{"keys":["A"]}`, withHeader("Origin", testConsoleOrigin), withCookie(sessionCookie, tok)); rec.Code != http.StatusForbidden {
			t.Fatalf("%s without the header: %d %s", action, rec.Code, rec.Body.String())
		}
		if rec := k.do("POST", target, `{"keys":["A"]}`, csrfOK(), withCookie(sessionCookie, tok)); rec.Code != http.StatusNotFound {
			t.Fatalf("%s with the header: %d %s", action, rec.Code, rec.Body.String())
		}
	}
}

// The enrol approval and denial are cookie writes like any other: without
// the CSRF header and a console Origin they are refused before the handler
// (DD q0qn).
func TestConsoleCSRFEnrollDecisions(t *testing.T) {
	k := newConsoleKit(t, true)
	_, tok := k.session(store.KindConsole)
	for _, target := range []string{"/v1/enroll-requests/BCDF-GHJK/approve", "/v1/enroll-requests/BCDF-GHJK/deny"} {
		for name, opts := range map[string][]reqOpt{
			"no header":    {withHeader("Origin", testConsoleOrigin), withHeader("Sec-Fetch-Site", "same-origin")},
			"other origin": {withHeader(ConsoleCSRFHeader, "1"), withHeader("Origin", "https://evil.example")},
			"cross-site":   {csrfOK(), withHeader("Sec-Fetch-Site", "cross-site")},
		} {
			opts = append(opts, withCookie(sessionCookie, tok))
			if rec := k.do("POST", target, `{"org_id":"00000000-0000-0000-0000-000000000000"}`, opts...); rec.Code != http.StatusForbidden {
				t.Fatalf("%s %s: %d %s", target, name, rec.Code, rec.Body.String())
			}
		}
		// With the CSRF rule met the request reaches the handler (no such code).
		if rec := k.do("POST", target, `{"org_id":"00000000-0000-0000-0000-000000000000"}`, csrfOK(), withCookie(sessionCookie, tok)); rec.Code == http.StatusForbidden {
			t.Fatalf("%s allowed: %d %s", target, rec.Code, rec.Body.String())
		}
	}
}
