package account_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kit "github.com/more-than-code/product-kit/server/account"
	"github.com/more-than-code/product-kit/server/humancheck"
	"github.com/more-than-code/product-kit/server/mail"
	"github.com/more-than-code/product-kit/server/mail/mailtest"
)

const (
	origin   = "https://console.example.test"
	goodPass = "correct horse battery"
	ip       = "192.0.2.1"
)

// lockable lets a test disable a user: no code path does it yet.
type lockable struct {
	*memstore.Mem
	disabled map[uuid.UUID]bool
}

func (l lockable) mark(u store.User, err error) (store.User, error) {
	if l.disabled[u.ID] {
		at := time.Unix(0, 0)
		u.DisabledAt = &at
	}
	return u, err
}

func (l lockable) GetUser(ctx context.Context, id uuid.UUID) (store.User, error) {
	return l.mark(l.Mem.GetUser(ctx, id))
}

func (l lockable) RecordSignIn(ctx context.Context, id uuid.UUID, in kit.Identity, at time.Time) (store.User, error) {
	return l.mark(l.Mem.RecordSignIn(ctx, id, in, at))
}

type fixture struct {
	t    *testing.T
	ctx  context.Context
	st   lockable
	svc  *account.Service
	mail *mailtest.Recorder
	log  *bytes.Buffer
	now  time.Time
	caps account.Caps
}

func newFixture(t *testing.T, hourlyCap int) *fixture {
	t.Helper()
	return newCheckedFixture(t, hourlyCap, nil)
}

