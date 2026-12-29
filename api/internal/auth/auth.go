// Package auth implements sign-in with a provider (the kit's handshake),
// console sessions, the device flow, and the MCP OAuth authorization server.
// Plaintext session tokens, device codes, authorization codes, and OAuth state stay out of the store.
package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kit "github.com/more-than-code/product-kit/server/account"
	"github.com/more-than-code/product-kit/server/ratelimit"
	"github.com/more-than-code/product-kit/server/signin/github"
	"github.com/more-than-code/product-kit/server/signin/google"
)

const (
	sweepEvery        = time.Minute
	consoleSessionTTL = 7 * 24 * time.Hour
	mcpSessionTTL     = 30 * 24 * time.Hour
	sessionConsole    = "console"
	sessionMCP        = "mcp"
	pollCap           = 10000

	// These cookies hold a sign-in under way, signed by the kit. The prefix
	// keeps another host of the domain from setting them.
	googleCookie = "__Host-bot_google"
	githubCookie = "__Host-bot_github"
	// GoogleCallbackPath is the console page Google returns to.
	GoogleCallbackPath = "/auth/google/callback"
	// GitHubCallbackPath is the console page GitHub returns to after a
	// sign-in. /auth/github/callback is Connect GitHub's.
	GitHubCallbackPath = "/auth/github/signin/callback"
)

// The per-address and per-user limits, counted in fixed clock windows by the
// kit's ratelimit (a one-minute window starts on the minute). Each rule has
// its own bounded store (limitRules, newLimiters). A full store gives up a
// bucket under its limit to take a new caller, so a flood of fresh keys
// refuses no one, and a key held at its limit stays held.
var (
	deviceIPRule       = ratelimit.Rule{Kind: "device-code-ip", Window: time.Minute, Limit: 10}
	tokenIPRule        = ratelimit.Rule{Kind: "device-token-ip", Window: time.Minute, Limit: 30}
	providerIPRule     = ratelimit.Rule{Kind: "provider-ip", Window: time.Minute, Limit: 20}
	oauthRegisterRule  = ratelimit.Rule{Kind: "oauth-register-ip", Window: time.Hour, Limit: 10}
	oauthAuthorizeRule = ratelimit.Rule{Kind: "oauth-authorize-ip", Window: time.Minute, Limit: 60}
	oauthTokenRule     = ratelimit.Rule{Kind: "oauth-token-ip", Window: time.Minute, Limit: 60}
	inviteUserRule     = ratelimit.Rule{Kind: "invite-user", Window: time.Minute, Limit: 30}
	inviteIPRule       = ratelimit.Rule{Kind: "invite-ip", Window: time.Minute, Limit: 60}

	limitRules = []ratelimit.Rule{deviceIPRule, tokenIPRule, providerIPRule, oauthRegisterRule,
		oauthAuthorizeRule, oauthTokenRule, inviteUserRule, inviteIPRule}
)

var (
	ErrPending      = errors.New("authorization_pending")
	ErrSlowDown     = errors.New("slow_down")
	ErrIPLimited    = errors.New("slow_down") // distinct from ErrSlowDown so HTTP can use 429
	ErrExpiredToken = errors.New("expired_token")
	ErrAccessDenied = errors.New("access_denied")
	ErrRedirect     = errors.New("redirect_uri not allowed")
	ErrUnavailable  = errors.New("unavailable")
	ErrRateLimited  = errors.New("rate_limited")
)

// Service is the provider and device-flow authenticator.
type Service struct {
	st        store.Store
	cfg       config.Config
	clock     func() time.Time
	mu        sync.Mutex
	google    *google.Handshake // nil while Google sign-in is off
	github    *github.Handshake // nil while GitHub sign-in is off
	stateKey  []byte            // signs the handshake cookies
	polls     map[string]pollRec
	limits    map[string]*ratelimit.Limiter // by rule Kind
	mcpSecret []byte
	lastSweep time.Time
	accounts  *account.Service
}

// Handshake is a finished sign-in at a provider.
type Handshake struct {
	Identity kit.Identity
	// Next and Data are what StartProvider was given.
	Next, Data string
}

