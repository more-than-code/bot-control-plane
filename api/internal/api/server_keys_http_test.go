package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/humancheck"
	"github.com/more-than-code/product-kit/server/llm/anthropic"
	"github.com/more-than-code/product-kit/server/mail/mailtest"
)

// Saving the server's own keys (api-v1 v1.118, docs/spec-server-keys-in-console.md).

const (
	settingsSave        = "/v1/server-settings/save"
	settingsClear       = "/v1/server-settings/clear"
	turnstileSiteName   = "BOT_API_TURNSTILE_SITE_KEY"
	turnstileSecretName = "BOT_API_TURNSTILE_SECRET_KEY"
	webhookSecretName   = "BOT_API_AGENT_RELEASE_WEBHOOK_SECRET"
	markerSecret        = "marker-turnstile-secret-7Qx9"
	supportKeyName      = "BOT_ASSISTANT_API_KEY"
	markerClaude        = "marker-claude-key-7Qx9"
	markerHook          = "marker-webhook-secret-7Qx9-0123456789abcdef"
)

// fakeCloudflare passes one secret with one token, and counts the questions.
type fakeCloudflare struct {
	calls int
	err   error
	hosts []string
}

func (f *fakeCloudflare) new(secret string, hosts ...string) (humancheck.Checker, error) {
	f.hosts = hosts
	return checkFunc(func(action, token string) (bool, error) {
		f.calls++
		return secret == markerSecret && token == "good" && action == robotCheckAction, f.err
	}), nil
}

type checkFunc func(action, token string) (bool, error)

func (f checkFunc) Check(_ context.Context, action, token string) (bool, error) {
	return f(action, token)
}

// keysWorld is the owner with a passkey on a server with email sign-in.
type keysWorld struct {
	*pkWorld
	t     *testing.T
	cf    *fakeCloudflare
	logs  *bytes.Buffer
	host  config.Config
	env   map[string]string // the variables of the limits, by key
	owner store.User
	tok   string
	phone *passkeytest.Authenticator
}

func newKeysWorld(t *testing.T) *keysWorld {
	t.Helper()
	k := &keysWorld{pkWorld: newPKWorld(t), t: t, cf: &fakeCloudflare{}, logs: &bytes.Buffer{}}
	k.srv.Log = slog.New(slog.NewTextHandler(k.logs, nil))
	k.srv.NewRobotCheck = k.cf.new
	k.setEmail(true)
	k.owner = k.user("alex@ex.com", "Alex")
	k.tok = k.token(k.owner.ID)
	k.phone = passkeytest.New(testConsoleOrigin)
	addPasskey(t, k.world, k.tok, k.phone, "Phone")
	if err := k.mem.SetServerOwner(k.owner.ID); err != nil {
		t.Fatal(err)
	}
	k.restart()
	return k
}

func (k *keysWorld) setEmail(on bool) {
	k.t.Helper()
	m := &account.Mail{Sender: &mailtest.Recorder{}, Origin: testConsoleOrigin}
	k.host.AccountSalt = ""
	if on {
		m.Salt, k.host.AccountSalt = []byte("0123456789abcdef"), "0123456789abcdef"
	}
	svc, err := account.New(account.Options{Store: k.mem, Audit: k.srv.Audit, Log: k.srv.Log, Now: k.srv.Now, Mail: m})
	if err != nil {
		k.t.Fatal(err)
	}
	k.srv.Auth.SetAccounts(svc)
}

// restart does what a start does, and answers the values it runs with.
func (k *keysWorld) restart() map[string]string {
	k.t.Helper()
	use, saved, err := UseSavedSettings(context.Background(), k.mem, k.srv.Secrets, k.host, func(c config.Config) error {
		if c.HumanCheckConfigured() && !c.EmailConfigured() {
			return errors.New("needs email sign-in")
		}
		return nil
	}, k.srv.Log)
	if err != nil {
		k.t.Fatal(err)
	}
	setLimits(k.t, k.srv, k.env)
	k.srv.Saved, k.srv.Settings = saved, k.host.WithSaved(use).Settings()
	return use
}

