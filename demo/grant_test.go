package demo

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hosted is a config that points at f, with a token file in a new folder.
func hosted(t *testing.T, f *fakeDeploybot) config {
	cfg := testConfig()
	cfg.APIOrigin, cfg.MCPResource = f.URL, f.URL+"/mcp"
	cfg.TokenFile = filepath.Join(t.TempDir(), "token.json")
	return cfg
}

// signedIn puts a working grant in the token file.
func signedIn(t *testing.T, f *fakeDeploybot, cfg config) {
	t.Helper()
	f.refresh = "refresh-first"
	if err := os.WriteFile(cfg.TokenFile, []byte(`{"client_id":"client-1","refresh_token":"refresh-first"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func onFile(t *testing.T, cfg config) savedGrant {
	t.Helper()
	var s savedGrant
	raw, err := os.ReadFile(cfg.TokenFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRefreshTokenIsSavedBeforeItsAccessTokenIsUsed(t *testing.T) {
	f := newFakeDeploybot(t)
	cfg := hosted(t, f)
	signedIn(t, f, cfg)
	g, err := openGrant(cfg, quiet)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		access, err := g.token(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got := onFile(t, cfg).RefreshToken; got != f.refresh || access != f.access {
			t.Fatalf("the file holds %q, the server expects %q", got, f.refresh)
		}
		if info, err := os.Stat(cfg.TokenFile); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v, err %v", info.Mode(), err)
		}
		before := f.issued
		if _, err := g.token(context.Background()); err != nil || f.issued != before {
			t.Fatalf("a fresh access token was renewed: %v", err)
		}
		g.expires = time.Now().Add(tokenSlack / 2)
	}
	if f.issued != 3 {
		t.Fatalf("%d renewals", f.issued)
	}
	// A restart goes on from the file.
	g2, err := openGrant(cfg, quiet)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g2.token(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestTokenThatCannotBeSavedIsNotUsed(t *testing.T) {
	f := newFakeDeploybot(t)
	cfg := hosted(t, f)
	signedIn(t, f, cfg)
	g, err := openGrant(cfg, quiet)
	if err != nil {
		t.Fatal(err)
	}
	good := g.path
	g.path = filepath.Join(t.TempDir(), "gone", "token.json")
	if _, err := g.token(context.Background()); err != errNotKept {
		t.Fatalf("token: %v", err)
	}
	g.path = good
	access, err := g.token(context.Background())
	if err != nil || access != f.access || f.issued != 1 {
		t.Fatalf("once the disk works again: %v, %d renewals", err, f.issued)
	}
	if onFile(t, cfg).RefreshToken != f.refresh {
		t.Fatal("the new refresh token was lost")
	}
}

func TestRevokedGrantIsForgottenWithOneLine(t *testing.T) {
	f := newFakeDeploybot(t)
	cfg := hosted(t, f)
	signedIn(t, f, cfg)
	f.refresh = "someone-revoked-it"
	var out bytes.Buffer
	g, err := openGrant(cfg, slog.New(slog.NewTextHandler(&out, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := g.token(context.Background()); err != errNoGrant {
			t.Fatalf("token: %v", err)
		}
	}
	if g.signedIn() || strings.Count(out.String(), "\n") != 1 || strings.Contains(out.String(), "refresh-first") {
		t.Fatalf("log:\n%s", out.String())
	}
	if _, err := os.Stat(cfg.TokenFile); !os.IsNotExist(err) {
		t.Fatalf("the file is still there: %v", err)
	}
}

func TestServerTroubleKeepsTheGrant(t *testing.T) {
	f := newFakeDeploybot(t)
	cfg := hosted(t, f)
	signedIn(t, f, cfg)
	g, err := openGrant(cfg, quiet)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := g.token(context.Background()); err == nil || !g.signedIn() || onFile(t, cfg).RefreshToken != "refresh-first" {
		t.Fatalf("err %v, signed in %v", err, g.signedIn())
	}
}

func TestSignIn(t *testing.T) {
	f := newFakeDeploybot(t)
	cfg := hosted(t, f)
	g, err := openGrant(cfg, quiet)
	if err != nil {
		t.Fatal(err)
	}
	to, err := g.authorizeURL(context.Background(), "state-1", "a-verifier")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(to)
	q := u.Query()
	if !strings.HasPrefix(to, f.URL+"/oauth/authorize?") || q.Get("resource") != cfg.MCPResource || q.Get("code_challenge_method") != "S256" ||
		q.Get("state") != "state-1" || q.Get("redirect_uri") != "https://demo.example.com/demo/callback" || q.Get("scope") != "deploybot" {
		t.Fatal(to)
	}
	if err := g.finish(context.Background(), "bad-code", "a-verifier"); err == nil || g.signedIn() {
		t.Fatalf("a bad code: %v", err)
	}
	if err := g.finish(context.Background(), "good-code", "a-verifier"); err != nil || !g.signedIn() {
		t.Fatal(err)
	}
	if onFile(t, cfg) != (savedGrant{"client-1", f.refresh}) {
		t.Fatal("the file does not hold the grant")
	}
	if err := g.finish(context.Background(), "good-code", "a-verifier"); err == nil {
		t.Fatal("a second sign-in replaced the first")
	}
}

func TestOnlyTheDemoAccountIsAccepted(t *testing.T) {
	all := newFakeDeploybot(t).slugs
	slugs := func(s ...string) func(*fakeDeploybot) { return func(f *fakeDeploybot) { f.slugs = s } }
	for name, change := range map[string]func(*fakeDeploybot){
		"one project more":                 slugs(append([]string{"tutored"}, all...)...),
		"one seat short":                   slugs(all[1:]...),
		"another project":                  slugs(append([]string{"tutored"}, all[1:]...)...),
		"a person's own":                   slugs("tutored"),
		"an admin of the organization":     func(f *fakeDeploybot) { f.via, f.orgs = "org", []string{"org-demo"} },
		"in the organization and projects": func(f *fakeDeploybot) { f.orgs = []string{"org-personal", "org-demo"} },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeDeploybot(t)
			change(f)
			cfg := hosted(t, f)
			signedIn(t, f, cfg)
			g, err := openGrant(cfg, quiet)
			if err != nil {
				t.Fatal(err)
			}
			bot := newDeploybot(cfg, g)
			p := newPool(cfg, bot, liveTiming, quiet)
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { defer close(done); watchAccount(ctx, g, bot, p, nil, quiet) }()
			for deadline := time.Now().Add(5 * time.Second); g.signedIn() && time.Now().Before(deadline); {
				time.Sleep(5 * time.Millisecond)
			}
			cancel()
			<-done
			if open, _ := p.open(); open || g.signedIn() || !f.revoked {
				t.Fatalf("open %v, signed in %v, revoked %v", open, g.signedIn(), f.revoked)
			}
			if len(f.tools) != 1 || f.tools[0] != "list_projects" {
				t.Fatalf("tools called as that account: %v", f.tools)
			}
		})
	}
}

func TestTokenFileFolderMustBeWritable(t *testing.T) {
	cfg := testConfig()
	cfg.TokenFile = filepath.Join(t.TempDir(), "missing", "token.json")
	if _, err := openGrant(cfg, quiet); err == nil {
		t.Fatal("a folder that is not there was accepted")
	}
}

func TestTheTokenDoesNotFollowARedirect(t *testing.T) {
	asked := make(chan struct{}, 1)
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked <- struct{}{} }))
	defer other.Close()
	mcpServer := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer mcpServer.Close()
	f := newFakeDeploybot(t)
	cfg := hosted(t, f)
	signedIn(t, f, cfg)
	cfg.MCPResource = mcpServer.URL + "/mcp"
	g, err := openGrant(cfg, quiet)
	if err != nil {
		t.Fatal(err)
	}
	if err := newDeploybot(cfg, g).checkAccount(t.Context()); err == nil {
		t.Fatal("a redirect was taken for an answer")
	}
	select {
	case <-asked:
		t.Fatal("the request went on to the other host")
	default:
	}
}

// Stopping during a renewal waits until the new refresh token is on disk: the
// old one is spent, so without the new one the demo account is signed out.
func TestStoppingKeepsTheNewRefreshToken(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	for name, listen := range map[string]string{"stopped": "127.0.0.1:0", "the port is taken": busy.Addr().String()} {
		t.Run(name, func(t *testing.T) {
			f := newFakeDeploybot(t)
			cfg := hosted(t, f)
			cfg.Listen = listen
			signedIn(t, f, cfg)
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			f.onRotate = func(string) {
				// A taken port stops the demo by itself. A stop from here too
				// could come before the demo listens, and then it never sees
				// that the port is taken.
				if name == "stopped" {
					stop()
				}
				time.Sleep(200 * time.Millisecond)
			}
			err := serve(ctx, cfg, consoleBuild, quiet)
			if (err != nil) != (listen != "127.0.0.1:0") {
				t.Fatalf("serve: %v", err)
			}
			time.Sleep(50 * time.Millisecond) // a renewal that nobody waited for has begun by now
			f.mu.Lock()
			want := f.refresh
			f.mu.Unlock()
			if got := onFile(t, cfg).RefreshToken; got != want {
				t.Fatalf("the file holds %q, the server expects %q", got, want)
			}
		})
	}
}
