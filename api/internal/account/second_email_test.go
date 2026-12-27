package account_test

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kit "github.com/more-than-code/product-kit/server/account"
	"github.com/more-than-code/product-kit/server/mail"
)

// docs/spec-second-sign-in-email.md; the numbers are its acceptance items.

const (
	ownEmail = "ann@example.com"
	second   = "ann@work.example"
)

// byGoogle is a person who signs in with Google and has no password.
func (f *fixture) byGoogle(email string) uuid.UUID {
	f.t.Helper()
	u, err := f.svc.SignInWithIdentity(f.ctx, google("g-"+email, email))
	f.must(err)
	return u.ID
}

func (f *fixture) ask(id uuid.UUID, email string) error {
	return f.svc.AddEmailSignIn(f.ctx, id, email, kit.Proof{SignedInAt: f.now})
}

// since is the mails after the first n, by address.
func (f *fixture) since(n int) map[string]mail.Message {
	f.t.Helper()
	f.svc.Wait()
	out := map[string]mail.Message{}
	for _, m := range f.mail.Sent()[n:] {
		if _, dup := out[m.To]; dup {
			f.t.Fatalf("two mails to %s", m.To)
		}
		out[m.To] = m
	}
	return out
}

func (f *fixture) wantMails(before int, want map[string]string) map[string]mail.Message {
	f.t.Helper()
	got := f.since(before)
	for to, subject := range want {
		if got[to].Subject != subject {
			f.t.Fatalf("to %s: %q, want %q", to, got[to].Subject, subject)
		}
	}
	if len(got) != len(want) {
		f.t.Fatalf("%d mails, want %d: %+v", len(got), len(want), got)
	}
	return got
}

var addLinkRE = regexp.MustCompile(origin + `/add-email#(dbl_\S+)`)

func (f *fixture) addToken(m mail.Message) string {
	f.t.Helper()
	got := addLinkRE.FindStringSubmatch(m.Text)
	if got == nil {
		f.t.Fatalf("no link in %q", m.Text)
	}
	return got[1]
}

// withSecond adds the second email to a new Google account.
func (f *fixture) withSecond(own, added string) uuid.UUID {
	f.t.Helper()
	id := f.byGoogle(own)
	n := f.sent()
	f.must(f.ask(id, added))
	f.must(f.svc.ConfirmEmailSignIn(f.ctx, id, uuid.New(), f.addToken(f.since(n)[added]), goodPass, ip))
	return id
}

const (
	subjectAsked = "A second email was requested for your Deploybot account"
	subjectAdded = "A second email can now sign in to your Deploybot account"
	subjectLink  = "Add this email to your Deploybot account"
	subjectTaken = "This address already has a Deploybot account"
	subjectReset = "Your Deploybot password was reset with your second email"
	subjectGone  = "Your second email can no longer sign in to your Deploybot account"
)

// A free address, from the request to the sign-in with it (1, 3, 4, 8).
func TestSecondEmail(t *testing.T) {
	f := newFixture(t, 0)
	id := f.byGoogle(ownEmail)
	n := f.sent()
	f.must(f.ask(id, " Ann@Work.example "))
	got := f.wantMails(n, map[string]string{second: subjectLink, ownEmail: subjectAsked})
	tok := f.addToken(got[second])
	if email, err := f.svc.InspectEmailSignIn(f.ctx, id, tok, ip); err != nil || email != second {
		t.Fatalf("inspect %q %v", email, err)
	}
	if err := f.svc.ConfirmEmailSignIn(f.ctx, id, uuid.New(), tok, "short", ip); !errors.Is(err, kit.ErrWeakPassword) {
		t.Fatalf("a weak password: %v", err)
	}
	n = f.sent()
	f.must(f.svc.ConfirmEmailSignIn(f.ctx, id, uuid.New(), tok, goodPass, ip))
	f.wantMails(n, map[string]string{ownEmail: subjectAdded})
	for _, email := range []string{second, ownEmail} {
		if u, err := f.svc.SignIn(f.ctx, email, goodPass, ip); err != nil || u.ID != id || u.Email != ownEmail {
			t.Fatalf("sign in with %s: %+v %v", email, u, err)
		}
	}
	if m, err := f.svc.Methods(f.ctx, id, f.now); err != nil || m.AddedEmail != second || !m.Password || len(m.Identities) != 1 {
		t.Fatalf("methods %+v %v", m, err)
	}

	// It counts as taken, and its mails reach it.
	n = f.sent()
	f.must(f.svc.Register(f.ctx, second, "", ip, ""))
	f.wantMails(n, map[string]string{second: "You already have a Deploybot account"})
	if _, err := f.svc.SignInWithIdentity(f.ctx, kit.Identity{Provider: "github", Subject: "9", Email: second, EmailVerified: true, Label: "ann"}); !errors.Is(err, kit.ErrSignInFirst) {
		t.Fatalf("GitHub with it: %v", err)
	}
	if err := f.ask(id, "third@example.com"); !errors.Is(err, kit.ErrHasPassword) {
		t.Fatalf("an account with a password: %v", err)
	}
}

