// Package passkey is the WebAuthn check behind reveal-again (api-v1 v1.81,
// spec docs/spec-secret-reveal.md). A passkey never signs anyone in: it
// confirms a console session for CheckTTL. Ceremonies and checks live in
// memory, keyed by console session id, like the OAuth states: one API
// process, a restart only asks for one more check.
package passkey

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

const (
	// CheckTTL is how long a passkey check lasts on its session (D5).
	CheckTTL = 5 * time.Minute
	// CeremonyTTL is how long a begun registration or check can finish.
	CeremonyTTL = 5 * time.Minute
	// SettingsTTL is how long a begun check for the Server settings page can
	// finish (api-v1 v1.102).
	SettingsTTL = 2 * time.Minute
	// PromptTTL is how long the prompt for one step can be answered (api-v1
	// v1.103).
	PromptTTL = 2 * time.Minute
	// maxEntries bounds each in-memory map.
	maxEntries = 10000
)

// Failure reasons, a closed list for the audit detail.
const (
	ReasonNoCeremony = "no_ceremony"
	ReasonInvalid    = "invalid"
	ReasonCounter    = "counter"
)

var (
	// ErrBusy is returned when the in-memory maps are full.
	ErrBusy = errors.New("passkey: too many ceremonies in flight")
	// ErrNoCeremony is a finish with no matching, live begin on this session.
	ErrNoCeremony = errors.New("passkey: no ceremony")
	// ErrNotProved is a further passkey whose begin answered no prompt with
	// one the user already had.
	ErrNotProved = errors.New("passkey: no prompt was answered for a further passkey")
)

// Failed is a refused finish; Reason is one of the Reason constants.
type Failed struct {
	Reason string
	Err    error
}

func (f *Failed) Error() string { return "passkey: " + f.Reason }
func (f *Failed) Unwrap() error { return f.Err }

type ceremonyKind int

const (
	kindRegister ceremonyKind = iota + 1
	kindCheck
	// kindSettings confirms one request of the Server settings page, the one
	// its purpose names (api-v1 v1.118). It never becomes the session's check,
	// and a check never stands in for it.
	kindSettings
	// kindPrompt confirms the one step its purpose names, once (api-v1
	// v1.103, D13). Like kindSettings it is no session check, nor the reverse.
	kindPrompt
)

type ceremony struct {
	kind   ceremonyKind
	userID uuid.UUID
	name   string
	// purpose is the step a prompt confirms. proved is on a registration
	// that a passkey the user already had confirmed.
	purpose string
	proved  bool
	data    webauthn.SessionData
	expires time.Time
}

type check struct {
	userID    uuid.UUID
	passkeyID uuid.UUID
	until     time.Time
}

// Service runs the ceremonies for one relying party: the console origin.
type Service struct {
	wa  *webauthn.WebAuthn
	now func() time.Time

	mu         sync.Mutex
	ceremonies map[uuid.UUID]ceremony
	checks     map[uuid.UUID]check
}

