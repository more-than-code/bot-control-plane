// Package account is Deploybot's wiring of the kit's server/account: email
// sign-up and sign-in, password reset, sign-in with a provider, and the ways
// to sign in to an account (api-v1 v1.84 and v1.97, docs/spec-email-sign-in.md
// and docs/spec-github-sign-in.md). The rules are the kit's. This package adds
// who may be mailed, the server's mail limits, the mail text and the audit
// rows. It opens no session: package auth does.
package account

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kit "github.com/more-than-code/product-kit/server/account"
	"github.com/more-than-code/product-kit/server/humancheck"
	"github.com/more-than-code/product-kit/server/mail"
	"github.com/more-than-code/product-kit/server/ratelimit"
	"github.com/more-than-code/product-kit/server/token"
)

const (
	// linkPrefix starts every mailed link's token and no other token.
	linkPrefix = "dbl_"
	// DefaultMailCap is the account mails an hour the whole server sends
	// when BOT_API_MAIL_HOURLY_CAP is unset.
	DefaultMailCap = 300
	// DefaultDailyMails is the emails of every kind a day the whole server
	// sends when BOT_API_MAIL_DAILY_CAP is unset: Resend's free allowance.
	DefaultDailyMails = 100
	// keepUnproven is how long a sign-up that was never confirmed, and a
	// used or expired link, is kept.
	keepUnproven = 7 * 24 * time.Hour
	// mailTimeout bounds the lookup and the send after the answer.
	mailTimeout = 30 * time.Second
)

// Shares is how many emails of each kind the server sends in a UTC day
// (docs/spec-signup-taken-address.md). No kind can use another's share, so a
// robot at the sign-up form stops neither a reset nor an alert.
type Shares struct {
	// HostProblems also holds, as at most a third of it, the emails that tell
	// people they joined an organization at the first start of api-v1 v1.126,
	// and the owner's weekly email about what visitors ask.
	SignUps, Resets, Changes, Protection, HostProblems int
	// ProtectionAlarms is not a share: it is the most alarms about protected
	// projects and passkeys that go out past Protection, on top of the total.
	ProtectionAlarms int
	// ChangeAlarms is the same for Changes: the notices of a removed way to
	// sign in and of a reset through the second email.
	ChangeAlarms int
}

// SharesOf splits the emails of a day; 0 is DefaultDailyMails.
func SharesOf(daily int) Shares {
	if daily == 0 {
		daily = DefaultDailyMails
	}
	tenth := daily / 10
	return Shares{SignUps: 4 * tenth, Resets: tenth, Changes: tenth, Protection: tenth, HostProblems: 3 * tenth, ProtectionAlarms: 2 * tenth, ChangeAlarms: 2 * tenth}
}

// noLimit is for a rule of the kit that has nothing to protect here.
const noLimit = 1_000_000_000

// limits are the kit's with Deploybot's numbers. sends is whether the server
// sends email at all.
func limits(shares Shares, sends bool) kit.Limits {
	l := kit.DefaultLimits()
	l.SignUpMails.Limit, l.ResetMails.Limit, l.ChangeMails.Limit = shares.SignUps, shares.Resets, shares.Changes
	if !sends {
		l.ChangeMails.Limit = noLimit // no notice goes out, so none can run out
	}
	// With Mail.HumanCheck, half of either share goes out before a person is
	// asked for; the kit's part of it for one network address holds.
	l.SignUpUnchecked.Limit, l.ResetUnchecked.Limit = shares.SignUps/2, shares.Resets/2
	// One network address uses up neither the day's sign-ups nor its resets.
	l.SignUpDay.Limit, l.ForgotDay.Limit = 10, 3
	l.ChangeDay.Limit = 3
	// The kit answers "" both for no one to tell and past this limit. Only the
	// first may keep a change out of the audit and the bell, so noticeShare
	// counts these notices instead.
	l.MethodNoticeDay.Limit = noLimit
	return l
}