// An address with an account: no link, and its owner is told, in their
// language, at most three times a day (2).
func TestSecondEmailTaken(t *testing.T) {
	f := newFixture(t, 0)
	holder := f.signUp(second)
	f.must(f.st.SetUserLanguage(f.ctx, holder.ID, store.LanguageTraditional))
	f.now = f.now.Add(24 * time.Hour)
	told := 0
	for i := range 4 {
		own := fmt.Sprintf("p%d@example.com", i)
		id := f.byGoogle(own)
		n := f.sent()
		f.must(f.ask(id, second))
		got := f.since(n)
		if got[own].Subject != subjectAsked {
			t.Fatalf("own address: %+v", got)
		}
		m, ok := got[second]
		if !ok {
			continue
		}
		told++
		if m.Subject != "這個電子郵件地址已有 Deploybot 帳號" || !strings.Contains(m.Text, "登入方式是密碼。") || !strings.Contains(m.Text, origin+"/signin\n") || strings.Contains(m.Text+m.HTML, "dbl_") {
			t.Fatalf("%q\n%s", m.Subject, m.Text)
		}
	}
	if told != 3 {
		t.Fatalf("%d mails to the holder, want 3", told)
	}
	// Nothing for a holder who may not be mailed.
	f.now = f.now.Add(24 * time.Hour)
	f.st.disabled[holder.ID] = true
	n := f.sent()
	f.must(f.ask(f.byGoogle(ownEmail), second))
	f.wantMails(n, map[string]string{ownEmail: subjectAsked})
}

// The account's own address needs no notice: it gets the reset link itself.
func TestSecondEmailIsTheOwn(t *testing.T) {
	f := newFixture(t, 0)
	id := f.byGoogle(ownEmail)
	n := f.sent()
	f.must(f.ask(id, ownEmail))
	f.wantMails(n, map[string]string{ownEmail: "Add a password to your Deploybot account"})
}

// Who may finish, and what voids the link (7, 17).
func TestSecondEmailLink(t *testing.T) {
	f := newFixture(t, 0)
	id, other := f.byGoogle(ownEmail), f.byGoogle("bob@example.com")
	ask := func(email string) string {
		t.Helper()
		n := f.sent()
		f.must(f.ask(id, email))
		return f.addToken(f.since(n)[email])
	}
	refused := func(who uuid.UUID, tok string, want error) {
		t.Helper()
		if _, err := f.svc.InspectEmailSignIn(f.ctx, who, tok, ip); !errors.Is(err, want) {
			t.Fatalf("inspect %v, want %v", err, want)
		}
		if err := f.svc.ConfirmEmailSignIn(f.ctx, who, uuid.New(), tok, goodPass, ip); !errors.Is(err, want) {
			t.Fatalf("confirm %v, want %v", err, want)
		}
	}
	old := ask(second)
	refused(other, old, kit.ErrWrongAccount)
	tok := ask("ann@third.example")
	refused(id, old, kit.ErrInvalidToken)
	f.must(f.svc.CancelSecondEmail(f.ctx, id))
	refused(id, tok, kit.ErrInvalidToken)
	f.now = f.now.Add(24 * time.Hour)
	tok = ask(second)
	f.now = f.now.Add(24*time.Hour + time.Second)
	refused(id, tok, kit.ErrInvalidToken)
	// Another account got the address meanwhile.
	tok = ask(second)
	f.signUp(second)
	if err := f.svc.ConfirmEmailSignIn(f.ctx, id, uuid.New(), tok, goodPass, ip); !errors.Is(err, kit.ErrEmailTaken) {
		t.Fatalf("a taken address: %v", err)
	}
}

// Three a day for a person, ten for the server (12).
func TestSecondEmailLimits(t *testing.T) {
	f := newFixture(t, 0)
	for i := range 10 {
		f.must(f.ask(f.byGoogle(fmt.Sprintf("p%d@example.com", i/3)), fmt.Sprintf("n%d@example.com", i)))
	}
	wantLimited(t, f.ask(f.byGoogle("p0@example.com"), "x@example.com"), false)
	n := f.sent()
	wantLimited(t, f.ask(f.byGoogle("p4@example.com"), "x@example.com"), true)
	if f.sent() != n {
		t.Fatal("a refused request sent a mail")
	}
}

// Removing it leaves the password with the own address (9).
func TestSecondEmailRemoved(t *testing.T) {
	f := newFixture(t, 0)
	id := f.withSecond(ownEmail, second)
	n := f.sent()
	if ok, err := f.svc.RemoveIdentity(f.ctx, id, kit.EmailProvider, uuid.New(), kit.Proof{SignedInAt: f.now}); err != nil || !ok {
		t.Fatalf("remove %v %v", ok, err)
	}
	f.wantMails(n, map[string]string{ownEmail: subjectGone})
	if _, err := f.svc.SignIn(f.ctx, second, goodPass, ip); !errors.Is(err, kit.ErrInvalidCredentials) {
		t.Fatalf("the removed address: %v", err)
	}
	if _, err := f.svc.SignIn(f.ctx, ownEmail, goodPass, ip); err != nil {
		t.Fatal(err)
	}
}

