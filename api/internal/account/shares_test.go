package account_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kit "github.com/more-than-code/product-kit/server/account"
)

// docs/spec-signup-taken-address.md; the numbers are its acceptance items.

func ipOf(i int) string { return fmt.Sprintf("198.51.%d.%d", i/250, i%250+1) }

func wantLimited(t *testing.T, err error, everyone bool) {
	t.Helper()
	var limited *kit.RateLimited
	if !errors.As(err, &limited) || limited.Everyone != everyone {
		t.Fatalf("got %v (%+v), want a limit with everyone %v", err, limited, everyone)
	}
}

// The owner of a taken address is told how they sign in (1, 2, 3, 6).
func TestTakenAddressTellsTheOwner(t *testing.T) {
	github := kit.Identity{Provider: "github", Subject: "7", Label: "octocat"}
	for name, c := range map[string]struct {
		google, github, password bool
		language, ways           string
	}{
		"Google":              {google: true, ways: "sign in to it with Google."},
		"password":            {password: true, ways: "sign in to it with your password."},
		"GitHub, password":    {github: true, password: true, ways: "sign in to it with GitHub or your password."},
		"all":                 {google: true, github: true, password: true, ways: "sign in to it with Google, GitHub or your password."},
		"Google, GitHub":      {google: true, github: true, ways: "sign in to it with Google or GitHub."},
		"Simplified":          {google: true, language: "zh-CN", ways: "登录方式是 Google。"},
		"Simplified, all":     {google: true, github: true, password: true, language: "zh-CN", ways: "登录方式是 Google、GitHub 或密码。"},
		"Traditional, both":   {google: true, github: true, language: "zh-TW", ways: "登入方式是 Google 或 GitHub。"},
		"Traditional, secret": {password: true, language: "zh-TW", ways: "登入方式是密碼。"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 0)
			var id uuid.UUID
			if c.password {
				id = f.signUp("ann@example.com").ID
			}
			if c.google {
				u, err := f.svc.SignInWithIdentity(f.ctx, gmail("g-1", "ann@example.com"))
				f.must(err)
				id = u.ID
			}
			if c.github {
				f.must(f.svc.AddIdentity(f.ctx, id, kit.AddData(id.String()), github))
			}
			before := f.sent()
			f.must(f.svc.Register(f.ctx, "Ann@example.com", "Win at evil.example", ip, c.language))
			f.svc.Wait()
			f.must(f.svc.Resend(f.ctx, "ann@example.com", ip, c.language))
			if n := f.sent(); n != before+2 {
				t.Fatalf("%d mails, want 2", n-before)
			}
			lang := c.language
			if lang == "" {
				lang = "en"
			}
			tip := map[string]string{"en": "Forgot your password?", "zh-CN": "忘记密码？", "zh-TW": "忘記密碼？"}[lang]
			for _, m := range f.mail.Sent()[before:] {
				if m.To != "ann@example.com" || !strings.Contains(m.Text, c.ways) || !strings.Contains(m.HTML, c.ways) ||
					!strings.Contains(m.Text, "\n"+origin+"/signin\n") || !strings.Contains(m.HTML, `lang="`+lang+`"`) {
					t.Fatalf("%q\n%s\n%s", m.Subject, m.Text, m.HTML)
				}
				all := m.Subject + m.Text + m.HTML
				if strings.Contains(m.Text, tip) == c.password || strings.Contains(m.HTML, tip) == c.password {
					t.Fatalf("the password line, with a password %v:\n%s", c.password, m.Text)
				}
				for _, no := range []string{"dbl_", "evil", "octocat", "{ways}"} {
					if strings.Contains(all, no) {
						t.Fatalf("the mail holds %q: %s", no, all)
					}
				}
				if regexp.MustCompile(`\p{Han}`).MatchString(all) != (lang != "en") {
					t.Fatalf("two languages: %s", all)
				}
			}
		})
	}
}

