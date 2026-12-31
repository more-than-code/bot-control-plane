package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/mail/mailtest"
	"github.com/more-than-code/product-kit/server/settings"
	"github.com/more-than-code/product-kit/server/usage"
)

// The limits on the Server settings page (api-v1 v1.142,
// docs/spec-settings-sections.md).

// setLimits gives srv its limits as a start does, with the variables in env by
// key and what is saved.
func setLimits(t testing.TB, srv *Server, env map[string]string) {
	t.Helper()
	l, err := limits.New(limits.Options{Store: srv.Store, Secrets: srv.Secrets, Now: srv.now, Log: srv.logger(),
		OnChange: srv.LimitsChanged, Getenv: func(name string) string { return env[strings.ToLower(name)] }})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	srv.Limits = l
}

func sectionBody(section string, changes []settings.Change, credential string) string {
	body := map[string]any{"section": section, "changes": changes}
	if credential == "" {
		body["purpose"] = "save"
	} else {
		body["credential"] = json.RawMessage(credential)
	}
	raw, _ := json.Marshal(body)
	return string(raw)
}

// open is what a direct link to the section shows before any passkey.
func (k *keysWorld) open(section string) (map[string]settings.View, string) {
	k.t.Helper()
	k.advance(time.Minute)
	status, env, raw := pkCall(k.t, k.world, k.tok, http.MethodPost, settingsChallenge, `{"purpose":"save","section":"`+section+`"}`)
	mustHTTP(k.t, status, env, http.StatusOK, "ok", "ok")
	var got struct {
		Payload struct {
			Section sectionView `json:"section"`
		} `json:"payload"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil || got.Payload.Section.ID != section {
		k.t.Fatalf("%v %s", err, raw)
	}
	out := map[string]settings.View{}
	for _, v := range got.Payload.Section.Limits {
		out[v.Key] = v
	}
	return out, raw
}

func (k *keysWorld) changesCheck(section string, changes []settings.Change) string {
	k.t.Helper()
	return k.check(sectionBody(section, changes, ""))
}

// saveLimit saves one limit as the page does, or removes it for "".
func (k *keysWorld) saveLimit(section, key, value string) {
	k.t.Helper()
	views, _ := k.open(section)
	c := settings.Change{Key: key, Was: views[key].Saved}
	if value != "" {
		c.Value = &value
	}
	changes := []settings.Change{c}
	k.ok(settingsSave, sectionBody(section, changes, k.changesCheck(section, changes)))
}

// refusedLimits is a Save with a good check that saves nothing and names fields,
// each "key code".
func (k *keysWorld) refusedLimits(what, section string, changes []settings.Change, fields ...string) {
	k.t.Helper()
	rows, denied := k.stored(), k.saves(audit.DecisionDenied)
	status, env, raw := pkCall(k.t, k.world, k.tok, http.MethodPost, settingsSave, sectionBody(section, changes, k.changesCheck(section, changes)))
	var got struct {
		Payload struct {
			Fields []settings.Field `json:"fields"`
		} `json:"payload"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		k.t.Fatal(err)
	}
	var named []string
	for _, f := range got.Payload.Fields {
		named = append(named, f.Key+" "+f.Code)
	}
	if status != http.StatusBadRequest || env.Code != settings.CodeInvalid || !slices.Equal(named, fields) {
		k.t.Fatalf("%s: %d %s, want %v", what, status, raw, fields)
	}
	if k.stored() != rows || k.saves(audit.DecisionDenied) != denied+1 {
		k.t.Fatalf("%s: %d rows, was %d; no denied audit row", what, k.stored(), rows)
	}
}

func (k *keysWorld) saves(decision string) (n int) {
	for _, row := range k.mem.AllAudits() {
		if row.Action == audit.ActionServerSettingsSave && row.Decision == decision {
			n++
		}
	}
	return n
}