// Mail is how the server sends email. With a Salt it turns email sign-in on;
// without one only the notices about sign-in methods are sent.
type Mail struct {
	Sender mail.Sender
	// Origin is the console origin the mailed links open.
	Origin string
	// Salt keys the limiter's HMAC of addresses, at least 16 bytes, or none.
	Salt []byte
	// Caps are the limits now, asked for each time one counts; nil is the
	// defaults.
	Caps func() Caps
	// HumanCheck asks for a person on a busy day; nil never asks.
	HumanCheck *HumanCheck
}

// Caps are the server's limits on email.
type Caps struct {
	// Hour is the most account mails an hour; 0 is DefaultMailCap.
	Hour int
	// Day is the most emails of every kind a day; 0 is DefaultDailyMails.
	Day int
}

// HumanCheck is a Cloudflare Turnstile widget (api-v1 v1.107): the key its page
// shows it with, and what asks Cloudflare about its tokens.
type HumanCheck struct {
	SiteKey string
	Checker humancheck.Checker
}

// Options are New's inputs. A nil Mail leaves email sign-in off; signing in
// with a provider still works.
type Options struct {
	Store store.Store
	Audit audit.Writer
	Log   *slog.Logger
	Now   func() time.Time
	Mail  *Mail
}

// Service runs the account flows.
type Service struct {
	st      store.Store
	aud     audit.Writer
	log     *slog.Logger
	now     func() time.Time
	users   kit.Store
	limiter *kit.Limiter
	check   humancheck.Checker

	mail    *Mail
	mailCap *ratelimit.Limiter // on the kit's counters
	pending sync.WaitGroup
	made    atomic.Pointer[capped]

	notices sync.Mutex // guards taking a notice's place in the shares

	mu     sync.Mutex
	logged map[string]time.Time // by Rule.Kind: the window last logged as full
}

// capped is what the caps decide. The counters are outside it, so what was
// counted before a cap changed still counts.
type capped struct {
	caps    Caps
	kit     *kit.Service
	limits  kit.Limits
	capRule ratelimit.Rule
	alarms  ratelimit.Rule // the server's notices past a full share
}

func (s *Service) withCaps(caps Caps) (*capped, error) {
	shares := SharesOf(caps.Day)
	c := &capped{
		caps: caps, limits: limits(shares, s.mail != nil),
		capRule: ratelimit.Rule{Kind: "account-mail", Window: time.Hour, Limit: cmp.Or(caps.Hour, DefaultMailCap)},
		alarms:  ratelimit.Rule{Kind: "account-notice-alarm-day", Window: 24 * time.Hour, Limit: shares.ChangeAlarms},
	}
	var err error
	c.kit, err = kit.New(kit.Config{Store: s.users, Limiter: s.limiter, LinkPrefix: linkPrefix, Now: s.now, Limits: c.limits,
		TellOwner: true, HumanCheck: s.check, OnFull: func(r kit.Rule, _ time.Duration) { s.shareFull(r) }})
	return c, err
}

// live is the kit's service and the rules with the caps as they are now.
func (s *Service) live() *capped {
	now := s.made.Load()
	if s.mail == nil || s.mail.Caps == nil {
		return now
	}
	caps := s.mail.Caps()
	if caps == now.caps {
		return now
	}
	next, err := s.withCaps(caps)
	if err != nil {
		s.log.Error("a changed limit on email is not in use yet")
		return now
	}
	s.made.Store(next)
	return next
}