// newCheckedFixture is a fixture that asks for a person on a busy day.
func newCheckedFixture(t *testing.T, hourlyCap int, check humancheck.Checker) *fixture {
	t.Helper()
	var human *account.HumanCheck
	if check != nil {
		human = &account.HumanCheck{SiteKey: "site", Checker: check}
	}
	f := &fixture{t: t, ctx: context.Background(), caps: account.Caps{Hour: hourlyCap}, mail: &mailtest.Recorder{}, log: &bytes.Buffer{},
		st: lockable{memstore.New(), map[uuid.UUID]bool{}}, now: time.Date(2026, 12, 22, 9, 5, 0, 0, time.UTC)}
	clock := func() time.Time { return f.now }
	log := slog.New(slog.NewTextHandler(f.log, nil))
	var err error
	f.svc, err = account.New(account.Options{
		Store: f.st, Audit: audit.Writer{Store: f.st, Log: log, Now: clock}, Log: log, Now: clock,
		Mail: &account.Mail{Sender: f.mail, Origin: origin + "/", Salt: []byte("0123456789abcdef"), Caps: func() account.Caps { return f.caps }, HumanCheck: human},
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

// sent waits for the mails under way and returns how many went in all.
func (f *fixture) sent() int {
	f.svc.Wait()
	return len(f.mail.Sent())
}

var linkRE = regexp.MustCompile(`https://\S+/(verify|reset)#(dbl_\S+)`)

// token is the token of the newest mail, which must be of kind.
func (f *fixture) token(kind string) string {
	f.t.Helper()
	f.svc.Wait()
	m, ok := f.mail.Last()
	if !ok {
		f.t.Fatal("no mail")
	}
	got := linkRE.FindStringSubmatch(m.Text)
	if got == nil || got[1] != kind {
		f.t.Fatalf("no %s link in %q", kind, m.Subject)
	}
	return got[2]
}

func (f *fixture) signUp(email string) store.User {
	f.t.Helper()
	f.must(f.svc.Register(f.ctx, email, "Ann", ip, ""))
	u, err := f.svc.Verify(f.ctx, f.token("verify"), goodPass, ip)
	f.must(err)
	return u
}

func (f *fixture) actions() []string {
	var out []string
	for _, r := range f.st.AllAudits() {
		out = append(out, r.Action)
	}
	return out
}

// google is a Google account whose mailbox Google does not run.
func google(subject, email string) kit.Identity {
	return kit.Identity{Provider: "google", Subject: subject, Email: email, EmailVerified: true, Label: email, Name: "Ann G"}
}

// gmail is one whose mailbox it does.
func gmail(subject, email string) kit.Identity {
	id := google(subject, email)
	id.HostsMailbox = true
	return id
}

func TestSignUpThenSignIn(t *testing.T) {
	f := newFixture(t, 0)
	f.must(f.svc.Register(f.ctx, " Ann@Example.com ", "Ann", ip, ""))
	tok := f.token("verify")
	if _, err := f.svc.SignIn(f.ctx, "ann@example.com", goodPass, ip); !errors.Is(err, kit.ErrInvalidCredentials) {
		t.Fatalf("before the link %v", err)
	}
	// Looking at the link uses nothing up.
	for range 2 {
		if email, err := f.svc.InspectVerify(f.ctx, tok, ip); err != nil || email != "ann@example.com" {
			t.Fatalf("inspect %q %v", email, err)
		}
	}
	// A weak password leaves the link usable.
	if _, err := f.svc.Verify(f.ctx, tok, "short", ip); !errors.Is(err, kit.ErrWeakPassword) {
		t.Fatalf("weak %v", err)
	}
	u, err := f.svc.Verify(f.ctx, tok, goodPass, ip)
	if err != nil || u.Email != "ann@example.com" || u.Name != "Ann" {
		t.Fatalf("verify %+v %v", u, err)
	}
	if got := f.actions(); len(got) != 1 || got[0] != audit.ActionAccountVerified {
		t.Fatalf("audits %v", got)
	}
	if _, err := f.svc.Verify(f.ctx, tok, goodPass, ip); !errors.Is(err, kit.ErrInvalidToken) {
		t.Fatalf("second use %v", err)
	}
	if _, err := f.svc.InspectVerify(f.ctx, tok, ip); !errors.Is(err, kit.ErrInvalidToken) {
		t.Fatalf("inspect after use %v", err)
	}
	if in, err := f.svc.SignIn(f.ctx, "ann@example.com", goodPass, ip); err != nil || in.ID != u.ID {
		t.Fatalf("sign in %+v %v", in, err)
	}
	if _, err := f.svc.SignIn(f.ctx, "ann@example.com", goodPass+"x", ip); !errors.Is(err, kit.ErrInvalidCredentials) {
		t.Fatalf("wrong password %v", err)
	}
}

// Answers must not tell whether an address has an account.
func TestAnswersHideAccounts(t *testing.T) {
	f := newFixture(t, 0)
	f.signUp("ann@example.com")
	before := f.sent()
	for name, err := range map[string]error{
		"register taken": f.svc.Register(f.ctx, "ann@example.com", "Mallory", ip, ""),
		"resend proven":  f.svc.Resend(f.ctx, "ann@example.com", ip, ""),
		"resend unknown": f.svc.Resend(f.ctx, "nobody@example.com", ip, ""),
		"forgot unknown": f.svc.Forgot(f.ctx, "nobody@example.com", ip, ""),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Only the owner is told, once for each of the first two requests.
	f.svc.Wait()
	for _, m := range f.mail.Sent()[before:] {
		if m.To != "ann@example.com" || strings.Contains(m.Text, "dbl_") {
			t.Fatalf("mail %q to %q", m.Subject, m.To)
		}
	}
	if n := f.sent(); n != before+2 {
		t.Fatalf("%d mails", n-before)
	}
	if u, err := f.st.UserByEmail(f.ctx, "ann@example.com"); err != nil || u.Name != "Ann" {
		t.Fatalf("the taken sign-up changed the account: %+v %v", u, err)
	}
}

// A stranger who signs up with someone's address gets nothing: the password
// is chosen on the link, and Google proves the owner without it.
func TestStrangerSignUpThenGoogle(t *testing.T) {
	f := newFixture(t, 0)
	f.must(f.svc.Register(f.ctx, "ann@example.com", "Mallory", ip, ""))
	tok := f.token("verify")
	u, err := f.svc.SignInWithIdentity(f.ctx, google("g-1", "Ann@example.com"))
	if err != nil || u.Email != "ann@example.com" || u.Name != "Ann G" {
		t.Fatalf("google %+v %v", u, err)
	}
	if _, err := f.svc.Verify(f.ctx, tok, goodPass, ip); !errors.Is(err, kit.ErrInvalidToken) {
		t.Fatalf("the stranger's link still works: %v", err)
	}
	got := f.actions()
	if strings.Join(got, " ") != audit.ActionAccountVerified+" "+audit.ActionAccountIdentityLinked {
		t.Fatalf("audits %v", got)
	}
	// Nobody had confirmed the account, so there is no one to tell: the only
	// mail is the stranger's link.
	if d := f.linkedDetail(); d["notice"] != false || f.sent() != 1 {
		t.Fatalf("detail %v, %d mails", d, f.sent())
	}
}

func (f *fixture) linkedDetail() map[string]any {
	f.t.Helper()
	for _, r := range f.st.AllAudits() {
		if r.Action == audit.ActionAccountIdentityLinked {
			var d map[string]any
			f.must(json.Unmarshal(r.Detail, &d))
			return d
		}
	}
	f.t.Fatal("no link audited")
	return nil
}

// Google joins a confirmed account only when it runs the mailbox (acceptance 2).
func TestGoogleJoinsEmailAccount(t *testing.T) {
	f := newFixture(t, 0)
	u := f.signUp("ann@example.com")
	before := f.sent()
	if _, err := f.svc.SignInWithIdentity(f.ctx, google("g-0", "ann@example.com")); !errors.Is(err, kit.ErrSignInFirst) {
		t.Fatalf("another mailbox: %v", err)
	}
	if ids, err := f.st.ListIdentities(f.ctx, u.ID); err != nil || len(ids) != 0 || f.sent() != before {
		t.Fatalf("the refusal stored %+v %v or sent a mail", ids, err)
	}
	for range 2 { // the second is an ordinary sign-in
		if got, err := f.svc.SignInWithIdentity(f.ctx, gmail("g-1", "ann@example.com")); err != nil || got.ID != u.ID {
			t.Fatalf("google %+v %v", got, err)
		}
	}
	n := 0
	for _, a := range f.actions() {
		if a == audit.ActionAccountIdentityLinked {
			n++
		}
	}
	if d := f.linkedDetail(); n != 1 || d["notice"] != true || d["how"] != "sign_in" || d["provider"] != "google" || d["label"] != "ann@example.com" {
		t.Fatalf("%d links, detail %v", n, d)
	}
	if n := f.sent(); n != before+1 {
		t.Fatalf("%d notices", n-before)
	}
	f.notice("Google can now sign in")
	if _, err := f.svc.SignIn(f.ctx, "ann@example.com", goodPass, ip); err != nil {
		t.Fatalf("the password stopped working: %v", err)
	}
	// Another Google account at the address is refused.
	if _, err := f.svc.SignInWithIdentity(f.ctx, gmail("g-2", "ann@example.com")); !errors.Is(err, kit.ErrIdentityConflict) {
		t.Fatalf("second subject %v", err)
	}
}

// notice checks the newest mail: its subject, in English as no language is
// saved, and no token.
func (f *fixture) notice(subject string) {
	f.t.Helper()
	f.svc.Wait()
	m, _ := f.mail.Last()
	if m.To != "ann@example.com" || !strings.Contains(m.Subject, subject) || !strings.Contains(m.HTML, `lang="en"`) ||
		strings.Count(m.Text, origin+"/account/sign-in\n") != 1 || !strings.Contains(m.Text, "If it was not") {
		f.t.Fatalf("mail to %q: %q\n%s", m.To, m.Subject, m.Text)
	}
	if strings.Contains(m.Text, "dbl_") {
		f.t.Fatal("the notice holds a link token")
	}
}

func TestAddAndRemoveIdentity(t *testing.T) {
	f := newFixture(t, 0)
	u := f.signUp("ann@example.com")
	add := func(who uuid.UUID, id kit.Identity) error {
		return f.svc.AddIdentity(f.ctx, who, kit.AddData(u.ID.String()), id)
	}
	other := google("g-1", "elsewhere@example.net")
	if err := add(uuid.Nil, other); !errors.Is(err, kit.ErrWrongAccount) {
		t.Fatalf("signed out: %v", err)
	}
	if err := add(f.signUp("bob@example.com").ID, other); !errors.Is(err, kit.ErrWrongAccount) {
		t.Fatalf("another account: %v", err)
	}
	before := f.sent()
	f.must(add(u.ID, other))
	f.notice("Google can now sign in")
	f.must(add(u.ID, other)) // again changes nothing and tells no one
	if d := f.linkedDetail(); d["how"] != "methods" || d["label"] != "elsewhere@example.net" || f.sent() != before+1 {
		t.Fatalf("detail %v, %d mails", d, f.sent()-before)
	}
	in, err := f.svc.SignInWithIdentity(f.ctx, other)
	if err != nil || in.ID != u.ID || in.Email != "ann@example.com" {
		t.Fatalf("sign in with it: %+v %v", in, err)
	}
	// It says nothing about the account's mailbox: a reset still arrives.
	f.must(f.svc.Forgot(f.ctx, "ann@example.com", ip, ""))
	f.token("reset")

	// The proof: a session of ten minutes at most, or the password.
	keep := uuid.New()
	old, fresh := f.now.Add(-kit.ProofTTL-time.Second), f.now.Add(-kit.ProofTTL)
	m, err := f.svc.Methods(f.ctx, u.ID, old)
	if err != nil || !m.Password || m.Fresh || len(m.Identities) != 1 || m.Identities[0] != (kit.LinkedIdentity{Provider: "google", Label: "elsewhere@example.net"}) {
		t.Fatalf("methods %+v %v", m, err)
	}
	for want, p := range map[error]kit.Proof{
		kit.ErrProofNeeded:   {SignedInAt: old},
		kit.ErrWrongPassword: {SignedInAt: old, Password: "not the password"},
	} {
		if _, err := f.svc.RemoveIdentity(f.ctx, u.ID, "google", keep, p); !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	}
	before = f.sent()
	if ok, err := f.svc.RemoveIdentity(f.ctx, u.ID, "google", keep, kit.Proof{SignedInAt: old, Password: goodPass}); err != nil || !ok {
		t.Fatalf("remove %v %v", ok, err)
	}
	f.notice("Google can no longer sign in")
	if ok, err := f.svc.RemoveIdentity(f.ctx, u.ID, "google", keep, kit.Proof{SignedInAt: fresh}); err != nil || ok {
		t.Fatalf("remove again %v %v", ok, err)
	}
	n := 0
	for _, r := range f.st.AllAudits() {
		if r.Action == audit.ActionAccountIdentityRemoved {
			n++
			if !strings.Contains(string(r.Detail), "elsewhere@example.net") {
				t.Fatalf("detail %s", r.Detail)
			}
		}
	}
	if n != 1 || f.sent() != before+1 {
		t.Fatalf("%d removals audited, %d mails", n, f.sent()-before)
	}
}

func (f *fixture) signUpOther2() uuid.UUID { return f.signUp("bob@example.com").ID }

// Without the account salt email sign-in is off, and the notices still go out.
func TestNoticesWithoutEmailSignIn(t *testing.T) {
	st, rec := memstore.New(), &mailtest.Recorder{}
	svc, err := account.New(account.Options{Store: st, Audit: audit.Writer{Store: st}, Mail: &account.Mail{Sender: rec, Origin: origin}})
	if err != nil || svc.EmailOn() {
		t.Fatalf("on %v", err)
	}
	ctx := context.Background()
	u, err := svc.SignInWithIdentity(ctx, gmail("g-1", "ann@example.com"))
	if err != nil {
		t.Fatal(err)
	}
	fresh := kit.Proof{SignedInAt: time.Now()}
	if _, err := svc.RemoveIdentity(ctx, u.ID, "google", uuid.New(), fresh); !errors.Is(err, kit.ErrLastMethod) {
		t.Fatalf("the only way in: %v", err)
	}
	if err := svc.AddIdentity(ctx, u.ID, kit.AddData(u.ID.String()), kit.Identity{Provider: "github", Subject: "1", Label: "octocat"}); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	if m, ok := rec.Last(); !ok || m.To != "ann@example.com" || !strings.Contains(m.Subject, "GitHub") || strings.Contains(m.Text, "octocat") {
		t.Fatalf("mail %+v", m)
	}
}

func TestReset(t *testing.T) {
	f := newFixture(t, 0)
	// Someone who only ever used Google sets a first password this way (D2).
	u, err := f.svc.SignInWithIdentity(f.ctx, google("g-1", "ann@example.com"))
	f.must(err)
	if len(f.actions()) != 0 {
		t.Fatalf("a new Google account audited %v", f.actions())
	}
	f.must(f.svc.Forgot(f.ctx, "ann@example.com", ip, ""))
	tok := f.token("reset")
	if email, err := f.svc.InspectReset(f.ctx, tok, ip); err != nil || email != "ann@example.com" {
		t.Fatalf("inspect %q %v", email, err)
	}
	if _, err := f.svc.InspectVerify(f.ctx, tok, ip); !errors.Is(err, kit.ErrInvalidToken) {
		t.Fatalf("a reset link read as a verify link: %v", err)
	}
	id, err := f.svc.Reset(f.ctx, tok, goodPass, ip)
	if err != nil || id != u.ID {
		t.Fatalf("reset %v %v", id, err)
	}
	if got := f.actions(); len(got) != 1 || got[0] != audit.ActionAccountPasswordReset {
		t.Fatalf("audits %v", got)
	}
	if in, err := f.svc.SignIn(f.ctx, "ann@example.com", goodPass, ip); err != nil || in.ID != u.ID {
		t.Fatalf("sign in %v", err)
	}
}

// After Google reports another address, the old mailbox may be someone
// else's: it gets no link.
func TestNoMailToAnAddressGoogleLeft(t *testing.T) {
	f := newFixture(t, 0)
	u, err := f.svc.SignInWithIdentity(f.ctx, google("g-1", "old@example.com"))
	f.must(err)
	moved, err := f.svc.SignInWithIdentity(f.ctx, google("g-1", "new@example.com"))
	if err != nil || moved.ID != u.ID || moved.Email != "old@example.com" {
		t.Fatalf("moved %+v %v", moved, err)
	}
	f.must(f.svc.Forgot(f.ctx, "old@example.com", ip, ""))
	if n := f.sent(); n != 0 {
		t.Fatalf("%d mails to the address Google left", n)
	}
}

func TestDisabledUser(t *testing.T) {
	f := newFixture(t, 0)
	u := f.signUp("ann@example.com")
	f.must(f.svc.Forgot(f.ctx, "ann@example.com", ip, ""))
	before := f.sent()
	f.st.disabled[u.ID] = true
	if _, err := f.svc.SignIn(f.ctx, "ann@example.com", goodPass, ip); !errors.Is(err, kit.ErrInvalidCredentials) {
		t.Fatalf("sign in %v", err)
	}
	if _, err := f.svc.SignInWithIdentity(f.ctx, gmail("g-1", "ann@example.com")); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatalf("google %v", err)
	}
	f.must(f.svc.Forgot(f.ctx, "ann@example.com", ip, ""))
	if n := f.sent(); n != before {
		t.Fatal("a disabled user was mailed")
	}
}

// The whole server sends at most the cap in an hour and logs it once.
func TestHourlyMailCap(t *testing.T) {
	f := newFixture(t, 2)
	mailAll := func(tag string) {
		for i := range 4 {
			f.must(f.svc.Register(f.ctx, fmt.Sprintf("%s%d@example.com", tag, i), "Ann", fmt.Sprintf("192.0.2.%d", i+1), ""))
			f.svc.Wait()
		}
	}
	mailAll("a")
	if n := f.sent(); n != 2 {
		t.Fatalf("%d mails, cap 2", n)
	}
	if n := strings.Count(f.log.String(), "account mails stopped"); n != 1 {
		t.Fatalf("logged %d times: %s", n, f.log)
	}
	f.now = f.now.Add(time.Hour)
	mailAll("b")
	if n := f.sent(); n != 4 {
		t.Fatalf("%d mails after the hour", n)
	}
}

// A failed send is logged with its status and nothing that identifies anyone.
func TestSendFailureLogsNoAddress(t *testing.T) {
	f := newFixture(t, 0)
	f.mail.Err = &mail.StatusError{Status: 422}
	f.must(f.svc.Register(f.ctx, "ann@example.com", "Ann", ip, ""))
	f.svc.Wait()
	out := f.log.String()
	if !strings.Contains(out, "status=422") {
		t.Fatalf("log %q", out)
	}
	for _, secret := range []string{"ann@example.com", "dbl_", "Ann"} {
		if strings.Contains(out, secret) {
			t.Fatalf("the log holds %q: %s", secret, out)
		}
	}
}

func TestMailText(t *testing.T) {
	f := newFixture(t, 0)
	f.must(f.svc.Register(f.ctx, "ann@example.com", "Win a prize at evil.example", ip, ""))
	tok := f.token("verify")
	f.must(f.svc.Forgot(f.ctx, f.signUpOther(), ip, ""))
	reset := f.token("reset")
	for _, m := range f.mail.Sent() {
		if strings.Contains(m.Text+m.HTML+m.Subject, "evil.example") {
			t.Fatalf("%q holds the name a stranger typed", m.Subject)
		}
		if !strings.Contains(m.Subject, "Deploybot") || !strings.Contains(m.HTML, `lang="en"`) {
			t.Fatalf("mail %q", m.Subject)
		}
	}
	first := f.mail.Sent()[0]
	link := origin + "/verify#" + tok
	if first.To != "ann@example.com" || strings.Count(first.Text, link) != 1 || strings.Count(first.HTML, `href="`+link+`"`) != 2 {
		t.Fatalf("verify mail %q", first.Text)
	}
	last, _ := f.mail.Last()
	if !strings.Contains(last.Text, origin+"/reset#"+reset) {
		t.Fatalf("reset mail %q", last.Text)
	}
}

// Each mail is in one language: the page's for a link, the account's for a
// notice, English for anything else.
func TestMailLanguage(t *testing.T) {
	han := regexp.MustCompile(`\p{Han}`)
	for language, want := range map[string]struct{ lang, verify, reset, added, removed string }{
		"en":     {"en", "Confirm your email", "Reset your", "can now sign in", "can no longer sign in"},
		"zh-CN":  {"zh-CN", "确认你的", "重置你的", "现在可以登录", "已无法登录"},
		"zh-TW":  {"zh-TW", "確認你的", "重設你的", "現在可以登入", "已無法登入"},
		"":       {"en", "Confirm your email", "Reset your", "can now sign in", "can no longer sign in"},
		"xx\"><": {"en", "Confirm your email", "Reset your", "", ""},
	} {
		t.Run(language, func(t *testing.T) {
			f := newFixture(t, 0)
			check := func(subject string) {
				t.Helper()
				f.svc.Wait()
				m, _ := f.mail.Last()
				if !strings.Contains(m.Subject, subject) || !strings.Contains(m.HTML, `<html lang="`+want.lang+`">`) ||
					strings.Contains(m.Subject+m.Text+m.HTML, "{provider}") {
					t.Fatalf("want %q in %s: %q\n%s", subject, want.lang, m.Subject, m.HTML)
				}
				if han.MatchString(m.Subject+m.Text+m.HTML) != (want.lang != "en") {
					t.Fatalf("two languages: %q\n%s", m.Subject, m.Text)
				}
			}
			f.must(f.svc.Register(f.ctx, "ann@example.com", "Ann", ip, language))
			check(want.verify)
			f.must(f.svc.Resend(f.ctx, "ann@example.com", ip, language))
			check(want.verify)
			u, err := f.svc.Verify(f.ctx, f.token("verify"), goodPass, ip)
			f.must(err)
			f.must(f.svc.Forgot(f.ctx, "ann@example.com", ip, language))
			check(want.reset)
			if want.added == "" {
				return
			}
			if language != "" {
				f.must(f.st.SetUserLanguage(f.ctx, u.ID, language))
			}
			f.must(f.svc.AddIdentity(f.ctx, u.ID, kit.AddData(u.ID.String()), google("g-1", "ann@example.com")))
			check(want.added)
			gone, err := f.svc.RemoveIdentity(f.ctx, u.ID, "google", uuid.New(), kit.Proof{Password: goodPass})
			if err != nil || !gone {
				t.Fatalf("remove %v %v", gone, err)
			}
			check(want.removed)
		})
	}
}

func (f *fixture) signUpOther() string {
	f.signUp("bob@example.com")
	return "bob@example.com"
}

func TestSweepAfterSevenDays(t *testing.T) {
	f := newFixture(t, 0)
	f.must(f.svc.Register(f.ctx, "ann@example.com", "Ann", ip, ""))
	f.svc.Wait()
	acc := f.st.Accounts(store.AccountHooks{})
	left := func() bool {
		u, err := acc.UserByEmail(f.ctx, "ann@example.com")
		f.must(err)
		return u != nil
	}
	f.now = f.now.Add(7 * 24 * time.Hour)
	f.must(f.svc.Sweep(f.ctx))
	if !left() {
		t.Fatal("swept at 7 days, not after")
	}
	f.now = f.now.Add(time.Second)
	f.must(f.svc.Sweep(f.ctx))
	if left() {
		t.Fatal("not swept after 7 days")
	}
}

// Without mail settings signing in with a provider still works.
func TestEmailOff(t *testing.T) {
	st := memstore.New()
	svc, err := account.New(account.Options{Store: st, Audit: audit.Writer{Store: st}})
	if err != nil || svc.EmailOn() {
		t.Fatalf("on %v", err)
	}
	if u, err := svc.SignInWithIdentity(context.Background(), google("g-1", "ann@example.com")); err != nil || u.Email != "ann@example.com" {
		t.Fatalf("google %+v %v", u, err)
	}
	if _, err := account.New(account.Options{Store: st, Mail: &account.Mail{Sender: &mailtest.Recorder{}, Origin: origin, Salt: []byte("short")}}); err == nil {
		t.Fatal("a short salt was taken")
	}
}
