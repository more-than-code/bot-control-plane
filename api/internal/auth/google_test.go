package auth_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/auth/googletest"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

const googleConsole = "https://console.example"

func googleConfig(g *googletest.Google) config.Config {
	return config.Config{
		GoogleClientID: googletest.ClientID, GoogleClientSecret: "dummy-google-client-secret", GoogleIssuer: g.URL,
		ConsoleOrigin: googleConsole + "/", OAuthRedirectURIs: []string{googleConsole + "/auth/google/callback"},
	}
}

func TestGoogleHandshake(t *testing.T) {
	ctx := context.Background()
	clk := &manualClock{t: time.Date(2026, 10, 13, 15, 0, 0, 0, time.UTC)}
	g := googletest.New(t, clk.Now)
	svc := auth.New(memstore.New(), googleConfig(g), clk.Now)
	svc.SetHTTPClient(g.Client())
	ada := googletest.Person{Subject: "g-1", Email: "Ada@Example.com", Name: "Ada Lovelace", Picture: "https://img.example/ada.png"}

	start := func() (string, *http.Cookie) {
		t.Helper()
		rec := httptest.NewRecorder()
		to, err := svc.StartProvider(ctx, rec, "google", "/hosts", "note")
		if err != nil {
			t.Fatal(err)
		}
		return to, rec.Result().Cookies()[0]
	}
	finish := func(query string, cookies ...*http.Cookie) (auth.Handshake, error) {
		req := httptest.NewRequest("GET", googleConsole+"/auth/google/callback?"+query, nil)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		out, err := svc.FinishProvider(ctx, rec, req, "google")
		if set := rec.Result().Cookies(); len(set) != 1 || set[0].MaxAge >= 0 {
			t.Fatalf("the state cookie stays: %+v", set)
		}
		return out, err
	}

	to, cookie := start()
	u, err := url.Parse(to)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	// Signing in again must offer Google's account chooser, not reuse the
	// browser's default account silently.
	if u.Path != "/auth" || q.Get("redirect_uri") != googleConsole+"/auth/google/callback" || q.Get("prompt") != "select_account" || q.Get("scope") != "openid email profile" {
		t.Fatalf("authorize %s", to)
	}
	if !strings.HasPrefix(cookie.Name, "__Host-") || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge != 600 {
		t.Fatalf("cookie %+v", cookie)
	}
	out, err := finish(g.Approve(to, ada), cookie)
	if err != nil || out.Next != "/hosts" || out.Data != "note" {
		t.Fatalf("finish %+v %v", out, err)
	}
	if id := out.Identity; id.Provider != "google" || id.Subject != "g-1" || id.Email != "Ada@Example.com" || !id.EmailVerified || id.HostsMailbox || id.Label != "Ada@Example.com" || id.Name != "Ada Lovelace" || id.Picture == "" {
		t.Fatalf("identity %+v", id)
	}

	// Another browser, another key (a restart), too late, and a refusal.
	to, cookie = start()
	if _, err := finish(g.Approve(to, ada)); !errors.Is(err, store.ErrState) {
		t.Fatalf("no cookie: %v", err)
	}
	_, other := start()
	if _, err := finish(g.Approve(to, ada), other); !errors.Is(err, store.ErrState) {
		t.Fatalf("another sign-in's cookie: %v", err)
	}
	if _, err := finish("error=access_denied&"+g.Approve(to, ada), cookie); !errors.Is(err, store.ErrState) {
		t.Fatalf("declined: %v", err)
	}
	query := g.Approve(to, ada)
	clk.Advance(10 * time.Minute)
	if _, err := finish(query, cookie); !errors.Is(err, store.ErrState) {
		t.Fatalf("after ten minutes: %v", err)
	}
	to, cookie = start()
	svc = auth.New(memstore.New(), googleConfig(g), clk.Now)
	svc.SetHTTPClient(g.Client())
	if _, err := finish(g.Approve(to, ada), cookie); !errors.Is(err, store.ErrState) {
		t.Fatalf("after a restart: %v", err)
	}

	// A code Google does not know is a failure, not a bad state.
	to, cookie = start()
	u, _ = url.Parse(to)
	if _, err := finish("code=bogus&state="+u.Query().Get("state"), cookie); err == nil || errors.Is(err, store.ErrState) {
		t.Fatalf("unknown code: %v", err)
	}
}

func TestGoogleOff(t *testing.T) {
	g := googletest.New(t, time.Now)
	for name, change := range map[string]func(*config.Config){
		"not configured": func(c *config.Config) { c.GoogleClientID = "" },
		"no console":     func(c *config.Config) { c.ConsoleOrigin = "" },
		// The operator's list still has to name the console's callback.
		"callback not listed": func(c *config.Config) { c.OAuthRedirectURIs = []string{"https://evil.example/cb"} },
	} {
		cfg := googleConfig(g)
		change(&cfg)
		svc := auth.New(memstore.New(), cfg, nil)
		rec := httptest.NewRecorder()
		if _, err := svc.StartProvider(t.Context(), rec, "google", "/", ""); !errors.Is(err, auth.ErrUnavailable) || svc.ProviderOn("google") || len(rec.Result().Cookies()) != 0 {
			t.Errorf("%s: %v on=%v", name, err, svc.ProviderOn("google"))
		}
	}
	// A set-up that is only half there says so in the log.
	var logged bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	cfg := googleConfig(g)
	cfg.ConsoleOrigin = ""
	auth.New(memstore.New(), cfg, nil)
	if !strings.Contains(logged.String(), "BOT_API_CONSOLE_ORIGIN") {
		t.Fatalf("log %q", logged.String())
	}

	svc := auth.New(memstore.New(), googleConfig(g), nil)
	if !svc.ProviderOn("google") || svc.ProviderOn("github") {
		t.Fatal("google must be on and github off")
	}
	g.Close()
	if _, err := svc.StartProvider(t.Context(), httptest.NewRecorder(), "google", "/", ""); !errors.Is(err, auth.ErrUnavailable) {
		t.Fatalf("Google out of reach: %v", err)
	}
}