// "Forgot your password?" for an account without one says so, and how its
// owner signs in; one with a password gets the usual text (DD i97b).
func TestResetMailSaysNoPasswordYet(t *testing.T) {
	github := kit.Identity{Provider: "github", Subject: "7", Label: "octocat"}
	for name, c := range map[string]struct {
		password        bool
		language, want  string
		subject, button string
	}{
		"English":     {language: "en", subject: "Add a password to your Deploybot account", want: "has no password yet. You sign in to it with Google or GitHub.", button: "Choose a password"},
		"Simplified":  {language: "zh-CN", subject: "为你的 Deploybot 账户添加密码", want: "还没有密码，登录方式是 Google 或 GitHub。", button: "设置密码"},
		"Traditional": {language: "zh-TW", subject: "為你的 Deploybot 帳號新增密碼", want: "還沒有密碼，登入方式是 Google 或 GitHub。", button: "設定密碼"},
		"password":    {password: true, language: "en", subject: "Reset your Deploybot password", want: "Open this link to choose a new password.", button: "Choose a new password"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 0)
			if c.password {
				f.signUp("ann@example.com")
			}
			u, err := f.svc.SignInWithIdentity(f.ctx, gmail("g-1", "ann@example.com"))
			f.must(err)
			f.must(f.svc.AddIdentity(f.ctx, u.ID, kit.AddData(u.ID.String()), github))
			f.svc.Wait() // the notice about GitHub goes out first
			f.must(f.svc.Forgot(f.ctx, "ann@example.com", ip, c.language))
			f.svc.Wait()
			m, ok := f.mail.Last()
			if !ok || m.Subject != c.subject || !strings.Contains(m.Text, c.want) || !strings.Contains(m.HTML, c.want) ||
				!strings.Contains(m.HTML, ">"+c.button+"</a>") || !strings.Contains(m.Text, "\n"+origin+"/reset#dbl_") {
				t.Fatalf("%q\n%s\n%s", m.Subject, m.Text, m.HTML)
			}
			all := m.Subject + m.Text + m.HTML
			if strings.Contains(all, "{ways}") || strings.Contains(all, "octocat") ||
				regexp.MustCompile(`\p{Han}`).MatchString(all) != (c.language != "en") {
				t.Fatal(all)
			}
		})
	}
}

// Three a day to one address, and none to an account that may not be mailed (4, 5).
func TestTakenAddressMailsAreFew(t *testing.T) {
	f := newFixture(t, 0)
	f.signUp("ann@example.com")
	f.now = f.now.Add(24 * time.Hour)
	before := f.sent()
	for i := range 5 {
		f.must(f.svc.Register(f.ctx, "ann@example.com", "", ipOf(i), ""))
		f.svc.Wait()
		f.now = f.now.Add(time.Hour) // the hour's limits are not what stops it
	}
	if n := f.sent() - before; n != 3 {
		t.Fatalf("%d mails, want 3", n)
	}

	f = newFixture(t, 0)
	f.st.disabled[f.signUp("off@example.com").ID] = true
	_, err := f.svc.SignInWithIdentity(f.ctx, google("g-1", "old@example.com"))
	f.must(err)
	_, err = f.svc.SignInWithIdentity(f.ctx, google("g-1", "new@example.com"))
	f.must(err)
	before = f.sent()
	f.must(f.svc.Register(f.ctx, "off@example.com", "", ip, ""))
	f.must(f.svc.Register(f.ctx, "old@example.com", "", ip, ""))
	if n := f.sent() - before; n != 0 {
		t.Fatalf("%d mails to a disabled and a moved account", n)
	}
}

// addresses are the kinds a total must count alike (8, 14).
func (f *fixture) addresses() map[string]string {
	f.t.Helper()
	f.signUp("taken@example.com")
	f.st.disabled[f.signUp("off@example.com").ID] = true
	f.now = f.now.Add(24 * time.Hour) // a day with its counts at zero
	return map[string]string{"new": "new@example.com", "taken": "taken@example.com", "disabled": "off@example.com", "past its own limit": "often@example.com"}
}