// New makes the service for consoleOrigin (scheme://host[:port]). The
// relying-party id is its host and the only allowed origin is it exactly.
func New(consoleOrigin string, now func() time.Time) (*Service, error) {
	u, err := url.Parse(consoleOrigin)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.Path != "" && u.Path != "/" {
		return nil, errors.New("passkey: bad console origin")
	}
	origin := u.Scheme + "://" + u.Host
	wa, err := webauthn.New(&webauthn.Config{
		RPID:          u.Hostname(),
		RPDisplayName: "Deploybot",
		RPOrigins:     []string{origin},
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementPreferred,
			UserVerification: protocol.VerificationRequired,
		},
		AttestationPreference: protocol.PreferNoAttestation,
		Timeouts: webauthn.TimeoutsConfig{
			Login:        webauthn.TimeoutConfig{Enforce: true, Timeout: CeremonyTTL, TimeoutUVD: CeremonyTTL},
			Registration: webauthn.TimeoutConfig{Enforce: true, Timeout: CeremonyTTL, TimeoutUVD: CeremonyTTL},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("passkey: %w", err)
	}
	if now == nil {
		now = time.Now
	}
	return &Service{wa: wa, now: now, ceremonies: map[uuid.UUID]ceremony{}, checks: map[uuid.UUID]check{}}, nil
}

// User is the account a ceremony is for.
type User struct {
	ID       uuid.UUID
	Email    string
	Name     string
	Passkeys []store.Passkey
}

type waUser struct{ u User }

func (w waUser) WebAuthnID() []byte { b := w.u.ID; return b[:] }
func (w waUser) WebAuthnName() string {
	if w.u.Email != "" {
		return w.u.Email
	}
	return w.u.ID.String()
}
func (w waUser) WebAuthnDisplayName() string {
	if w.u.Name != "" {
		return w.u.Name
	}
	return w.WebAuthnName()
}
func (w waUser) WebAuthnCredentials() []webauthn.Credential {
	out := make([]webauthn.Credential, 0, len(w.u.Passkeys))
	for _, p := range w.u.Passkeys {
		out = append(out, toCredential(p))
	}
	return out
}

func toCredential(p store.Passkey) webauthn.Credential {
	transports := make([]protocol.AuthenticatorTransport, len(p.Transports))
	for i, t := range p.Transports {
		transports[i] = protocol.AuthenticatorTransport(t)
	}
	return webauthn.Credential{
		ID:        p.CredentialID,
		PublicKey: p.PublicKey,
		Transport: transports,
		Flags: webauthn.CredentialFlags{
			UserVerified:   true,
			BackupEligible: p.BackupEligible,
			BackupState:    p.BackedUp,
		},
		Authenticator: webauthn.Authenticator{SignCount: uint32(p.SignCount)},
	}
}

// sweepLocked drops expired ceremonies and checks. The caller holds s.mu.
func (s *Service) sweepLocked(now time.Time) {
	for id, c := range s.ceremonies {
		if !now.Before(c.expires) {
			delete(s.ceremonies, id)
		}
	}
	for id, c := range s.checks {
		if !now.Before(c.until) {
			delete(s.checks, id)
		}
	}
}

// Sweep drops expired entries; the API calls it every minute.
func (s *Service) Sweep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(s.now())
}

func (s *Service) putCeremony(sessionID uuid.UUID, c ceremony, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if _, ok := s.ceremonies[sessionID]; !ok && len(s.ceremonies) >= maxEntries {
		s.sweepLocked(now)
		if len(s.ceremonies) >= maxEntries {
			return ErrBusy
		}
	}
	c.expires = now.Add(ttl)
	// One ceremony per session: a new begin replaces an unfinished one.
	s.ceremonies[sessionID] = c
	return nil
}

// takeCeremony removes and returns the session's ceremony of kind for
// userID: single use, whatever the finish's outcome.
func (s *Service) takeCeremony(sessionID, userID uuid.UUID, kind ceremonyKind) (ceremony, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.ceremonies[sessionID]
	if !ok {
		return ceremony{}, false
	}
	delete(s.ceremonies, sessionID)
	if c.kind != kind || c.userID != userID || !s.now().Before(c.expires) {
		return ceremony{}, false
	}
	return c, true
}

// BeginRegistration starts adding a passkey named name for u on the
// session. The answer is the PublicKeyCredentialCreationOptions JSON. The
// user's existing passkeys are excluded. proved says that the caller has just
// had one of them confirm this step; without it only a first passkey can be
// added.
func (s *Service) BeginRegistration(sessionID uuid.UUID, u User, name string, proved bool) (json.RawMessage, error) {
	if len(u.Passkeys) > 0 && !proved {
		return nil, ErrNotProved
	}
	wu := waUser{u}
	creation, data, err := s.wa.BeginRegistration(wu,
		webauthn.WithExclusions(webauthn.Credentials(wu.WebAuthnCredentials()).CredentialDescriptors()),
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementPreferred),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation),
	)
	if err != nil {
		return nil, err
	}
	if err := s.putCeremony(sessionID, ceremony{kind: kindRegister, userID: u.ID, name: name, proved: proved, data: *data}, CeremonyTTL); err != nil {
		return nil, err
	}
	return json.Marshal(creation.Response)
}