// SessionIssue is a new console session. Token is the plaintext bearer, returned once.
type SessionIssue struct {
	Token     string
	ExpiresAt time.Time
	User      store.User
	Session   store.Session
}

// New returns a service. A nil clock uses time.Now().UTC.
func New(st store.Store, cfg config.Config, now func() time.Time) *Service {
	s := &Service{
		st:    st,
		cfg:   cfg,
		clock: now,
		polls: map[string]pollRec{},
		// A new key at each start: a restart ends the sign-ins under way.
		stateKey: make([]byte, 32),
	}
	_, _ = rand.Read(s.stateKey)
	s.google = s.newGoogle(nil)
	s.github = s.newGitHub("")
	s.limits = newLimiters(s.now, 0)
	if st != nil {
		accounts, err := account.New(account.Options{Store: st, Audit: audit.Writer{Store: st, Now: s.now}, Now: s.now})
		if err != nil {
			panic(err) // only for a nil store
		}
		s.accounts = accounts
	}
	return s
}

// SetAccounts replaces the account service New made, which has no mail, with
// one that has. Call it before serving.
func (s *Service) SetAccounts(a *account.Service) { s.accounts = a }

// Accounts is the account service: email sign-in and the ways to sign in.
func (s *Service) Accounts() *account.Service { return s.accounts }

// newGoogle is the kit's Google handshake, or nil when Google sign-in is not
// configured. client nil is the kit's own.
func (s *Service) newGoogle(client *http.Client) *google.Handshake {
	if s.cfg.GoogleClientID == "" {
		return nil
	}
	if s.cfg.ConsoleOrigin == "" {
		slog.Error("Google sign-in is off: it needs BOT_API_CONSOLE_ORIGIN")
		return nil
	}
	callback := strings.TrimRight(s.cfg.ConsoleOrigin, "/") + GoogleCallbackPath
	if !s.cfg.RedirectAllowed(callback) {
		slog.Error("Google sign-in is off: the console callback is not in BOT_API_OAUTH_REDIRECT_URIS")
		return nil
	}
	h, err := google.New(google.Config{
		ClientID: s.cfg.GoogleClientID, ClientSecret: s.cfg.GoogleClientSecret,
		RedirectURL: callback, Key: s.stateKey, Cookie: googleCookie,
		Issuer: s.cfg.GoogleIssuer, HTTPClient: client, Now: s.now,
	})
	if err != nil {
		slog.Error("Google sign-in is off", "error", err)
		return nil
	}
	return h
}

// newGitHub is the kit's GitHub handshake, or nil when GitHub sign-in is not
// configured. at is the address of a test's GitHub, "" for github.com.
func (s *Service) newGitHub(at string) *github.Handshake {
	if s.cfg.GitHubSignInID == "" || s.cfg.GitHubSignInSecret == "" || s.cfg.ConsoleOrigin == "" {
		return nil
	}
	h, err := github.New(github.Config{
		ClientID: s.cfg.GitHubSignInID, ClientSecret: s.cfg.GitHubSignInSecret,
		RedirectURL: strings.TrimRight(s.cfg.ConsoleOrigin, "/") + GitHubCallbackPath,
		Key:         s.stateKey, Cookie: githubCookie, Email: true, WebURL: at, APIURL: at, Now: s.now,
	})
	if err != nil {
		slog.Error("GitHub sign-in is off", "error", err)
		return nil
	}
	return h
}

// ProviderOn reports whether people can sign in with provider.
func (s *Service) ProviderOn(provider string) bool {
	switch provider {
	case google.Provider:
		return s.google != nil
	case github.Provider:
		return s.github != nil
	}
	return false
}

// SetHTTPClient sets the client that talks to Google. Tests only, before
// serving.
func (s *Service) SetHTTPClient(c *http.Client) { s.google = s.newGoogle(c) }

// SetGitHubURL points GitHub sign-in at a test's GitHub. Tests only, before
// serving.
func (s *Service) SetGitHubURL(url string) { s.github = s.newGitHub(url) }

func (s *Service) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now().UTC()
}

