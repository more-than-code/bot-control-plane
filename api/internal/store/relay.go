package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Host sessions through an SSH relay (api-v1 v1.135, migration 0083, spec
// docs/spec-ssh-relay.md).

// States of a host session besides RequestPending, RequestDeclined and the
// computed RequestExpired.
const (
	HostSessionOpening = "opening"
	HostSessionOpen    = "open"
	HostSessionEnded   = "ended"
	HostSessionFailed  = "failed"
)

// States of a command.
const (
	HostCommandRunning = "running"
	HostCommandDone    = "done"    // it ended by itself, with an exit code
	HostCommandTimeout = "timeout" // its own time limit stopped it
	HostCommandStopped = "stopped" // it ended with the session
	HostCommandUnknown = "unknown" // no answer came: it may have run
)

// ErrTooManyHostCommands is a command past the most that AddHostCommand was given.
var ErrTooManyHostCommands = errors.New("this session has run as many commands as one session may")

// Relay is the one SSH relay of an organization.
type Relay struct {
	ID    uuid.UUID
	OrgID uuid.UUID
	// The server that may connect as this relay.
	GoogleProject, ServerID, ServiceAccount string
	KeyVersion                              string // of the signing key in Google Cloud KMS
	CAKey                                   string // its public half, as SSH writes it
	Address                                 string
	CreatedAt, UpdatedAt                    time.Time
	LastSeenAt                              *time.Time
	// ProvenAt is when its server first connected, nil for a draft.
	ProvenAt *time.Time
	// SetBy made it in the Google project it has now, nil once the account is
	// gone. The two texts are read with the row.
	SetBy                 *uuid.UUID
	SetByName, SetByEmail string
	Hosts                 []RelayHost // by name
}

// SameServer reports whether both name the same server in Google, as its token
// tells it.
func (r Relay) SameServer(o Relay) bool {
	return r.ServerID == o.ServerID && r.GoogleProject == o.GoogleProject && r.ServiceAccount == o.ServiceAccount
}

// LeftRelay is a relay that someone else than the organization's owner of now
// set up.
type LeftRelay struct {
	RelayID, OrgID uuid.UUID
	OrgName        string
	SetBy          *uuid.UUID // nil once the account is gone
	Email          string
	UpdatedAt      time.Time // of the relay's setup
}

// LeftHost is a host that is no longer its organization's relay's and still
// needs the removal block (api-v1 v1.158, migration 0095).
type LeftHost struct {
	HostID uuid.UUID
	Name   string // read with the row
	LeftAt time.Time
}

// RelayHost is one host that was set up for a relay.
type RelayHost struct {
	HostID      uuid.UUID
	Address     string
	Port        int
	HostKey     string
	LastLoginAt *time.Time
	OffAt       *time.Time
	OffBy       *uuid.UUID
	HostName    string // read with the row
	// TurnOn, for PutRelay, turns a host on that was turned off.
	TurnOn bool
}

// Host is the relay's entry for a host.
func (r Relay) Host(id uuid.UUID) (RelayHost, bool) {
	for _, h := range r.Hosts {
		if h.HostID == id {
			return h, true
		}
	}
	return RelayHost{}, false
}

// HostSession is one request for commands on one host, and the session.
type HostSession struct {
	ID      uuid.UUID
	Hash    []byte
	OrgID   uuid.UUID
	HostID  uuid.UUID
	UserID  *uuid.UUID // nil once the account is gone
	Via     string     // console or mcp
	GrantID *uuid.UUID // the agent's connection, nil once it is gone
	KeyHash []byte
	Reason  string
	Minutes int
	State   string
	Failure string // of a failed one
	// Passkey is the fingerprint of the passkey that approved it.
	Passkey    string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	AnsweredAt *time.Time
	OpenedAt   *time.Time
	EndsAt     *time.Time
	EndedAt    *time.Time
	EndedBy    *uuid.UUID
	EndReason  string
	// The rest is read with the row.
	HostName            string
	UserName, UserEmail string
	ClientName          string
	ConnectedAt         *time.Time
	LastUsedAt          *time.Time
	GrantRevoked        bool // also when the connection is gone
}

// Terminal reports whether the person asked for it in the console, to type in
// it themselves (api-v1 v1.155). Anything else is an agent's.
func (s HostSession) Terminal() bool { return s.Via == "console" }

// Kind is agent or terminal.
func (s HostSession) Kind() string {
	if s.Terminal() {
		return "terminal"
	}
	return "agent"
}

// Active reports whether the session is opening or open.
func (s HostSession) Active() bool {
	return s.State == HostSessionOpening || s.State == HostSessionOpen
}

// StateAt is the session's state at a time.
func (s HostSession) StateAt(at time.Time) string {
	if s.State == RequestPending && (!at.Before(s.ExpiresAt) || s.Via == "mcp" && s.GrantRevoked) {
		return RequestExpired
	}
	return s.State
}

// OpenErr is nil for a request that can be answered at at.
func (s HostSession) OpenErr(at time.Time) error {
	return requestOpenErr(s.StateAt(at))
}

// HostOutput is one masked output of a command: its start and, when it was
// cut, its end and how many bytes between the two are missing.
type HostOutput struct {
	Head, Tail string
	Cut        int64
}

// HostCommand is one command of a session. Its texts are empty once they are
// older than the log is kept.
type HostCommand struct {
	Number         int
	Command        string
	Seconds        int
	State          string
	Exit           *int
	Stdout, Stderr HostOutput
	StartedAt      time.Time
	ChangedAt      time.Time // its state or its output
	FinishedAt     *time.Time
}

// RelayStore keeps the relays, the sessions and their commands.
type RelayStore interface {
	// PutRelay sets the relay of in.OrgID with its hosts, which replace the
	// ones it had. The id, the creation time, the last logins and which hosts
	// are off stay, except where TurnOn is set. A host that is not a live one
	// of the organization is ErrNotFound; a server id that another relay has
	// proven is ErrConflict. Another server makes the relay a draft again, and
	// SetBy counts only for a new relay and with another Google project. The
	// hosts it had and has no more are left hosts from in.UpdatedAt.
	PutRelay(ctx context.Context, in Relay) (Relay, error)
	GetRelay(ctx context.Context, orgID uuid.UUID) (Relay, error)
	// RelaysByServer is every relay, proven or a draft, that names the server,
	// without the hosts.
	RelaysByServer(ctx context.Context, serverID string) ([]Relay, error)
	// ProveRelay notes that the relay's server connected. The other relays that
	// name it were drafts: they are deleted and returned, and their hosts are
	// left hosts from at. It is ErrNotFound when
	// the relay has another server by now, and ErrConflict when another one has
	// proven this server.
	ProveRelay(ctx context.Context, id uuid.UUID, serverID string, at time.Time) ([]Relay, error)
	// ListLeftRelays is the relays of the organizations userID owns that
	// someone else set up, ordered by id.
	ListLeftRelays(ctx context.Context, userID uuid.UUID) ([]LeftRelay, error)
	// DeleteRelay deletes it. Its hosts are left hosts from at.
	DeleteRelay(ctx context.Context, orgID uuid.UUID, at time.Time) error
	// ListLeftHosts is the organization's left hosts, oldest first, without
	// those that are its relay's again.
	ListLeftHosts(ctx context.Context, orgID uuid.UUID) ([]LeftHost, error)
	// ForgetLeftHosts takes those off the list that left at exactly their
	// LeftAt, and returns their ids.
	ForgetLeftHosts(ctx context.Context, orgID uuid.UUID, hosts []LeftHost) ([]uuid.UUID, error)
	SetRelaySeen(ctx context.Context, id uuid.UUID, at time.Time) error
	// TurnOffRelayHost refuses sessions on the host from now on. A host that is
	// not set up is ErrNotFound. Each call leaves a later OffAt than the one
	// before, also for a host that is off already, so that TurnOnRelayHost
	// notices it.
	TurnOffRelayHost(ctx context.Context, hostID, userID uuid.UUID, at time.Time) error
	// TurnOnRelayHost lets sessions on the relay's host again if its OffAt is
	// still offAt (nil: only the relay had it off). Otherwise it is ErrConflict.
	TurnOnRelayHost(ctx context.Context, relayID, hostID uuid.UUID, offAt *time.Time) error

	// CreateHostSession stores a pending request. An earlier pending one of the
	// same connection and host expires.
	CreateHostSession(ctx context.Context, in HostSession) error
	GetHostSession(ctx context.Context, hash []byte) (HostSession, error)
	HostSessionByID(ctx context.Context, id uuid.UUID) (HostSession, error)
	// ListHostSessions is a host's newest sessions, newest first, without the
	// requests nobody approved.
	ListHostSessions(ctx context.Context, hostID uuid.UUID, limit int) ([]HostSession, error)
	// ListActiveHostSessions is every session that is opening or open.
	ListActiveHostSessions(ctx context.Context) ([]HostSession, error)
	// StartHostSession turns userID's pending request into an opening session.
	// ErrRequestUsed and ErrRequestExpired as for the requests, ErrConflict
	// while the organization has another active session, ErrNotFound for
	// someone else's.
	StartHostSession(ctx context.Context, id, userID uuid.UUID, at time.Time) error
	DeclineHostSession(ctx context.Context, id, userID uuid.UUID, at time.Time) error
	// HostSessionOpened, FailHostSession and EndHostSession are ErrNotFound for
	// a session in another state: opening, opening, and opening or open.
	// Opening one is also the host's last login. Ending one leaves the command
	// that still runs as HostCommandUnknown.
	HostSessionOpened(ctx context.Context, id uuid.UUID, passkey string, at, ends time.Time) error
	FailHostSession(ctx context.Context, id uuid.UUID, failure string) error
	EndHostSession(ctx context.Context, id uuid.UUID, by *uuid.UUID, why string, at time.Time) error

	// AddHostCommand stores a running command and gives it the next number. A
	// session that is not open is ErrState, one that runs a command
	// ErrConflict.
	AddHostCommand(ctx context.Context, sessionID uuid.UUID, command string, seconds, most int, at time.Time) (int, error)
	// SetHostCommandOutput replaces the outputs of a running command, and
	// FinishHostCommand also ends it. Any other command is ErrNotFound.
	SetHostCommandOutput(ctx context.Context, sessionID uuid.UUID, number int, stdout, stderr HostOutput, at time.Time) error
	FinishHostCommand(ctx context.Context, sessionID uuid.UUID, in HostCommand) error
	// GetHostCommand is one command of the session; number 0 is the newest.
	GetHostCommand(ctx context.Context, sessionID uuid.UUID, number int) (HostCommand, error)
	// ListHostCommands is the session's commands that changed at since or later,
	// in the order of the changes; the zero time is all of them. It stops
	// before the texts are over maxBytes, but not before the second command,
	// and then says that there is more.
	ListHostCommands(ctx context.Context, sessionID uuid.UUID, since time.Time, maxBytes int) (list []HostCommand, more bool, err error)
	// ForgetHostCommands empties the texts of the commands started before
	// before.
	ForgetHostCommands(ctx context.Context, before time.Time) error
}
