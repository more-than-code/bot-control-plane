package api

// api-v1 v1.84: email sign-up and sign-in (docs/spec-email-sign-in.md).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/auth/googletest"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kit "github.com/more-than-code/product-kit/server/account"
	"github.com/more-than-code/product-kit/server/humancheck"
	"github.com/more-than-code/product-kit/server/humancheck/humanchecktest"
	"github.com/more-than-code/product-kit/server/mail/mailtest"
)

const accountPass = "correct horse battery"

type accountKit struct {
	*consoleKit
	mail *mailtest.Recorder
}

// newAccountKit is the console with email sign-in on.
func newAccountKit(t *testing.T) *accountKit {
	t.Helper()
	return newCheckedAccountKit(t, nil)
}

// newCheckedAccountKit also asks for a person on a busy day.
func newCheckedAccountKit(t *testing.T, check *account.HumanCheck) *accountKit {
	t.Helper()
	k := &accountKit{consoleKit: newConsoleKit(t, true), mail: &mailtest.Recorder{}}
	svc, err := account.New(account.Options{
		Store: k.mem, Audit: k.srv.Audit, Log: k.srv.Log, Now: k.srv.Now,
		Mail: &account.Mail{Sender: k.mail, Origin: testConsoleOrigin, Salt: []byte("0123456789abcdef"), HumanCheck: check},
	})
	if err != nil {
		t.Fatal(err)
	}
	k.srv.Auth.SetAccounts(svc)
	return k
}

type accountAnswer struct {
	status  int
	code    string
	payload map[string]any
	rec     *httptest.ResponseRecorder
}

func (k *accountKit) post(path string, body any, opts ...reqOpt) accountAnswer {
	k.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		k.t.Fatal(err)
	}
	rec := k.do("POST", path, string(raw), append([]reqOpt{csrfOK()}, opts...)...)
	var env struct {
		Code    string         `json:"code"`
		Payload map[string]any `json:"payload"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		k.t.Fatalf("%s: %s", path, rec.Body)
	}
	return accountAnswer{rec.Code, env.Code, env.Payload, rec}
}

func (k *accountKit) want(a accountAnswer, status int, code string) accountAnswer {
	k.t.Helper()
	if a.status != status || a.code != code {
		k.t.Fatalf("got %d %s, want %d %s: %s", a.status, a.code, status, code, a.rec.Body)
	}
	return a
}

var accountLinkRE = regexp.MustCompile(`#(dbl_\S+)`)

func (k *accountKit) mailed() string {
	k.t.Helper()
	k.srv.Auth.Accounts().Wait()
	m, ok := k.mail.Last()
	if !ok {
		k.t.Fatal("no mail")
	}
	return accountLinkRE.FindStringSubmatch(m.Text)[1]
}

type m = map[string]string

// signUp registers and confirms email, and returns the session cookie value.
func (k *accountKit) signUp(email string) string {
	k.t.Helper()
	k.want(k.post("/auth/register", m{"email": email, "name": "Ann"}), 200, "ok")
	a := k.want(k.post("/auth/verify", m{"token": k.mailed(), "password": accountPass}), 200, "ok")
	return k.sessionOf(a)
}

func (k *accountKit) sessionOf(a accountAnswer) string {
	k.t.Helper()
	c := cookieFrom(a.rec, sessionCookie)
	if c == nil || c.Value == "" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge != sessionMaxAge {
		k.t.Fatalf("session cookie %+v", c)
	}
	return c.Value
}

func (k *accountKit) signedInAs(cookie string) int {
	return k.do("GET", "/v1/me", "", withCookie(sessionCookie, cookie)).Code
}

func TestAccountSignUpAndSignIn(t *testing.T) {
	k := newAccountKit(t)
	a := k.want(k.post("/auth/register", m{"email": "Ann@Example.com", "name": "Ann"}), 200, "ok")
	if len(a.payload) != 0 || cookieFrom(a.rec, sessionCookie) != nil {
		t.Fatalf("register answered %s", a.rec.Body)
	}
	tok := k.mailed()
	if a = k.want(k.post("/auth/verify/inspect", m{"token": tok}), 200, "ok"); a.payload["email"] != "ann@example.com" || len(a.payload) != 1 {
		t.Fatalf("inspect %v", a.payload)
	}
	k.want(k.post("/auth/verify", m{"token": tok, "password": "short"}), 400, "weak_password")
	a = k.want(k.post("/auth/verify", m{"token": tok, "password": accountPass}), 200, "ok")
	if a.payload["next"] != defaultNext {
		t.Fatalf("verify %v", a.payload)
	}
	if a.rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("the answer that opens a session is cacheable")
	}
	first := k.sessionOf(a)
	if code := k.signedInAs(first); code != 200 {
		t.Fatalf("me %d", code)
	}
	k.want(k.post("/auth/verify", m{"token": tok, "password": accountPass}), 401, "invalid_token")

	k.want(k.post("/auth/signin/password", m{"email": "ann@example.com", "password": "wrong password"}), 401, "invalid_credentials")
	k.want(k.post("/auth/signin/password", m{"email": "nobody@example.com", "password": accountPass}), 401, "invalid_credentials")
	for next, want := range (m{"/hosts?x=1": "/hosts?x=1", "//evil.example": defaultNext, "": defaultNext}) {
		a = k.want(k.post("/auth/signin/password", m{"email": "ann@example.com", "password": accountPass, "next": next}), 200, "ok")
		if a.payload["next"] != want {
			t.Fatalf("next %q became %v", next, a.payload["next"])
		}
	}
	if k.sessionOf(a) == first {
		t.Fatal("a sign-in reused the old session")
	}
	n := 0
	for _, r := range k.mem.AllAudits() {
		if r.Action == audit.ActionSignIn && strings.Contains(string(r.Detail), `"password"`) {
			n++
		}
	}
	if n != 4 { // the confirm and three sign-ins
		t.Fatalf("%d sign_in audits", n)
	}
}

