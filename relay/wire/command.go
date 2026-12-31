package wire

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// commandLabel starts the text that is hashed for a Command, so that its
// approval never counts for a session or a TurnOn, nor the other way round.
const commandLabel = "deploybot-relay/command/v2\n"

// ActCommand is the act of a Command.
const ActCommand = "command"

// Limits of a Command. They are part of the format: the approval page, the
// relay and the host that runs it hold the same ones.
const (
	CommandVersion   = 2
	MaxOwnCommand    = 2000 // characters, all of them ASCII
	MaxCommandAhead  = 10 * time.Minute
	maxCommandTerms  = 8192 // bytes; JSON may write one character of the command as two
	commandTimeStyle = "2006-01-02T15:04:05Z"
)

// Command is what the person approves to run one command, once, on the server
// that runs Deploybot itself (docs/spec-ssh-own-server.md). The order of the
// fields is part of the format, as in Terms.
type Command struct {
	V        int       `json:"v"`
	Act      string    `json:"act"`
	Relay    uuid.UUID `json:"relay"`
	Request  uuid.UUID `json:"request"`
	HostID   uuid.UUID `json:"host_id"`
	Host     string    `json:"host"`
	Address  string    `json:"address"` // ip:port
	Reason   string    `json:"reason"`
	GrantID  uuid.UUID `json:"grant_id"`
	Agent    string    `json:"agent"`
	Code     string    `json:"code"`
	Nonce    string    `json:"nonce"`
	Command  string    `json:"command"`
	Seconds  int       `json:"seconds"`
	Internet bool      `json:"internet"`
	Ends     string    `json:"ends"` // when the approval ends: UTC, whole seconds
}

// CommandTime writes a time as Command.Ends has it.
func CommandTime(t time.Time) string { return t.UTC().Format(commandTimeStyle) }

// EndsAt is Ends as a time. It is good only for a Command that was checked.
func (t Command) EndsAt() time.Time {
	at, _ := time.Parse(commandTimeStyle, t.Ends)
	return at
}

// Encode returns the one text of the terms.
func (t Command) Encode() ([]byte, error) { return encodeTerms(t) }

// ParseCommand reads text that Encode wrote, and nothing else.
func ParseCommand(text []byte) (Command, error) {
	return parseTermsUpTo[Command](text, maxCommandTerms)
}

// CanStart is nil while the approval may be used: it has not ended, and ends
// at most MaxCommandAhead from now.
func (t Command) CanStart(now time.Time) error {
	switch left := t.EndsAt().Sub(now); {
	case left <= 0:
		return errors.New("the approval has ended")
	case left > MaxCommandAhead:
		return errors.New("the approval ends too far ahead")
	}
	return nil
}

// ChallengeCommand is what the passkey signs for the encoded terms.
func ChallengeCommand(text []byte) []byte { return challenge(commandLabel, text) }

func (t Command) check() error {
	at, err := time.Parse(commandTimeStyle, t.Ends)
	switch {
	case t.V != CommandVersion || t.Act != ActCommand:
		return fmt.Errorf("%w: version %d, act %q", ErrTerms, t.V, t.Act)
	case t.Relay == uuid.Nil || t.Request == uuid.Nil || t.HostID == uuid.Nil || t.GrantID == uuid.Nil:
		return fmt.Errorf("%w: an id is missing", ErrTerms)
	case !isAddress(t.Address):
		return fmt.Errorf("%w: address", ErrTerms)
	case !Readable(t.Host, maxName) || !Readable(t.Agent, maxName) || !Readable(t.Reason, MaxReason) || !Readable(t.Code, 20):
		return fmt.Errorf("%w: a text is empty, too long or has a character that cannot be seen", ErrTerms)
	case !isNonce(t.Nonce):
		return fmt.Errorf("%w: nonce", ErrTerms)
	case !PlainCommand(t.Command):
		return fmt.Errorf("%w: command", ErrTerms)
	case t.Seconds < 1 || t.Seconds > int(MaxTimeout/time.Second):
		return fmt.Errorf("%w: seconds", ErrTerms)
	case err != nil || CommandTime(at) != t.Ends:
		return fmt.Errorf("%w: end time", ErrTerms)
	}
	return nil
}

// PlainCommand reports whether text can be approved as a Command: 1 to
// MaxOwnCommand characters of visible ASCII, spaces, line breaks and tabs, so
// that nothing in it looks like something else.
func PlainCommand(text string) bool {
	if len(text) > MaxOwnCommand || strings.TrimSpace(text) == "" {
		return false
	}
	for i := range len(text) {
		if c := text[i]; (c < ' ' || c > '~') && c != '\n' && c != '\t' {
			return false
		}
	}
	return true
}

// HostAnswer is one line that the host writes to the relay about an approved
// command: first Started or Refused, and at the end Result.
type HostAnswer struct {
	// Refused is why nothing was run and nothing will be.
	Refused string  `json:"refused,omitempty"`
	Started bool    `json:"started,omitempty"`
	Result  *Result `json:"result,omitempty"`
	// Changed names the files that protect the host and differ after the
	// command.
	Changed []string `json:"changed,omitempty"`
}

// Why the host refused an approved command, besides ReasonRefused and
// ReasonBusy.
const (
	ReasonUsed     = "used"      // it was run before
	ReasonHostFile = "host_file" // the host's own settings, or a file whose values must be hidden, cannot be read
	ReasonNoStart  = "no_start"  // the host could not start it
)
