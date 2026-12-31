package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/api"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/db"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

func TestReadTimeoutIsSet(t *testing.T) {
	body, err := os.ReadFile("run.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if !strings.Contains(text, "ReadTimeout:") || !strings.Contains(text, "30 * time.Second") {
		t.Fatal("REST ReadTimeout of 30s is missing")
	}
}

func TestRunMigrateIsOptIn(t *testing.T) {
	var opened, migrated, served bool
	d := deps{
		open: func(context.Context, string) (*db.DB, error) {
			opened = true
			return nil, errors.New("database connection failed")
		},
		migrate: func(context.Context, string, string) error {
			migrated = true
			return nil
		},
		serve: func(string, http.Handler, func()) error {
			served = true
			return nil
		},
	}
	getenv := func(k string) string {
		switch k {
		case "BOT_API_LISTEN":
			return "127.0.0.1:0"
		case "DATABASE_URL":
			return "postgres://example.invalid/deploybot"
		case "BOT_API_GOOGLE_CLIENT_ID":
			return "dummy-google-client-id"
		case "BOT_API_GOOGLE_CLIENT_SECRET":
			return "dummy-google-client-secret"
		case "BOT_API_DEVICE_VERIFICATION_URI":
			return "http://127.0.0.1/device"
		case "BOT_API_AGENT_WS_URL":
			return "ws://127.0.0.1/agent/v1/ws"
		case "BOT_API_OAUTH_REDIRECT_URIS":
			return "http://127.0.0.1/callback"
		default:
			return ""
		}
	}
	if err := run(context.Background(), nil, getenv, d); err == nil {
		t.Fatal("expected open to fail")
	}
	if !opened || migrated || served {
		t.Fatalf("opened=%v migrated=%v served=%v", opened, migrated, served)
	}

	opened, migrated, served = false, false, false
	err := run(context.Background(), []string{"--migrate"}, func(k string) string {
		if k == "BOT_API_MIGRATE_DATABASE_URL" {
			return "postgres://example.invalid/deploybot"
		}
		return ""
	}, d)
	if err != nil {
		t.Fatal(err)
	}
	if opened || !migrated || served {
		t.Fatalf("opened=%v migrated=%v served=%v", opened, migrated, served)
	}
}

func TestRunRejectsMCPSecretMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp-secret")
	if err := os.WriteFile(path, []byte("test-mcp-client-secret-0123456789ab\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	var opened bool
	d := deps{
		open: func(context.Context, string) (*db.DB, error) {
			opened = true
			return nil, errors.New("database connection failed")
		},
		migrate: func(context.Context, string, string) error { return nil },
		serve:   func(string, http.Handler, func()) error { return nil },
	}
	getenv := func(k string) string {
		switch k {
		case "BOT_API_LISTEN":
			return "127.0.0.1:0"
		case "DATABASE_URL":
			return "postgres://example.invalid/deploybot"
		case "BOT_API_GOOGLE_CLIENT_ID":
			return "dummy-google-client-id"
		case "BOT_API_GOOGLE_CLIENT_SECRET":
			return "dummy-google-client-secret"
		case "BOT_API_DEVICE_VERIFICATION_URI":
			return "http://127.0.0.1/device"
		case "BOT_API_AGENT_WS_URL":
			return "ws://127.0.0.1/agent/v1/ws"
		case "BOT_API_OAUTH_REDIRECT_URIS":
			return "http://127.0.0.1/callback"
		case "BOT_API_MCP_RESOURCE":
			return "http://mcp.example"
		case "BOT_API_MCP_CLIENT_SECRET_FILE":
			return path
		default:
			return ""
		}
	}
	err := run(context.Background(), nil, getenv, d)
	if err == nil || !strings.Contains(err.Error(), "0600") {
		t.Fatalf("mode error: %v", err)
	}
	if opened {
		t.Fatal("bad secret file opened the database")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	err = run(context.Background(), nil, getenv, d)
	if err == nil || !opened {
		t.Fatalf("0600 file err=%v opened=%v", err, opened)
	}
}

func walkGo(root string) ([]string, error) {
	var out []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() && (info.Name() == ".git" || info.Name() == "vendor") {
			return filepath.SkipDir
		}
		// Test files quote SQL phrases when they assert on migration text.
		// They are not a server path that runs DDL.
		if !info.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			out = append(out, path)
		}
		return nil
	})
	return out, err
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func containsAny(s, sub string) bool {
	return strings.Contains(s, sub)
}

