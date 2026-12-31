package wire

import (
	"fmt"

	"github.com/google/uuid"
)

// turnOnLabel starts the text that is hashed for a TurnOn, so that its
// approval never counts for a session, nor the other way round.
const turnOnLabel = "deploybot-relay/turn-on/v1\n"

// ActTurnOn is the act of a TurnOn.
const ActTurnOn = "turn_on"

// TurnOn is what the person approves to turn SSH access to a host on again
// (docs/spec-ssh-turn-on.md). The order of the fields is part of the format,
// as in Terms.
type TurnOn struct {
	V       int       `json:"v"`
	Act     string    `json:"act"`
	Relay   uuid.UUID `json:"relay"`
	Request uuid.UUID `json:"request"`
	HostID  uuid.UUID `json:"host_id"`
	Host    string    `json:"host"`
	Address string    `json:"address"` // ip:port
	Nonce   string    `json:"nonce"`
}

// Encode returns the one text of the terms.
func (t TurnOn) Encode() ([]byte, error) { return encodeTerms(t) }

// ParseTurnOn reads text that Encode wrote, and nothing else.
func ParseTurnOn(text []byte) (TurnOn, error) { return parseTerms[TurnOn](text) }

// ChallengeTurnOn is what the passkey signs for the encoded terms.
func ChallengeTurnOn(text []byte) []byte { return challenge(turnOnLabel, text) }

func (t TurnOn) check() error {
	switch {
	case t.V != TermsVersion || t.Act != ActTurnOn:
		return fmt.Errorf("%w: version %d, act %q", ErrTerms, t.V, t.Act)
	case t.Relay == uuid.Nil || t.Request == uuid.Nil || t.HostID == uuid.Nil:
		return fmt.Errorf("%w: an id is missing", ErrTerms)
	case !isAddress(t.Address):
		return fmt.Errorf("%w: address", ErrTerms)
	case !Readable(t.Host, maxName):
		return fmt.Errorf("%w: the host's name is empty, too long or has a character that cannot be seen", ErrTerms)
	case !isNonce(t.Nonce):
		return fmt.Errorf("%w: nonce", ErrTerms)
	}
	return nil
}