// StartProvider begins a handshake with provider: it sets the state cookie on
// w and returns the address at the provider to send the browser to. next is
// where the browser goes afterwards and data a note the callback gets back. A
// provider that is off or cannot be reached is ErrUnavailable.
func (s *Service) StartProvider(ctx context.Context, w http.ResponseWriter, provider, next, data string) (string, error) {
	if !s.ProviderOn(provider) {
		return "", ErrUnavailable
	}
	if provider == github.Provider {
		return s.github.Start(w, github.StartOptions{Next: next, Data: data})
	}
	to, err := s.google.Start(ctx, w, google.StartOptions{Next: next, Data: data})
	if errors.Is(err, google.ErrUnavailable) {
		return "", ErrUnavailable
	}
	return to, err
}

// FinishProvider finishes a handshake on the provider's redirect back and
// clears its state cookie. A missing, expired or foreign state, and a person
// who declined, are store.ErrState.
func (s *Service) FinishProvider(ctx context.Context, w http.ResponseWriter, r *http.Request, provider string) (Handshake, error) {
	if !s.ProviderOn(provider) {
		return Handshake{}, ErrUnavailable
	}
	if provider == github.Provider {
		out, err := s.github.Callback(ctx, w, r)
		switch {
		case errors.Is(err, github.ErrState), errors.Is(err, github.ErrDenied):
			return Handshake{}, fmt.Errorf("%w: %w", store.ErrState, err)
		case err != nil:
			return Handshake{}, err
		}
		return Handshake{Identity: out.Identity(), Next: out.Next, Data: out.Data}, nil
	}
	out, err := s.google.Callback(ctx, w, r)
	switch {
	case errors.Is(err, google.ErrState), errors.Is(err, google.ErrDenied):
		return Handshake{}, fmt.Errorf("%w: %w", store.ErrState, err)
	case err != nil:
		return Handshake{}, err
	}
	return Handshake{Identity: out.Identity, Next: out.Next, Data: out.Data}, nil
}

// Sweep drops idle device-poll records. The rate
// limiter drops its own old windows.
// It runs at most once a minute.
func (s *Service) Sweep(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
}

func (s *Service) sweepLocked(now time.Time) {
	if !s.lastSweep.IsZero() && now.Sub(s.lastSweep) < sweepEvery {
		return
	}
	s.lastSweep = now
	for key, rec := range s.polls {
		expired := !rec.expires.IsZero() && !now.Before(rec.expires)
		idle := rec.seen && !rec.last.IsZero() && now.Sub(rec.last) > 24*time.Hour
		if expired || idle {
			delete(s.polls, key)
		}
	}
}

// AllowDeviceIP counts one code request for ip. More than 10 in a minute returns ErrIPLimited.
func (s *Service) AllowDeviceIP(ip string) error {
	return s.allow(deviceIPRule, ip, ErrIPLimited)
}

// AllowDeviceTokenIP counts one token poll for ip. More than 30 in a minute returns ErrIPLimited.
func (s *Service) AllowDeviceTokenIP(ip string) error {
	return s.allow(tokenIPRule, ip, ErrIPLimited)
}

// AllowProviderIP counts one sign-in start at a provider for ip. More than 20 in a minute returns ErrUnavailable.
func (s *Service) AllowProviderIP(ip string) error {
	return s.allow(providerIPRule, ip, ErrUnavailable)
}

// AllowOAuthRegister counts one dynamic registration for ip. More than 10 in an hour returns ErrRateLimited.
func (s *Service) AllowOAuthRegister(ip string) error {
	return s.allow(oauthRegisterRule, ip, ErrRateLimited)
}

// AllowOAuthAuthorize counts one authorization request for ip. More than 60 in a minute returns ErrRateLimited.
func (s *Service) AllowOAuthAuthorize(ip string) error {
	return s.allow(oauthAuthorizeRule, ip, ErrRateLimited)
}

// AllowOAuthToken counts one token request for ip. More than 60 in a minute returns ErrRateLimited.
func (s *Service) AllowOAuthToken(ip string) error {
	return s.allow(oauthTokenRule, ip, ErrRateLimited)
}