// New returns a Service.
func New(o Options) (*Service, error) {
	if o.Store == nil {
		return nil, errors.New("account: Store is required")
	}
	s := &Service{st: o.Store, aud: o.Audit, log: o.Log, now: o.Now, mail: o.Mail, logged: map[string]time.Time{}}
	if s.now == nil {
		s.now = func() time.Time { return time.Now().UTC() }
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	s.users = o.Store.Accounts(store.AccountHooks{Now: s.now, Verified: s.verified})
	salt := make([]byte, 32)
	_, _ = rand.Read(salt)
	var caps Caps
	if s.mail != nil {
		if s.mail.Sender == nil || s.mail.Origin == "" {
			return nil, errors.New("account: mail needs a sender and the console origin")
		}
		if len(s.mail.Salt) > 0 {
			salt = s.mail.Salt
		}
		if s.mail.Caps != nil {
			caps = s.mail.Caps()
		}
	}
	// One API process, so the counters live in memory like the other
	// sign-in limits (package auth).
	counters := ratelimit.NewMemStore(0)
	var err error
	if s.mailCap, err = ratelimit.New(counters, s.now); err != nil {
		return nil, err
	}
	if s.limiter, err = kit.NewLimiter(counters, salt, s.now); err != nil {
		return nil, err
	}
	if s.HumanSiteKey() != "" {
		s.check = s.mail.HumanCheck.Checker
	}
	made, err := s.withCaps(caps)
	if err != nil {
		return nil, err
	}
	s.made.Store(made)
	return s, nil
}

// EmailOn reports whether email sign-in is configured.
func (s *Service) EmailOn() bool { return s.mail != nil && len(s.mail.Salt) > 0 }

// HumanSiteKey is the public key of the widget that a busy day asks for, or ""
// when it never asks.
func (s *Service) HumanSiteKey() string {
	if s.mail == nil || s.mail.HumanCheck == nil {
		return ""
	}
	return s.mail.HumanCheck.SiteKey
}

// verified audits an account that a link, a reset or a provider just proved.
func (s *Service) verified(ctx context.Context, userID uuid.UUID) {
	s.record(ctx, userID, audit.ActionAccountVerified, nil)
}

func (s *Service) record(ctx context.Context, userID uuid.UUID, action string, detail map[string]any) {
	// The change is committed, so its row is written even if the caller left.
	s.aud.Record(context.WithoutCancel(ctx), store.AuditRow{
		ActorUserID: &userID, Via: audit.ViaConsole, Action: action,
		Decision: audit.DecisionAllowed, Detail: detail,
	})
}

// user is the user a flow returned. A disabled one is refused.
func (s *Service) user(ctx context.Context, id string, refusal error) (store.User, error) {
	uid, err := uuid.Parse(id)
	if err != nil {
		return store.User{}, err
	}
	u, err := s.st.GetUser(ctx, uid)
	if err != nil {
		return store.User{}, err
	}
	if u.DisabledAt != nil {
		return store.User{}, refusal
	}
	return u, nil
}

// Register creates an unproven account and mails its link, or tells the owner
// of a taken address how they sign in. Both happen after the answer, which is
// the same. The person chooses the password on the page the link opens (D8).
// language is the page's, for the mail; so it is in Resend and Forgot.
func (s *Service) Register(ctx context.Context, email, name, ip, language string) error {
	return s.laterErr(ctx, language)(s.live().kit.RegisterLater(ctx, email, name, ip))
}

// Resend mails a new verify link to an unproven account, or tells the owner of
// a proven one how they sign in.
func (s *Service) Resend(ctx context.Context, email, ip, language string) error {
	return s.laterErr(ctx, language)(s.live().kit.ResendVerification(ctx, email, ip))
}

// Forgot mails a reset link.
func (s *Service) Forgot(ctx context.Context, email, ip, language string) error {
	return s.laterErr(ctx, language)(s.live().kit.Forgot(ctx, email, ip))
}

// InspectVerify is the address of a verify link, without using it up. The
// kit has no call for it, so this takes the kit's own confirm limit.
func (s *Service) InspectVerify(ctx context.Context, tok, ip string) (string, error) {
	if err := s.limiter.IP(ctx, kit.DefaultLimits().Verify, ip); err != nil {
		return "", err
	}
	if !token.WellFormed(tok, linkPrefix) {
		return "", kit.ErrInvalidToken
	}
	link, err := s.users.PeekLink(ctx, token.Hash(tok), kit.PurposeVerify, s.now())
	if err != nil {
		return "", err
	}
	if link == nil {
		return "", kit.ErrInvalidToken
	}
	return link.Email, nil
}

// Verify confirms a sign-up, sets the password the person chose and returns
// the user to sign in.
func (s *Service) Verify(ctx context.Context, tok, plain, ip string) (store.User, error) {
	out, err := s.live().kit.ConfirmRegistration(ctx, tok, plain, ip)
	if err != nil {
		return store.User{}, err
	}
	return s.user(ctx, out.UserID, kit.ErrInvalidToken)
}

// SignIn checks an address and password. A disabled user is answered like a
// wrong password.
func (s *Service) SignIn(ctx context.Context, email, plain, ip string) (store.User, error) {
	id, err := s.live().kit.SignIn(ctx, email, plain, ip)
	if err != nil {
		return store.User{}, err
	}
	return s.user(ctx, id, kit.ErrInvalidCredentials)
}

// InspectReset is the address of a reset link, without using it up.
func (s *Service) InspectReset(ctx context.Context, tok, ip string) (string, error) {
	return s.live().kit.InspectReset(ctx, tok, ip)
}

// Reset sets a new password and signs the user out everywhere (D5). Through
// the account's second email it tells the owner at their own address.
func (s *Service) Reset(ctx context.Context, tok, plain, ip string) (uuid.UUID, error) {
	// The kit's Reset does not say which address the link went to.
	through, err := s.live().kit.InspectReset(ctx, tok, ip)
	if err != nil {
		return uuid.Nil, err
	}
	raw, err := s.live().kit.Reset(ctx, tok, plain, ip)
	if err != nil {
		return uuid.Nil, err
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, err
	}
	s.record(ctx, id, audit.ActionAccountPasswordReset, nil)
	s.tellReset(ctx, id, through)
	return id, nil
}

// Sweep deletes sign-ups never confirmed and old links after 7 days.
func (s *Service) Sweep(ctx context.Context) error {
	_, err := s.st.SweepAccounts(ctx, s.now().Add(-keepUnproven))
	return err
}

// Wait waits for the mails still being sent. Tests only.
func (s *Service) Wait() { s.pending.Wait() }

func (s *Service) laterErr(ctx context.Context, language string) func(kit.Later, error) error {
	return func(l kit.Later, err error) error {
		if err == nil {
			s.later(ctx, language, l)
		}
		return err
	}
}

// later looks the account up and sends its mail apart from the request, so
// the answer and its timing do not depend on either. Its log lines name no
// address.
func (s *Service) later(ctx context.Context, language string, l kit.Later) {
	s.send(ctx, true, func(ctx context.Context) (*letter, error) {
		m, err := l(ctx)
		if m == nil || err != nil {
			return nil, err
		}
		return newLetter(s.mail.Origin, language, *m)
	})
}

// letter is a mail to send.
type letter struct {
	mail.Message
	// noAccount says that To may have no account: it is an address a person
	// asked to add to theirs.
	noAccount bool
}

func newLetter(origin, language string, m kit.Mail) (*letter, error) {
	msg, err := message(origin, language, m)
	if err != nil {
		return nil, err
	}
	return &letter{Message: msg, noAccount: m.Kind == kit.MailAddEmail}, nil
}

// send makes a mail and sends it, apart from the request, if its account may
// be mailed and, when capped, the server is under its hour. The day's share of
// its kind was taken before.
func (s *Service) send(ctx context.Context, capped bool, build func(context.Context) (*letter, error)) {
	s.pending.Add(1)
	go func() {
		defer s.pending.Done()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mailTimeout)
		defer cancel()
		m, err := build(ctx)
		if err != nil {
			s.log.Error("account mail not sent", "step", "link")
			return
		}
		if m == nil {
			return
		}
		ok := m.noAccount
		if !ok {
			if ok, err = s.mailable(ctx, m.To); err != nil {
				s.log.Error("account mail not sent", "step", "lookup")
				return
			}
		}
		if !ok || capped && !s.underCap(ctx) {
			return
		}
		if err := s.mail.Sender.Send(ctx, m.Message); err != nil {
			status := 0
			var refused *mail.StatusError
			if errors.As(err, &refused) {
				status = refused.Status
			}
			s.log.Error("account mail not sent", "step", "send", "status", status)
		}
	}()
}

