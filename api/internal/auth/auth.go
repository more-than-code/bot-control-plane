// Package auth implements Google OIDC sign-in, console sessions, the device flow,
// and the MCP OAuth authorization server.
// Plaintext session tokens, device codes, authorization codes, and OAuth state stay out of the store.
package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/ratelimit"
	"golang.org/x/oauth2"
)

const (
	oauthStateTTL     = 10 * time.Minute
	oauthSweepEvery   = time.Minute
	oauthStateCap     = 10000
	consoleSessionTTL = 7 * 24 * time.Hour
	mcpSessionTTL     = 30 * 24 * time.Hour
	sessionConsole    = "console"
	sessionMCP        = "mcp"
	pollCap           = 10000
)

// The per-address and per-user limits, counted in fixed clock windows by the
// kit's ratelimit (a one-minute window starts on the minute). Each rule has
// its own bounded store (limitRules, newLimiters). A full store gives up a
// bucket under its limit to take a new caller, so a flood of fresh keys
// refuses no one, and a key held at its limit stays held.
var (
	deviceIPRule       = ratelimit.Rule{Kind: "device-code-ip", Window: time.Minute, Limit: 10}
	tokenIPRule        = ratelimit.Rule{Kind: "device-token-ip", Window: time.Minute, Limit: 30}
	googleIPRule       = ratelimit.Rule{Kind: "google-ip", Window: time.Minute, Limit: 20}
	oauthRegisterRule  = ratelimit.Rule{Kind: "oauth-register-ip", Window: time.Hour, Limit: 10}
	oauthAuthorizeRule = ratelimit.Rule{Kind: "oauth-authorize-ip", Window: time.Minute, Limit: 60}
	oauthTokenRule     = ratelimit.Rule{Kind: "oauth-token-ip", Window: time.Minute, Limit: 60}
	inviteUserRule     = ratelimit.Rule{Kind: "invite-user", Window: time.Minute, Limit: 30}
	inviteIPRule       = ratelimit.Rule{Kind: "invite-ip", Window: time.Minute, Limit: 60}

	limitRules = []ratelimit.Rule{deviceIPRule, tokenIPRule, googleIPRule, oauthRegisterRule,
		oauthAuthorizeRule, oauthTokenRule, inviteUserRule, inviteIPRule}
)

var (
	ErrUnverified   = errors.New("unverified email")
	ErrPending      = errors.New("authorization_pending")
	ErrSlowDown     = errors.New("slow_down")
	ErrIPLimited    = errors.New("slow_down") // distinct from ErrSlowDown so HTTP can use 429
	ErrExpiredToken = errors.New("expired_token")
	ErrAccessDenied = errors.New("access_denied")
	ErrRedirect     = errors.New("redirect_uri not allowed")
	ErrUnavailable  = errors.New("unavailable")
	ErrRateLimited  = errors.New("rate_limited")
)

// Service is the Google and device-flow authenticator.
type Service struct {
	st        store.Store
	cfg       config.Config
	clock     func() time.Time
	mu        sync.Mutex
	client    *http.Client
	prov      *oidc.Provider
	states    map[string]oauthState
	polls     map[string]pollRec
	limits    map[string]*ratelimit.Limiter // by rule Kind
	mcpSecret []byte
	lastSweep time.Time
	accounts  *account.Service
}

type oauthState struct {
	verifier    string
	redirectURI string
	expires     time.Time
}

// GoogleStart is the authorization redirect and the single-use state.
type GoogleStart struct {
	AuthorizeURL string
	State        string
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
		st:     st,
		cfg:    cfg,
		clock:  now,
		states: map[string]oauthState{},
		polls:  map[string]pollRec{},
	}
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

// Accounts is the account service: email sign-in and the Google link.
func (s *Service) Accounts() *account.Service { return s.accounts }

// GoogleOn reports whether Google sign-in is configured (api-v1 v1.84).
func (s *Service) GoogleOn() bool { return s.cfg.GoogleClientID != "" }

// SetHTTPClient sets the client used for discovery and token exchange.
func (s *Service) SetHTTPClient(c *http.Client) {
	s.mu.Lock()
	s.client = c
	s.mu.Unlock()
}

func (s *Service) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now().UTC()
}

func (s *Service) withClient(ctx context.Context) context.Context {
	s.mu.Lock()
	c := s.client
	s.mu.Unlock()
	if c == nil {
		return ctx
	}
	ctx = oidc.ClientContext(ctx, c)
	return context.WithValue(ctx, oauth2.HTTPClient, c)
}

func (s *Service) provider(ctx context.Context) (*oidc.Provider, error) {
	s.mu.Lock()
	p := s.prov
	s.mu.Unlock()
	if p != nil {
		return p, nil
	}
	p, err := oidc.NewProvider(s.withClient(ctx), s.cfg.GoogleIssuer)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.prov != nil {
		return s.prov, nil
	}
	s.prov = p
	return p, nil
}

