package account

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/config"
	ownerlimits "github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/settings"
)

func TestProtectionMails(t *testing.T) {
	at := time.Date(2026, 12, 26, 21, 30, 0, 0, time.UTC)
	han := regexp.MustCompile(`\p{Han}`)
	for kind := MailProtectionOn; kind <= MailDatabaseJobsOff; kind++ {
		for _, want := range []struct{ saved, lang, time string }{
			{"", store.LanguageEnglish, "26 Dec 2026 at 21:30 UTC"},
			{store.LanguageEnglish, store.LanguageEnglish, "26 Dec 2026 at 21:30 UTC"},
			{store.LanguageSimplified, store.LanguageSimplified, "2026-12-26 21:30 UTC"},
			{store.LanguageTraditional, store.LanguageTraditional, "2026-12-26 21:30 UTC"},
		} {
			m, err := ProtectionMail{Kind: kind, Project: "Shop\r\nBcc: {person}@evil.example <b>", Path: "/projects/p?tab=settings", Person: "ann@example.com", At: at, Section: config.SectionEmail}.
				Message("https://console.example/", want.saved, "owner@example.com")
			if err != nil {
				t.Fatal(err)
			}
			if m.To != "owner@example.com" || m.Subject == "" || strings.ContainsAny(m.Subject, "\r\n") || strings.Contains(m.HTML, "<b>") {
				t.Fatalf("kind %d: %+v", kind, m)
			}
			all := m.Subject + m.Text + m.HTML
			if !strings.Contains(m.HTML, `<html lang="`+want.lang+`">`) || han.MatchString(all) != (want.lang != store.LanguageEnglish) {
				t.Fatalf("kind %d is not in %s: %q", kind, want.lang, m.Text)
			}
			for _, left := range []string{"{project}", "{at}", "{section}", "ann@example.com@evil.example"} {
				if strings.Contains(all, left) {
					t.Fatalf("kind %d holds %s: %q", kind, left, m.Text)
				}
			}
			link := "https://console.example/projects/p?tab=settings"
			if kind >= MailPasskeyAdded {
				link = "https://console.example/account/passkeys"
			}
			if kind >= MailSupportKeySaved {
				link = "https://console.example/server-settings"
			}
			if kind == MailDatabaseJobsOff {
				link = "https://console.example/projects/p?tab=settings"
			}
			if kind == MailLimitsRaised {
				link += "/email"
			}
			if strings.Count(m.Text, link) != 1 {
				t.Fatalf("kind %d: no link %s in %q", kind, link, m.Text)
			}
			timed := kind == MailUnlocked || kind == MailMemberPasskeyRemoval || kind == MailPasskeyRemoval
			if strings.Contains(m.Text, want.time) != timed {
				t.Fatalf("kind %d: time in %q", kind, m.Text)
			}
		}
	}
}

func TestLimitsRaisedMail(t *testing.T) {
	m := ProtectionMail{Kind: MailLimitsRaised, Section: config.SectionAssistant, Raised: []LimitRaise{
		{Key: ownerlimits.AssistantDay, Kind: settings.USD, From: "3", To: "12.5"},
		{Key: ownerlimits.AssistantPerson30Days, Kind: settings.USD, From: "0.125", To: "1000"},
		{Key: ownerlimits.AssistantPersonChanges, Kind: settings.Count, From: "30", To: "10000"},
		{Key: ownerlimits.AssistantPersonMessages, Kind: settings.Count, From: "40", To: "0"},
	}}
	for language, want := range map[string][]string{
		store.LanguageEnglish:     {"under Assistant,", "Everyone together, a day", "US$3.00 → US$12.50", "US$0.125 → US$1,000.00", "30 → 10,000", "40 → No limit"},
		store.LanguageSimplified:  {"“助手”", "所有人合计，每天", "US$3.00 → US$12.50", "40 → 不限"},
		store.LanguageTraditional: {"「助理」", "所有人合計，每天", "US$3.00 → US$12.50", "40 → 不限"},
	} {
		got, err := m.Message("https://console.example", language, "owner@example.com")
		if err != nil {
			t.Fatal(err)
		}
		for _, part := range want {
			if !strings.Contains(got.Text, part) || !strings.Contains(got.HTML, part) {
				t.Errorf("%s: no %q in %q", language, part, got.Text)
			}
		}
	}
}

func TestLongerCopiesInTheMail(t *testing.T) {
	m := ProtectionMail{Kind: MailLimitsRaised, Section: config.SectionServer, Raised: []LimitRaise{{Key: ownerlimits.DatabaseManualKeep, Kind: settings.Duration, From: "1d", To: "45d"}}}
	for language, want := range map[string]string{store.LanguageEnglish: "1 day → 45 days", store.LanguageSimplified: "1 天 → 45 天", store.LanguageTraditional: "1 天 → 45 天"} {
		got, err := m.Message("https://console.example", language, "owner@example.com")
		if err != nil || !strings.Contains(got.Text, want) || !strings.Contains(got.Text, limitSections[config.SectionServer].in(language)) {
			t.Errorf("%s: %v %q", language, err, got.Text)
		}
	}
}

// Every limit that can be raised has its name and its section's in each language.
func TestLimitWords(t *testing.T) {
	list, err := ownerlimits.New(ownerlimits.Options{Getenv: func(string) string { return "" }, Store: memstore.New()})
	if err != nil {
		t.Fatal(err)
	}
	views, err := list.Section(t.Context(), "")
	if err != nil || len(views) == 0 {
		t.Fatalf("%d limits, %v", len(views), err)
	}
	for _, v := range views {
		if v.Kind == settings.Duration && v.Key != ownerlimits.DatabaseManualKeep && v.Key != ownerlimits.DeployLinesKeep && v.Key != ownerlimits.CopyMinutes {
			continue
		}
		for i := range 3 {
			if limitNames[v.Key][i] == "" || limitSections[v.Section][i] == "" {
				t.Errorf("%s in %s has no words in language %d", v.Key, v.Section, i)
			}
			for _, choice := range v.Choices {
				if choiceWords[choice][i] == "" {
					t.Errorf("%s of %s has no words in language %d", choice, v.Key, i)
				}
			}
		}
	}
}
