package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The Server settings page (api-v1 v1.102, docs/spec-server-settings-page.md).

const (
	settingsChallenge = "/v1/server-settings/challenge"
	settingsRead      = "/v1/server-settings/read"
)

func settingsOptions(t *testing.T, w *world, tok string) []byte {
	t.Helper()
	status, env, raw := pkCall(t, w, tok, http.MethodPost, settingsChallenge, "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	return optionsOf(t, raw)
}

func settingsAudits(w *world, action string) (n int) {
	for _, row := range w.mem.AllAudits() {
		if row.Action == action {
			n++
		}
	}
	return n
}

func TestServerSettings(t *testing.T) {
	pw := newPKWorld(t)
	w := pw.world
	alex, mira := w.user("alex@ex.com", "Alex"), w.user("mira@ex.com", "Mira")
	tok, other, miraTok := w.token(alex.ID), w.token(alex.ID), w.token(mira.ID)
	const secret = "marker-secret-7Qx9"
	w.srv.Settings = config.Config{ResendAPIKey: secret, SecretsKeyFile: "/etc/" + secret, MailFrom: "Deploybot <no-reply@example.com>"}.Settings()
	phone, theirs := passkeytest.New(testConsoleOrigin), passkeytest.New(testConsoleOrigin)
	addPasskey(t, w, tok, phone, "Phone")
	addPasskey(t, w, miraTok, theirs, "Theirs")

	// Anyone but the owner, with a passkey or without, a good body or a bad one,
	// gets the answer of an address that does not exist.
	refused := func(what, tok string) {
		t.Helper()
		_, _, unknown := pkCall(t, w, tok, http.MethodPost, "/v1/no-such-route", "{}")
		for _, call := range [][2]string{{settingsChallenge, ""}, {settingsRead, "{}"}, {settingsRead, `{"credential":{}}`}} {
			status, _, raw := pkCall(t, w, tok, http.MethodPost, call[0], call[1])
			if status != http.StatusNotFound || raw != unknown {
				t.Fatalf("%s: %s %d %s", what, call[0], status, raw)
			}
		}
	}
	refused("no owner set", tok)
	if err := w.mem.SetServerOwner(alex.ID); err != nil {
		t.Fatal(err)
	}
	refused("someone else", miraTok)
	for _, path := range []string{settingsChallenge, settingsRead} {
		if status, _, _ := pkCall(t, w, "", http.MethodPost, path, "{}"); status != http.StatusUnauthorized {
			t.Fatalf("signed out %s %d", path, status)
		}
		status, env, _ := pkCall(t, w, tokenKind(t, w, alex.ID, store.KindDelegated), http.MethodPost, path, "{}")
		mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")
		if status, _, _ := pkCall(t, w, tok, http.MethodGet, path, ""); status != http.StatusNotFound {
			t.Fatalf("GET %s %d", path, status)
		}
	}

	failed := func(what, tok, body string) {
		t.Helper()
		before := settingsAudits(w, audit.ActionPasskeyCheck)
		status, env, raw := pkCall(t, w, tok, http.MethodPost, settingsRead, body)
		if status != http.StatusForbidden || env.Code != "forbidden" || env.Payload != nil {
			t.Fatalf("%s: %d %s", what, status, raw)
		}
		if settingsAudits(w, audit.ActionPasskeyCheck) != before+1 {
			t.Fatalf("%s: not audited", what)
		}
	}
	// Adding the passkey counts as the 5-minute check: it opens nothing here.
	if passkeyList(t, w, tok)["checked_until"] == nil {
		t.Fatal("no current check to test with")
	}
	failed("no challenge", tok, `{"credential":{"id":"x"}}`)

	answer := credentialJSON(phone.Assert(settingsOptions(t, w, tok)))
	failed("another session", other, answer)
	status, env, raw := pkCall(t, w, tok, http.MethodPost, settingsRead, answer)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if strings.Contains(raw, secret) || strings.Contains(raw, "/etc/") {
		t.Fatalf("a secret or a path in %s", raw)
	}
	var got struct {
		Payload struct {
			Features []settingsFeature `json:"features"`
			Settings []config.Setting  `json:"settings"`
		} `json:"payload"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Payload.Settings) != len(w.srv.Settings) || len(got.Payload.Features) != 7 {
		t.Fatalf("%s", raw)
	}
	for i, s := range got.Payload.Settings {
		want := w.srv.Settings[i]
		if want.Name == config.AssistantActionsName {
			want.Default = config.AssistantActionsOff // read live (settingViews)
		}
		if s != want {
			t.Fatalf("%v, want %v", s, want)
		}
	}
	// This world has a secrets key and no mail, whatever the settings say.
	on := map[string]bool{}
	for _, f := range got.Payload.Features {
		on[f.ID] = f.On
	}
	if !on["stored_secrets"] || on["mail"] || on["email_sign_in"] || on["github_sign_in"] || on["connect_github"] {
		t.Fatalf("features %v", on)
	}
	failed("used before", tok, answer)

	answer = credentialJSON(phone.Assert(settingsOptions(t, w, tok)))
	pw.advance(passkey.SettingsTTL)
	failed("too late", tok, answer)
	failed("someone else's passkey", tok, credentialJSON(theirs.Assert(settingsOptions(t, w, tok))))

	// A challenge of the 5-minute check does not open the page.
	status, env, raw = pkCall(t, w, tok, http.MethodPost, "/v1/me/passkey-check/begin", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	failed("the other kind", tok, credentialJSON(phone.Assert(optionsOf(t, raw))))
	// Nor the other way round, and a read is no 5-minute check.
	status, env, _ = pkCall(t, w, other, http.MethodPost, "/v1/me/passkey-check/finish", credentialJSON(phone.Assert(settingsOptions(t, w, other))))
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "the passkey check failed")
	status, env, _ = pkCall(t, w, other, http.MethodPost, settingsRead, credentialJSON(phone.Assert(settingsOptions(t, w, other))))
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if passkeyList(t, w, other)["checked_until"] != nil {
		t.Fatal("a read counts as a check")
	}

	// One row per read, with no setting in it.
	reads := 0
	for _, row := range w.mem.AllAudits() {
		if strings.Contains(string(row.Detail), secret) || strings.Contains(string(row.Detail), "BOT_") {
			t.Fatalf("a setting in audit %s", row.Action)
		}
		if row.Action == audit.ActionServerSettingsRead {
			reads++
			if row.ActorUserID == nil || *row.ActorUserID != alex.ID {
				t.Fatalf("row %+v", row)
			}
		}
	}
	if reads != 2 {
		t.Fatalf("%d read rows", reads)
	}

	// The ownership moves on the next request.
	if err := w.mem.SetServerOwner(uuid.Nil); err != nil {
		t.Fatal(err)
	}
	refused("the owner before", tok)
}

func TestServerSettingsLimits(t *testing.T) {
	pw := newPKWorld(t)
	w := pw.world
	alex := w.user("alex@ex.com", "Alex")
	tok := w.token(alex.ID)
	if err := w.mem.SetServerOwner(alex.ID); err != nil {
		t.Fatal(err)
	}
	status, env, _ := pkCall(t, w, tok, http.MethodPost, settingsChallenge, "")
	mustHTTP(t, status, env, http.StatusConflict, "conflict", "add a passkey first")
	pw.advance(time.Minute)
	addPasskey(t, w, tok, passkeytest.New(testConsoleOrigin), "Phone")
	for range 9 {
		settingsOptions(t, w, tok)
	}
	status, env, _ = pkCall(t, w, tok, http.MethodPost, settingsChallenge, "")
	mustHTTP(t, status, env, http.StatusTooManyRequests, "rate_limited", "rate limited")
}