func TestSaveSeveralLimits(t *testing.T) {
	k := newKeysWorld(t)
	k.env = map[string]string{limits.MailNoticesHour: "70"}
	k.restart()
	const section = config.SectionEmail
	before, _ := k.open(section)
	if len(before) != 6 || before[limits.MailNoticesHour].Value != "70" || before[limits.MailNoticesHour].Source != "server" || before[limits.MailDay].Source != "default" || before[limits.MailProblemGap].Max != "1d" {
		t.Fatalf("%+v", before)
	}
	fifty, day, gap := "50", "500", "15m"
	changes := []settings.Change{{Key: limits.MailNoticesHour, Value: &fifty}, {Key: limits.MailDay, Value: &day}, {Key: limits.MailProblemGap, Value: &gap}}
	k.ok(settingsSave, sectionBody(section, changes, k.changesCheck(section, changes)))
	// In use at once, by what applies them.
	if n := k.srv.noticeLimits(); n.Hour != 50 || n.ProblemGap != 15*time.Minute || n.PersonDay != 20 || k.srv.mailShares().SignUps != 200 {
		t.Fatalf("%+v %+v", n, k.srv.mailShares())
	}
	k.restart()
	if n := k.srv.noticeLimits(); n.Hour != 50 {
		t.Fatalf("after a restart %+v", n)
	}
	// One row and one notice for the three.
	if k.saves(audit.DecisionAllowed) != 1 {
		t.Fatalf("%d audit rows", k.saves(audit.DecisionAllowed))
	}
	notices, err := k.srv.serverSettingsNotices(t.Context(), k.owner.ID)
	if err != nil || len(notices) != 1 {
		t.Fatalf("%d notices %v", len(notices), err)
	}
	want := []limitChange{{limits.MailDay, "100", "500"}, {limits.MailNoticesHour, "70", "50"}, {limits.MailProblemGap, "10m", "15m"}}
	if n := notices[0]; n.Kind != "server_limits_saved" || n.Label != section || n.Href != "/server-settings/email" || !slices.Equal(n.Changes, want) || !strings.Contains(n.Detail, "BOT_API_MAIL_NOTICES_HOUR from 70 to 50") {
		t.Fatalf("%+v", n)
	}
	// Removing the saved one brings the variable back, and says so.
	k.saveLimit(section, limits.MailNoticesHour, "")
	if n := k.srv.noticeLimits(); n.Hour != 70 {
		t.Fatalf("%+v", n)
	}
	notices, _ = k.srv.serverSettingsNotices(t.Context(), k.owner.ID)
	if !slices.ContainsFunc(notices, func(n notification) bool {
		return slices.Equal(n.Changes, []limitChange{{limits.MailNoticesHour, "50", "70"}})
	}) {
		t.Fatalf("%+v", notices)
	}
}

// One email for a Save that raises a limit, with only what was raised, in the
// owner's language; none for a Save that lowers, is refused or changes nothing.
func TestEmailWhenALimitIsRaised(t *testing.T) {
	k := newKeysWorld(t)
	mails := &mailtest.Recorder{}
	k.srv.Mail = mails
	if err := k.mem.SetUserLanguage(t.Context(), k.owner.ID, store.LanguageSimplified); err != nil {
		t.Fatal(err)
	}
	const section = config.SectionEmail
	sent := func(what string, want int) {
		t.Helper()
		k.srv.protectionMails.runs.Wait()
		if n := len(mails.Sent()); n != want {
			t.Fatalf("%s: %d emails, want %d", what, n, want)
		}
	}
	changes := []settings.Change{{Key: limits.MailNoticesHour, Value: new("50")}, {Key: limits.MailDay, Value: new("1500")}, {Key: limits.MailProblemGap, Value: new("15m")}}
	k.ok(settingsSave, sectionBody(section, changes, k.changesCheck(section, changes)))
	sent("one of three raised", 1)
	m := mails.Sent()[0]
	if m.To != k.owner.Email || !strings.Contains(m.Subject, "上限") || !strings.Contains(m.Text, "100 → 1,500") ||
		strings.Count(m.Text, "→") != 1 || !strings.Contains(m.Text, "/server-settings/email") {
		t.Fatalf("%q %q", m.Subject, m.Text)
	}
	k.saveLimit(section, limits.MailDay, "1500")
	sent("the same value again", 1)
	k.saveLimit(section, limits.MailDay, "200")
	sent("lowered", 1)
	k.refusedLimits("too large", section, []settings.Change{{Key: limits.MailDay, Value: new("100001"), Was: new("200")}}, limits.MailDay+" too_large")
	sent("refused", 1)
	// Removing a saved value that was lower than the default raises the limit.
	k.saveLimit(section, limits.MailNoticesHour, "")
	sent("a removal that raises", 2)
	if text := mails.Sent()[1].Text; !strings.Contains(text, "50 → 60") {
		t.Fatal(text)
	}
}

