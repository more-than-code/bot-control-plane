package wire

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Version is the version of the messages. Both ends refuse any other.
const Version = 1

// MaxMessage bounds one message on the connection, in bytes. A result holds
// both outputs, and JSON may write one byte as six.
const MaxMessage = 1 << 20

// Limits of a command.
const (
	MaxCommand     = 16000 // characters
	MaxTimeout     = 15 * time.Minute
	DefaultTimeout = time.Minute
	// KeepOutput is how much is kept of the start and of the end of each
	// output.
	KeepOutput = 32 << 10
)

// Types of a message.
const (
	TypeHello   = "hello"    // relay: Hello
	TypeHostOff = "host_off" // API: HostID, refused from now on
	// Session is the id of the request, also where it is a TurnOn.
	TypeNonce    = "nonce"     // API: Session; relay: Session, Nonce
	TypeTurnOn   = "turn_on"   // API: Session, Open; only to a relay that can
	TypeTurnedOn = "turned_on" // relay: Session, HostID, Passkey
	TypeOpen     = "open"      // API: Session, Open
	// TypeCommand is a Command that was approved. The relay answers with
	// opened when the host has started it and with result at its end, or with
	// failed when it never started. It repeats the result until the API says
	// end. ended without a result means that the command may have run.
	TypeCommand = "command" // API: Session, Open; only to a relay that can
	TypeOpened  = "opened"  // relay: Session, Until, Passkey
	// TypeTerminal opens a Terminal that was approved: the relay answers as for
	// open. Its bytes are counted from its start, in both directions, and At is
	// the place of the first one. A place is used once. The relay writes each
	// byte of input at most once and tells how far it got. It takes a piece only
	// where the one before it ended. After a loss the API goes on at a later
	// place and says so with Skip; without that the relay refuses everything
	// behind the hole, and says so once. It keeps the screen until the API has seen
	// it, and sends that part again after a loss of the connection.
	TypeTerminal = "terminal" // API: Session, Open; only to a relay that can
	TypeInput    = "input"    // API: Session, At, Bytes; behind a hole also Skip and Taken
	TypeTyped    = "typed"    // relay: Session, Taken and At, which is less by what still waits for the host; Refused
	TypeScreen   = "screen"   // relay: Session, At, Bytes
	TypeSeen     = "seen"     // API: Session, At, the end of what was seen
	TypeSize     = "size"     // API: Session, Size
	TypeRun      = "run"      // API: Session, Run
	TypeOutput   = "output"   // relay: Session, Result so far
	TypeResult   = "result"   // relay: Session, Result
	TypeEnd      = "end"      // API: Session
	TypeEnded    = "ended"    // relay: Session, Reason
	TypeFailed   = "failed"   // relay: Session, Reason; the session never opened, or the host stays off
)

// Reasons of failed and ended.
const (
	ReasonRefused     = "approval_refused"
	ReasonUnreachable = "unreachable"
	ReasonHostKey     = "host_key_mismatch"
	ReasonLogin       = "login_refused"
	ReasonKeyService  = "key_service"
	ReasonHostOff     = "host_off"
	ReasonBusy        = "busy"
	ReasonNotSaved    = "not_saved"    // the relay cannot write down that a host is on
	ReasonTime        = "time"         // the end time came
	ReasonAsked       = "asked"        // the API sent end
	ReasonExit        = "exit"         // the shell of the terminal ended
	ReasonNoTerminal  = "no_terminal"  // the host has no script or bash to make one
	ReasonLost        = "lost"         // the connection to the host was lost
	ReasonRelayAsleep = "relay_asleep" // set by the API
)

// Message is one message in either direction. Fields that its type does not
// name are empty.
type Message struct {
	V       int       `json:"v"`
	Type    string    `json:"type"`
	Session uuid.UUID `json:"session,omitzero"`
	HostID  uuid.UUID `json:"host_id,omitzero"`
	Reason  string    `json:"reason,omitempty"`
	Nonce   string    `json:"nonce,omitempty"`
	Until   time.Time `json:"until,omitzero"`
	// Passkey is the fingerprint of the one that approved the session.
	Passkey string  `json:"passkey,omitempty"`
	Hello   *Hello  `json:"hello,omitempty"`
	Open    *Open   `json:"open,omitempty"`
	Run     *Run    `json:"run,omitempty"`
	Result  *Result `json:"result,omitempty"`
	// Changed comes with the result of a Command, as in HostAnswer.
	Changed []string `json:"changed,omitempty"`
	// At, Bytes and Size belong to a terminal.
	At int64 `json:"at,omitempty"`
	// Taken is the end of the input that reached the relay: after a loss of the
	// connection, what the API sent after it is gone.
	Taken int64 `json:"taken,omitempty"`
	// Skip says that the API knows of the hole from Taken to At.
	Skip bool `json:"skip,omitempty"`
	// Refused says that the relay takes no input after Taken without Skip.
	Refused bool   `json:"refused,omitempty"`
	Bytes   []byte `json:"bytes,omitempty"`
	Size    *Size  `json:"size,omitempty"`
}

// Hello is the relay's first message.
type Hello struct {
	Relay   uuid.UUID `json:"relay"`
	Program string    `json:"program"` // its release
	// Boot is random and made when the program starts: only the same run of
	// the relay goes on with a session.
	Boot  string      `json:"boot"`
	Hosts []HelloHost `json:"hosts"`
	// Session is the one that is still open, after a short loss of the
	// connection.
	Session uuid.UUID `json:"session,omitzero"`
	// Can names what this relay's program knows besides the first messages.
	Can []string `json:"can,omitempty"`
}