// check answers a prompt made with body, such as {"purpose":"save",...}.
func (k *keysWorld) check(body string) string {
	k.t.Helper()
	k.advance(time.Minute) // the limit is 10 prompts a minute
	status, env, raw := pkCall(k.t, k.world, k.tok, http.MethodPost, settingsChallenge, body)
	mustHTTP(k.t, status, env, http.StatusOK, "ok", "ok")
	var c struct {
		Credential json.RawMessage `json:"credential"`
	}
	if err := json.Unmarshal([]byte(credentialJSON(k.phone.Assert(optionsOf(k.t, raw)))), &c); err != nil {
		k.t.Fatal(err)
	}
	return string(c.Credential)
}

func (k *keysWorld) saveCheck(group string) string {
	return k.check(`{"purpose":"save","group":"` + group + `"}`)
}

func saveBody(credential string, values map[string]string, proof string) string {
	raw, _ := json.Marshal(map[string]any{"credential": json.RawMessage(credential), "values": values, "proof": proof})
	return string(raw)
}

func pair(site, secret string) map[string]string {
	return map[string]string{turnstileSiteName: site, turnstileSecretName: secret}
}

func (k *keysWorld) stored() int {
	k.t.Helper()
	rows, err := k.mem.ServerSettings(context.Background())
	if err != nil {
		k.t.Fatal(err)
	}
	return len(rows)
}

// refused is a call that changes nothing and asks Cloudflare nothing.
func (k *keysWorld) refused(what, tok, path, body string, status int, code string) {
	k.t.Helper()
	rows, calls := k.stored(), k.cf.calls
	got, env, raw := pkCall(k.t, k.world, tok, http.MethodPost, path, body)
	if got != status || env.Code != code || strings.Contains(raw, markerSecret) || strings.Contains(raw, markerHook) {
		k.t.Fatalf("%s: %d %s", what, got, raw)
	}
	if k.stored() != rows || k.cf.calls != calls {
		k.t.Fatalf("%s: %d rows, was %d; %d questions, was %d", what, k.stored(), rows, k.cf.calls, calls)
	}
}

