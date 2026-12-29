package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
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
	if n := strings.Count(s.log.String(), "limit=protection-email-day"); n != 1 {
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

// One account that uses up the share cannot silence the alarms of another
// person, and many accounts together stop at the alarms' own total.
func TestProtectionAlarmsPastTheShare(t *testing.T) {
	s := newMailScene(t)
	ctx, srv := context.Background(), s.w.srv
	send := func(kind account.ProtectionMailKind, to uuid.UUID) bool {
		before := len(s.box.Sent())
		srv.sendProtectionMail(ctx, account.ProtectionMail{Kind: kind}, []recipient{{to, "owner@example.com"}})
		return len(s.box.Sent()) == before+1
	}
	attacker := uuid.New()
	for i := range 10 {
		if !send(account.MailProtectionOn, attacker) {
			t.Fatalf("email %d of the share refused", i+1)
		}
	}
	reserve := 0
	for _, kind := range []account.ProtectionMailKind{account.MailPasskeyRemoval, account.MailMemberPasskeyRemoval,
		account.MailProtectionOff, account.MailProtectionOffHost} {
		victim := uuid.New()
		if send(account.MailPasskeyAdded, victim) || send(account.MailUnlocked, victim) {
			t.Fatal("an ordinary email went out past the share")
		}
		if !send(kind, victim) || !send(kind, victim) {
			t.Fatalf("alarm %d silenced by another account", kind)
		}
		if send(kind, victim) {
			t.Fatalf("a third alarm %d past the share", kind)
		}
		reserve += 2
	}
	for send(account.MailPasskeyRemoval, uuid.New()) {
		reserve++
	}
	if reserve != 20 {
		t.Fatalf("%d alarms past the share, want 20", reserve)
	}
	if n := strings.Count(s.log.String(), "limit=protection-alarm-day"); n != 1 {
		t.Fatalf("%d log lines, want 1", n)
	}
	s.set(s.at.Add(24 * time.Hour))
	if !send(account.MailPasskeyAdded, attacker) {
		t.Fatal("no email the next day")
	}
}

// The hour's limit does not hold an alarm back either, and an email refused by
// the day's share takes no place in the hour.
func TestProtectionAlarmPastTheHour(t *testing.T) {
	s := newMailScene(t)
	ctx, srv := context.Background(), s.w.srv
	setLimits(t, srv, map[string]string{limits.MailDay: "10000", limits.MailNoticesHour: "15", limits.MailNoticesPersonDay: "4"})
	for i := range 15 {
		if !srv.takeProtectionMail(ctx, account.MailUnlocked, uuid.New()) {
			t.Fatalf("email %d of the hour refused", i+1)
		}
	}
	victim := uuid.New()
	if srv.takeProtectionMail(ctx, account.MailUnlocked, victim) || !srv.takeProtectionMail(ctx, account.MailPasskeyRemoval, victim) {
		t.Fatal("past the hour only an alarm goes out")
	}

	s = newMailScene(t)
	srv = s.w.srv
	for range 100 { // 10 go out, 90 are refused
		srv.takeProtectionMail(ctx, account.MailUnlocked, uuid.New())
	}
	limits := srv.protectionMails.limits.limiter(srv.now)
	if full, _, err := limits.Blocked(ctx, srv.noticeLimits().hourRule(protectionMailKind), "all"); err != nil || full {
		t.Fatalf("refused emails used up the hour: %v", err)
	}
}

func TestProtectionMailPersonDay(t *testing.T) {
	s := newMailScene(t)
	ctx, srv := context.Background(), s.w.srv
	setLimits(t, srv, map[string]string{limits.MailDay: "10000", limits.MailNoticesHour: "15", limits.MailNoticesPersonDay: "4"})
	person := uuid.New()
	for i := range 4 {
		if !srv.takeProtectionMail(ctx, account.MailUnlocked, person) {
			t.Fatalf("email %d refused", i+1)
		}
	}
	if srv.takeProtectionMail(ctx, account.MailUnlocked, person) || !srv.takeProtectionMail(ctx, account.MailUnlocked, uuid.New()) {
		t.Fatal("the fifth goes to nobody but another person")
	}
}