// What a relay can do besides the first messages: it takes TypeTurnOn,
// TypeCommand, or TypeTerminal and what belongs to it.
const (
	CanTurnOn   = "turn_on"
	CanCommand  = "command"
	CanTerminal = "terminal"
)

// OnlyCommand is the Only of a host that takes no sessions: each command there
// is approved on its own (docs/spec-ssh-own-server.md).
const OnlyCommand = "command"

// HelloHost is a host of the relay's file, without its key.
type HelloHost struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Address string    `json:"address"` // as in the terms
	Off     bool      `json:"off,omitempty"`
	Only    string    `json:"only,omitempty"` // "" or OnlyCommand
}

// Open carries the terms, of a session, a TurnOn, a Command or a Terminal,
// exactly as the person approved them and the answer of the passkey as the
// browser gave it.
type Open struct {
	Terms  string          `json:"terms"`
	Answer json.RawMessage `json:"answer"`
}

// Run is one command.
type Run struct {
	Number  int    `json:"number"`
	Command string `json:"command"`
	Seconds int    `json:"seconds"`
}

// Result is what a command gave, so far or at its end.
type Result struct {
	Number int    `json:"number"`
	Stdout Output `json:"stdout"`
	Stderr Output `json:"stderr"`
	// Exit is nil while the command runs and when it has no exit code,
	// because it was stopped or its end is not known.
	Exit *int `json:"exit,omitempty"`
	// Stopped is "" for a command that ended by itself, or StoppedTime or
	// StoppedSession.
	Stopped string `json:"stopped,omitempty"`
}

// Why a command did not end by itself.
const (
	StoppedTime    = "time"    // its own limit
	StoppedSession = "session" // the session ended
)

// Output is the start of one output and, when it was cut, its end.
type Output struct {
	Head []byte `json:"head,omitempty"`
	Tail []byte `json:"tail,omitempty"`
	// Cut is how many bytes between the two were dropped.
	Cut int64 `json:"cut,omitempty"`
}

// ErrMessage is wrapped by every refusal of Decode.
var ErrMessage = errors.New("message refused")

// Encode writes a message.
func Encode(m Message) ([]byte, error) {
	m.V = Version
	return json.Marshal(m)
}

// Decode reads a message. Fields it does not know are ignored.
func Decode(data []byte) (Message, error) {
	var m Message
	if len(data) > MaxMessage {
		return m, fmt.Errorf("%w: too long", ErrMessage)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, fmt.Errorf("%w: not JSON", ErrMessage)
	}
	if m.V != Version {
		return m, fmt.Errorf("%w: version %d, this side speaks %d", ErrMessage, m.V, Version)
	}
	missing := false
	switch m.Type {
	case TypeHello:
		missing = m.Hello == nil || m.Hello.Relay == uuid.Nil || m.Hello.Boot == ""
	case TypeHostOff:
		missing = m.HostID == uuid.Nil
	case TypeNonce, TypeEnd, TypeEnded, TypeFailed:
		missing = m.Session == uuid.Nil
	case TypeOpen, TypeTurnOn, TypeCommand, TypeTerminal:
		missing = m.Session == uuid.Nil || m.Open == nil
	case TypeTurnedOn:
		missing = m.Session == uuid.Nil || m.HostID == uuid.Nil
	case TypeOpened:
		missing = m.Session == uuid.Nil || m.Until.IsZero()
	case TypeRun:
		missing = m.Session == uuid.Nil || m.Run == nil
	case TypeOutput, TypeResult:
		missing = m.Session == uuid.Nil || m.Result == nil
	case TypeInput, TypeScreen:
		missing = m.Session == uuid.Nil || len(m.Bytes) == 0
	case TypeTyped, TypeSeen:
		missing = m.Session == uuid.Nil
	case TypeSize:
		missing = m.Session == uuid.Nil || m.Size == nil || !m.Size.OK()
	default:
		return m, fmt.Errorf("%w: unknown type", ErrMessage)
	}
	if m.badPiece() {
		return m, fmt.Errorf("%w: a piece of %s is too long or out of place", ErrMessage, m.Type)
	}
	if missing {
		return m, fmt.Errorf("%w: a field of %s is missing", ErrMessage, m.Type)
	}
	return m, nil
}

// Writer keeps the first and the last KeepOutput bytes written to it.
type Writer struct {
	head, tail []byte
	total      int64
}

func (w *Writer) Write(p []byte) (int, error) {
	n := len(p)
	w.total += int64(n)
	if room := KeepOutput - len(w.head); room > 0 {
		k := min(room, len(p))
		w.head = append(w.head, p[:k]...)
		p = p[k:]
	}
	if len(p) >= KeepOutput {
		w.tail = append(w.tail[:0], p[len(p)-KeepOutput:]...)
		return n, nil
	}
	w.tail = append(w.tail, p...)
	if over := len(w.tail) - KeepOutput; over > 0 {
		w.tail = append(w.tail[:0], w.tail[over:]...)
	}
	return n, nil
}

// Output is a copy of what is kept now.
func (w *Writer) Output() Output {
	return Output{
		Head: append([]byte(nil), w.head...), Tail: append([]byte(nil), w.tail...),
		Cut: w.total - int64(len(w.head)) - int64(len(w.tail)),
	}
}