func (s *Service) oauthConf(p *oidc.Provider, redirectURI string) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     s.cfg.GoogleClientID,
		ClientSecret: s.cfg.GoogleClientSecret,
		Endpoint:     p.Endpoint(),
		RedirectURL:  redirectURI,
		Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
	}
}

// StartGoogle begins an authorization-code flow when redirectURI is allowlisted.
// The in-memory state map is capped at 10 000 entries. A full map returns ErrUnavailable.
func (s *Service) StartGoogle(ctx context.Context, redirectURI string) (GoogleStart, error) {
	if !s.GoogleOn() {
		return GoogleStart{}, ErrUnavailable
	}
	if !s.cfg.RedirectAllowed(redirectURI) {
		return GoogleStart{}, ErrRedirect
	}
	now := s.now()
	if err := s.reserveState(now); err != nil {
		return GoogleStart{}, err
	}
	p, err := s.provider(ctx)
	if err != nil {
		return GoogleStart{}, err
	}
	plain, _, err := secret.NewToken()
	if err != nil {
		return GoogleStart{}, err
	}
	verifier := oauth2.GenerateVerifier()
	if err := s.putState(plain, verifier, redirectURI); err != nil {
		return GoogleStart{}, err
	}
	// prompt=select_account: Google shows its account chooser on every sign-in
	// instead of silently reusing the account the browser is signed in to.
	u := s.oauthConf(p, redirectURI).AuthCodeURL(plain, oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("prompt", "select_account"))
	return GoogleStart{AuthorizeURL: u, State: plain}, nil
}

// reserveState sweeps expired entries and rejects a start when the map is full.
func (s *Service) reserveState(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
	if len(s.states) >= oauthStateCap {
		return ErrUnavailable
	}
	return nil
}

func (s *Service) putState(plain, verifier, redirectURI string) error {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
	if len(s.states) >= oauthStateCap {
		return ErrUnavailable
	}
	s.states[plain] = oauthState{
		verifier:    verifier,
		redirectURI: redirectURI,
		expires:     now.Add(oauthStateTTL),
	}
	return nil
}

// Sweep drops expired OAuth state and idle device-poll records. The rate
// limiter drops its own old windows.
// It runs at most once a minute.
func (s *Service) Sweep(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
}

func (s *Service) sweepLocked(now time.Time) {
	if !s.lastSweep.IsZero() && now.Sub(s.lastSweep) < oauthSweepEvery {
		return
	}
	s.lastSweep = now
	for key, st := range s.states {
		if !now.Before(st.expires) {
			delete(s.states, key)
		}
	}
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

// AllowGoogleIP counts one authorization start for ip. More than 20 in a minute returns ErrUnavailable.
func (s *Service) AllowGoogleIP(ip string) error {
	return s.allow(googleIPRule, ip, ErrUnavailable)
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

// FinishGoogle exchanges the code, checks the ID token, and issues a console session.
func (s *Service) FinishGoogle(ctx context.Context, code, state, redirectURI string) (SessionIssue, error) {
	verifier, err := s.takeState(state, redirectURI)
	if err != nil {
		return SessionIssue{}, err
	}
	p, err := s.provider(ctx)
	if err != nil {
		return SessionIssue{}, err
	}
	tok, err := s.oauthConf(p, redirectURI).Exchange(s.withClient(ctx), code, oauth2.VerifierOption(verifier))
	if err != nil {
		return SessionIssue{}, err
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return SessionIssue{}, errors.New("id_token missing")
	}
	idt, err := p.Verifier(&oidc.Config{
		ClientID: s.cfg.GoogleClientID,
		Now:      s.now,
	}).Verify(ctx, raw)
	if err != nil {
		return SessionIssue{}, err
	}
	var claims struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := idt.Claims(&claims); err != nil {
		return SessionIssue{}, err
	}
	email := strings.ToLower(claims.Email)
	if email == "" || !claims.EmailVerified {
		return SessionIssue{}, ErrUnverified
	}
	user, err := s.accounts.Google(ctx, store.GoogleSignIn{
		Subject:   claims.Sub,
		Email:     email,
		Name:      claims.Name,
		AvatarURL: claims.Picture,
		At:        s.now(),
	})
	if err != nil {
		return SessionIssue{}, err
	}
	return s.OpenConsoleSession(ctx, user)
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

// takeState deletes the state. Missing, expired, used, or a redirect mismatch is store.ErrState.
func (s *Service) takeState(state, redirectURI string) (string, error) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.states[state]
	if !ok {
		return "", store.ErrState
	}
	delete(s.states, state)
	if !now.Before(st.expires) || st.redirectURI != redirectURI {
		return "", store.ErrState
	}
	return st.verifier, nil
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
	return s.st.GetSession(ctx, secret.Hash(token), s.now())
}

// SignOut deletes the session.
func (s *Service) SignOut(ctx context.Context, sessionID uuid.UUID) error {
	return s.st.DeleteSession(ctx, sessionID)
}