// A reset through the second email is told to the own one, also when the
// day's share is used up, twice a day; one through the own is not (14, 15).
func TestResetThroughSecondEmail(t *testing.T) {
	f := newFixture(t, 0)
	id := f.withSecond(ownEmail, second)
	reset := func(through string, want map[string]string) {
		t.Helper()
		f.now = f.now.Add(time.Hour)
		n := f.sent()
		f.must(f.svc.Forgot(f.ctx, through, ip, ""))
		f.wantMails(n, map[string]string{through: "Reset your Deploybot password"})
		n = f.sent()
		if got, err := f.svc.Reset(f.ctx, f.token("reset"), goodPass, ip); err != nil || got != id {
			t.Fatalf("reset %v %v", got, err)
		}
		f.wantMails(n, want)
	}
	reset(ownEmail, nil)
	for i := range 9 { // the server's ten, with the request above
		f.must(f.ask(f.byGoogle(fmt.Sprintf("p%d@example.com", i/3)), fmt.Sprintf("n%d@example.com", i)))
	}
	reset(second, map[string]string{ownEmail: subjectReset})
	reset(second, map[string]string{ownEmail: subjectReset})
	n := 0
	for _, a := range f.actions() {
		if a == audit.ActionAccountPasswordReset {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("%d resets audited", n)
	}
}

// A person's third alarm past a full share is held back, and the alarms of
// all people together have a total.
func TestNoticeAlarmsEnd(t *testing.T) {
	f := newFixture(t, 0)
	var people []uuid.UUID
	for i := range 21 {
		id := f.byGoogle(fmt.Sprintf("p%d@example.com", i))
		f.now = f.now.Add(24 * time.Hour)
		f.must(f.svc.AddIdentity(f.ctx, id, kit.AddData(id.String()), kit.Identity{Provider: "github", Subject: fmt.Sprint(i), Label: "x"}))
		people = append(people, id)
	}
	f.now = f.now.Add(24 * time.Hour)
	for i := range 10 {
		f.must(f.ask(f.byGoogle(fmt.Sprintf("q%d@example.com", i/3)), fmt.Sprintf("n%d@example.com", i)))
	}
	for i, id := range people {
		n := f.sent()
		if ok, err := f.svc.RemoveIdentity(f.ctx, id, "github", uuid.New(), kit.Proof{SignedInAt: f.now}); err != nil || !ok {
			t.Fatalf("remove %v %v", ok, err)
		}
		if got := f.sent() - n; got != 1 && i < 20 || got != 0 && i == 20 {
			t.Fatalf("removal %d sent %d mails", i+1, got)
		}
	}
}

// An address registered and never confirmed can be added, and then the
// registration opens nothing (16).
func TestSecondEmailOverUnconfirmedSignUp(t *testing.T) {
	f := newFixture(t, 0)
	f.must(f.svc.Register(f.ctx, second, "Eve", ip, ""))
	verify := f.token("verify")
	f.withSecond(ownEmail, second)
	if _, err := f.svc.Verify(f.ctx, verify, "eve's own password", ip); !errors.Is(err, kit.ErrInvalidToken) {
		t.Fatalf("the registration's link: %v", err)
	}
	if _, err := f.svc.SignIn(f.ctx, second, "eve's own password", ip); !errors.Is(err, kit.ErrInvalidCredentials) {
		t.Fatalf("the registration's password: %v", err)
	}
	if u, err := f.svc.SignIn(f.ctx, second, goodPass, ip); err != nil || u.Email != ownEmail {
		t.Fatalf("%+v %v", u, err)
	}
}

// Each mail is in the account's one language and names no address (18, D6).
func TestSecondEmailTexts(t *testing.T) {
	for _, language := range []string{store.LanguageEnglish, store.LanguageSimplified, store.LanguageTraditional} {
		t.Run(language, func(t *testing.T) {
			f := newFixture(t, 0)
			id := f.byGoogle(ownEmail)
			f.must(f.st.SetUserLanguage(f.ctx, id, language))
			f.withSecond(ownEmail, second)
			_, err := f.svc.RemoveIdentity(f.ctx, id, kit.EmailProvider, uuid.New(), kit.Proof{SignedInAt: f.now})
			f.must(err)
			if n := f.sent(); n != 4 {
				t.Fatalf("%d mails, want 4", n)
			}
			for _, m := range f.mail.Sent() {
				// The footer names the reader's own address and the support one.
				all := strings.NewReplacer(m.To, "", "support@deploybot.dev", "").Replace(m.Subject + m.Text + m.HTML)
				if !strings.Contains(m.HTML, `lang="`+language+`"`) || regexp.MustCompile(`\p{Han}`).MatchString(all) != (language != store.LanguageEnglish) {
					t.Fatalf("language: %s", all)
				}
				if strings.Contains(strings.ReplaceAll(all, "@media", ""), "@") || strings.Contains(m.Subject+m.Text, "{") {
					t.Fatalf("an address or a placeholder: %s", all)
				}
			}
		})
	}
}