func TestNoDDLInGo(t *testing.T) {
	// The phrases are split so this file does not contain them.
	needles := []string{"CREATE " + "TABLE", "create_" + "hypertable"}
	root := "."
	entries, err := walkGo(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range entries {
		if containsAny(path, "migrations/") {
			continue
		}
		body := readFile(t, path)
		for _, n := range needles {
			if containsAny(body, n) {
				t.Errorf("%s contains %s", path, n)
			}
		}
	}
}

func TestRunUnknownArgumentExitsOne(t *testing.T) {
	if code := Run(context.Background(), []string{"--bogus"}); code != 1 {
		t.Fatalf("Run(--bogus) = %d, want 1", code)
	}
}

func TestOrgSource(t *testing.T) {
	if got, err := orgSource(""); err != nil || got.Chosen {
		t.Fatalf("unset %+v %v", got, err)
	}
	if got, err := orgSource("none"); err != nil || !got.Chosen || got.Mapping != nil {
		t.Fatalf("none %+v %v", got, err)
	}
	if _, err := orgSource(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("missing file accepted")
	}
	path := filepath.Join(t.TempDir(), "orgs.json")
	if err := os.WriteFile(path, []byte(`{"orgs":[{"slug":"mtc","name":"MTC","owner_email":"o@example.com","projects":["p"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := orgSource(path); err != nil || !got.Chosen || got.Mapping == nil {
		t.Fatalf("file %+v %v", got, err)
	}
}

// TestGitHubClientConfig is api-v1 v1.29 item 1: both settings and a console
// origin turn Connect GitHub on; a set file that fails the checks stops startup.
func TestGitHubClientConfig(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "gh")
	if err := os.WriteFile(good, []byte("gh-secret-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loose := filepath.Join(dir, "loose")
	if err := os.WriteFile(loose, []byte("gh-secret-value\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{GitHubClientID: "cid", GitHubClientSecretFile: good, ConsoleOrigin: "http://console.test"}
	if c, err := githubClient(cfg); err != nil || c == nil {
		t.Fatalf("configured %v %v", c, err)
	}
	for name, c := range map[string]config.Config{
		"no id":     {GitHubClientSecretFile: good, ConsoleOrigin: "http://console.test"},
		"no file":   {GitHubClientID: "cid", ConsoleOrigin: "http://console.test"},
		"no origin": {GitHubClientID: "cid", GitHubClientSecretFile: good},
	} {
		if got, err := githubClient(c); err != nil || got != nil {
			t.Fatalf("%s: %v %v", name, got, err)
		}
	}
	cfg.GitHubClientSecretFile = loose
	if _, err := githubClient(cfg); err == nil || strings.Contains(err.Error(), "gh-secret-value") {
		t.Fatalf("loose file %v", err)
	}
}

// TestStartProblemsOff is spec-bell-problems L8: with BOT_API_PROBLEMS=off
// the API sets no deploy hook on the hub and starts no sweep; otherwise it
// does both.
func TestStartProblemsOff(t *testing.T) {
	for _, value := range []string{"off", "on", ""} {
		getenv := func(k string) string {
			switch k {
			case "BOT_API_LISTEN":
				return "127.0.0.1:0"
			case "DATABASE_URL":
				return "postgres://example.invalid/deploybot"
			case "BOT_API_GOOGLE_CLIENT_ID":
				return "dummy-google-client-id"
			case "BOT_API_GOOGLE_CLIENT_SECRET":
				return "dummy-google-client-secret"
			case "BOT_API_DEVICE_VERIFICATION_URI":
				return "http://127.0.0.1/device"
			case "BOT_API_AGENT_WS_URL":
				return "ws://127.0.0.1/agent/v1/ws"
			case "BOT_API_OAUTH_REDIRECT_URIS":
				return "http://127.0.0.1/callback"
			case "BOT_API_PROBLEMS":
				return value
			}
			return ""
		}
		cfg, err := config.FromEnv(getenv, false)
		if err != nil {
			t.Fatalf("%q: %v", value, err)
		}
		hooked := false
		swept := make(chan struct{}, 1)
		startProblems(context.Background(), cfg.ProblemsOff, slog.New(slog.NewTextHandler(io.Discard, nil)),
			func() { hooked = true }, func(context.Context) { swept <- struct{}{} })
		if value == "off" {
			select {
			case <-swept:
				t.Fatal("off: the sweep started")
			case <-time.After(50 * time.Millisecond):
			}
			if hooked {
				t.Fatal("off: the deploy hook was set")
			}
			continue
		}
		select {
		case <-swept:
		case <-time.After(5 * time.Second):
			t.Fatalf("%q: no sweep", value)
		}
		if !hooked {
			t.Fatalf("%q: no deploy hook", value)
		}
	}
}

// TestStartBackgroundUpkeep is spec-github-token-refresh §10.1 (T4): the
// GitHub login upkeep starts with BOT_API_PROBLEMS=off, when the problem
// sweep does not, and also with the problems on.
func TestStartBackgroundUpkeep(t *testing.T) {
	for _, problemsOff := range []bool{true, false} {
		ctx, cancel := context.WithCancel(context.Background())
		swept := make(chan struct{}, 1)
		upkept := make(chan struct{}, 1)
		startBackground(ctx, config.Config{ProblemsOff: problemsOff}, slog.New(slog.NewTextHandler(io.Discard, nil)),
			func() {}, func(context.Context) { swept <- struct{}{} }, func(context.Context) { upkept <- struct{}{} })
		select {
		case <-upkept:
		case <-time.After(5 * time.Second):
			t.Fatalf("problems off %v: upkeep not started", problemsOff)
		}
		if problemsOff {
			select {
			case <-swept:
				t.Fatal("problems off: the sweep started")
			case <-time.After(50 * time.Millisecond):
			}
		} else {
			select {
			case <-swept:
			case <-time.After(5 * time.Second):
				t.Fatal("problems on: no sweep")
			}
		}
		cancel()
	}
}

type fakeReleaseStore struct {
	calls []string
	err   error
}

func (f *fakeReleaseStore) RecordReleaseServed(_ context.Context, v string, _ time.Time) error {
	f.calls = append(f.calls, v)
	return f.err
}

// api-v1 v1.57: the API records its own version at startup; "unknown" (an
// unparsable CHANGELOG) is not recorded, and a failure only logs one line.
func TestRecordReleaseServed(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	f := &fakeReleaseStore{}
	recordReleaseServed(context.Background(), f, "0.2.48", time.Now(), log)
	recordReleaseServed(context.Background(), f, "unknown", time.Now(), log)
	if len(f.calls) != 1 || f.calls[0] != "0.2.48" || buf.Len() != 0 {
		t.Fatalf("calls %v log %q", f.calls, buf.String())
	}
	// The cause is logged so an operator can tell a missing grant from a
	// missing table, but never a connection URL.
	f.err = errors.New("permission denied for table release_first_served")
	recordReleaseServed(context.Background(), f, "0.2.48", time.Now(), log)
	f.err = errors.New("dial postgres://deploybot_api:secret@db/deploybot")
	recordReleaseServed(context.Background(), f, "0.2.48", time.Now(), log)
	out := buf.String()
	if strings.Count(out, "\n") != 2 || strings.Count(out, "level=WARN") != 2 || !strings.Contains(out, "permission denied") ||
		strings.Contains(out, "secret") || !strings.Contains(out, "err=redacted") {
		t.Fatalf("log %q", out)
	}
}

// api-v1 v1.84: a bad mail setting stops the start before the database, and
// its error names no value.
func TestAccountMail(t *testing.T) {
	if s, err := mailSender(config.Config{}); err != nil || s != nil {
		t.Fatalf("no sender: %v %v", s, err)
	}
	if m, err := accountMail(config.Config{}, nil); err != nil || m != nil {
		t.Fatalf("off: %v %v", m, err)
	}
	good := config.Config{ResendAPIKey: "re_test_not_a_key", AccountSalt: "0123456789abcdef", MailFrom: "Deploybot <no-reply@example.com>",
		ConsoleOrigin: "https://console.example.com"}
	sender, err := mailSender(good)
	if err != nil || sender == nil {
		t.Fatalf("sender: %v", err)
	}
	if m, err := accountMail(good, sender); err != nil || m.Origin != good.ConsoleOrigin || m.Sender == nil || string(m.Salt) != good.AccountSalt {
		t.Fatalf("on: %+v %v", m, err)
	}
	// api-v1 v1.107: asked for only with the Turnstile keys.
	if m, err := accountMail(good, sender); err != nil || m.HumanCheck != nil {
		t.Fatalf("a check without keys: %+v %v", m, err)
	}
	checked := good
	checked.TurnstileSiteKey, checked.TurnstileSecretKey = "site-1", "ts_test"
	if m, err := accountMail(checked, sender); err != nil || m.HumanCheck == nil || m.HumanCheck.SiteKey != "site-1" || m.HumanCheck.Checker == nil {
		t.Fatalf("check: %+v %v", m, err)
	}
	checked.TurnstileSecretKey, checked.TurnstileSecretKeyFile = "", filepath.Join(t.TempDir(), "none")
	if _, err := accountMail(checked, sender); err == nil {
		t.Fatal("a missing secret key file was taken")
	}
	bad := good
	bad.AccountSalt = "short"
	if _, err := accountMail(bad, sender); err == nil || strings.Contains(err.Error(), "re_test") {
		t.Fatalf("short salt: %v", err)
	}
	// api-v1 v1.95: the key and the sender alone send host problem emails and
	// leave email sign-in off; without a salt only the notices go out (v1.97).
	hostsOnly := good
	hostsOnly.AccountSalt = ""
	if s, err := mailSender(hostsOnly); err != nil || s == nil {
		t.Fatalf("host emails only: %v", err)
	}
	if m, err := accountMail(hostsOnly, sender); err != nil || m == nil || m.Salt != nil || m.Sender == nil {
		t.Fatalf("notices without email sign-in: %+v %v", m, err)
	}
}

// Each limit reaches the part that applies it, with values that are not the defaults.
func TestLimitsReachWhatAppliesThem(t *testing.T) {
	env := map[string]string{
		"BOT_ASSISTANT_DAY_BUDGET_USD": "7", "BOT_ASSISTANT_PERSON_DAY_USD": "0.35", "BOT_ASSISTANT_PERSON_30_DAYS_USD": "4", "BOT_ASSISTANT_PERSON_DAY_MESSAGES": "0", "BOT_ASSISTANT_RUNNING": "8",
		"BOT_API_MAIL_NOTICES_HOUR": "1", "BOT_API_MAIL_NOTICES_PERSON_DAY": "2", "BOT_API_MAIL_PROBLEM_GAP_MINUTES": "3", "BOT_API_MAIL_PROBLEM_QUIET_HOURS": "4",
		"BOT_FEEDBACK_DAY_REPORTS": "5", "BOT_FEEDBACK_PERSON_DAY_REPORTS": "6", "BOT_FEEDBACK_PERSON_DAY_ADDITIONS": "7", "BOT_FEEDBACK_REPORT_ADDITIONS": "9",
	}
	l, err := serverLimits(config.Config{}, func(name string) string { return env[name] }, &db.DB{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	v := l.Values()
	if got, want := api.AssistantLimitsOf(v), (api.AssistantLimits{Day: 7_000_000, PersonDay: 350_000, Person30Days: 4_000_000, Running: 8}); got != want {
		t.Errorf("assistant %+v", got)
	}
	if got, want := api.NoticeLimitsOf(v), (api.NoticeLimits{Hour: 1, PersonDay: 2, ProblemGap: 3 * time.Minute, ProblemQuiet: 4 * time.Hour}); got != want {
		t.Errorf("notices %+v", got)
	}
	if got, want := api.ReportLimitsOf(v), (api.ReportLimits{Reports: 5, PersonReports: 6, PersonAdditions: 7, ReportAdditions: 9}); got != want {
		t.Errorf("reports %+v", got)
	}
	if hour, day := limits.Count(limits.Defaults(), limits.MailHour), limits.Count(limits.Defaults(), limits.MailDay); hour != account.DefaultMailCap || day != account.DefaultDailyMails {
		t.Errorf("the defaults of the mail caps are %d and %d here, and others in package account", hour, day)
	}
}

// A support agent key saved in the console never stops the start: one the
// agent cannot start with is found here and skipped.
func TestRunsWithSavedSupportKey(t *testing.T) {
	host := config.Config{ConsoleEmbed: true, AssistantModel: config.DefaultAssistantModel}
	getenv := func(string) string { return "" }
	noConsole, noPrice := host, host
	noConsole.ConsoleEmbed, noPrice.AssistantModel = false, "claude-made-up"
	for name, c := range map[string]struct {
		host config.Config
		ok   bool
	}{"good": {host, true}, "no console": {noConsole, false}, "a model without a price": {noPrice, false}} {
		if err := runsWith(c.host, getenv, &db.DB{}, nil); err != nil {
			t.Fatalf("%s, no key: %v", name, err)
		}
		saved := c.host.WithSaved(map[string]string{config.AssistantAPIKeyName: "marker"})
		err := runsWith(saved, getenv, &db.DB{}, nil)
		if (err == nil) != c.ok || err != nil && strings.Contains(err.Error(), "marker") {
			t.Fatalf("%s: %v", name, err)
		}
		if saved.AssistantTrialOff {
			t.Fatal("a saved key opened the agent to everyone")
		}
	}
	// A variable too small for one answer stops nothing without an assistant,
	// and keeps a saved key out of use.
	small := func(name string) string { return map[string]string{"BOT_ASSISTANT_PERSON_DAY_USD": "0.001"}[name] }
	if err := runsWith(host, small, &db.DB{}, nil); err != nil {
		t.Errorf("no assistant: %v", err)
	}
	if err := runsWith(host.WithSaved(map[string]string{config.AssistantAPIKeyName: "marker"}), small, &db.DB{}, nil); err == nil || !strings.Contains(err.Error(), "BOT_ASSISTANT_PERSON_DAY_USD") {
		t.Errorf("too small for one answer: %v", err)
	}
}

type fakeAdoption struct {
	store.AdoptionStore
	out store.Adoption
	err error
}

func (f fakeAdoption) AdoptAccounts(context.Context, bool, time.Time) (store.Adoption, error) {
	return f.out, f.err
}

// The first start without a yes stops the server and says what to do; any
// other outcome but an error lets it go on.
func TestAdoptAccounts(t *testing.T) {
	broken := errors.New("broken")
	for name, tc := range map[string]struct {
		st   fakeAdoption
		want string
		logs string
	}{
		"needs a yes": {fakeAdoption{out: store.Adoption{Joined: 3}, err: store.ErrAdoptionNeedsYes}, "BOT_API_ACCOUNTS_ADOPTION=approved is needed for the first start of this version", "people_joined=3"},
		"broken":      {fakeAdoption{err: broken}, "broken", ""},
		"ran":         {fakeAdoption{out: store.Adoption{Ran: true, Joined: 2}}, "", "people_joined=2"},
		"ran before":  {fakeAdoption{}, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			err := adoptAccounts(context.Background(), tc.st, false, time.Now(), slog.New(slog.NewTextHandler(&buf, nil)))
			if got := fmt.Sprint(err); (tc.want == "" && err != nil) || (tc.want != "" && got != tc.want) {
				t.Errorf("error %v, want %q", err, tc.want)
			}
			if (tc.logs == "") != (buf.Len() == 0) || !strings.Contains(buf.String(), tc.logs) {
				t.Errorf("log %q, want %q", buf.String(), tc.logs)
			}
		})
	}
}

func TestHostSessionLimits(t *testing.T) {
	got := hostSessionLimits(config.Config{RelaySessionMinutes: 20, RelayRequestMinutes: 2, RelayPersonRequests: 3, RelaySessionCommands: 4, RelayLogDays: 5, RelayHeldHours: 6, RelayAwayMinutes: 7})
	want := api.HostSessionLimits{Minutes: 20, RequestTTL: 2 * time.Minute, PersonHour: 3, Commands: 4, CommandsKeep: 120 * time.Hour, Held: 6 * time.Hour, Away: 7 * time.Minute}
	if got != want {
		t.Fatalf("%+v", got)
	}
}
