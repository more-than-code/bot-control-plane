// Package wire is what the API, the SSH relay and the approval page agree on:
// the terms a person approves and the messages between the API and the relay
// (docs/spec-ssh-relay.md).
package wire

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Limits of the terms.
const (
	TermsVersion = 1
	MinMinutes   = 15
	MaxMinutes   = 120
	MaxReason    = 200 // characters
	maxName      = 100
	maxTerms     = 4096 // bytes
	// NonceTTL is how long a nonce of the relay counts. The relay checks it
	// itself; no setting reaches it.
	NonceTTL = 5 * time.Minute
	NonceLen = 43 // 32 bytes, unpadded base64url
)

// termsLabel starts the text that is hashed, so that the challenge of a
// session can never be the hash of anything else.
const termsLabel = "deploybot-relay/open/v1\n"

// ErrTerms is wrapped by every refusal of ParseTerms.
var ErrTerms = errors.New("the terms cannot be read")

// Terms is what the person approves. The order of the fields is part of the
// format: approve/ writes and reads the same one.
type Terms struct {
	V       int       `json:"v"`
	Relay   uuid.UUID `json:"relay"`
	Session uuid.UUID `json:"session"`
	HostID  uuid.UUID `json:"host_id"`
	Host    string    `json:"host"`
	Address string    `json:"address"` // ip:port
	Minutes int       `json:"minutes"`
	Reason  string    `json:"reason"`
	GrantID uuid.UUID `json:"grant_id"`
	Agent   string    `json:"agent"`
	Code    string    `json:"code"`
	Nonce   string    `json:"nonce"`
}

// Encode returns the one text of the terms.
func (t Terms) Encode() ([]byte, error) { return encodeTerms(t) }

func encodeTerms(t interface{ check() error }) ([]byte, error) {
	if err := t.check(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // as JSON.stringify
	if err := enc.Encode(t); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTerms, err)
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// ParseTerms reads text that Encode wrote. Any other way to write the same
// terms is refused.
func ParseTerms(text []byte) (Terms, error) { return parseTerms[Terms](text) }

func parseTerms[T interface{ check() error }](text []byte) (T, error) {
	return parseTermsUpTo[T](text, maxTerms)
}

func parseTermsUpTo[T interface{ check() error }](text []byte, limit int) (T, error) {
	var t, none T
	if len(text) > limit {
		return none, fmt.Errorf("%w: too long", ErrTerms)
	}
	if err := json.Unmarshal(text, &t); err != nil {
		return none, fmt.Errorf("%w: %w", ErrTerms, err)
	}
	again, err := encodeTerms(t)
	if err != nil {
		return none, err
	}
	if !bytes.Equal(again, text) {
		return none, fmt.Errorf("%w: not in the one form", ErrTerms)
	}
	return t, nil
}

// Challenge is what the passkey signs for the encoded terms.
func Challenge(text []byte) []byte { return challenge(termsLabel, text) }

func challenge(label string, text []byte) []byte {
	sum := sha256.Sum256(append([]byte(label), text...))
	return sum[:]
}

func (t Terms) check() error {
	switch {
	case t.V != TermsVersion:
		return fmt.Errorf("%w: version %d", ErrTerms, t.V)
	case t.Relay == uuid.Nil || t.Session == uuid.Nil || t.HostID == uuid.Nil || t.GrantID == uuid.Nil:
		return fmt.Errorf("%w: an id is missing", ErrTerms)
	case !isAddress(t.Address):
		return fmt.Errorf("%w: address", ErrTerms)
	case t.Minutes < MinMinutes || t.Minutes > MaxMinutes:
		return fmt.Errorf("%w: minutes", ErrTerms)
	case !Readable(t.Host, maxName) || !Readable(t.Agent, maxName) || !Readable(t.Reason, MaxReason) || !Readable(t.Code, 20):
		return fmt.Errorf("%w: a text is empty, too long or has a character that cannot be seen", ErrTerms)
	case !isNonce(t.Nonce):
		return fmt.Errorf("%w: nonce", ErrTerms)
	}
	return nil
}

// isAddress reports whether text is ip:port, written in its one way.
func isAddress(text string) bool {
	addr, err := netip.ParseAddrPort(text)
	return err == nil && addr.String() == text && addr.Port() != 0
}

func isNonce(text string) bool { return len(text) == NonceLen && Readable(text, NonceLen) }

// Readable reports whether text is one line of 1 to limit characters that a
// person reads as it is: no control or zero-width character and no mark that
// turns the direction of the text.
func Readable(text string, limit int) bool {
	if text == "" || !utf8.ValidString(text) || utf8.RuneCountInString(text) > limit {
		return false
	}
	for _, r := range text {
		if Hidden(r) {
			return false
		}
	}
	return true
}

// Hidden reports whether a person cannot see r as it is.
func Hidden(r rune) bool {
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Zl, unicode.Zp, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}
