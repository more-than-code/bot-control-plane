// Package account is Deploybot's wiring of the kit's server/account: email
// sign-up and sign-in, password reset, and the link between a Google sign-in
// and an account (api-v1 v1.84, docs/spec-email-sign-in.md). The rules are
// the kit's. This package adds who may be mailed, the server-wide mail cap,
// the mail text and the audit rows. It opens no session: package auth does.
package account

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kit "github.com/more-than-code/product-kit/server/account"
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
	// keepUnproven is how long a sign-up that was never confirmed, and a
	// used or expired link, is kept.
	keepUnproven = 7 * 24 * time.Hour
	// mailTimeout bounds the lookup and the send after the answer.
	mailTimeout = 30 * time.Second
)

// Mail turns email sign-in on.
type Mail struct {
	Sender mail.Sender
	// Origin is the console origin the mailed links open.
	Origin string
	// Salt keys the limiter's HMAC of addresses, at least 16 bytes.
	Salt []byte
	// HourlyCap is the most account mails an hour; 0 is DefaultMailCap.
	HourlyCap int
}

// Options are New's inputs. A nil Mail leaves email sign-in off; the Google
// link still works.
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
	kit     *kit.Service
	limiter *kit.Limiter

	mail    *Mail
	mailCap *ratelimit.Limiter
	capRule ratelimit.Rule
	pending sync.WaitGroup

	mu        sync.Mutex
	capLogged time.Time
}

// New returns a Service.
func New(o Options) (*Service, error) {
	if o.Store == nil {
		return nil, errors.New("account: Store is required")
	}
	s := &Service{st: o.Store, aud: o.Audit, log: o.Log, now: o.Now, mail: o.Mail}
	if s.now == nil {
		s.now = func() time.Time { return time.Now().UTC() }
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	s.users = o.Store.Accounts(store.AccountHooks{Now: s.now, Verified: s.verified})
	salt := make([]byte, 32)
	_, _ = rand.Read(salt)
	if s.mail != nil {
		if s.mail.Sender == nil || s.mail.Origin == "" {
			return nil, errors.New("account: mail needs a sender and the console origin")
		}
		salt = s.mail.Salt
		limit := s.mail.HourlyCap
		if limit == 0 {
			limit = DefaultMailCap
		}
		s.capRule = ratelimit.Rule{Kind: "account-mail", Window: time.Hour, Limit: limit}
	}
	// One API process, so the counters live in memory like the other
	// sign-in limits (package auth).
	var err error
	if s.mailCap, err = ratelimit.New(ratelimit.NewMemStore(0), s.now); err != nil {
		return nil, err
	}
	if s.limiter, err = kit.NewLimiter(ratelimit.NewMemStore(0), salt, s.now); err != nil {
		return nil, err
	}
	s.kit, err = kit.New(kit.Config{Store: s.users, Limiter: s.limiter, LinkPrefix: linkPrefix, Now: s.now})
	return s, err
}

// EmailOn reports whether email sign-in is configured.
func (s *Service) EmailOn() bool { return s.mail != nil }

// verified audits an account that a link, a reset or Google just proved.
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

// Google finds, links or creates the account of a Google sign-in whose
// address Google vouches for. An address whose account belongs to another
// Google identity is store.ErrConflict, a disabled user store.ErrUnauthorized.
func (s *Service) Google(ctx context.Context, in store.GoogleSignIn) (store.User, error) {
	out, err := s.kit.SignInWithIdentity(ctx, kit.Identity{
		Provider: "google", Subject: in.Subject, Email: in.Email, EmailVerified: true,
		Name: in.Name, Picture: in.AvatarURL,
	}, true)
	if errors.Is(err, kit.ErrIdentityConflict) {
		return store.User{}, store.ErrConflict
	}
	if err != nil {
		return store.User{}, err
	}
	id, err := uuid.Parse(out.UserID)
	if err != nil {
		return store.User{}, err
	}
	if out.Linked {
		// An unproven account lost its password in the link, so what is
		// there now is the person's own.
		linked, err := s.users.UserByID(ctx, out.UserID)
		if err != nil {
			return store.User{}, err
		}
		s.record(ctx, id, audit.ActionAccountIdentityLinked, map[string]any{
			"provider": "google", "email": strings.ToLower(in.Email),
			"had_password": linked != nil && linked.PasswordHash != "",
		})
	}
	u, err := s.st.RecordGoogleSignIn(ctx, id, in)
	if err != nil {
		return store.User{}, err
	}
	if u.DisabledAt != nil {
		return store.User{}, store.ErrUnauthorized
	}
	return u, nil
}

// Register creates an unproven account and mails its link. A taken address
// is no error, so the answer is the same. The kit asks for a password; the
// person chooses theirs on the page the link opens (D8), so it gets a random
// one that never signs in.
func (s *Service) Register(ctx context.Context, email, name, ip string) error {
	reg, err := s.kit.Register(ctx, email, token.New(linkPrefix), name, ip)
	if errors.Is(err, kit.ErrEmailTaken) {
		return nil
	}
	if err != nil {
		return err
	}
	s.later(ctx, func(context.Context) (*kit.Mail, error) { return reg.Mail, nil })
	return nil
}

// Resend mails a new verify link to an unproven account.
func (s *Service) Resend(ctx context.Context, email, ip string) error {
	return s.laterErr(ctx)(s.kit.ResendVerification(ctx, email, ip))
}

// Forgot mails a reset link.
func (s *Service) Forgot(ctx context.Context, email, ip string) error {
	return s.laterErr(ctx)(s.kit.Forgot(ctx, email, ip))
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
	out, err := s.kit.ConfirmRegistration(ctx, tok, plain, ip)
	if err != nil {
		return store.User{}, err
	}
	return s.user(ctx, out.UserID, kit.ErrInvalidToken)
}

// SignIn checks an address and password. A disabled user is answered like a
// wrong password.
func (s *Service) SignIn(ctx context.Context, email, plain, ip string) (store.User, error) {
	id, err := s.kit.SignIn(ctx, email, plain, ip)
	if err != nil {
		return store.User{}, err
	}
	return s.user(ctx, id, kit.ErrInvalidCredentials)
}

// InspectReset is the address of a reset link, without using it up.
func (s *Service) InspectReset(ctx context.Context, tok, ip string) (string, error) {
	return s.kit.InspectReset(ctx, tok, ip)
}

// Reset sets a new password and signs the user out everywhere (D5).
func (s *Service) Reset(ctx context.Context, tok, plain, ip string) (uuid.UUID, error) {
	raw, err := s.kit.Reset(ctx, tok, plain, ip)
	if err != nil {
		return uuid.Nil, err
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, err
	}
	s.record(ctx, id, audit.ActionAccountPasswordReset, nil)
	return id, nil
}

// Sweep deletes sign-ups never confirmed and old links after 7 days.
func (s *Service) Sweep(ctx context.Context) error {
	_, err := s.st.SweepAccounts(ctx, s.now().Add(-keepUnproven))
	return err
}

// Wait waits for the mails still being sent. Tests only.
func (s *Service) Wait() { s.pending.Wait() }

func (s *Service) laterErr(ctx context.Context) func(kit.Later, error) error {
	return func(l kit.Later, err error) error {
		if err == nil {
			s.later(ctx, l)
		}
		return err
	}
}

// later looks the account up and sends its mail apart from the request, so
// the answer and its timing do not depend on either. Its log lines name no
// address.
func (s *Service) later(ctx context.Context, l kit.Later) {
	s.pending.Add(1)
	go func() {
		defer s.pending.Done()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mailTimeout)
		defer cancel()
		m, err := l(ctx)
		if err != nil {
			s.log.Error("account mail not sent", "step", "link")
			return
		}
		if m == nil {
			return
		}
		ok, err := s.mailable(ctx, m.To)
		if err != nil {
			s.log.Error("account mail not sent", "step", "lookup")
			return
		}
		if !ok || !s.underCap(ctx) {
			return
		}
		if err := s.mail.Sender.Send(ctx, message(s.mail.Origin, *m)); err != nil {
			status := 0
			var refused *mail.StatusError
			if errors.As(err, &refused) {
				status = refused.Status
			}
			s.log.Error("account mail not sent", "step", "send", "status", status)
		}
	}()
}