// The section of the server's own limits has its name in the bell, and copies
// kept longer send the email.
func TestServerLimitsSaved(t *testing.T) {
	k := newKeysWorld(t)
	mails := &mailtest.Recorder{}
	k.srv.Mail = mails
	k.saveLimit(config.SectionServer, limits.DatabaseManualKeep, "14d")
	k.saveLimit(config.SectionServer, limits.DatabaseManualKeep, "45d")
	k.srv.protectionMails.runs.Wait()
	if sent := mails.Sent(); len(sent) != 1 || !strings.Contains(sent[0].Text, "14 days → 45 days") {
		t.Fatalf("%+v", sent)
	}
	notices, err := k.srv.serverSettingsNotices(t.Context(), k.owner.ID)
	if err != nil || len(notices) != 2 {
		t.Fatalf("%d notices %v", len(notices), err)
	}
	for _, n := range notices {
		if n.Title != "Limits changed in Server settings: server and database" {
			t.Fatalf("%q", n.Title)
		}
	}
}

func TestLimitsSavedAllOrNone(t *testing.T) {
	k := newKeysWorld(t)
	good, none, high, words := "50", "0", "100001", "many"
	k.refusedLimits("two bad ones of three", config.SectionEmail, []settings.Change{{Key: limits.MailHour, Value: &good}, {Key: limits.MailDay, Value: &high}, {Key: limits.MailNoticesHour, Value: &none}},
		limits.MailDay+" too_large", limits.MailNoticesHour+" too_small")
	k.refusedLimits("words", config.SectionReports, []settings.Change{{Key: limits.ReportsDay, Value: &words}}, limits.ReportsDay+" invalid")
	k.refusedLimits("another section's", config.SectionReports, []settings.Change{{Key: limits.ReportsDay, Value: &good}, {Key: limits.MailHour, Value: &good}}, limits.MailHour+" unknown")
	k.refusedLimits("a key", config.SectionAssistant, []settings.Change{{Key: "bot_assistant_api_key", Value: &good}}, "bot_assistant_api_key unknown")
	k.refusedLimits("no limit", config.SectionEmail, []settings.Change{{Key: limits.MailHour, Value: new("none")}}, limits.MailHour+" needs_some")
}

