package auth_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/signin/github/githubtest"
)

func githubConfig() config.Config {
	return config.Config{GitHubSignInID: githubtest.ClientID, GitHubSignInSecret: githubtest.ClientSecret, ConsoleOrigin: googleConsole + "/"}
}

func TestGitHubHandshake(t *testing.T) {
	clk := &manualClock{t: time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)}
	g := githubtest.New(t)
	g.SetEmails(7, githubtest.Email{Email: "old@example.com", Verified: true}, githubtest.Email{Email: "Ada@Example.com", Primary: true, Verified: true})
	svc := auth.New(memstore.New(), githubConfig(), clk.Now)
	svc.SetGitHubURL(g.URL)

	start := func() (string, *http.Cookie) {
		t.Helper()
		rec := httptest.NewRecorder()
		to, err := svc.StartProvider(t.Context(), rec, "github", "/hosts", "note")
		if err != nil {
			t.Fatal(err)
		}
		return to, rec.Result().Cookies()[0]
	}
	finish := func(callback string, cookies ...*http.Cookie) (auth.Handshake, error) {
		req := httptest.NewRequest("GET", callback, nil)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		return svc.FinishProvider(t.Context(), httptest.NewRecorder(), req, "github")
	}

	to, cookie := start()
	u, _ := url.Parse(to)
	if got := u.Query().Get("redirect_uri"); got != googleConsole+"/auth/github/signin/callback" || u.Query().Get("scope") != "user:email" {
		t.Fatalf("authorize %s", to)
	}
	if got := u.Query().Get("prompt"); got != "select_account" {
		t.Fatalf("GitHub does not ask which account to use: %s", to)
	}
	if cookie.Name != "__Host-bot_github" || !cookie.HttpOnly || !cookie.Secure {
		t.Fatalf("cookie %+v", cookie)
	}
	out, err := finish(g.Approve(t, to, 7, "ada"), cookie)
	if err != nil || out.Next != "/hosts" || out.Data != "note" {
		t.Fatalf("finish %+v %v", out, err)
	}
	if id := out.Identity; id.Provider != "github" || id.Subject != "7" || id.Label != "ada" || id.Email != "Ada@Example.com" || !id.EmailVerified || id.HostsMailbox {
		t.Fatalf("identity %+v", id)
	}

	to, cookie = start()
	callback := g.Approve(t, to, 7, "ada")
	if _, err := finish(callback); !errors.Is(err, store.ErrState) {
		t.Fatalf("no cookie: %v", err)
	}
	if _, err := finish(callback+"&error=access_denied", cookie); !errors.Is(err, store.ErrState) {
		t.Fatalf("declined: %v", err)
	}
	g.Close()
	if _, err := finish(callback, cookie); err == nil || errors.Is(err, store.ErrState) {
		t.Fatalf("GitHub out of reach: %v", err)
	}
}

func TestGitHubOff(t *testing.T) {
	for name, change := range map[string]func(*config.Config){
		"no id":      func(c *config.Config) { c.GitHubSignInID = "" },
		"no secret":  func(c *config.Config) { c.GitHubSignInSecret = "" },
		"no console": func(c *config.Config) { c.ConsoleOrigin = "" },
		"only Connect GitHub": func(c *config.Config) {
			c.GitHubClientID, c.GitHubClientSecret, c.GitHubSignInID, c.GitHubSignInSecret = "a", "b", "", ""
		},
	} {
		cfg := githubConfig()
		change(&cfg)
		svc := auth.New(memstore.New(), cfg, nil)
		if _, err := svc.StartProvider(t.Context(), httptest.NewRecorder(), "github", "/", ""); !errors.Is(err, auth.ErrUnavailable) || svc.ProviderOn("github") {
			t.Errorf("%s: %v on=%v", name, err, svc.ProviderOn("github"))
		}
	}
	if svc := auth.New(memstore.New(), githubConfig(), nil); !svc.ProviderOn("github") || svc.ProviderOn("google") {
		t.Error("github must be on and google off")
	}
}
