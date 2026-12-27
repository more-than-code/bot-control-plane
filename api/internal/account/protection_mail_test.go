package account

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

func TestProtectionMails(t *testing.T) {
	at := time.Date(2026, 12, 26, 21, 30, 0, 0, time.UTC)
	han := regexp.MustCompile(`\p{Han}`)
	for kind := MailProtectionOn; kind <= MailSupportKeyCleared; kind++ {
		for _, want := range []struct{ saved, lang, time string }{
			{"", store.LanguageEnglish, "26 Dec 2026 at 21:30 UTC"},
			{store.LanguageEnglish, store.LanguageEnglish, "26 Dec 2026 at 21:30 UTC"},
			{store.LanguageSimplified, store.LanguageSimplified, "2026-12-26 21:30 UTC"},
			{store.LanguageTraditional, store.LanguageTraditional, "2026-12-26 21:30 UTC"},
		} {
			m, err := ProtectionMail{Kind: kind, Project: "Shop\r\nBcc: {person}@evil.example <b>", Path: "/projects/p?tab=settings", Person: "ann@example.com", At: at}.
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
			for _, left := range []string{"{project}", "{at}", "ann@example.com@evil.example"} {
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