// FinishRegistration verifies the browser's answer to the session's
// registration and returns the passkey to store (no id yet) with the name
// given at begin. A good finish also counts as a check for the session.
func (s *Service) FinishRegistration(sessionID uuid.UUID, u User, body []byte) (store.Passkey, error) {
	c, ok := s.takeCeremony(sessionID, u.ID, kindRegister)
	if !ok {
		return store.Passkey{}, &Failed{Reason: ReasonNoCeremony, Err: ErrNoCeremony}
	}
	// A passkey was added on another session since a first one was begun here.
	if len(u.Passkeys) > 0 && !c.proved {
		return store.Passkey{}, ErrNotProved
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(body)
	if err != nil {
		return store.Passkey{}, &Failed{Reason: ReasonInvalid, Err: err}
	}
	cred, err := s.wa.CreateCredential(waUser{u}, c.data, parsed)
	if err != nil {
		return store.Passkey{}, &Failed{Reason: ReasonInvalid, Err: err}
	}
	if !cred.Flags.UserVerified {
		return store.Passkey{}, &Failed{Reason: ReasonInvalid, Err: errors.New("user not verified")}
	}
	transports := make([]string, 0, len(cred.Transport))
	for _, t := range cred.Transport {
		transports = append(transports, string(t))
	}
	return store.Passkey{
		UserID:         u.ID,
		CredentialID:   cred.ID,
		PublicKey:      cred.PublicKey,
		SignCount:      int64(cred.Authenticator.SignCount),
		Transports:     transports,
		BackupEligible: cred.Flags.BackupEligible,
		BackedUp:       cred.Flags.BackupState,
		Name:           c.name,
		CreatedAt:      s.now().UTC(),
	}, nil
}

// BeginCheck starts a passkey check for u on the session, allowing only
// u's passkeys. The answer is the PublicKeyCredentialRequestOptions JSON.
func (s *Service) BeginCheck(sessionID uuid.UUID, u User) (json.RawMessage, error) {
	return s.beginAssertion(sessionID, u, ceremony{kind: kindCheck}, CeremonyTTL)
}

// BeginSettings is BeginCheck for one request of the Server settings page
// (api-v1 v1.102): purpose says which one, and only FinishSettings with the
// same purpose accepts the answer.
func (s *Service) BeginSettings(sessionID uuid.UUID, u User, purpose string) (json.RawMessage, error) {
	return s.beginAssertion(sessionID, u, ceremony{kind: kindSettings, purpose: purpose}, SettingsTTL)
}

// BeginPrompt is BeginCheck for one step only: purpose names the action and
// its target, and only FinishPrompt with the same purpose accepts the answer.
func (s *Service) BeginPrompt(sessionID uuid.UUID, u User, purpose string) (json.RawMessage, error) {
	return s.beginAssertion(sessionID, u, ceremony{kind: kindPrompt, purpose: purpose}, PromptTTL)
}

func (s *Service) beginAssertion(sessionID uuid.UUID, u User, c ceremony, ttl time.Duration) (json.RawMessage, error) {
	if len(u.Passkeys) == 0 {
		return nil, errors.New("passkey: no passkeys")
	}
	assertion, data, err := s.wa.BeginLogin(waUser{u}, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, err
	}
	c.userID, c.data = u.ID, *data
	if err := s.putCeremony(sessionID, c, ttl); err != nil {
		return nil, err
	}
	assertion.Response.Timeout = int(ttl.Milliseconds())
	return json.Marshal(assertion.Response)
}

// Used is the passkey a check used and its new counter and backed-up flag.
type Used struct {
	PasskeyID uuid.UUID
	SignCount int64
	BackedUp  bool
}

// FinishCheck verifies the browser's answer to the session's check. On
// success the session is checked until the returned time.
func (s *Service) FinishCheck(sessionID uuid.UUID, u User, body []byte) (Used, time.Time, error) {
	used, err := s.finishAssertion(sessionID, u, ceremony{kind: kindCheck}, body)
	if err != nil {
		return Used{}, time.Time{}, err
	}
	return used, s.MarkChecked(sessionID, u.ID, used.PasskeyID), nil
}

// FinishSettings verifies the browser's answer to BeginSettings. It counts for
// the one request purpose names: the session's check is neither read nor set.
func (s *Service) FinishSettings(sessionID uuid.UUID, u User, purpose string, body []byte) (Used, error) {
	return s.finishAssertion(sessionID, u, ceremony{kind: kindSettings, purpose: purpose}, body)
}

// FinishPrompt verifies the browser's answer to BeginPrompt for purpose. It
// confirms that step once: the session's check is neither read nor set.
func (s *Service) FinishPrompt(sessionID uuid.UUID, u User, purpose string, body []byte) (Used, error) {
	return s.finishAssertion(sessionID, u, ceremony{kind: kindPrompt, purpose: purpose}, body)
}

// finishAssertion checks origin, relying-party id, challenge, signature, user
// verification and a sign count that did not go backwards.
func (s *Service) finishAssertion(sessionID uuid.UUID, u User, want ceremony, body []byte) (Used, error) {
	c, ok := s.takeCeremony(sessionID, u.ID, want.kind)
	if !ok || c.purpose != want.purpose {
		return Used{}, &Failed{Reason: ReasonNoCeremony, Err: ErrNoCeremony}
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(body)
	if err != nil {
		return Used{}, &Failed{Reason: ReasonInvalid, Err: err}
	}
	cred, err := s.wa.ValidateLogin(waUser{u}, c.data, parsed)
	if err != nil {
		return Used{}, &Failed{Reason: ReasonInvalid, Err: err}
	}
	if cred.Authenticator.CloneWarning {
		return Used{}, &Failed{Reason: ReasonCounter, Err: errors.New("sign count went backwards")}
	}
	var used Used
	for _, p := range u.Passkeys {
		if bytes.Equal(p.CredentialID, cred.ID) {
			used = Used{PasskeyID: p.ID, SignCount: int64(cred.Authenticator.SignCount), BackedUp: cred.Flags.BackupState}
			break
		}
	}
	if used.PasskeyID == uuid.Nil {
		return Used{}, &Failed{Reason: ReasonInvalid, Err: errors.New("unknown credential")}
	}
	return used, nil
}

// MarkChecked records a check with passkeyID on the session for CheckTTL
// and returns its end. The check map is bounded like the ceremonies: when
// full of live checks, the oldest is dropped (it only asks for one more check).
func (s *Service) MarkChecked(sessionID, userID, passkeyID uuid.UUID) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if _, ok := s.checks[sessionID]; !ok && len(s.checks) >= maxEntries {
		s.sweepLocked(now)
		if len(s.checks) >= maxEntries {
			var oldest uuid.UUID
			var at time.Time
			for id, c := range s.checks {
				if at.IsZero() || c.until.Before(at) {
					oldest, at = id, c.until
				}
			}
			delete(s.checks, oldest)
		}
	}
	until := now.Add(CheckTTL).UTC()
	s.checks[sessionID] = check{userID: userID, passkeyID: passkeyID, until: until}
	return until
}

// Checked is the end of the session's current check for userID and the
// passkey it used, or the zero time when there is none.
func (s *Service) Checked(sessionID, userID uuid.UUID) (time.Time, uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.checks[sessionID]
	if !ok || c.userID != userID || !s.now().Before(c.until) {
		return time.Time{}, uuid.Nil
	}
	return c.until, c.passkeyID
}

// CheckedUntil is Checked without the passkey.
func (s *Service) CheckedUntil(sessionID, userID uuid.UUID) time.Time {
	until, _ := s.Checked(sessionID, userID)
	return until
}

// Forget drops everything held for the sessions (sign-out, sign out
// everywhere, a removed passkey set).
func (s *Service) Forget(sessionIDs ...uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range sessionIDs {
		delete(s.ceremonies, id)
		delete(s.checks, id)
	}
}

// ForgetUser drops every check and ceremony of userID, on every session.
func (s *Service) ForgetUser(userID uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, c := range s.ceremonies {
		if c.userID == userID {
			delete(s.ceremonies, id)
		}
	}
	for id, c := range s.checks {
		if c.userID == userID {
			delete(s.checks, id)
		}
	}
}
