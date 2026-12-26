package account

import (
	"strings"
	"testing"
	"time"
)

func TestProtectionMails(t *testing.T) {
	at := time.Date(2026, 12, 26, 21, 30, 0, 0, time.UTC)
	for kind := MailProtectionOn; kind <= MailPasskeyRemoval; kind++ {
		m := ProtectionMail{Kind: kind, Project: "Shop\r\nBcc: x@evil.example <b>", Path: "/projects/p?tab=settings", Person: "ann@example.com", At: at}.
			Message("https://console.example/", "owner@example.com")
		if m.To != "owner@example.com" || m.Subject == "" || strings.ContainsAny(m.Subject, "\r\n") || strings.Contains(m.HTML, "<b>") {
			t.Fatalf("kind %d: %+v", kind, m)
		}
		en, zh, ok := strings.Cut(m.Text, "\n\n---\n\n")
		if !ok || strings.TrimSpace(en) == "" || strings.TrimSpace(zh) == "" || !strings.Contains(m.Subject, " / ") {
			t.Fatalf("kind %d is not in both languages: %q", kind, m.Text)
		}
		link := "https://console.example/projects/p?tab=settings"
		if kind >= MailPasskeyAdded {
			link = "https://console.example/account/passkeys"
		}
		if strings.Count(m.Text, link) != 2 {
			t.Fatalf("kind %d: no link %s in %q", kind, link, m.Text)
		}
		timed := kind == MailUnlocked || kind == MailMemberPasskeyRemoval || kind == MailPasskeyRemoval
		if strings.Contains(en, "26 Dec 2026 at 21:30 UTC") != timed || strings.Contains(zh, "2026-12-26 21:30 UTC") != timed {
			t.Fatalf("kind %d: time in %q", kind, m.Text)
		}
	}
}
