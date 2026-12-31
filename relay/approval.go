package relay

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/relay/wire"
)

const (
	nonceTTL = wire.NonceTTL
	// maxNonces bounds the nonces kept at a time; the oldest goes first.
	maxNonces = 50
)

// nonces are the ones this run of the relay made: one per request, in memory
// only, so a restart voids them all.
type nonces map[uuid.UUID]madeNonce

type madeNonce struct {
	text string
	at   time.Time
}

// make returns a new nonce for the request and voids its last one.
func (n nonces) make(session uuid.UUID, now time.Time) string {
	for id, m := range n {
		if now.Sub(m.at) >= nonceTTL {
			delete(n, id)
		}
	}
	if len(n) >= maxNonces {
		var oldest uuid.UUID
		for id, m := range n {
			if oldest == uuid.Nil || m.at.Before(n[oldest].at) {
				oldest = id
			}
		}
		delete(n, oldest)
	}
	var b [32]byte
	_, _ = rand.Read(b[:]) // never fails (crypto/rand)
	text := base64.RawURLEncoding.EncodeToString(b[:])
	n[session] = madeNonce{text, now}
	return text
}

// take reports whether text is the request's nonce, and voids it either way.
func (n nonces) take(session uuid.UUID, text string, now time.Time) bool {
	m, ok := n[session]
	delete(n, session)
	return ok && now.Sub(m.at) < nonceTTL && subtle.ConstantTimeCompare([]byte(m.text), []byte(text)) == 1
}

// approved is a session that the relay may open, or a command that it may
// hand over.
type approved struct {
	host    *Host
	passkey string    // its fingerprint
	ends    time.Time // of the session, or of the wait for the command
}

// approve checks what the API passes on: the terms and the passkey's answer.
// The error is for the relay's own log; the API hears only "refused".
func (f *File) approve(n nonces, session uuid.UUID, open wire.Open, now time.Time) (approved, error) {
	var out approved
	text := []byte(open.Terms)
	terms, err := wire.ParseTerms(text)
	if err != nil {
		return out, err
	}
	host, passkey, err := f.check(n, session, named{terms.Relay, terms.Session, terms.HostID, terms.Host, terms.Address, terms.Nonce}, wire.Challenge(text), open.Answer, now)
	if err != nil {
		return out, err
	}
	if host.Only != "" {
		return out, errors.New("the host takes no sessions")
	}
	return approved{host, passkey, now.Add(time.Duration(terms.Minutes) * time.Minute)}, nil
}

// approveTerminal checks the approval of a terminal, in the same way.
func (f *File) approveTerminal(n nonces, session uuid.UUID, open wire.Open, now time.Time) (approved, error) {
	var out approved
	text := []byte(open.Terms)
	terms, err := wire.ParseTerminal(text)
	if err != nil {
		return out, err
	}
	host, passkey, err := f.check(n, session, named{terms.Relay, terms.Session, terms.HostID, terms.Host, terms.Address, terms.Nonce}, wire.ChallengeTerminal(text), open.Answer, now)
	if err != nil {
		return out, err
	}
	if host.Only != "" {
		return out, errors.New("the host takes no terminal")
	}
	return approved{host, passkey, now.Add(time.Duration(terms.Minutes) * time.Minute)}, nil
}

// approveCommand checks the approval of one command, in the same way. The host
// checks all of it again.
func (f *File) approveCommand(n nonces, request uuid.UUID, open wire.Open, now time.Time) (approved, error) {
	var out approved
	text := []byte(open.Terms)
	terms, err := wire.ParseCommand(text)
	if err != nil {
		return out, err
	}
	host, passkey, err := f.check(n, request, named{terms.Relay, terms.Request, terms.HostID, terms.Host, terms.Address, terms.Nonce}, wire.ChallengeCommand(text), open.Answer, now)
	if err != nil {
		return out, err
	}
	if host.Only != wire.OnlyCommand {
		return out, errors.New("the host takes sessions, not single commands")
	}
	if err := terms.CanStart(now); err != nil {
		return out, err
	}
	return approved{host, passkey, now.Add(loginWait + time.Duration(terms.Seconds)*time.Second + 2*commandGrace)}, nil
}

// approveTurnOn checks the approval to turn a host on again, in the same way.
// It returns the host and the passkey's fingerprint.
func (f *File) approveTurnOn(n nonces, request uuid.UUID, open wire.Open, now time.Time) (*Host, string, error) {
	text := []byte(open.Terms)
	terms, err := wire.ParseTurnOn(text)
	if err != nil {
		return nil, "", err
	}
	return f.check(n, request, named{terms.Relay, terms.Request, terms.HostID, terms.Host, terms.Address, terms.Nonce}, wire.ChallengeTurnOn(text), open.Answer, now)
}

// named is what the terms of every kind name.
type named struct {
	relay, request, hostID uuid.UUID
	host, address, nonce   string
}

// check is what every approval must hold. request is the one the API names.
func (f *File) check(n nonces, request uuid.UUID, t named, challenge []byte, answer json.RawMessage, now time.Time) (*Host, string, error) {
	// The nonce is spent by the first try, whatever comes of it.
	fresh := n.take(t.request, t.nonce, now)
	host := f.host(t.hostID)
	switch {
	case !fresh:
		return nil, "", errors.New("the nonce is not this relay's, is used or is old")
	case t.request != request:
		return nil, "", errors.New("the terms are for another request")
	case t.relay != f.RelayID:
		return nil, "", errors.New("the terms are for another relay")
	case host == nil:
		return nil, "", errors.New("the host is not in the relay's file")
	case host.Name != t.host || host.Address != t.address:
		return nil, "", errors.New("the host's name or address differs from the relay's file")
	}
	key, err := f.verify(challenge, answer)
	if err != nil {
		return nil, "", err
	}
	return host, key.Fingerprint(), nil
}

// verify checks the passkey's answer to the challenge.
func (f *File) verify(challenge []byte, answer json.RawMessage) (Passkey, error) {
	parsed, err := protocol.ParseCredentialRequestResponseBytes(answer)
	if err != nil {
		return Passkey{}, fmt.Errorf("the answer cannot be read: %w", err)
	}
	for _, p := range f.Passkeys {
		if p.ID != base64.RawURLEncoding.EncodeToString(parsed.RawID) {
			continue
		}
		err := parsed.Verify(base64.RawURLEncoding.EncodeToString(challenge), f.RPID, "", []string{f.Origin}, nil, nil,
			protocol.TopOriginExplicitVerificationMode, false, true, true, p.raw, protocol.SignaturePolicy{})
		if err != nil {
			return Passkey{}, fmt.Errorf("the passkey's answer does not hold: %w", err)
		}
		return p, nil
	}
	return Passkey{}, errors.New("the passkey is not in the relay's file")
}