func TestAccountResetSignsOutEverywhere(t *testing.T) {
	k := newAccountKit(t)
	cookie := k.signUp("ann@example.com")
	k.want(k.post("/auth/forgot", m{"email": "ann@example.com"}), 200, "ok")
	tok := k.mailed()
	if a := k.want(k.post("/auth/reset/inspect", m{"token": tok}), 200, "ok"); a.payload["email"] != "ann@example.com" {
		t.Fatalf("inspect %v", a.payload)
	}
	a := k.want(k.post("/auth/reset", m{"token": tok, "password": "another good one"}), 200, "ok")
	if cookieFrom(a.rec, sessionCookie) != nil {
		t.Fatal("a reset signed someone in")
	}
	if code := k.signedInAs(cookie); code != 401 {
		t.Fatalf("the old session still works: %d", code)
	}
	k.want(k.post("/auth/signin/password", m{"email": "ann@example.com", "password": accountPass}), 401, "invalid_credentials")
	cookie = k.sessionOf(k.want(k.post("/auth/signin/password", m{"email": "ann@example.com", "password": "another good one"}), 200, "ok"))
	k.want(k.post("/auth/reset", m{"token": tok, "password": "another good one"}), 401, "invalid_token")

	// The bell tells the owner, and a Google link to the account too.
	if _, err := k.srv.Auth.Accounts().SignInWithIdentity(context.Background(), kit.Identity{
		Provider: "google", Subject: "g-1", Email: "ann@example.com", EmailVerified: true, HostsMailbox: true, Label: "ann@example.com",
	}); err != nil {
		t.Fatal(err)
	}
	rec := k.do("GET", "/v1/me/notifications", "", withCookie(sessionCookie, cookie))
	var got struct {
		Payload notificationsWire `json:"payload"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, it := range got.Payload.Items {
		kinds[it.Kind] = it.Title
	}
	if kinds["password_reset"] == "" || !strings.Contains(kinds["sign_in_method_added"], "ann@example.com") {
		t.Fatalf("bell %v", kinds)
	}
}

// Answers for a taken, an unknown and an unproven address are the same.
func TestAccountAnswersAreUniform(t *testing.T) {
	k := newAccountKit(t)
	k.signUp("ann@example.com")
	k.want(k.post("/auth/register", m{"email": "new@example.com", "name": "New"}), 200, "ok")
	for _, path := range []string{"/auth/register", "/auth/verify/resend", "/auth/forgot"} {
		var bodies []string
		for _, email := range []string{"ann@example.com", "nobody-" + strings.ReplaceAll(path[1:], "/", "-") + "@example.com", "new@example.com"} {
			a := k.want(k.post(path, m{"email": email}), 200, "ok")
			bodies = append(bodies, a.rec.Body.String())
		}
		if bodies[0] != bodies[1] || bodies[1] != bodies[2] {
			t.Fatalf("%s: %v", path, bodies)
		}
	}
	k.srv.Auth.Accounts().Wait()
}

func TestAccountRequestsRefused(t *testing.T) {
	k := newAccountKit(t)
	writes := []string{"/auth/register", "/auth/verify/inspect", "/auth/verify", "/auth/verify/resend", "/auth/signin/password",
		"/auth/forgot", "/auth/reset/inspect", "/auth/reset"}
	for _, path := range writes {
		if rec := k.do("POST", path, `{}`); rec.Code != 403 {
			t.Errorf("%s without the console header: %d", path, rec.Code)
		}
		if rec := k.do("POST", path, `{}`, csrfOK(), withHeader("Origin", "https://evil.example")); rec.Code != 403 {
			t.Errorf("%s from another origin: %d", path, rec.Code)
		}
		if a := k.post(path, m{"surprise": "x"}); a.status != 400 {
			t.Errorf("%s with an unknown key: %d", path, a.status)
		}
		// The routes are the console's: the API host has none of them.
		if rec := k.do("POST", path, `{}`, csrfOK(), onHost(testAPIHost)); rec.Code != 404 {
			t.Errorf("%s on the API host: %d", path, rec.Code)
		}
		// These two answer every address alike, a malformed one included.
		if path == "/auth/verify/resend" || path == "/auth/forgot" {
			k.want(k.post(path, m{"email": "not-an-address"}), 200, "ok")
			continue
		}
		if a := k.post(path, m{}); a.status < 400 || a.status >= 500 {
			t.Errorf("%s with nothing: %d %s", path, a.status, a.code)
		}
	}
	for name, body := range map[string]m{
		"address": {"email": "not-an-address"}, "control character": {"email": "a@example.com", "name": "A\nB"},
	} {
		if a := k.post("/auth/register", body); a.status != 400 {
			t.Errorf("%s: %d %s", name, a.status, a.code)
		}
	}
	for _, tok := range []string{"", "dbl_short", "dbs_" + strings.Repeat("a", 43)} {
		k.want(k.post("/auth/verify/inspect", m{"token": tok}), 401, "invalid_token")
	}
	k.srv.Auth.Accounts().Wait()
	if n := len(k.mail.Sent()); n != 0 {
		t.Fatalf("%d mails from refused requests", n)
	}
	k.want(accountAnswerOf(k, kit.ErrEmailUnverified), 403, "email_unverified")
	a := k.want(accountAnswerOf(k, errors.New("pq: secret detail")), 500, "error")
	if strings.Contains(a.rec.Body.String(), "secret detail") {
		t.Fatal("an internal error was shown")
	}
}

func accountAnswerOf(k *accountKit, err error) accountAnswer {
	rec := httptest.NewRecorder()
	k.srv.failAccount(rec, err)
	var env struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	return accountAnswer{status: rec.Code, code: env.Code, rec: rec}
}

func TestAccountRateLimit(t *testing.T) {
	k := newAccountKit(t)
	for i := 0; ; i++ {
		a := k.post("/auth/signin/password", m{"email": "ann@example.com", "password": accountPass})
		if a.status == 401 {
			if i > 200 {
				t.Fatal("no limit on password tries")
			}
			continue
		}
		k.want(a, 429, "rate_limited")
		if a.rec.Header().Get("Retry-After") == "" {
			t.Fatal("no Retry-After")
		}
		return
	}
}

func fromIP(ip string) reqOpt { return func(r *http.Request) { r.RemoteAddr = ip + ":1234" } }

// The day's sign-ups are used up: new, taken and repeated addresses all get
// the same answer, and it is not this person's own limit. A reset still works.
func TestSignUpsFull(t *testing.T) {
	k := newAccountKit(t)
	k.signUp("ann@example.com")
	share := account.SharesOf(0).SignUps
	for i := 1; i < share; i++ {
		body := m{"email": fmt.Sprintf("p%d@example.com", i), "name": "P"}
		k.want(k.post("/auth/register", body, fromIP(fmt.Sprintf("198.51.100.%d", i))), 200, "ok")
	}
	other := fromIP("203.0.113.9")
	for _, a := range []accountAnswer{
		k.post("/auth/register", m{"email": "new@example.com", "name": "New"}, other),
		k.post("/auth/register", m{"email": "ann@example.com", "name": "Ann"}, other),
		k.post("/auth/verify/resend", m{"email": "p1@example.com"}, other),
	} {
		k.want(a, 429, "sign_ups_full")
		if a.rec.Header().Get("Retry-After") == "" {
			t.Fatal("no Retry-After")
		}
	}
	k.want(k.post("/auth/forgot", m{"email": "ann@example.com"}, other), 200, "ok")
}

// One network address past its own limit is told that it tried too often.
func TestSignUpsOwnLimit(t *testing.T) {
	k := newAccountKit(t)
	for i := 0; i < 50; i++ {
		a := k.post("/auth/register", m{"email": fmt.Sprintf("p%d@example.com", i), "name": "P"})
		if a.status == 200 {
			continue
		}
		k.want(a, 429, "rate_limited")
		return
	}
	t.Fatal("no limit on one network address")
}

// On a busy day the page learns that a person is asked for, shows the widget
// and sends its token; each answer has its own code (api-v1 v1.107).
func TestHumanCheckRoutes(t *testing.T) {
	for name, c := range map[string]struct {
		check  humancheck.Checker
		status int
		code   string
	}{
		"passes":      {humanchecktest.Passes(), 200, "ok"},
		"fails":       {humanchecktest.Fails(), 403, "human_check_failed"},
		"unavailable": {humanchecktest.Unavailable(), 503, "human_check_unavailable"},
	} {
		t.Run(name, func(t *testing.T) {
			k := newCheckedAccountKit(t, &account.HumanCheck{SiteKey: "site-1", Checker: c.check})
			if got := k.do("GET", "/auth/methods", "").Body.String(); !strings.Contains(got, `"human_check":{"site_key":"site-1"}`) {
				t.Fatalf("methods %s", got)
			}
			shares := account.SharesOf(0)
			for i := range shares.SignUps / 2 {
				k.want(k.post("/auth/register", m{"email": fmt.Sprintf("p%d@example.com", i), "name": "P"}, fromIP(fmt.Sprintf("198.51.100.%d", i+1))), 200, "ok")
			}
			for i := range shares.Resets / 2 {
				k.want(k.post("/auth/forgot", m{"email": fmt.Sprintf("p%d@example.com", i)}, fromIP(fmt.Sprintf("198.51.100.%d", i+1))), 200, "ok")
			}
			other := fromIP("203.0.113.9")
			for path, body := range map[string]m{
				"/auth/register":      {"email": "p1@example.com", "name": "P"},
				"/auth/verify/resend": {"email": "p1@example.com"},
				"/auth/forgot":        {"email": "p1@example.com"},
			} {
				k.want(k.post(path, body, other), 403, "human_check_needed")
				body["human_token"] = "t"
				k.want(k.post(path, body, other), c.status, c.code)
			}
		})
	}
}

func TestAuthMethodsAndEmailOff(t *testing.T) {
	methods := func(k *consoleKit) string {
		rec := k.do("GET", "/auth/methods", "")
		if rec.Code != 200 {
			t.Fatalf("methods %d %s", rec.Code, rec.Body)
		}
		var env struct {
			Payload json.RawMessage `json:"payload"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		return string(env.Payload)
	}
	off := newConsoleKit(t, true)
	if got := methods(off); got != `{"google":true,"github":false,"email":false,"human_check":null}` {
		t.Fatalf("google only: %s", got)
	}
	if rec := off.do("POST", "/auth/register", `{"email":"a@example.com"}`, csrfOK()); rec.Code != 404 {
		t.Fatalf("register while off: %d", rec.Code)
	}
	on := newAccountKit(t)
	if got := methods(on.consoleKit); got != `{"google":true,"github":false,"email":true,"human_check":null}` {
		t.Fatalf("both: %s", got)
	}
	// Email only: Google sign-in says so instead of failing half way.
	svc := on.srv.Auth.Accounts()
	on.srv.Auth = auth.New(on.mem, config.Config{}, on.srv.Now)
	on.srv.Auth.SetAccounts(svc)
	on.h = on.srv.Handler()
	if got := methods(on.consoleKit); got != `{"google":false,"github":false,"email":true,"human_check":null}` {
		t.Fatalf("email only: %s", got)
	}
	if rec := on.do("POST", "/auth/signin", "", csrfOK()); rec.Code != 503 {
		t.Fatalf("google while off: %d %s", rec.Code, rec.Body)
	}
}