func (k *keysWorld) ok(path, body string) map[string]settingView {
	k.t.Helper()
	status, env, raw := pkCall(k.t, k.world, k.tok, http.MethodPost, path, body)
	mustHTTP(k.t, status, env, http.StatusOK, "ok", "ok")
	if strings.Contains(raw, markerSecret) || strings.Contains(raw, markerHook) {
		k.t.Fatalf("a secret in %s", raw)
	}
	var got struct {
		Payload struct {
			Features []settingsFeature `json:"features"`
			Settings []settingView     `json:"settings"`
		} `json:"payload"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil || len(got.Payload.Features) != 7 {
		k.t.Fatalf("%v %s", err, raw)
	}
	out := map[string]settingView{}
	for _, s := range got.Payload.Settings {
		out[s.Name] = s
	}
	return out
}

func (k *keysWorld) list() map[string]settingView {
	k.t.Helper()
	return k.ok(settingsRead, `{"credential":`+k.check("")+`}`)
}

func (k *keysWorld) want(got settingView, set bool, origin string, editable bool, pending, reason string) {
	k.t.Helper()
	if got.Set != set || got.Origin != origin || got.Editable != editable || got.Pending != pending || got.Reason != reason {
		k.t.Fatalf("%+v, want set %v, origin %q, editable %v, pending %q, reason %q", got, set, origin, editable, pending, reason)
	}
}

func TestSaveServerKeys(t *testing.T) {
	k := newKeysWorld(t)
	k.want(k.list()[turnstileSecretName], false, "", true, "", "")

	// The robot check: one prompt, then the pair with its proof.
	got := k.ok(settingsSave, saveBody(k.saveCheck("robot-check"), pair(" site-1 ", markerSecret+"\n"), "good"))
	k.want(got[turnstileSiteName], false, "console", true, "restart", "")
	k.want(got[turnstileSecretName], false, "console", true, "restart", "")
	if k.cf.calls != 1 || len(k.cf.hosts) != 1 || strings.Contains(k.cf.hosts[0], "/") || !strings.Contains(testConsoleOrigin, k.cf.hosts[0]) {
		t.Fatalf("Cloudflare %+v", k.cf)
	}
	if use := k.restart(); use[turnstileSiteName] != "site-1" || use[turnstileSecretName] != markerSecret {
		t.Fatal("the pair is not in use after a restart")
	}
	got = k.list()
	k.want(got[turnstileSiteName], true, "console", true, "", "")
	k.want(got[turnstileSecretName], true, "console", true, "", "")
	if got[turnstileSiteName].Value != "site-1" || got[turnstileSecretName].Value != "" || got[turnstileSecretName].Source != "" {
		t.Fatalf("%+v %+v", got[turnstileSiteName], got[turnstileSecretName])
	}

	// The webhook secret needs no proof and asks nobody.
	got = k.ok(settingsSave, saveBody(k.saveCheck("agent-release-webhook"), map[string]string{webhookSecretName: markerHook}, ""))
	k.want(got[webhookSecretName], false, "console", true, "restart", "")
	k.want(got[turnstileSecretName], true, "console", true, "", "")
	if k.cf.calls != 1 || k.restart()[webhookSecretName] != markerHook {
		t.Fatalf("webhook, %d questions", k.cf.calls)
	}

	// Cleared: in use until the restart.
	got = k.ok(settingsClear, `{"credential":`+k.check(`{"purpose":"clear","group":"robot-check"}`)+`,"group":"robot-check"}`)
	k.want(got[turnstileSecretName], true, "", true, "restart", "")
	// Again: nothing is left to clear, so nothing is on record twice.
	k.ok(settingsClear, `{"credential":`+k.check(`{"purpose":"clear","group":"robot-check"}`)+`,"group":"robot-check"}`)
	if use := k.restart(); use[turnstileSecretName] != "" || use[webhookSecretName] != markerHook {
		t.Fatal("clear")
	}
	k.want(k.list()[turnstileSecretName], false, "", true, "", "")
	if saves, clears := settingsAudits(k.world, audit.ActionServerSettingsSave), settingsAudits(k.world, audit.ActionServerSettingsClear); saves != 2 || clears != 1 {
		t.Fatalf("%d saves, %d clears on record", saves, clears)
	}

	// The bell, and no value in it, in a log line or in an audit row.
	status, env, raw := pkCall(t, k.world, k.tok, http.MethodGet, "/v1/me/notifications", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if strings.Count(raw, `"server_setting_saved"`) != 2 || strings.Count(raw, `"server_setting_cleared"`) != 1 || !strings.Contains(raw, `"label":"robot-check"`) {
		t.Fatalf("bell %s", raw)
	}
	all := raw + k.logs.String()
	for _, row := range k.mem.AllAudits() {
		all += string(row.Detail)
	}
	for _, marker := range []string{markerSecret, markerHook, "site-1"} {
		if strings.Contains(all, marker) {
			t.Fatalf("%s is in a log line, an audit row or a notice", marker)
		}
	}
	if !strings.Contains(all, turnstileSecretName) {
		t.Fatal("the audit row does not name the setting")
	}
	k.pkWorld.advance(8 * 24 * time.Hour)
	if notices, err := k.srv.serverSettingsNotices(context.Background(), k.owner.ID); err != nil || len(notices) != 0 {
		t.Fatalf("old notices %v %v", notices, err)
	}
}

func TestSaveServerKeysRefusals(t *testing.T) {
	k := newKeysWorld(t)
	good := pair("site-1", markerSecret)
	hook := map[string]string{webhookSecretName: markerHook}
	clearBody := func(credential string) string { return `{"credential":` + credential + `,"group":"robot-check"}` }

	// Only the owner, in the console.
	mira := k.user("mira@ex.com", "Mira")
	for path, body := range map[string]string{settingsSave: saveBody(`{}`, good, "good"), settingsClear: clearBody(`{}`)} {
		k.refused("someone else", k.token(mira.ID), path, body, http.StatusNotFound, "not_found")
		k.refused("an agent", tokenKind(t, k.world, k.owner.ID, store.KindDelegated), path, body, http.StatusForbidden, "forbidden")
		k.refused("signed out", "", path, body, http.StatusUnauthorized, "unauthorized")
		k.refused("no check", k.tok, path, body, http.StatusForbidden, "forbidden")
		// Adding the passkey left a current 5-minute check: it opens nothing.
		k.refused("an empty check", k.tok, path, strings.Replace(body, `"credential":{}`, `"credential":null`, 1), http.StatusForbidden, "forbidden")
	}

	// A check is good for the purpose and group it names, once.
	for what, made := range map[string]string{
		"made to open the page": "", "made to read": `{"purpose":"read"}`,
		"made to clear":          `{"purpose":"clear","group":"robot-check"}`,
		"made for another group": `{"purpose":"save","group":"agent-release-webhook"}`,
	} {
		k.refused(what, k.tok, settingsSave, saveBody(k.check(made), good, "good"), http.StatusForbidden, "forbidden")
	}
	k.refused("save, to clear", k.tok, settingsClear, clearBody(k.saveCheck("robot-check")), http.StatusForbidden, "forbidden")
	k.refused("save, to read", k.tok, settingsRead, `{"credential":`+k.saveCheck("robot-check")+`}`, http.StatusForbidden, "forbidden")
	used := k.saveCheck("agent-release-webhook")
	k.ok(settingsSave, saveBody(used, hook, ""))
	k.refused("used before", k.tok, settingsSave, saveBody(used, hook, ""), http.StatusForbidden, "forbidden")

	// Names outside the list or of two groups never reach the check.
	for _, values := range []map[string]string{nil, {}, {"BOT_API_RESEND_API_KEY": "x"}, {turnstileSiteName: "s", webhookSecretName: markerHook}, {turnstileSiteName: "s", "HTTPS_PROXY": "x"}} {
		k.refused("names", k.tok, settingsSave, saveBody(`{}`, values, "good"), http.StatusBadRequest, "validation")
	}
	k.refused("unknown group", k.tok, settingsClear, `{"credential":{},"group":"mail"}`, http.StatusBadRequest, "validation")
	for _, body := range []string{`{"purpose":"save"}`, `{"purpose":"save","group":"mail"}`, `{"purpose":"read","group":"robot-check"}`, `{"group":"robot-check"}`, `{"purpose":"open","group":"robot-check"}`} {
		k.refused(body, k.tok, settingsChallenge, body, http.StatusBadRequest, "validation")
	}

	// Values the server could not run with.
	for what, values := range map[string]map[string]string{
		"half a pair": {turnstileSiteName: "site-1"}, "an empty half": pair("site-1", " "),
		"a line break": pair("site-1", "a\nb"), "a control character": pair("si\x00te", markerSecret),
		"too long": pair("site-1", strings.Repeat("x", 513)),
	} {
		k.refused(what, k.tok, settingsSave, saveBody(k.saveCheck("robot-check"), values, "good"), http.StatusBadRequest, "validation")
	}
	k.refused("a short secret", k.tok, settingsSave, saveBody(k.saveCheck("agent-release-webhook"), map[string]string{webhookSecretName: "short"}, ""), http.StatusBadRequest, "validation")

	// Cloudflare refuses the pair, or cannot be asked.
	rows := k.stored()
	for _, c := range []struct {
		proof, secret string
		err           error
		status        int
		code          string
	}{
		{"bad", markerSecret, nil, http.StatusBadRequest, "validation"},
		{"", markerSecret, nil, http.StatusBadRequest, "validation"},
		{"good", "another-secret", nil, http.StatusBadRequest, "validation"},
		{"good", markerSecret, errors.New("no answer"), http.StatusServiceUnavailable, "unavailable"},
	} {
		k.cf.err = c.err
		status, env, raw := pkCall(t, k.world, k.tok, http.MethodPost, settingsSave, saveBody(k.saveCheck("robot-check"), pair("site-1", c.secret), c.proof))
		if status != c.status || env.Code != c.code || k.stored() != rows {
			t.Fatalf("%+v: %d %s", c, status, raw)
		}
	}
	k.cf.err = nil

	// The host sets one name of the pair, here as a file.
	made := k.saveCheck("robot-check")
	k.host.TurnstileSecretKeyFile = "/etc/x"
	k.restart()
	k.refused("on the host, asked", k.tok, settingsChallenge, `{"purpose":"save","group":"robot-check"}`, http.StatusConflict, "conflict")
	k.refused("on the host", k.tok, settingsSave, saveBody(made, good, "good"), http.StatusConflict, "conflict")
	got := k.list()
	k.want(got[turnstileSecretName], true, "host", false, "", "")
	k.want(got[turnstileSiteName], false, "", false, "", "")
	k.want(got["BOT_API_ACCOUNT_SALT"], true, "host", false, "", "")
	k.want(got["BOT_API_RESEND_API_KEY"], false, "", false, "", "")
	k.host.TurnstileSecretKeyFile = ""
	k.restart()

	// The robot check needs email sign-in, and saving needs the secrets key.
	k.setEmail(false)
	k.refused("no email sign-in", k.tok, settingsChallenge, `{"purpose":"save","group":"robot-check"}`, http.StatusServiceUnavailable, "unavailable")
	k.setEmail(true)
	made = k.saveCheck("robot-check")
	k.srv.Secrets = nil
	k.refused("no secrets key, asked", k.tok, settingsChallenge, `{"purpose":"save","group":"robot-check"}`, http.StatusServiceUnavailable, "unavailable")
	k.refused("no secrets key", k.tok, settingsSave, saveBody(made, good, "good"), http.StatusServiceUnavailable, "unavailable")

	// The bell tells of the one save that worked, not of the refused ones.
	if notices, err := k.srv.serverSettingsNotices(context.Background(), k.owner.ID); err != nil || len(notices) != 1 {
		t.Fatalf("notices %v %v", notices, err)
	}

	// No passkey.
	if _, err := k.mem.DeletePasskey(context.Background(), k.owner.ID, onlyPasskey(t, k)); err != nil {
		t.Fatal(err)
	}
	k.srv.Secrets = testBox(t)
	k.refused("no passkey, asked", k.tok, settingsChallenge, `{"purpose":"save","group":"robot-check"}`, http.StatusConflict, "conflict")
	k.refused("no passkey", k.tok, settingsSave, saveBody(`{}`, good, "good"), http.StatusConflict, "conflict")
}

func onlyPasskey(t *testing.T, k *keysWorld) uuid.UUID {
	t.Helper()
	keys, err := k.mem.ListPasskeys(context.Background(), k.owner.ID)
	if err != nil || len(keys) != 1 {
		t.Fatalf("%d passkeys %v", len(keys), err)
	}
	return keys[0].ID
}

// A saved value that cannot be used never stops the start, and the page says why.
func TestSavedServerKeysNotUsed(t *testing.T) {
	ctx := context.Background()
	k := newKeysWorld(t)
	k.ok(settingsSave, saveBody(k.saveCheck("robot-check"), pair("site-1", markerSecret), "good"))
	k.ok(settingsSave, saveBody(k.saveCheck("agent-release-webhook"), map[string]string{webhookSecretName: markerHook}, ""))
	rows, err := k.mem.ServerSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]seal.Sealed{}
	for name, row := range rows {
		values[name] = row.Value()
	}
	unused := func(reason string, editable bool) {
		t.Helper()
		if use := k.restart(); use[turnstileSiteName] != "" || use[turnstileSecretName] != "" {
			t.Fatalf("%s: in use", reason)
		}
		got := k.list()[turnstileSecretName]
		if got.Pending != "unused" || got.Reason != reason || got.Editable != editable || got.Set != (reason == "host") {
			t.Fatalf("%s: %+v", reason, got)
		}
	}

	// The host's file gained the other half of the pair, and wins.
	k.host.TurnstileSecretKey = "from-the-host"
	unused("host", false)
	k.host.TurnstileSecretKey = ""

	// Email sign-in went off.
	k.setEmail(false)
	unused("invalid", true)
	k.setEmail(true)

	// Half the pair is gone.
	if _, err := k.mem.ClearServerSettings(ctx, []string{turnstileSiteName}); err != nil {
		t.Fatal(err)
	}
	unused("invalid", true)

	// A value moved from another row does not open.
	if err := k.mem.SaveServerSettings(ctx, map[string]seal.Sealed{turnstileSiteName: rows[turnstileSiteName].Value(), turnstileSecretName: rows[webhookSecretName].Value()}, k.owner.ID, k.now); err != nil {
		t.Fatal(err)
	}
	unused("unreadable", true)
	if err := k.mem.SaveServerSettings(ctx, map[string]seal.Sealed{turnstileSecretName: seal.Joined([]byte("short"), seal.KeyVersion)}, k.owner.ID, k.now); err != nil {
		t.Fatal(err)
	}
	unused("unreadable", true)

	// No secrets key, then a table that cannot be read (an older schema).
	if err := k.mem.SaveServerSettings(ctx, values, k.owner.ID, k.now); err != nil {
		t.Fatal(err)
	}
	box := k.srv.Secrets
	k.srv.Secrets = nil
	unused("unreadable", true)
	k.srv.Secrets = box
	if use, saved, err := UseSavedSettings(ctx, brokenSettings{k.mem}, box, k.host, func(config.Config) error { return nil }, k.srv.Log); err != nil || len(use) != 0 || saved == nil {
		t.Fatal("a table that cannot be read")
	}
	if use := k.restart(); use[turnstileSecretName] != markerSecret {
		t.Fatal("not in use again")
	}
	if logs := k.logs.String(); strings.Contains(logs, "marker") || !strings.Contains(logs, "reason=host") {
		t.Fatalf("logs %s", logs)
	}
}

type brokenSettings struct{ store.ServerSettingStore }

func (brokenSettings) ServerSettings(context.Context) (map[string]store.SealedSetting, error) {
	return nil, errors.New("no table " + markerSecret)
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The kit's own checker, with Cloudflare's answers: it names a secret key that
// Cloudflare does not know only in the text of its error.
func TestProveRobotCheckWithKit(t *testing.T) {
	before := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = before })
	s := &Server{ConsoleOrigin: "https://console.example.com:8443", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for answer, want := range map[string]string{
		`{"success":true,"hostname":"console.example.com","action":"server-settings"}`: "",
		`{"success":true,"hostname":"other.example.com","action":"server-settings"}`:   "validation",
		`{"success":true,"hostname":"console.example.com","action":"sign-up"}`:         "validation",
		`{"success":false,"error-codes":["invalid-input-response"]}`:                   "validation",
		`{"success":false,"error-codes":["invalid-input-secret"]}`:                     "validation",
		`{"success":false,"error-codes":["internal-error"]}`:                           "unavailable",
		`<html>`: "unavailable",
	} {
		http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(answer)), Request: r}, nil
		})
		if code, _ := s.proveRobotCheck(context.Background(), "secret", "token"); code != want {
			t.Errorf("%s: %q, want %q", answer, code, want)
		}
	}
}

// The kit's question about the key: to Anthropic's own address with this key,
// whatever the environment says, and no message sent.
func TestCheckSupportKeyWithKit(t *testing.T) {
	t.Setenv("ANTHROPIC_BASE_URL", "https://elsewhere.example.com")
	t.Setenv("ANTHROPIC_API_KEY", "another-key")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "another-token")
	before := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = before })
	var logs bytes.Buffer
	s := &Server{CheckSupportKey: SupportKeyCheck(config.DefaultAssistantModel), Log: slog.New(slog.NewTextHandler(&logs, nil))}
	refusal := `{"type":"error","error":{"type":"x","message":"` + markerClaude + `"}}`
	for _, c := range []struct {
		status     int
		body, want string
	}{
		{http.StatusOK, `{"type":"model","id":"` + config.DefaultAssistantModel + `"}`, ""},
		{http.StatusUnauthorized, refusal, "validation"},
		{http.StatusForbidden, refusal, "validation"},
		{http.StatusNotFound, refusal, "validation"},
		{http.StatusTooManyRequests, refusal, "unavailable"},
		{http.StatusInternalServerError, refusal, "unavailable"},
		{http.StatusForbidden, "<html>", "unavailable"},
	} {
		calls := 0
		http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Method != http.MethodGet || r.URL.Scheme+"://"+r.URL.Host+r.URL.Path != "https://api.anthropic.com/v1/models/"+config.DefaultAssistantModel {
				t.Errorf("asked %s %s", r.Method, r.URL)
			}
			if r.Header.Get("Authorization") != "Bearer "+markerClaude || r.Header.Get("X-Api-Key") != "" {
				t.Error("asked with another key")
			}
			return &http.Response{StatusCode: c.status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(c.body)), Request: r}, nil
		})
		if code, _ := s.proveSupportKey(context.Background(), markerClaude); code != c.want || calls != 1 {
			t.Errorf("%d %s: %q after %d calls, want %q", c.status, c.body, code, calls, c.want)
		}
	}
	if strings.Contains(logs.String(), markerClaude) || !strings.Contains(logs.String(), "status 500") {
		t.Errorf("logs: %s", &logs)
	}
}

// The support agent's key (rev 3 of the spec).

// withSupport is a server that has the console and asks a stand-in about a key.
func (k *keysWorld) withSupport() (asked *[]string, answer *error, mails *mailtest.Recorder) {
	asked, answer, mails = &[]string{}, new(error), &mailtest.Recorder{}
	k.srv.ConsoleEmbed, k.srv.Mail = true, mails
	k.srv.CheckSupportKey = func(_ context.Context, key string) error {
		*asked = append(*asked, key)
		return *answer
	}
	return asked, answer, mails
}

func supportValues(key string) map[string]string { return map[string]string{supportKeyName: key} }

func TestSaveSupportAgentKey(t *testing.T) {
	k := newKeysWorld(t)
	asked, _, mails := k.withSupport()
	if err := k.mem.SetUserLanguage(context.Background(), k.owner.ID, store.LanguageSimplified); err != nil {
		t.Fatal(err)
	}

	got := k.ok(settingsSave, saveBody(k.saveCheck("support-agent"), supportValues(" "+markerClaude+"\n"), ""))
	k.want(got[supportKeyName], false, "console", true, "restart", "")
	if len(*asked) != 1 || (*asked)[0] != markerClaude || k.cf.calls != 0 {
		t.Fatalf("asked %v, Cloudflare %d", *asked, k.cf.calls)
	}
	if use := k.restart(); use[supportKeyName] != markerClaude {
		t.Fatal("the key is not in use after a restart")
	}
	k.want(k.list()[supportKeyName], true, "console", true, "", "")
	k.ok(settingsClear, `{"credential":`+k.check(`{"purpose":"clear","group":"support-agent"}`)+`,"group":"support-agent"}`)
	// Nothing is left to clear: no second email.
	k.ok(settingsClear, `{"credential":`+k.check(`{"purpose":"clear","group":"support-agent"}`)+`,"group":"support-agent"}`)
	if len(*asked) != 1 || k.restart()[supportKeyName] != "" {
		t.Fatal("clear")
	}

	k.srv.protectionMails.runs.Wait()
	all := k.logs.String()
	sent := mails.Sent()
	if len(sent) != 2 {
		t.Fatalf("%d emails", len(sent))
	}
	for _, m := range sent {
		if m.To != k.owner.Email || !strings.Contains(m.Subject, "助手") || !strings.Contains(m.Text, "/server-settings") {
			t.Fatalf("email %q to the owner in their language", m.Subject)
		}
		all += m.Subject + m.Text + m.HTML
	}
	for _, row := range k.mem.AllAudits() {
		all += string(row.Detail)
	}
	status, env, raw := pkCall(t, k.world, k.tok, http.MethodGet, "/v1/me/notifications", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if all += raw; strings.Contains(all, markerClaude) || strings.Count(raw, `"label":"support-agent"`) != 2 {
		t.Fatalf("the key is somewhere, or the bell lacks it: %s", raw)
	}

	// 30 days in the bell, where the other keys have 7.
	k.ok(settingsSave, saveBody(k.saveCheck("agent-release-webhook"), map[string]string{webhookSecretName: markerHook}, ""))
	k.pkWorld.advance(8 * 24 * time.Hour)
	if notices, err := k.srv.serverSettingsNotices(context.Background(), k.owner.ID); err != nil || len(notices) != 2 {
		t.Fatalf("after 8 days %v %v", notices, err)
	}
	k.pkWorld.advance(23 * 24 * time.Hour)
	if notices, err := k.srv.serverSettingsNotices(context.Background(), k.owner.ID); err != nil || len(notices) != 0 {
		t.Fatalf("after 31 days %v %v", notices, err)
	}
}

func TestSaveSupportAgentKeyRefusals(t *testing.T) {
	k := newKeysWorld(t)
	asked, answer, mails := k.withSupport()
	values := supportValues(markerClaude)

	// Refused before Anthropic is asked.
	k.refused("a check for another group", k.tok, settingsSave, saveBody(k.saveCheck("robot-check"), values, ""), http.StatusForbidden, "forbidden")
	k.refused("no check", k.tok, settingsSave, saveBody(`{}`, values, ""), http.StatusForbidden, "forbidden")
	k.refused("an agent", tokenKind(t, k.world, k.owner.ID, store.KindDelegated), settingsSave, saveBody(`{}`, values, ""), http.StatusForbidden, "forbidden")
	k.refused("a line break", k.tok, settingsSave, saveBody(k.saveCheck("support-agent"), supportValues("a\nb"), ""), http.StatusBadRequest, "validation")
	// The other settings of the agent are not in the list: they are limits.
	for _, name := range []string{"BOT_ASSISTANT_TRIAL", "BOT_ASSISTANT_DAY_BUDGET_USD", "BOT_ASSISTANT_PERSON_DAY_USD", "BOT_ASSISTANT_MODEL"} {
		k.refused(name, k.tok, settingsSave, saveBody(`{}`, map[string]string{name: "off"}, ""), http.StatusBadRequest, "validation")
	}
	made := k.saveCheck("support-agent")
	k.srv.ConsoleEmbed = false
	k.refused("no console, asked", k.tok, settingsChallenge, `{"purpose":"save","group":"support-agent"}`, http.StatusServiceUnavailable, "unavailable")
	k.refused("no console", k.tok, settingsSave, saveBody(made, values, ""), http.StatusServiceUnavailable, "unavailable")
	k.srv.ConsoleEmbed = true
	made = k.saveCheck("support-agent")
	k.host.AssistantAPIKeyFile = "/etc/x"
	k.restart()
	k.refused("on the host", k.tok, settingsSave, saveBody(made, values, ""), http.StatusConflict, "conflict")
	k.host.AssistantAPIKeyFile = ""
	k.restart()
	if len(*asked) != 0 {
		t.Fatalf("Anthropic was asked %d times", len(*asked))
	}

	// Refused by Anthropic, or no answer.
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{anthropic.ErrKeyRefused, http.StatusBadRequest, "validation"},
		{anthropic.ErrModelUnavailable, http.StatusBadRequest, "validation"},
		{anthropic.ErrUnavailable, http.StatusServiceUnavailable, "unavailable"},
	} {
		*answer = c.err
		k.refused(c.err.Error(), k.tok, settingsSave, saveBody(k.saveCheck("support-agent"), values, ""), c.status, c.code)
	}
	k.srv.protectionMails.runs.Wait()
	if len(*asked) != 3 || len(mails.Sent()) != 0 || strings.Contains(k.logs.String(), markerClaude) {
		t.Fatalf("asked %d, %d emails, logs %s", len(*asked), len(mails.Sent()), k.logs)
	}

	// Without email the save works; the form is told.
	for _, on := range []bool{true, false} {
		if !on {
			k.srv.Mail = nil
		}
		k.advance(time.Minute)
		_, _, raw := pkCall(t, k.world, k.tok, http.MethodPost, settingsChallenge, `{"purpose":"save","group":"support-agent"}`)
		if want := map[bool]string{true: `"mail":true`, false: `"mail":false`}[on]; !strings.Contains(raw, want) {
			t.Fatalf("no %s in %s", want, raw)
		}
	}
	// It is also told whether the key opens the agent to everyone.
	for _, off := range []bool{false, true} {
		k.host.AssistantTrialOff = off
		k.restart()
		k.advance(time.Minute)
		_, _, raw := pkCall(t, k.world, k.tok, http.MethodPost, settingsChallenge, `{"purpose":"save","group":"support-agent"}`)
		if want := map[bool]string{false: `"trial":true`, true: `"trial":false`}[off]; !strings.Contains(raw, want) {
			t.Fatalf("no %s in %s", want, raw)
		}
	}
	*answer = nil
	k.ok(settingsSave, saveBody(k.saveCheck("support-agent"), values, ""))
}

// Who the assistant may prepare changes for (api-v1 v1.124) is in effect at
// once, and the host's value wins, "off" too.
func TestSaveAssistantActions(t *testing.T) {
	k := newKeysWorld(t)
	const name, group = config.AssistantActionsName, config.SavedAssistantActions
	k.srv.ConsoleEmbed, k.host.ConsoleEmbed = true, true
	value := func(want, origin string) {
		t.Helper()
		got := k.list()[name]
		if got.Value != want || got.Origin != origin || got.Pending != "" || got.Set != (want != "") {
			t.Fatalf("%+v, want %q from %q", got, want, origin)
		}
	}
	value("", "")
	k.refused("another word", k.tok, settingsSave, saveBody(k.saveCheck(group), map[string]string{name: "everyone"}, ""), http.StatusBadRequest, "validation")
	k.ok(settingsSave, saveBody(k.saveCheck(group), map[string]string{name: "owner"}, ""))
	value("owner", "console")
	k.restart()
	value("owner", "console")
	k.ok(settingsClear, `{"credential":`+k.check(`{"purpose":"clear","group":"`+group+`"}`)+`,"group":"`+group+`"}`)
	value("", "")
	if notices, err := k.srv.serverSettingsNotices(context.Background(), k.owner.ID); err != nil || len(notices) != 2 {
		t.Fatalf("%d notices %v", len(notices), err)
	}
	k.host.AssistantActions = "off"
	k.restart()
	value("off", "host")
	if k.list()[name].Editable {
		t.Fatal("the console can change what the host sets")
	}
}
