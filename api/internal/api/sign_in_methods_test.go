package api

// api-v1 v1.97: the ways to sign in to the caller's account
// (docs/spec-github-sign-in.md).

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/auth/googletest"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kit "github.com/more-than-code/product-kit/server/account"
)

const methodsPath = "/v1/me/sign-in-methods"

type methodsKit struct {
	*accountKit
	g *googletest.Google
}

func newMethodsKit(t *testing.T) *methodsKit {
	k := &methodsKit{accountKit: newAccountKit(t)}
	k.g = k.withGoogle()
	return k
}

// call is a console call of session to one of the routes.
func (k *methodsKit) call(session, method, path, body string) accountAnswer {
	k.t.Helper()
	rec := k.do(method, path, body, csrfOK(), withCookie(sessionCookie, session))
	var env struct {
		Code    string         `json:"code"`
		Payload map[string]any `json:"payload"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		k.t.Fatalf("%s %s: %s", method, path, rec.Body)
	}
	return accountAnswer{rec.Code, env.Code, env.Payload, rec}
}

func (k *methodsKit) list(session string) string {
	k.t.Helper()
	raw, _ := json.Marshal(k.want(k.call(session, "GET", methodsPath, ""), 200, "ok").payload)
	return string(raw)
}

// add starts adding Google and comes back as who, with the cookies in opts.
func (k *methodsKit) add(session, body string, who googletest.Person, opts ...reqOpt) *httptest.ResponseRecorder {
	k.t.Helper()
	a := k.want(k.call(session, "POST", methodsPath+"/google", body), 200, "ok")
	to, _ := a.payload["url"].(string)
	return k.do("GET", callbackPath+k.g.Approve(to, who), "", append(opts, stateCookie(k.t, a.rec))...)
}

func TestSignInMethods(t *testing.T) {
	k := newMethodsKit(t)
	ann := k.signUp("ann@example.com")
	as := func(session string) reqOpt { return withCookie(sessionCookie, session) }
	elsewhere := googletest.Person{Subject: "g-1", Email: "ann@elsewhere.example"}
	back := func(rec *httptest.ResponseRecorder, want string) {
		t.Helper()
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want || cookieFrom(rec, sessionCookie) != nil {
			t.Fatalf("%d %q, want %q", rec.Code, rec.Header().Get("Location"), want)
		}
	}

	if got := k.list(ann); got != `{"fresh":true,"identities":[],"password":true}` {
		t.Fatalf("methods %s", got)
	}
	// The browser that comes back must be signed in as who started it.
	bob := k.signUp("bob@example.com")
	back(k.add(ann, "", elsewhere), "/account/sign-in?error=wrong_account")
	back(k.add(ann, "", elsewhere, as(bob)), "/account/sign-in?error=wrong_account")
	if got := k.list(bob); !strings.Contains(got, `"identities":[]`) {
		t.Fatalf("bob got it: %s", got)
	}
	back(k.add(ann, "", elsewhere, as(ann)), "/account/sign-in")
	if got := k.list(ann); got != `{"fresh":true,"identities":[{"label":"ann@elsewhere.example","provider":"google"}],"password":true}` {
		t.Fatalf("methods %s", got)
	}
	back(k.add(bob, "", elsewhere, as(bob)), "/account/sign-in?error=identity_taken")

	// It signs in to ann's account now, and the bell and a mail say so.
	to, cookie := k.toGoogle(`{"next":"/hosts"}`)
	rec := k.do("GET", callbackPath+k.g.Approve(to, elsewhere), "", cookie)
	other := cookieFrom(rec, sessionCookie)
	if rec.Code != http.StatusSeeOther || other == nil {
		t.Fatalf("sign in with it: %d %s", rec.Code, rec.Body)
	}
	if me := k.do("GET", "/v1/me", "", as(other.Value)).Body.String(); !strings.Contains(me, `"ann@example.com"`) || !strings.Contains(me, `"label":"ann@elsewhere.example"`) {
		t.Fatalf("me %s", me)
	}
	k.bell(ann, "sign_in_method_added", "Google account ann@elsewhere.example")
	k.lastMail("ann@example.com", "Google can now sign in")

	// After ten minutes a change needs the password.
	mcp := k.mcpSession(ann)
	k.now = k.now.Add(10*time.Minute + time.Second)
	if got := k.list(ann); !strings.Contains(got, `"fresh":false`) {
		t.Fatalf("methods %s", got)
	}
	for _, method := range []string{"POST", "DELETE"} {
		k.want(k.call(ann, method, methodsPath+"/google", ""), 403, "proof_needed")
		k.want(k.call(ann, method, methodsPath+"/google", `{"password":"not this one"}`), 401, "wrong_password")
		k.want(k.call(ann, method, methodsPath+"/google", `{"pass":"x"}`), 400, "bad_request")
	}
	if code := k.signedInAs(ann); code != 200 {
		t.Fatalf("a wrong password ended the session: %d", code)
	}
	k.want(k.call(ann, "POST", methodsPath+"/google", `{"password":"`+accountPass+`"}`), 200, "ok")

	// Removing ends every other session, MCP access included, and keeps this one.
	k.want(k.call(ann, "DELETE", methodsPath+"/google", `{"password":"`+accountPass+`"}`), 200, "ok")
	if this, that, agent := k.signedInAs(ann), k.signedInAs(other.Value), k.bearer(mcp); this != 200 || that != 401 || agent != 401 {
		t.Fatalf("this session %d, the other %d, MCP %d", this, that, agent)
	}
	k.bell(ann, "sign_in_method_removed", "Google account ann@elsewhere.example")
	k.lastMail("ann@example.com", "Google can no longer sign in")
	// Again changes nothing.
	k.want(k.call(ann, "DELETE", methodsPath+"/google", `{"password":"`+accountPass+`"}`), 200, "ok")
	if n := countAction(k.mem.AllAudits(), audit.ActionAccountIdentityRemoved); n != 1 {
		t.Fatalf("%d removals audited", n)
	}
}

func TestSignInMethodsRefused(t *testing.T) {
	k := newMethodsKit(t)
	to, cookie := k.toGoogle("")
	rec := k.do("GET", callbackPath+k.g.Approve(to, googletest.Person{Subject: "g-1", Email: "ann@example.com"}), "", cookie)
	ann := cookieFrom(rec, sessionCookie).Value

	k.want(k.call(ann, "DELETE", methodsPath+"/google", ""), 409, "last_method")
	k.want(k.call(ann, "DELETE", methodsPath+"/gitlab", ""), 404, "not_found")
	k.want(k.call(ann, "POST", methodsPath+"/gitlab", ""), 404, "not_found")
	k.want(k.call(ann, "POST", methodsPath+"/github", ""), 404, "not_found") // off

	for _, r := range []struct{ method, path string }{{"GET", methodsPath}, {"POST", methodsPath + "/google"}, {"DELETE", methodsPath + "/google"}} {
		if r.method != "GET" {
			if rec := k.do(r.method, r.path, "", withCookie(sessionCookie, ann)); rec.Code != 403 {
				t.Errorf("%s without the console header: %d", r.method, rec.Code)
			}
		}
		if rec := k.do(r.method, r.path, "", csrfOK()); rec.Code != 401 {
			t.Errorf("%s signed out: %d", r.method, rec.Code)
		}
		_, mcp := k.session(store.KindDelegated)
		if rec := k.do(r.method, r.path, "", onHost(testAPIHost), withHeader("Authorization", "Bearer "+mcp)); rec.Code != 403 {
			t.Errorf("%s over MCP: %d %s", r.method, rec.Code, rec.Body)
		}
	}
	if n := len(k.mail.Sent()); n != 0 {
		t.Fatalf("%d mails", n)
	}
}

// A Google address with a confirmed account whose mailbox Google does not run
// has to sign in first (acceptance 2).
func TestGoogleSignInFirst(t *testing.T) {
	k := newMethodsKit(t)
	ann := k.signUp("ann@example.com")
	to, cookie := k.toGoogle("")
	rec := k.do("GET", callbackPath+k.g.Approve(to, googletest.Person{Subject: "g-1", Email: "ann@example.com"}), "", cookie)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/signin?error=sign_in_first&provider=google" || cookieFrom(rec, sessionCookie) != nil {
		t.Fatalf("%d %q", rec.Code, rec.Header().Get("Location"))
	}
	// A Workspace account runs its mailbox, so it joins.
	to, cookie = k.toGoogle("")
	rec = k.do("GET", callbackPath+k.g.Approve(to, googletest.Person{Subject: "g-1", Email: "ann@example.com", Workspace: "example.com"}), "", cookie)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != defaultNext || cookieFrom(rec, sessionCookie) == nil {
		t.Fatalf("%d %q", rec.Code, rec.Header().Get("Location"))
	}
	k.bell(ann, "sign_in_method_added", "Google account ann@example.com")
}

func (k *methodsKit) bell(session, kind, title string) {
	k.t.Helper()
	rec := k.do("GET", "/v1/me/notifications", "", withCookie(sessionCookie, session))
	var got struct {
		Payload notificationsWire `json:"payload"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		k.t.Fatal(err)
	}
	for _, it := range got.Payload.Items {
		if it.Kind == kind && strings.HasPrefix(it.Title, title) && title == "Google account "+it.Label && it.Provider == "google" && it.Href == "/account/sign-in" {
			return
		}
	}
	k.t.Fatalf("no %s in the bell: %+v", kind, got.Payload.Items)
}