// The mail is in the language of the page that asked; an unknown one is
// English and changes nothing in the answer.
func TestAccountMailLanguage(t *testing.T) {
	k := newAccountKit(t)
	last := func() string {
		k.srv.Auth.Accounts().Wait()
		m, _ := k.mail.Last()
		return m.Subject
	}
	for _, c := range []struct{ path, email, language, want string }{
		{"/auth/register", "ann@example.com", "zh-CN", "确认你的 Deploybot 邮箱"},
		{"/auth/verify/resend", "ann@example.com", "zh-TW", "確認你的 Deploybot 電子郵件"},
		{"/auth/register", "bob@example.com", "tlh", "Confirm your email for Deploybot"},
	} {
		body := m{"email": c.email, "language": c.language}
		if a := k.want(k.post(c.path, body), 200, "ok"); len(a.payload) != 0 {
			t.Fatalf("%s answered %s", c.path, a.rec.Body)
		}
		if got := last(); got != c.want {
			t.Fatalf("%s in %s: %q", c.path, c.language, got)
		}
	}
	k.want(k.post("/auth/verify", m{"token": k.mailed(), "password": accountPass}), 200, "ok")
	k.want(k.post("/auth/forgot", m{"email": "bob@example.com", "language": "zh-CN"}), 200, "ok")
	if got := last(); got != "重置你的 Deploybot 密码" {
		t.Fatalf("forgot: %q", got)
	}
}

