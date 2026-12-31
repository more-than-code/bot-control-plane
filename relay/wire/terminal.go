package wire

import (
	"fmt"

	"github.com/google/uuid"
)

// terminalLabel starts the text that is hashed for a Terminal, so that its
// approval never counts for anything else, nor the other way round.
const terminalLabel = "deploybot-relay/terminal/v1\n"

// ActTerminal is the act of a Terminal.
const ActTerminal = "terminal"

// Limits of an open terminal. Both ends hold the same ones.
const (
	// MaxPiece is how many bytes of input or screen one message carries.
	MaxPiece = 32 << 10
	// MaxWaiting is how much of the screen may be on its way to the person, and
	// how much input on its way to the host.
	MaxWaiting = 256 << 10
	// MinSide and MaxSide are the columns or rows a terminal can have.
	MinSide = 2
	MaxSide = 500
	// maxPlace is far more than a terminal passes on in its time.
	maxPlace = 1 << 50
)

// Terminal is what the person approves to open a terminal on a host and type
// in it (docs/spec-ssh-terminal.md). The order of the fields is part of the
// format, as in Terms.
type Terminal struct {
	V       int       `json:"v"`
	Act     string    `json:"act"`
	Relay   uuid.UUID `json:"relay"`
	Session uuid.UUID `json:"session"`
	HostID  uuid.UUID `json:"host_id"`
	Host    string    `json:"host"`
	Address string    `json:"address"` // ip:port
	Minutes int       `json:"minutes"`
	Nonce   string    `json:"nonce"`
}

// Encode returns the one text of the terms.
func (t Terminal) Encode() ([]byte, error) { return encodeTerms(t) }

// ParseTerminal reads text that Encode wrote, and nothing else.
func ParseTerminal(text []byte) (Terminal, error) { return parseTerms[Terminal](text) }

// ChallengeTerminal is what the passkey signs for the encoded terms.
func ChallengeTerminal(text []byte) []byte { return challenge(terminalLabel, text) }

func (t Terminal) check() error {
	switch {
	case t.V != TermsVersion || t.Act != ActTerminal:
		return fmt.Errorf("%w: version %d, act %q", ErrTerms, t.V, t.Act)
	case t.Relay == uuid.Nil || t.Session == uuid.Nil || t.HostID == uuid.Nil:
		return fmt.Errorf("%w: an id is missing", ErrTerms)
	case !isAddress(t.Address):
		return fmt.Errorf("%w: address", ErrTerms)
	case t.Minutes < MinMinutes || t.Minutes > MaxMinutes:
		return fmt.Errorf("%w: minutes", ErrTerms)
	case !Readable(t.Host, maxName):
		return fmt.Errorf("%w: the host's name is empty, too long or has a character that cannot be seen", ErrTerms)
	case !isNonce(t.Nonce):
		return fmt.Errorf("%w: nonce", ErrTerms)
	}
	return nil
}

// Size is how large the terminal is.
type Size struct {
	Columns int `json:"columns"`
	Rows    int `json:"rows"`
}

// OK reports whether a terminal can have this size.
func (s Size) OK() bool {
	return s.Columns >= MinSide && s.Columns <= MaxSide && s.Rows >= MinSide && s.Rows <= MaxSide
}

// badPiece reports whether the place or the bytes of m cannot be.
func (m Message) badPiece() bool {
	return m.At < 0 || m.At > maxPlace || len(m.Bytes) > MaxPiece
}