// mailable reports whether the account at email may get a link: it is not
// disabled, and its Google identity, if any, still has that address. After
// Google reports another one the old mailbox may be someone else's.
func (s *Service) mailable(ctx context.Context, email string) (bool, error) {
	if s.mail == nil {
		return false, nil
	}
	acc, err := s.users.UserByEmail(ctx, email)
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
	idents, err := s.st.ListIdentities(ctx, u.ID)
	if err != nil {
		return false, err
	}
	return AddressCurrent(idents, email), nil
}

// AddressCurrent reports whether mail for an account may go to email: its
// Google identity, if any, still has that address.
func AddressCurrent(idents []store.Identity, email string) bool {
	for _, i := range idents {
		if i.Provider == "google" && !strings.EqualFold(i.Email, email) {
			return false
		}
	}
	return true
}

// underCap takes one mail of the server's hour. Over it nothing is sent and
// one log line an hour says so.
func (s *Service) underCap(ctx context.Context) bool {
	ok, _, err := s.mailCap.Allow(ctx, s.capRule, "all")
	if err == nil && ok {
		return true
	}
	hour := s.now().Truncate(time.Hour)
	s.mu.Lock()
	first := !hour.Equal(s.capLogged)
	s.capLogged = hour
	s.mu.Unlock()
	if first {
		s.log.Warn("account mails stopped for this hour (BOT_API_MAIL_HOURLY_CAP)", "cap", s.capRule.Limit)
	}
	return false
}
