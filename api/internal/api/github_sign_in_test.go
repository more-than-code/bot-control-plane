package api

// api-v1 v1.97: signing in with GitHub (docs/spec-github-sign-in.md, acceptance
// 3, 6 and 8), through the kit's fake GitHub.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/product-kit/server/signin/github/githubtest"
)

type githubKit struct {
	*methodsKit
	gh *githubtest.GitHub
}

func newGitHubKit(t *testing.T) *githubKit {
	k := &githubKit{&methodsKit{accountKit: newAccountKit(t)}, githubtest.New(t)}
	accounts := k.srv.Auth.Accounts()
	k.srv.Auth = auth.New(k.mem, config.Config{
		GitHubSignInID: githubtest.ClientID, GitHubSignInSecret: githubtest.ClientSecret, ConsoleOrigin: testConsoleOrigin,
	}, func() time.Time { return k.now })
	k.srv.Auth.SetGitHubURL(k.gh.URL)
	k.srv.Auth.SetAccounts(accounts)
	k.h = k.srv.Handler()
	return k
}

// back is the browser coming back from GitHub as the account id, called login,
// after a was the answer that sent it there.
func (k *githubKit) back(a accountAnswer, id int64, login string, opts ...reqOpt) *httptest.ResponseRecorder {
	k.t.Helper()
	to, _ := a.payload["authorize_url"].(string)
	if to == "" {
		to, _ = a.payload["url"].(string)
	}
	callback := strings.TrimPrefix(k.gh.Approve(k.t, to, id, login), testConsoleOrigin)
	return k.do("GET", callback, "", append(opts, stateCookieOf(k.t, a.rec, "__Host-bot_github"))...)
}

func (k *githubKit) signIn(id int64, login string) *httptest.ResponseRecorder {
	k.t.Helper()
	return k.back(k.want(k.post("/auth/signin", m{"provider": "github"}), 200, "ok"), id, login)
}

// in is signIn that has to open a session, whose cookie it returns.
func (k *githubKit) in(id int64, login string) string {
	k.t.Helper()
	rec := k.signIn(id, login)
	c := cookieFrom(rec, sessionCookie)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != defaultNext || c == nil {
		k.t.Fatalf("%d %q", rec.Code, rec.Header().Get("Location"))
	}
	return c.Value
}

func (k *githubKit) refused(rec *httptest.ResponseRecorder, want string) {
	k.t.Helper()
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want || cookieFrom(rec, sessionCookie) != nil {
		k.t.Fatalf("%d %q, want %q", rec.Code, rec.Header().Get("Location"), want)
	}
}

func (k *githubKit) me(session string) map[string]any {
	k.t.Helper()
	user, _ := k.want(k.call(session, "GET", "/v1/me", ""), 200, "ok").payload["user"].(map[string]any)
	return user
}

func verified(email string) githubtest.Email {
	return githubtest.Email{Email: email, Primary: true, Verified: true}
}

func TestGitHubSignInNewPerson(t *testing.T) {
	k := newGitHubKit(t)
	// Without a verified primary address there is no account to make.
	k.refused(k.signIn(7, "ada"), "/signin?error=identity_unverified")
	k.gh.SetEmails(7, githubtest.Email{Email: "ada@example.com", Primary: true}, githubtest.Email{Email: "other@example.com", Verified: true})
	k.refused(k.signIn(7, "ada"), "/signin?error=identity_unverified")

	k.gh.SetEmails(7, verified("Ada@Example.com"))
	ada := k.in(7, "ada")
	if me := k.me(ada); me["email"] != "ada@example.com" || me["name"] != "ada" {
		t.Fatalf("me %v", me)
	}
	// Renamed, with another address and then with none: GitHub's number is who
	// they are. The page shows the new login.
	k.gh.SetEmails(7, verified("ada@new.example"))
	renamed := k.in(7, "countess")
	if k.me(renamed)["id"] != k.me(ada)["id"] || k.me(renamed)["email"] != "ada@example.com" {
		t.Fatalf("me %v", k.me(renamed))
	}
	if got := k.list(renamed); !strings.Contains(got, `{"label":"countess","provider":"github"}`) {
		t.Fatalf("methods %s", got)
	}
	k.gh.SetEmails(7)
	if got := k.me(k.in(7, "countess")); got["id"] != k.me(ada)["id"] || got["name"] != "ada" {
		t.Fatalf("me %v", got)
	}
	// Someone who takes the old login is another person.
	k.gh.SetEmails(8, verified("eve@example.com"))
	if eve := k.in(8, "ada"); k.me(eve)["id"] == k.me(ada)["id"] {
		t.Fatal("the old login opened the account")
	}
}