// mailable reports whether the account at email may get a mail: it is not
// disabled, and when email is its own address, its Google identity, if any,
// still has it. After Google reports another one the old mailbox may be
// someone else's. A second email says nothing about Google.
func (s *Service) mailable(ctx context.Context, email string) (bool, error) {
	if s.mail == nil {
		return false, nil
	}
	acc, err := s.holder(ctx, email)
	if err != nil || acc == nil {
		return false, err
	}
	u, err := s.user(ctx, acc.ID, store.ErrUnauthorized)
	if errors.Is(err, store.ErrUnauthorized) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if acc.Email != email {
		return true, nil
	}
	idents, err := s.st.ListIdentities(ctx, u.ID)
	if err != nil {
		return false, err
	}
	return AddressCurrent(idents, email), nil
}

// AddressCurrent reports whether mail for an account may go to email: its
// Google identity, if any, still has that address. One the person added on
// the Sign-in methods page holds no address and says nothing about it.
func AddressCurrent(idents []store.Identity, email string) bool {
	for _, i := range idents {
		if i.Provider == "google" && i.Email != "" && !strings.EqualFold(i.Email, email) {
			return false
		}
	}
	return true
}

// underCap takes one mail of the server's hour. Over it nothing is sent and
// one log line an hour says so.
func (s *Service) underCap(ctx context.Context) bool {
	rule := s.live().capRule
	ok, _, err := s.mailCap.Allow(ctx, rule, "all")
	if err == nil && ok {
		return true
	}
	if s.firstFull(rule) {
		s.log.Warn("account mails stopped for this hour (BOT_API_MAIL_HOURLY_CAP)", "cap", rule.Limit)
	}
	return false
}

