package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
)

// Emails about protected projects stop at their own share of the day
// (docs/spec-signup-taken-address.md) and leave the host problems' alone.
func TestProtectionEmailDayShare(t *testing.T) {
	s := newMailScene(t)
	ctx, srv := context.Background(), s.w.srv
	var to []recipient
	for range 12 {
		to = append(to, recipient{uuid.New(), "owner@example.com"})
	}
	send := func() int {
		before := len(s.box.Sent())
		srv.sendProtectionMail(ctx, account.ProtectionMail{Kind: account.MailPasskeyAdded}, to)
		return len(s.box.Sent()) - before
	}
	if n := send(); n != 10 {
		t.Fatalf("%d emails, want 10", n)
	}
	if n := send(); n != 0 {
		t.Fatalf("%d emails past the share", n)
	}
	if n := strings.Count(s.log.String(), "protection emails stopped for today"); n != 1 {
		t.Fatalf("%d log lines, want 1", n)
	}
	if !srv.takeProblemEmail(ctx, uuid.New()) {
		t.Fatal("host problems share the protection emails' day")
	}
	s.set(s.at.Add(24 * time.Hour))
	if n := send(); n != 10 {
		t.Fatalf("%d emails the next day, want 10", n)
	}
}