func (k *methodsKit) lastMail(to, subject string) {
	k.t.Helper()
	k.srv.Auth.Accounts().Wait()
	if m, _ := k.mail.Last(); m.To != to || !strings.Contains(m.Subject, subject) {
		k.t.Fatalf("mail %q to %q", m.Subject, m.To)
	}
}

func (k *methodsKit) bearer(token string) int {
	return k.do("GET", "/v1/me", "", onHost(testAPIHost), withHeader("Authorization", "Bearer "+token)).Code
}

// mcpSession opens an MCP session for the person signed in with session.
func (k *methodsKit) mcpSession(session string) string {
	k.t.Helper()
	_, u, err := k.srv.Auth.Authenticate(context.Background(), "Bearer "+session)
	if err != nil {
		k.t.Fatal(err)
	}
	plain, hash, err := secret.NewToken()
	if err != nil {
		k.t.Fatal(err)
	}
	if _, err := k.mem.CreateSession(context.Background(), u.ID, hash, store.KindDelegated, k.now.Add(time.Hour), k.now); err != nil {
		k.t.Fatal(err)
	}
	if code := k.bearer(plain); code != 200 {
		k.t.Fatalf("the MCP session does not work: %d", code)
	}
	return plain
}

// Past the day's notices the browser comes back with a code the page words.
func TestAddMethodRateLimited(t *testing.T) {
	if got := identityRefusal(&kit.RateLimited{Everyone: true}); got != "rate_limited" {
		t.Fatalf("code %q", got)
	}
}
