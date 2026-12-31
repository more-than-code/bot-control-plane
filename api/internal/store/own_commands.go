package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
)

// Single approved commands on the server that runs Deploybot itself (api-v1
// v1.145, migration 0087, docs/spec-ssh-own-server.md).

// States of a command besides RequestPending, RequestDeclined, RequestWithdrawn
// and the computed RequestExpired.
const (
	OwnCommandRunning = "running" // approved; no answer yet
	OwnCommandHeld    = "held"    // it ended, and its output waits for the person
	OwnCommandUnknown = "unknown" // no answer came: it may have run
	OwnCommandSent    = "sent"    // the person gave the output to the agent
	OwnCommandDeleted = "deleted" // or deleted it
	OwnCommandFailed  = "failed"  // it never started
)

// ErrCommandUndecided is a new command while the person has not decided about
// the output of the one before.
var ErrCommandUndecided = errors.New("the command before this one still waits for the person")

// OwnCommand is one request and what became of it.
type OwnCommand struct {
	ID      uuid.UUID
	Hash    []byte // of the id in the link
	OrgID   uuid.UUID
	HostID  uuid.UUID
	UserID  *uuid.UUID // nil once the account is gone
	GrantID *uuid.UUID // the agent's connection, nil once it is gone
	KeyHash []byte
	Reason  string
	Seconds int
	Network bool
	// Content is the sealed command, with its output while there is one. It is
	// nil once both are forgotten.
	Content *seal.Sealed
	State   string
	Failure string // of a failed one
	// Passkey is the fingerprint of the passkey that approved it.
	Passkey    string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	AnsweredAt *time.Time
	StartedAt  *time.Time // the host said that it runs
	EndedAt    *time.Time // its answer came, or none did
	DecidedAt  *time.Time
	Stopped    bool // on purpose, by StopOwnCommand
	// The rest is read with the row.
	HostName            string
	UserName, UserEmail string
	ClientName          string
	ConnectedAt         *time.Time
	LastUsedAt          *time.Time
	GrantRevoked        bool // also when the connection is gone
}

// Undecided reports whether the person has still to decide about it.
func (c OwnCommand) Undecided() bool {
	return c.State == OwnCommandRunning || c.State == OwnCommandHeld || c.State == OwnCommandUnknown
}

// MayRun reports whether it may still run although nobody stopped it.
func (c OwnCommand) MayRun() bool {
	return !c.Stopped && (c.State == OwnCommandRunning || c.State == OwnCommandUnknown)
}

// StateAt is the command's state at a time.
func (c OwnCommand) StateAt(at time.Time) string {
	if c.State == RequestPending && (!at.Before(c.ExpiresAt) || c.GrantRevoked) {
		return RequestExpired
	}
	return c.State
}

// OpenErr is nil for a request that can be answered at at.
func (c OwnCommand) OpenErr(at time.Time) error { return requestOpenErr(c.StateAt(at)) }

// OwnCommandStore keeps them. A method that changes a command in another state
// than the ones it names is ErrNotFound.
type OwnCommandStore interface {
	// CreateOwnCommand stores a pending request. An earlier pending one of the
	// same connection expires. While a command of the host is undecided it is
	// ErrCommandUndecided.
	CreateOwnCommand(ctx context.Context, in OwnCommand) error
	GetOwnCommand(ctx context.Context, hash []byte) (OwnCommand, error)
	OwnCommandByID(ctx context.Context, id uuid.UUID) (OwnCommand, error)
	// ListOwnCommands is a host's newest commands, newest first, without the
	// requests nobody approved and without their content.
	ListOwnCommands(ctx context.Context, hostID uuid.UUID, limit int) ([]OwnCommand, error)
	// ListUndecidedOwnCommands is every command that is undecided, oldest first,
	// without its content.
	ListUndecidedOwnCommands(ctx context.Context) ([]OwnCommand, error)
	// StartOwnCommand turns userID's pending request into a running command.
	// ErrRequestUsed, ErrRequestExpired and ErrRequestWithdrawn as for the
	// requests, ErrCommandUndecided as above, ErrNotFound for someone else's.
	StartOwnCommand(ctx context.Context, id, userID uuid.UUID, at time.Time) error
	DeclineOwnCommand(ctx context.Context, id, userID uuid.UUID, at time.Time) error
	// OwnCommandStarted keeps which passkey the host accepted, once, for a
	// running command. It is also the host's last login.
	OwnCommandStarted(ctx context.Context, id uuid.UUID, passkey string, at time.Time) error
	// FailOwnCommand ends a running command that never started.
	FailOwnCommand(ctx context.Context, id uuid.UUID, failure string, at time.Time) error
	// HoldOwnCommand keeps the output of a running or unknown command with it.
	HoldOwnCommand(ctx context.Context, id uuid.UUID, content seal.Sealed, at time.Time) error
	// LoseOwnCommand is for a running command whose answer will not come.
	LoseOwnCommand(ctx context.Context, id uuid.UUID, at time.Time) error
	// StopOwnCommand marks a running or unknown command, once, as stopped on
	// purpose. It is unknown from then on.
	StopOwnCommand(ctx context.Context, id uuid.UUID, at time.Time) error
	// SendOwnCommand gives the agent the output of a held command, or that
	// nothing is known of an unknown one. from is the state the person saw.
	SendOwnCommand(ctx context.Context, id uuid.UUID, from string, at time.Time) error
	// DeleteOwnCommand forgets the output of a held or unknown command. content
	// is what stays, nil for nothing.
	DeleteOwnCommand(ctx context.Context, id uuid.UUID, content *seal.Sealed, at time.Time) error
	// ForgetOwnCommands forgets the content of the commands asked for before
	// before that are not undecided.
	ForgetOwnCommands(ctx context.Context, before time.Time) error
}