func TestGitHubSignInKnownAddress(t *testing.T) {
	k := newGitHubKit(t)
	ann := k.signUp("ann@example.com")
	k.gh.SetEmails(7, verified("ann@example.com"))
	k.refused(k.signIn(7, "octo-ann"), "/signin?error=sign_in_first&provider=github")

	add := k.want(k.call(ann, "POST", methodsPath+"/github", ""), 200, "ok")
	k.refused(k.back(add, 7, "octo-ann", withCookie(sessionCookie, ann)), "/account/sign-in")
	if me := k.me(k.in(7, "octo-ann")); me["id"] != k.me(ann)["id"] || me["name"] != "Ann" {
		t.Fatalf("me %v, want Ann's account under her own name", me)
	}
	if got := k.list(ann); got != `{"fresh":true,"identities":[{"label":"octo-ann","provider":"github"}],"password":true}` {
		t.Fatalf("methods %s", got)
	}
	k.lastMail("ann@example.com", "GitHub can now sign in")
	k.want(k.call(ann, "DELETE", methodsPath+"/github", ""), 200, "ok")
	k.refused(k.signIn(7, "octo-ann"), "/signin?error=sign_in_first&provider=github")
}

// An address somebody registered and never confirmed goes to the person GitHub
// verified it for, and the name they chose goes with it.
func TestGitHubSignInUnconfirmedAddress(t *testing.T) {
	k := newGitHubKit(t)
	k.want(k.post("/auth/register", m{"email": "ann@example.com", "name": "Somebody Else"}), 200, "ok")
	k.gh.SetEmails(7, verified("ann@example.com"))
	if me := k.me(k.in(7, "octo-ann")); me["email"] != "ann@example.com" || me["name"] != "octo-ann" {
		t.Fatalf("me %v", me)
	}
}

// Saying no at GitHub, or a sign-in that took too long, leads back to where
// the person started.
func TestGitHubSignInCancelled(t *testing.T) {
	k := newGitHubKit(t)
	const declined = "/auth/github/signin/callback?error=access_denied&state=x"
	page := func(want string, opts ...reqOpt) {
		t.Helper()
		if rec := k.do("GET", declined, "", opts...); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `<a href="`+want+`">`) {
			t.Fatalf("%d %s, want a link to %s", rec.Code, rec.Body, want)
		}
	}
	page("/signin")
	page("/account/sign-in", withCookie(sessionCookie, k.signUp("ann@example.com")))
}

func TestGitHubSignInOff(t *testing.T) {
	k := newMethodsKit(t) // Google and email only
	if got := k.do("GET", "/auth/methods", "").Body.String(); !strings.Contains(got, `"github":false`) {
		t.Fatalf("methods %s", got)
	}
	if rec := k.do("GET", "/auth/github/signin/callback?code=x&state=y", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("callback %d", rec.Code)
	}
	k.want(k.post("/auth/signin", m{"provider": "github"}), 503, "unavailable")
	on := newGitHubKit(t)
	if got := on.do("GET", "/auth/methods", "").Body.String(); !strings.Contains(got, `"github":true`) || !strings.Contains(got, `"google":false`) {
		t.Fatalf("methods %s", got)
	}
}
