package api

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/mail"
	"github.com/more-than-code/product-kit/server/mail/mailtest"
)

// The emails about the move of people (api-v1 v1.126).
type adoptionScene struct {
	w     *world
	box   *mailtest.Recorder
	log   *bytes.Buffer
	owner uuid.UUID
	guest uuid.UUID
	org   uuid.UUID
}

func newAdoptionScene(t *testing.T) *adoptionScene {
	t.Helper()
	w := newWorld(t)
	s := &adoptionScene{w: w, box: &mailtest.Recorder{}, log: &bytes.Buffer{}, org: uuid.New()}
	w.srv.Mail, w.srv.ConsoleOrigin = s.box, mailOrigin
	w.srv.Log = slog.New(slog.NewTextHandler(s.log, nil))
	s.owner, s.guest = s.person("owner"), s.person("guest")
	w.mem.AddAdoptionMail(s.row(s.guest, "Gina", false))
	return s
}

func (s *adoptionScene) person(name string) uuid.UUID {
	return s.w.user(name+"@ex.com", name).ID
}

func (s *adoptionScene) row(user uuid.UUID, name string, returned bool) store.AdoptionMail {
	return store.AdoptionMail{OrgID: s.org, OrgName: "Acme www.evil.com", OwnerID: s.owner, UserID: user, Name: name,
		Projects: []string{"Shop", "Blog"}, Returned: returned, Person: true, Owner: true}
}

func (s *adoptionScene) round(t *testing.T, tries map[string]int, wantLeft, wantSent int) {
	t.Helper()
	left, err := s.w.srv.mailAdoption(context.Background(), tries)
	if err != nil || left != wantLeft || len(s.box.Sent()) != wantSent {
		t.Fatalf("left %d, sent %d, %v; want %d and %d (log %s)", left, len(s.box.Sent()), err, wantLeft, wantSent, s.log)
	}
}

func (s *adoptionScene) to(t *testing.T, address string) mail.Message {
	t.Helper()
	for _, m := range s.box.Sent() {
		if m.To == address {
			return m
		}
	}
	t.Fatalf("no email to %s", address)
	return mail.Message{}
}

func TestAdoptionEmails(t *testing.T) {
	s := newAdoptionScene(t)
	back := s.person("back")
	s.w.mem.AddAdoptionMail(s.row(back, "Bo\nhttps://evil.com", true))
	if err := s.w.mem.SetUserLanguage(context.Background(), s.guest, store.LanguageSimplified); err != nil {
		t.Fatal(err)
	}
	s.round(t, map[string]int{}, 0, 3) // one for the owner, about both
	guest, owner := s.to(t, "guest@ex.com"), s.to(t, "owner@ex.com")
	if guest.Subject != "你现在是一个组织的成员" || !strings.Contains(guest.Text, "Shop、Blog") {
		t.Fatalf("guest got %+v", guest)
	}
	if owner.Subject != "New members in your organization" || !strings.Contains(owner.Text, "Now members: Gina") ||
		!strings.Contains(owner.Text, "members again: Bo https:") || !strings.Contains(owner.Text, "choose Remove") {
		t.Fatalf("owner got %+v", owner)
	}
	for _, m := range s.box.Sent() {
		if strings.Contains(m.Text+m.HTML, "evil.com") {
			t.Fatalf("a name can turn into a link: %q", m.Text)
		}
		for _, other := range []string{"guest@", "owner@", "back@"} {
			if !strings.HasPrefix(m.To, other) && strings.Contains(m.Text+m.HTML, other) {
				t.Fatalf("the email to %s shows the address of %s", m.To, other)
			}
		}
	}
	// A restart sends nothing again.
	s.round(t, map[string]int{}, 0, 3)
	if log := s.log.String(); strings.Contains(log, "ex.com") || strings.Contains(log, "Gina") {
		t.Fatalf("the log names someone: %s", log)
	}
}

func TestAdoptionEmailsDayLimit(t *testing.T) {
	s := newAdoptionScene(t)
	at := time.Now().UTC().Truncate(time.Second)
	s.w.srv.Now = func() time.Time { return at }
	for range s.w.srv.mailShares().HostProblems/3 - 1 { // these take a third of it
		s.w.srv.takeAdoptionMail(t.Context())
	}
	tries := map[string]int{}
	s.round(t, tries, 1, 1)
	s.round(t, tries, 1, 1)
	at = at.Add(25 * time.Hour)
	s.round(t, tries, 0, 2)
}

func TestAdoptionEmailsRetry(t *testing.T) {
	s := newAdoptionScene(t)
	s.box.Err = &mail.StatusError{Status: 500}
	tries := map[string]int{}
	s.round(t, tries, 2, 0)
	s.round(t, tries, 2, 0)
	s.round(t, tries, 0, 0) // three times each, then not in this process
	s.box.Err = nil
	s.round(t, tries, 0, 0)
	s.round(t, map[string]int{}, 0, 2) // the next start
}

// Every text is there in every language, with the names it promises.
func TestAdoptionTexts(t *testing.T) {
	for _, l := range []string{store.LanguageEnglish, store.LanguageSimplified, store.LanguageTraditional} {
		w := adoptionTexts[l]
		for what, v := range map[string]string{"subject": w.subject, "intro": w.intro, "shows": w.shows, "button": w.button, "why": w.why,
			"ownerSubject": w.ownerSubject, "ownerIntro": w.ownerIntro, "remove": w.remove, "whyOwner": w.whyOwner, "comma": w.comma} {
			if v == "" {
				t.Errorf("%s: %s is empty", l, what)
			}
		}
		if !strings.Contains(w.row, "{projects}") || !strings.Contains(w.joined, "{people}") || !strings.Contains(w.returned, "{people}") || !strings.Contains(w.more, "%d") {
			t.Errorf("%s: a name is missing", l)
		}
	}
	many := make([]string, adoptionNames+2)
	for i := range many {
		many[i] = "x"
	}
	if got := adoptionTexts[store.LanguageEnglish].names(many); !strings.HasSuffix(got, "x and 2 more") {
		t.Fatal(got)
	}
}
