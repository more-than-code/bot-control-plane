package api

// api-v1 v1.112: a second email with a password on the caller's account
// (docs/spec-second-sign-in-email.md; the numbers are its acceptance items).

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/auth/googletest"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
)

const secondPath = methodsPath + "/email"

// byGoogle signs a person in with Google, who then has no password.
func (k *methodsKit) byGoogle(email string) string {
	k.t.Helper()
	to, cookie := k.toGoogle("")
	rec := k.do("GET", callbackPath+k.g.Approve(to, googletest.Person{Subject: "g-" + email, Email: email}), "", cookie)
	c := cookieFrom(rec, sessionCookie)
	if c == nil {
		k.t.Fatalf("sign in with Google: %d %s", rec.Code, rec.Body)
	}
	return c.Value
}

// linkTo is the token of the newest mail to email that has a link.
func (k *methodsKit) linkTo(email string) string {
	k.t.Helper()
	k.srv.Auth.Accounts().Wait()
	sent := k.mail.Sent()
	for i := len(sent) - 1; i >= 0; i-- {
		if got := accountLinkRE.FindStringSubmatch(sent[i].Text); sent[i].To == email && got != nil {
			return got[1]
		}
	}
	k.t.Fatalf("no link to %s", email)
	return ""
}

func TestSecondEmailRoutes(t *testing.T) {
	const own, second = "ann@example.com", "ann@work.example"
	k := newMethodsKit(t)
	ann := k.byGoogle(own)
	bob := k.signUp("bob@example.com")
	empty := func(a accountAnswer) {
		t.Helper()
		if len(a.payload) != 0 {
			t.Fatalf("answered %s", a.rec.Body)
		}
	}

	// The same answer for a free and a taken address (1, 2).
	empty(k.want(k.call(ann, "POST", secondPath, `{"email":"bob@example.com"}`), 200, "ok"))
	k.srv.Auth.Accounts().Wait() // the next link voids this one's
	empty(k.want(k.call(ann, "POST", secondPath, `{"email":"`+second+`"}`), 200, "ok"))
	tok := k.linkTo(second)
	for _, body := range []string{"", `{}`, `{"email":"ann"}`, `{"email":"a@b.example","x":1}`} {
		k.want(k.call(ann, "POST", secondPath, body), 400, "bad_request")
	}
	k.want(k.call(bob, "POST", secondPath, `{"email":"x@example.com"}`), 409, "has_password") // 6
	// 7
	k.want(k.call(k.byGoogle("cat@example.com"), "POST", secondPath+"/inspect", `{"token":"`+tok+`"}`), 403, "wrong_account")
	k.want(k.call(ann, "POST", secondPath+"/inspect", `{"token":"dbl_no"}`), 401, "invalid_token")

	// 3
	if a := k.want(k.call(ann, "POST", secondPath+"/inspect", `{"token":"`+tok+`"}`), 200, "ok"); a.payload["email"] != second || len(a.payload) != 1 {
		t.Fatalf("inspect %v", a.payload)
	}
	k.want(k.call(ann, "POST", secondPath+"/confirm", `{"token":"`+tok+`","password":"short"}`), 400, "weak_password")
	other, mcp := k.byGoogle(own), k.mcpSession(ann)
	empty(k.want(k.call(ann, "POST", secondPath+"/confirm", `{"token":"`+tok+`","password":"`+accountPass+`"}`), 200, "ok"))
	if this, that, agent := k.signedInAs(ann), k.signedInAs(other), k.bearer(mcp); this != 200 || that != 401 || agent != 401 {
		t.Fatalf("this session %d, the other %d, MCP %d", this, that, agent)
	}
	k.lastMail(own, "A second email can now sign in")
	k.secondInBell(ann, "sign_in_method_added", "Second email "+second+" can now sign in to your account")
	if got := k.list(ann); got != `{"added_email":"`+second+`","fresh":true,"identities":[{"label":"`+own+`","provider":"google"}],"password":true}` {
		t.Fatalf("methods %s", got)
	}

	// 4
	signedIn := k.sessionOf(k.want(k.post("/auth/signin/password", m{"email": second, "password": accountPass}), 200, "ok"))
	var me struct {
		Payload struct {
			User       struct{ Email string }
			Identities []struct{ Provider string }
		}
	}
	if err := json.Unmarshal(k.do("GET", "/v1/me", "", withCookie(sessionCookie, signedIn)).Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if me.Payload.User.Email != own || len(me.Payload.Identities) != 1 || me.Payload.Identities[0].Provider != "google" {
		t.Fatalf("me %+v", me.Payload)
	}

	// A reset through it is told to the own address and in the bell (14).
	k.want(k.post("/auth/forgot", m{"email": second}), 200, "ok")
	k.want(k.post("/auth/reset", m{"token": k.linkTo(second), "password": "another good one"}), 200, "ok")
	k.lastMail(own, "reset with your second email")
	ann = k.sessionOf(k.want(k.post("/auth/signin/password", m{"email": own, "password": "another good one"}), 200, "ok"))
	k.secondInBell(ann, "password_reset", "Password was reset")

	// 9
	empty(k.want(k.call(ann, "DELETE", secondPath, ""), 200, "ok"))
	k.secondInBell(ann, "sign_in_method_removed", "Second email "+second+" can no longer sign in to your account")
	k.want(k.post("/auth/signin/password", m{"email": second, "password": "another good one"}), 401, "invalid_credentials")
	k.want(k.post("/auth/signin/password", m{"email": own, "password": "another good one"}), 200, "ok")
}

func (k *methodsKit) secondInBell(session, kind, title string) {
	k.t.Helper()
	rec := k.do("GET", "/v1/me/notifications", "", withCookie(sessionCookie, session))
	if !strings.Contains(rec.Body.String(), `"`+kind+`"`) || !strings.Contains(rec.Body.String(), `"`+title+`"`) {
		k.t.Fatalf("no %s %q in the bell: %s", kind, title, rec.Body)
	}
}

// An old session is no proof, and the fourth request of a day is refused (12).
func TestSecondEmailProofAndLimit(t *testing.T) {
	k := newMethodsKit(t)
	ann := k.byGoogle("ann@example.com")
	for range 3 {
		k.want(k.call(ann, "POST", secondPath, `{"email":"ann@work.example"}`), 200, "ok")
	}
	k.want(k.call(ann, "POST", secondPath, `{"email":"ann@work.example"}`), 429, "rate_limited")
	k.now = k.now.Add(10*time.Minute + time.Second)
	k.want(k.call(ann, "POST", secondPath, `{"email":"ann@work.example"}`), 403, "proof_needed")
}

// With a passkey the request asks for its own prompt, the link does not (5,
// D5), and "Sign out everywhere" voids the link (17).
func TestSecondEmailNeedsPrompt(t *testing.T) {
	k := newMethodsKit(t)
	ann := k.byGoogle("ann@example.com")
	a := passkeytest.New(testConsoleOrigin)
	options := func(rec *httptest.ResponseRecorder) []byte { return optionsOf(t, rec.Body.String()) }
	first := k.want(k.call(ann, "POST", "/v1/me/passkeys/register/begin", `{}`), 200, "ok")
	k.want(k.call(ann, "POST", "/v1/me/passkeys/register/finish", credentialJSON(a.Register(options(first.rec)))), 201, "ok")
	prompt := func(action, target string) string {
		t.Helper()
		p := k.want(k.call(ann, "POST", "/v1/me/passkey-prompt", `{"action":"`+action+`","target":"`+target+`"}`), 200, "ok")
		return strings.TrimPrefix(credentialJSON(a.Assert(options(p.rec))), "{")
	}
	ask := func(email string) {
		t.Helper()
		k.want(k.call(ann, "POST", secondPath, `{"email":"`+email+`",`+prompt("add_sign_in_method", "email")), 200, "ok")
	}
	k.want(k.call(ann, "POST", secondPath, `{"email":"ann@work.example"}`), 403, "step_up_required")
	k.want(k.call(ann, "POST", secondPath, `{"email":"ann@work.example",`+prompt("add_sign_in_method", "google")), 403, "forbidden")
	ask("ann@work.example")
	tok := k.linkTo("ann@work.example")
	k.want(k.call(ann, "POST", secondPath+"/confirm", `{"token":"`+tok+`","password":"`+accountPass+`"}`), 200, "ok")
	k.want(k.call(ann, "DELETE", secondPath, ""), 403, "step_up_required")
	k.want(k.call(ann, "DELETE", secondPath, "{"+prompt("remove_sign_in_method", "email")), 200, "ok")

	bob := k.byGoogle("bob@example.com")
	k.want(k.call(bob, "POST", secondPath, `{"email":"bob@work.example"}`), 200, "ok")
	tok = k.linkTo("bob@work.example")
	if rec := k.do("POST", "/v1/me/sessions/signout-all", "", csrfOK(), withCookie(sessionCookie, bob)); rec.Code != 204 {
		t.Fatalf("sign out everywhere: %d %s", rec.Code, rec.Body)
	}
	bob = k.byGoogle("bob@example.com")
	k.want(k.call(bob, "POST", secondPath+"/inspect", `{"token":"`+tok+`"}`), 401, "invalid_token")
}

// Without email sign-in there is nothing to add (10), and none of the routes
// takes a request from elsewhere (11; MCP is in delegated_routes_test.go).
func TestSecondEmailOff(t *testing.T) {
	k := newMethodsKit(t)
	ann := k.byGoogle("ann@example.com")
	bodies := map[string]string{"": `{"email":"ann@work.example"}`, "/inspect": `{"token":"dbl_x"}`, "/confirm": `{"token":"dbl_x","password":"` + accountPass + `"}`}
	for path, body := range bodies {
		if rec := k.do("POST", secondPath+path, body, withCookie(sessionCookie, ann)); rec.Code != 403 {
			t.Errorf("%s without the console header: %d", path, rec.Code)
		}
		if rec := k.do("POST", secondPath+path, body, csrfOK()); rec.Code != 401 {
			t.Errorf("%s signed out: %d", path, rec.Code)
		}
	}
	svc, err := account.New(account.Options{Store: k.mem, Audit: k.srv.Audit, Log: k.srv.Log, Now: k.srv.Now,
		Mail: &account.Mail{Sender: k.mail, Origin: testConsoleOrigin}}) // notices only
	if err != nil {
		t.Fatal(err)
	}
	k.srv.Auth.SetAccounts(svc)
	for path, body := range bodies {
		k.want(k.call(ann, "POST", secondPath+path, body), 404, "not_found")
	}
}