// The check is for these changes of this section, once.
func TestLimitsNeedTheirOwnCheck(t *testing.T) {
	k := newKeysWorld(t)
	five, six := "5", "6"
	changes := []settings.Change{{Key: limits.ReportsDay, Value: &five}}
	save := func(credential string, c []settings.Change) string {
		return sectionBody(config.SectionReports, c, credential)
	}
	for what, credential := range map[string]string{
		"opening the page":                k.check(""),
		"a key":                           k.saveCheck(config.SavedAgentReleaseWebhook),
		"another value":                   k.changesCheck(config.SectionReports, []settings.Change{{Key: limits.ReportsDay, Value: &six}}),
		"more changes":                    k.changesCheck(config.SectionReports, append(slices.Clone(changes), settings.Change{Key: limits.ReportsPersonDay, Value: &five})),
		"the same changes, other section": k.changesCheck(config.SectionEmail, changes),
		"none":                            "{}",
	} {
		k.refused(what, k.tok, settingsSave, save(credential, changes), http.StatusForbidden, "forbidden")
	}
	good := k.changesCheck(config.SectionReports, changes)
	k.ok(settingsSave, save(good, changes))
	k.refused("used twice", k.tok, settingsSave, save(good, changes), http.StatusForbidden, "forbidden")
	// Nor does it count for a key.
	k.refused("for a key", k.tok, settingsSave, saveBody(k.changesCheck(config.SectionReports, changes), map[string]string{webhookSecretName: markerHook}, ""), http.StatusForbidden, "forbidden")

	k.refused("no changes", k.tok, settingsSave, save("{}", nil), http.StatusBadRequest, "validation")
	k.refused("no such section", k.tok, settingsSave, sectionBody("money", changes, "{}"), http.StatusBadRequest, "validation")
	k.refused("a key among them", k.tok, settingsSave, `{"credential":{},"section":"reports","changes":[],"values":{"`+webhookSecretName+`":"x"}}`, http.StatusBadRequest, "validation")
}

func TestLimitsAreTheOwners(t *testing.T) {
	k := newKeysWorld(t)
	mira := k.user("mira@ex.com", "Mira")
	miraTok := k.token(mira.ID)
	addPasskey(t, k.world, miraTok, passkeytest.New(testConsoleOrigin), "Theirs")
	five := "5"
	changes := []settings.Change{{Key: limits.ReportsDay, Value: &five}}
	open, start := `{"purpose":"save","section":"reports"}`, sectionBody("reports", changes, "")
	for _, call := range [][2]string{{settingsChallenge, open}, {settingsChallenge, start}, {settingsSave, sectionBody("reports", changes, "{}")}} {
		_, _, unknown := pkCall(t, k.world, miraTok, http.MethodPost, "/v1/no-such-route", "{}")
		if status, _, raw := pkCall(t, k.world, miraTok, http.MethodPost, call[0], call[1]); status != http.StatusNotFound || raw != unknown {
			t.Fatalf("someone else: %d %s", status, raw)
		}
		if status, _, _ := pkCall(t, k.world, "", http.MethodPost, call[0], call[1]); status != http.StatusUnauthorized {
			t.Fatalf("signed out: %d", status)
		}
		status, env, _ := pkCall(t, k.world, tokenKind(t, k.world, k.owner.ID, store.KindDelegated), http.MethodPost, call[0], call[1])
		mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")
	}
	if k.stored() != 0 {
		t.Fatal("something was saved")
	}
	for range 10 {
		pkCall(t, k.world, k.tok, http.MethodPost, settingsChallenge, open)
	}
	status, env, _ := pkCall(t, k.world, k.tok, http.MethodPost, settingsChallenge, open)
	mustHTTP(t, status, env, http.StatusTooManyRequests, "rate_limited", "rate limited")
}

// Before the passkey a direct link shows the limits of its section and nothing
// else: no key, no other setting, no other section.
func TestSectionBeforeThePasskey(t *testing.T) {
	k := newKeysWorld(t)
	k.host.MailFrom, k.host.AssistantAPIKey, k.host.AssistantModel = "marker-from@example.com", markerClaude, "marker-model"
	k.restart()
	all := map[string]bool{}
	for _, section := range config.Sections() {
		if !slices.Contains([]string{"visitor-chats", "assistant", "email", "reports", "server"}, section) {
			k.advance(time.Minute)
			k.refused("a section without limits", k.tok, settingsChallenge, `{"purpose":"save","section":"`+section+`"}`, http.StatusBadRequest, "validation")
			continue
		}
		views, raw := k.open(section)
		for key, v := range views {
			if v.Section != section || all[key] {
				t.Errorf("%s in %s", key, section)
			}
			all[key] = true
		}
		for _, part := range []string{"marker", "options", "features", "settings", "API_KEY", "MAIL_FROM", "TRIAL"} {
			if strings.Contains(raw, part) {
				t.Errorf("%s shows %q: %s", section, part, raw)
			}
		}
		if strings.Contains(raw, "visitor_chats\"") != (section == config.SectionVisitorChats) {
			t.Errorf("the visitors' chats in %s", section)
		}
	}
	if len(all) != 30 {
		t.Fatalf("%d limits", len(all))
	}
}