// noticeAlarmPersonRule is the alarms a day to one person that may go out
// past the other limits.
var noticeAlarmPersonRule = ratelimit.Rule{Kind: "account-notice-alarm-to", Window: 24 * time.Hour, Limit: 2}

// noticeShare takes one notice about a change that is not refused from the
// person's day and the server's: the same counts the kit takes an added method
// from. Without room, a person's first alarms of the day still go out, up to
// the alarms' own total: whoever uses the share up first must not silence the
// notice of a removed method. Counters that fail hold no notice back.
func (s *Service) noticeShare(ctx context.Context, userID uuid.UUID, alarm bool) bool {
	s.notices.Lock()
	defer s.notices.Unlock()
	person, now := "user:"+userID.String(), s.live()
	firstAlarm := false
	if alarm {
		ok, _, err := s.mailCap.Allow(ctx, noticeAlarmPersonRule, person)
		firstAlarm = err != nil || ok
	}
	room := true
	if full, _, err := s.mailCap.Blocked(ctx, now.limits.ChangeDay, person); err == nil && full {
		room = false
	} else if full, _, err := s.mailCap.Blocked(ctx, now.limits.ChangeMails, "all"); err == nil && full {
		s.shareFull(now.limits.ChangeMails)
		room = false
	}
	if !room {
		if !firstAlarm {
			return false
		}
		if ok, _, err := s.mailCap.Allow(ctx, now.alarms, "all"); err == nil && !ok {
			s.shareFull(now.alarms)
			return false
		}
	}
	// An alarm past a full one still counts in the other.
	_, _, _ = s.mailCap.Allow(ctx, now.limits.ChangeDay, person)
	_, _, _ = s.mailCap.Allow(ctx, now.limits.ChangeMails, "all")
	return true
}

// shareFull logs once a day that a kind of email used up its share.
func (s *Service) shareFull(r kit.Rule) {
	if s.firstFull(r) {
		s.log.Warn("account mails of one kind stopped for today (BOT_API_MAIL_DAILY_CAP)", "kind", r.Kind, "share", r.Limit)
	}
}

// firstFull reports whether r was not reported full in this window yet.
func (s *Service) firstFull(r ratelimit.Rule) bool {
	window := s.now().Truncate(r.Window)
	s.mu.Lock()
	defer s.mu.Unlock()
	first := !window.Equal(s.logged[r.Kind])
	s.logged[r.Kind] = window
	return first
}