// When the day's sign-ups or resets are used up, every address is refused
// alike, and each kind of address moved the count by one. The other kinds of
// mail go on.
func TestDayTotalsSayNothingAboutAnAddress(t *testing.T) {
	shares := account.SharesOf(0)
	if shares != (account.Shares{SignUps: 40, Resets: 10, Changes: 10, Protection: 10, HostProblems: 30, ProtectionAlarms: 20, ChangeAlarms: 20}) {
		t.Fatalf("shares %+v", shares)
	}
	for _, kind := range []string{"new", "taken", "disabled", "past its own limit"} {
		for _, c := range []struct {
			name  string
			total int
			run   func(f *fixture, email, ip string) error
		}{
			{"register", shares.SignUps, func(f *fixture, email, ip string) error { return f.svc.Register(f.ctx, email, "", ip, "") }},
			{"resend", shares.SignUps, func(f *fixture, email, ip string) error { return f.svc.Resend(f.ctx, email, ip, "") }},
			{"forgot", shares.Resets, func(f *fixture, email, ip string) error { return f.svc.Forgot(f.ctx, email, ip, "") }},
		} {
			t.Run(kind+"/"+c.name, func(t *testing.T) {
				f := newFixture(t, 0)
				addrs := f.addresses()
				// "often" uses up its own hour; the rest of the total goes to others.
				for i := range c.total - 1 {
					email := fmt.Sprintf("p%d@example.com", i)
					if i < 4 {
						email = addrs["past its own limit"]
					}
					f.must(c.run(f, email, ipOf(i)))
				}
				f.must(c.run(f, addrs[kind], ipOf(200)))
				f.svc.Wait()
				accounts, mails := f.unproven("late@example.com"), f.sent()
				for i, email := range []string{"late@example.com", addrs["taken"], addrs["disabled"]} {
					wantLimited(t, c.run(f, email, ipOf(201+i)), true)
				}
				f.svc.Wait()
				if f.unproven("late@example.com") != accounts || accounts || f.sent() != mails {
					t.Fatal("a refused request stored an account or sent a mail")
				}
				if n := strings.Count(f.log.String(), "BOT_API_MAIL_DAILY_CAP"); n != 1 {
					t.Fatalf("logged %d times: %s", n, f.log)
				}
				if c.name == "forgot" {
					f.must(f.svc.Register(f.ctx, "other@example.com", "", ipOf(210), ""))
				} else {
					f.must(f.svc.Forgot(f.ctx, addrs["taken"], ipOf(210), ""))
				}
				if f.sent() != mails+1 {
					t.Fatal("the other share did not go on")
				}
				f.now = f.now.Add(24 * time.Hour)
				f.must(c.run(f, "late@example.com", ipOf(201)))
			})
		}
	}
}

func (f *fixture) unproven(email string) bool {
	f.t.Helper()
	u, err := f.st.Accounts(store.AccountHooks{}).UserByEmail(f.ctx, email)
	f.must(err)
	return u != nil
}

// One network address gets 10 sign-ups, "send again" included, and 3 resets
// a day (15).
func TestOneNetworkAddressADay(t *testing.T) {
	f := newFixture(t, 0)
	for i := range 10 {
		email := fmt.Sprintf("p%d@example.com", i)
		if i%2 == 0 {
			f.must(f.svc.Register(f.ctx, email, "", ip, ""))
		} else {
			f.must(f.svc.Resend(f.ctx, email, ip, ""))
		}
		f.now = f.now.Add(time.Hour)
	}
	wantLimited(t, f.svc.Register(f.ctx, "x@example.com", "", ip, ""), false)
	wantLimited(t, f.svc.Resend(f.ctx, "x@example.com", ip, ""), false)
	for i := range 3 {
		f.must(f.svc.Forgot(f.ctx, fmt.Sprintf("p%d@example.com", i), ip, ""))
		f.now = f.now.Add(time.Hour)
	}
	wantLimited(t, f.svc.Forgot(f.ctx, "x@example.com", ip, ""), false)
	f.must(f.svc.Register(f.ctx, "x@example.com", "", ipOf(1), ""))
}

// changer adds and removes Google on one account.
type changer struct {
	f *fixture
	u uuid.UUID
}