// AllowInvite counts one invite lookup or accept. More than 30 in a minute
// for the user, or 60 in a minute for the IP, returns ErrRateLimited. The
// user is counted first; a call the user's limit refuses does not count for
// the IP.
func (s *Service) AllowInvite(userID, ip string) error {
	if userID == "" {
		userID = "unknown"
	}
	if err := s.allow(inviteUserRule, userID, ErrRateLimited); err != nil {
		return err
	}
	return s.allow(inviteIPRule, ip, ErrRateLimited)
}

// TokenRateExempt reports a token request that authenticated as bot-mcp-server.
// A missing Basic header or a wrong secret is not exempt, and the secret compare still runs when Basic is present.
func (s *Service) TokenRateExempt(user, pass string, hasBasic bool) bool {
	if !hasBasic {
		return false
	}
	match := s.secretMatches(pass)
	return user == store.ClientMCP && match
}

// newLimiters makes the in-memory limiters for one API process: one per rule
// in limitRules, each over its own MemStore of maxBuckets (zero is the kit's
// default).
func newLimiters(now func() time.Time, maxBuckets int) map[string]*ratelimit.Limiter {
	out := make(map[string]*ratelimit.Limiter, len(limitRules))
	for _, rule := range limitRules {
		l, err := ratelimit.New(ratelimit.NewMemStore(maxBuckets), now)
		if err != nil {
			panic(err) // only for a nil store
		}
		out[rule.Kind] = l
	}
	return out
}

// allow takes one slot of rule for key ("unknown" when empty) and returns
// over when there is none. A limiter error refuses too.
func (s *Service) allow(rule ratelimit.Rule, key string, over error) error {
	if key == "" {
		key = "unknown"
	}
	l := s.limits[rule.Kind]
	if l == nil {
		return over
	}
	ok, _, err := l.Allow(context.Background(), rule, key)
	if err != nil || !ok {
		return over
	}
	return nil
}

// OpenConsoleSession issues a console session for a user a sign-in just
// proved. A disabled user is store.ErrUnauthorized.
func (s *Service) OpenConsoleSession(ctx context.Context, user store.User) (SessionIssue, error) {
	if user.DisabledAt != nil {
		return SessionIssue{}, store.ErrUnauthorized
	}
	at := s.now()
	plain, hash, err := secret.NewToken()
	if err != nil {
		return SessionIssue{}, err
	}
	exp := at.Add(consoleSessionTTL)
	sess, err := s.st.CreateSession(ctx, user.ID, hash, sessionConsole, exp, at)
	if err != nil {
		return SessionIssue{}, err
	}
	return SessionIssue{
		Token:     plain,
		ExpiresAt: sess.ExpiresAt,
		User:      user,
		Session:   sess,
	}, nil
}

// Authenticate resolves a session token. It does not touch last_seen.
func (s *Service) Authenticate(ctx context.Context, bearer string) (store.Session, store.User, error) {
	token := bearer
	if strings.HasPrefix(token, "Bearer ") {
		token = strings.TrimPrefix(token, "Bearer ")
	}
	if token == "" {
		return store.Session{}, store.User{}, store.ErrUnauthorized
	}
	sess, user, err := s.st.GetSession(ctx, secret.Hash(token), s.now())
	if err == nil && sess.Kind == store.KindProjectView {
		return store.Session{}, store.User{}, store.ErrUnauthorized
	}
	return sess, user, err
}

// AuthenticateProjectView finds the session of a project_view token (oauth-v1
// v1.7), and of no other kind. Only the routes that take one call it: to
// Authenticate the same token is unknown.
func (s *Service) AuthenticateProjectView(ctx context.Context, authorization string) (store.Session, store.User, error) {
	token, ok := strings.CutPrefix(authorization, "Bearer ")
	if !ok || token == "" {
		return store.Session{}, store.User{}, store.ErrUnauthorized
	}
	sess, user, err := s.st.GetSession(ctx, secret.ProjectViewHash(token), s.now())
	if err != nil {
		return store.Session{}, store.User{}, err
	}
	if sess.Kind != store.KindProjectView || sess.ProjectID == nil {
		return store.Session{}, store.User{}, store.ErrUnauthorized
	}
	return sess, user, nil
}

// SignOut deletes the session.
func (s *Service) SignOut(ctx context.Context, sessionID uuid.UUID) error {
	return s.st.DeleteSession(ctx, sessionID)
}