// disabledStore is a store where every user is disabled.
type disabledStore struct{ *memstore.Mem }

func (s disabledStore) RecordSignIn(ctx context.Context, id uuid.UUID, in kit.Identity, at time.Time) (store.User, error) {
	u, err := s.Mem.RecordSignIn(ctx, id, in, at)
	u.DisabledAt = &at
	return u, err
}

// A disabled user is told so after Google, and gets no session.
func TestGoogleCallbackDisabledUser(t *testing.T) {
	k := newConsoleKit(t, true)
	g := k.withGoogle()
	ann := googletest.Person{Subject: "g-1", Email: "ann@example.test"}
	svc, err := account.New(account.Options{Store: disabledStore{k.mem}, Audit: k.srv.Audit, Now: k.srv.Now})
	if err != nil {
		t.Fatal(err)
	}
	k.srv.Auth.SetAccounts(svc)
	to, cookie := k.toGoogle("")
	rec := k.do("GET", callbackPath+g.Approve(to, ann), "", cookie)
	if rec.Code != 403 || cookieFrom(rec, sessionCookie) != nil || !strings.Contains(rec.Body.String(), "cannot sign in") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// A person who signed in by email can approve an MCP client and a device.
func TestEmailSessionApprovesMCPAndDevice(t *testing.T) {
	f := newOAuthFX(t)
	rec := &mailtest.Recorder{}
	svc, err := account.New(account.Options{
		Store: f.mem, Audit: f.srv.Audit, Log: f.srv.Log, Now: f.clk.Now,
		Mail: &account.Mail{Sender: rec, Origin: oauthConsole, Salt: []byte("0123456789abcdef")},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.srv.Auth.SetAccounts(svc)
	ctx := context.Background()
	if err := svc.Register(ctx, "ann@example.com", "Ann", "192.0.2.9", ""); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	mail, _ := rec.Last()
	user, err := svc.Verify(ctx, accountLinkRE.FindStringSubmatch(mail.Text)[1], accountPass, "192.0.2.9")
	if err != nil {
		t.Fatal(err)
	}
	issued, err := f.srv.Auth.OpenConsoleSession(ctx, user)
	if err != nil {
		t.Fatal(err)
	}

	const redirect = "http://127.0.0.1:9999/callback"
	client := f.register(t, "C", redirect)
	id := requestID(t, f.authorize(client.ClientID, redirect, "s").Header().Get("Location"))
	if code, _ := codeFromRedirect(t, f.approve(t, issued.Token, id)); code == "" {
		t.Fatal("no code")
	}

	started := f.do("POST", "/v1/auth/device/code", `{"client_name":"cli"}`, "application/json", "")
	code := regexp.MustCompile(`"user_code":"([^"]+)"`).FindStringSubmatch(started.Body.String())
	if code == nil {
		t.Fatalf("device code %d %s", started.Code, started.Body)
	}
	if got := f.do("POST", "/v1/auth/device/"+code[1]+"/approve", "", "", issued.Token); got.Code != 200 {
		t.Fatalf("device %d %s", got.Code, got.Body)
	}
}