func (f *fixture) changer(i int) changer {
	f.t.Helper()
	email := fmt.Sprintf("c%d@example.com", i)
	f.must(f.svc.Register(f.ctx, email, "", ipOf(i), ""))
	u, err := f.svc.Verify(f.ctx, f.token("verify"), goodPass, ipOf(i))
	f.must(err)
	return changer{f, u.ID}
}

func (c changer) add() error {
	err := c.f.svc.AddIdentity(c.f.ctx, c.u, kit.AddData(c.u.String()), google("g-"+c.u.String(), "g@example.com"))
	c.f.svc.Wait()
	return err
}

func (c changer) remove() {
	c.f.t.Helper()
	ok, err := c.f.svc.RemoveIdentity(c.f.ctx, c.u, "google", uuid.New(), kit.Proof{SignedInAt: c.f.now})
	if err != nil || !ok {
		c.f.t.Fatalf("remove %v %v", ok, err)
	}
	c.f.svc.Wait()
}

func (c changer) ways() int {
	c.f.t.Helper()
	ids, err := c.f.st.ListIdentities(c.f.ctx, c.u)
	c.f.must(err)
	return len(ids)
}

// No method is added without room for its notice. A removal is never refused,
// and it is audited, which the bell shows, also without a mail (16). A
// person's first two removals of a day are mailed past every full limit
// (docs/spec-second-sign-in-email.md D13).
func TestNoticesCannotBeSilenced(t *testing.T) {
	f := newFixture(t, 0)
	one := f.changer(0)
	before := f.sent()
	f.must(one.add())
	one.remove()
	f.must(one.add()) // the person's third
	if n := f.sent() - before; n != 3 {
		t.Fatalf("%d notices, want 3", n)
	}
	one.remove() // past the person's day, and the second alarm of it
	if n := f.sent() - before; n != 4 {
		t.Fatalf("%d notices, want 4", n)
	}
	wantLimited(t, one.add(), false)
	if n := f.removals(); n != 2 || one.ways() != 0 {
		t.Fatalf("%d removals audited, %d ways", n, one.ways())
	}

	// Others use up the server's ten: 4 above, then 1, 3 and 2.
	last := f.changer(4)
	f.must(last.add())
	for i := 1; i <= 2; i++ {
		c := f.changer(i)
		f.must(c.add())
		c.remove()
		if i == 1 {
			f.must(c.add())
		}
	}
	victim := f.changer(3)
	before = f.sent()
	wantLimited(t, victim.add(), true)
	if victim.ways() != 0 {
		t.Fatal("a method was added without a notice")
	}
	removed := f.removals()
	last.remove()
	if f.sent() != before+1 || f.removals() != removed+1 {
		t.Fatalf("%d mails, %d removals audited", f.sent()-before, f.removals()-removed)
	}
	f.now = f.now.Add(24 * time.Hour)
	f.must(victim.add())
}

func (f *fixture) removals() int {
	n := 0
	for _, a := range f.actions() {
		if a == audit.ActionAccountIdentityRemoved {
			n++
		}
	}
	return n
}

// A sign-in that joins an account by itself is not refused when the notices
// are used up, and the bell still tells the owner.
func TestJoinWithoutRoomForANotice(t *testing.T) {
	f := newFixture(t, 0)
	c := f.changer(0)
	f.must(c.add())
	c.remove()
	f.must(c.add())
	c.remove()
	before := f.sent()
	if u, err := f.svc.SignInWithIdentity(f.ctx, gmail("g-9", "c0@example.com")); err != nil || u.ID != c.u {
		t.Fatalf("%+v %v", u, err)
	}
	joined := 0
	for _, r := range f.st.AllAudits() {
		if r.Action == audit.ActionAccountIdentityLinked && strings.Contains(string(r.Detail), `"sign_in"`) && strings.Contains(string(r.Detail), `"notice":true`) {
			joined++
		}
	}
	if joined != 1 || f.sent() != before {
		t.Fatalf("%d joins audited with a notice, %d mails", joined, f.sent()-before)
	}
}

// The hour's cap stops sign-up mails and never the notice of a new way in.
func TestHourlyCapKeepsNotices(t *testing.T) {
	f := newFixture(t, 1)
	c := f.changer(0)
	f.must(f.svc.Register(f.ctx, "x@example.com", "", ip, ""))
	before := f.sent()
	f.must(c.add())
	if f.sent() != before+1 {
		t.Fatal("no notice")
	}
}

