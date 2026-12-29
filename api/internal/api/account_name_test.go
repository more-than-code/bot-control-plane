package api

// api-v1 v1.131: what a person's own account is called
// (docs/spec-account-name.md, acceptance 1 to 4).

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/auth/googletest"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

func (k *githubKit) account(session string) string {
	k.t.Helper()
	raw, _ := json.Marshal(k.want(k.call(session, "GET", "/v1/me", ""), 200, "ok").payload["account"])
	return string(raw)
}

func (k *githubKit) named(session, want string) {
	k.t.Helper()
	if got := k.account(session); got != want {
		k.t.Fatalf("account %s, want %s", got, want)
	}
}

// own is the person's own account.
func (k *githubKit) own(session string) store.Org {
	k.t.Helper()
	id, _ := k.me(session)["id"].(string)
	orgs, err := k.mem.ListUserOrgs(k.t.Context(), uuid.MustParse(id))
	if err != nil {
		k.t.Fatal(err)
	}
	for _, o := range orgs {
		if o.Personal {
			return o
		}
	}
	k.t.Fatal("no account")
	return store.Org{}
}

func TestAccountNameEmail(t *testing.T) {
	k := newGitHubKit(t)
	ann := k.signUp("ann@example.com")
	const want = `{"github":false,"name":"ann@example.com"}`
	k.named(ann, want)
	k.now = k.now.Add(time.Minute)
	add := k.want(k.call(ann, "POST", methodsPath+"/github", ""), 200, "ok")
	k.refused(k.back(add, 7, "octo-ann", withCookie(sessionCookie, ann)), "/account/sign-in")
	k.gh.SetEmails(7, verified("ann@example.com"))
	k.named(k.in(7, "octo-ann"), want)
	if h := k.own(ann).Handle; h != nil {
		t.Fatalf("the added GitHub account gave the name %s", *h)
	}
}

func TestAccountNameGoogle(t *testing.T) {
	k := newMethodsKit(t)
	who := googletest.Person{Subject: "g-1", Email: "ada@example.com", Name: "Ada"}
	a := k.want(k.post("/auth/signin", m{"provider": "google"}), 200, "ok")
	to, _ := a.payload["authorize_url"].(string)
	c := cookieFrom(k.do("GET", callbackPath+k.g.Approve(to, who), "", stateCookie(t, a.rec)), sessionCookie)
	if c == nil {
		t.Fatal("not signed in")
	}
	raw, _ := json.Marshal(k.want(k.call(c.Value, "GET", "/v1/me", ""), 200, "ok").payload["account"])
	if string(raw) != `{"github":false,"name":"ada@example.com"}` {
		t.Fatalf("account %s", raw)
	}
}

func TestAccountNameGitHub(t *testing.T) {
	k := newGitHubKit(t)
	k.gh.SetEmails(7, verified("ann@example.com"))
	ann := k.in(7, "Ann-Dev")
	k.named(ann, `{"github":true,"name":"ann-dev"}`)
	rows := 0
	for _, a := range k.mem.AllAudits() {
		if a.Action == audit.ActionOrgHandle {
			rows++
			if a.ActorUserID != nil || a.Via != audit.ViaSystem || a.OrgID == nil || *a.OrgID != k.own(ann).ID {
				t.Fatalf("audit %+v", a)
			}
		}
	}
	if rows != 1 {
		t.Fatalf("%d history rows, want 1", rows)
	}

	// A new login on GitHub, and a name the person picked, both leave it alone.
	k.now = k.now.Add(time.Minute)
	k.named(k.in(7, "countess"), `{"github":true,"name":"ann-dev"}`)
	k.want(k.call(ann, "PUT", "/v1/orgs/"+k.own(ann).ID.String()+"/handle", `{"handle":"ann-picked"}`), 200, "ok")
	k.named(k.in(7, "ann-dev"), `{"github":true,"name":"ann-picked"}`)

	// The organization the account turns into keeps the username.
	k.want(k.call(ann, "POST", "/v1/orgs/"+k.own(ann).ID.String()+"/convert", `{"handle":"ann-picked"}`), 200, "ok")
	k.named(k.in(7, "ann-dev"), `{"github":true,"name":"ann@example.com"}`)
}

func TestAccountNameTaken(t *testing.T) {
	k := newGitHubKit(t)
	k.gh.SetEmails(7, verified("ann@example.com"))
	k.in(7, "ann-dev")
	for id, c := range map[int64]struct{ login, email string }{
		8:  {"Ann-Dev", "bo@example.com"}, // somebody has it
		9:  {"support", "cy@example.com"}, // reserved
		10: {"di_corp", "di@example.com"}, // no unique name has this form
	} {
		k.gh.SetEmails(id, verified(c.email))
		session := k.in(id, c.login)
		k.named(session, `{"github":true,"name":"`+c.email+`"}`)
		if id == 8 {
			k.want(k.call(session, "PUT", "/v1/orgs/"+k.own(session).ID.String()+"/handle", `{"handle":"bo-dev"}`), 200, "ok")
			k.named(session, `{"github":true,"name":"bo-dev"}`)
		}
	}
}