// The page after the passkey: every section, and each setting in one of them.
func TestReadAnswersTheSections(t *testing.T) {
	aw := newAssistantWorld(t, nil)
	if err := aw.srv.Assistant.meter.Store.Record(t.Context(), usage.Row{Account: "p", Surface: "llm", Model: "m", CallSite: "assistant", Action: "chat_turn", RunKey: "r", Plan: assistantGroup, CostMicroUSD: 420_000, At: aw.at}); err != nil {
		t.Fatal(err)
	}
	views, err := aw.srv.sectionViews(t.Context(), visitorChatsView{})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	known := map[string]bool{}
	for _, v := range views {
		ids = append(ids, v.ID)
		known[v.ID] = true
		if (v.Spent != nil) != (v.ID == config.SectionAssistant) {
			t.Errorf("%s: spent %v", v.ID, v.Spent)
		}
		if v.Spent != nil && (*v.Spent != 420_000 || v.ResetsAt == nil) {
			t.Errorf("spent %d until %v", *v.Spent, v.ResetsAt)
		}
	}
	if !slices.Equal(ids, config.Sections()) {
		t.Fatalf("%v", ids)
	}
	for _, s := range (config.Config{}).Settings() {
		if !known[s.Section] {
			t.Errorf("%s stands in section %q", s.Name, s.Section)
		}
	}
}

func TestTwoTabsWithLimits(t *testing.T) {
	k := newKeysWorld(t)
	five, six := "5", "6"
	k.saveLimit(config.SectionReports, limits.ReportsDay, five)
	for what, was := range map[string]*string{"nothing saved": nil, "another value": &six} {
		changes := []settings.Change{{Key: limits.ReportsDay, Value: &six, Was: was}}
		status, env, raw := pkCall(t, k.world, k.tok, http.MethodPost, settingsSave, sectionBody(config.SectionReports, changes, k.changesCheck(config.SectionReports, changes)))
		if status != http.StatusConflict || env.Code != settings.CodeChanged {
			t.Fatalf("%s: %d %s", what, status, raw)
		}
	}
	if views, _ := k.open(config.SectionReports); views[limits.ReportsDay].Value != five {
		t.Fatalf("%+v", views[limits.ReportsDay])
	}
}

func TestLimitsWithoutTheSecretsKey(t *testing.T) {
	k := newKeysWorld(t)
	five := "5"
	k.saveLimit(config.SectionReports, limits.ReportsDay, five)
	k.srv.Secrets = nil
	k.restart()
	views, _ := k.open(config.SectionReports)
	if v := views[limits.ReportsDay]; v.Editable || v.Value != "50" || v.Problem != settings.ProblemInvalid {
		t.Fatalf("%+v", v)
	}
	changes := []settings.Change{{Key: limits.ReportsPersonDay, Value: &five}}
	k.advance(time.Minute)
	k.refused("no secrets key", k.tok, settingsChallenge, sectionBody(config.SectionReports, changes, ""), http.StatusServiceUnavailable, "unavailable")
}

// A changed number of prepared changes counts for the next one.
func TestPersonChangesCountAtOnce(t *testing.T) {
	aw := newActionWorld(t, config.AssistantActionsOn)
	setLimits(t, aw.srv, map[string]string{limits.AssistantPersonChanges: "1"})
	aw.card(t, "prepare_stop", aw.input("web", ""))
	if err := aw.srv.limitAssistantActions(t.Context(), aw.person.ID); err == nil {
		t.Fatal("past a limit of 1")
	}
	setLimits(t, aw.srv, map[string]string{limits.AssistantPersonChanges: "2"})
	if err := aw.srv.limitAssistantActions(t.Context(), aw.person.ID); err != nil {
		t.Fatal(err)
	}
}