// A changed limit counts at once, and what was sent before still counts in it.
func TestCapsCountAtOnce(t *testing.T) {
	f := newFixture(t, 1)
	register := func(i int) int {
		t.Helper()
		before := f.sent()
		f.must(f.svc.Register(f.ctx, fmt.Sprintf("p%d@example.com", i), "", fmt.Sprintf("192.0.2.%d", i+1), ""))
		return f.sent() - before
	}
	if register(0) != 1 || register(1) != 0 {
		t.Fatal("the hour's limit of 1 does not hold")
	}
	f.caps.Hour = 3
	if register(2) != 1 || register(3) != 1 || register(4) != 0 {
		t.Fatal("the hour's new limit of 3 does not hold, with the first one counted")
	}
	// 40 sign-ups of 100 emails a day, 80 of 200.
	f.now = f.now.Add(24 * time.Hour)
	f.caps = account.Caps{Hour: 1000, Day: 100}
	sent := 0
	for i := range 100 {
		if i == 60 {
			if sent != 40 {
				t.Fatalf("%d of 100 emails a day are sign-ups, want 40", sent)
			}
			f.caps.Day = 200
		}
		before := f.sent()
		_ = f.svc.Register(f.ctx, fmt.Sprintf("d%d@example.com", i), "", fmt.Sprintf("198.51.100.%d", i+1), "")
		sent += f.sent() - before
	}
	if sent != 80 {
		t.Fatalf("%d sign-ups after the change to 200, want 80", sent)
	}
}

// A server that sends no email has no notice to keep room for.
func TestAddingWithoutMail(t *testing.T) {
	st := memstore.New()
	svc, err := account.New(account.Options{Store: st, Audit: audit.Writer{Store: st}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := range 12 {
		u, err := svc.SignInWithIdentity(ctx, google(fmt.Sprint("g-", i), fmt.Sprintf("p%d@example.com", i)))
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.AddIdentity(ctx, u.ID, kit.AddData(u.ID.String()), kit.Identity{Provider: "github", Subject: fmt.Sprint(i)}); err != nil {
			t.Fatalf("the %d. added method: %v", i+1, err)
		}
	}
}

func TestSharesGrowTogether(t *testing.T) {
	if s := account.SharesOf(1000); s != (account.Shares{SignUps: 400, Resets: 100, Changes: 100, Protection: 100, HostProblems: 300, ProtectionAlarms: 200, ChangeAlarms: 200}) {
		t.Fatalf("shares %+v", s)
	}
}

// Every email has a share of the day (13). A new place that sends one fails
// here: give it a share in account.Shares first, then list it.
func TestEveryEmailHasAShare(t *testing.T) {
	want := []string{
		"internal/account/account.go: s.mail.Sender.Send(ctx, m.Message)", // what s.send built
		"internal/account/account.go: s.send(ctx, true, ",                 // the kit's flows: SignUps, Resets
		"internal/account/methods.go: s.send(ctx, false, ",                // Changes
		"internal/account/second_email.go: s.send(ctx, true, ",            // Changes, one for up to three mails
		"internal/api/adoption_emails.go: s.Mail.Send(ctx, msg)",          // HostProblems, at most a third of it
		"internal/api/problem_emails.go: s.Mail.Send(ctx, msg)",           // HostProblems
		"internal/api/protection_notices.go: s.Mail.Send(ctx, m)",         // Protection
		"internal/api/visitor_summary.go: s.Mail.Send(ctx, msg)",          // HostProblems, one a week
	}
	call := regexp.MustCompile(`\S*(?:[mM]ail|[sS]ender)\w*\.Send\([^)]*\)|s\.send\(ctx, (?:true|false), `)
	var got []string
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		for _, m := range call.FindAllString(string(src), -1) {
			got = append(got, filepath.ToSlash(rel)+": "+m)
		}
		return err
	})
	slices.Sort(got)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v\ngot  %q\nwant %q", err, got, want)
	}
}
