package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Passkeys (api-v1 v1.81, spec docs/spec-secret-reveal.md, migration 0049).
// A passkey never signs anyone in: it confirms a console session before a
// saved secret value is shown again. Fallback mode: a person who lost every
// passkey asks for their removal, which takes effect after PasskeyRemovalHold.

// MaxPasskeys is how many passkeys one user may hold.
const MaxPasskeys = 10

// PasskeyRemovalHold is how long a removal without a passkey check waits (D10).
const PasskeyRemovalHold = 24 * time.Hour

// Passkey is one stored WebAuthn credential.
type Passkey struct {
	ID             uuid.UUID
	UserID         uuid.UUID
	CredentialID   []byte
	PublicKey      []byte
	SignCount      int64
	Transports     []string
	BackupEligible bool
	BackedUp       bool
	Name           string
	CreatedAt      time.Time
	LastUsedAt     *time.Time
}

// PasskeyRemoval is a pending removal of all of a user's passkeys.
type PasskeyRemoval struct {
	UserID      uuid.UUID
	RequestedAt time.Time
	EffectiveAt time.Time
}

// AppliedPasskeyRemoval is a removal that took effect, with the passkeys it deleted.
type AppliedPasskeyRemoval struct {
	UserID   uuid.UUID
	Passkeys []Passkey
}

// PasskeyStore keeps passkeys, pending removals and the reads the passkey
// and reveal-again routes need.
type PasskeyStore interface {
	// ListPasskeys is the user's passkeys, oldest first.
	ListPasskeys(ctx context.Context, userID uuid.UUID) ([]Passkey, error)
	// CreatePasskey stores p with a new id. A credential id already stored
	// (for anyone) or a user who already holds MaxPasskeys is ErrConflict.
	CreatePasskey(ctx context.Context, p Passkey) (Passkey, error)
	// DeletePasskey deletes one of the user's passkeys and returns it.
	// Another user's id is ErrNotFound.
	DeletePasskey(ctx context.Context, userID, id uuid.UUID) (Passkey, error)
	// TouchPasskey records a successful check: the new sign count, the
	// backed-up flag and the time. A missing passkey is ErrNotFound.
	TouchPasskey(ctx context.Context, id uuid.UUID, signCount int64, backedUp bool, at time.Time) error

	// RequestPasskeyRemoval starts the removal of all the user's passkeys,
	// effective PasskeyRemovalHold after at, or ProtectedRemovalHold for a
	// person who can change a protected project. A pending removal is returned
	// as it is: a second call does not move the time. created is true only
	// when this call made the request (the caller audits on it).
	RequestPasskeyRemoval(ctx context.Context, userID uuid.UUID, at time.Time) (rm PasskeyRemoval, created bool, err error)
	// GetPasskeyRemoval is the user's pending removal, or ErrNotFound. Its
	// EffectiveAt is ProtectedRemovalHold after the request once they can
	// change a protected project, also when that came after the request.
	GetPasskeyRemoval(ctx context.Context, userID uuid.UUID) (PasskeyRemoval, error)
	// CancelPasskeyRemoval deletes the user's pending removal; none is ErrNotFound.
	CancelPasskeyRemoval(ctx context.Context, userID uuid.UUID) error
	// ApplyPasskeyRemovals carries out every removal due at at (only the
	// given user's when userID is not nil): it deletes the request and the
	// user's passkeys in one transaction and returns what it deleted.
	ApplyPasskeyRemovals(ctx context.Context, at time.Time, userID *uuid.UUID) ([]AppliedPasskeyRemoval, error)

	// ListPasskeyAudit is the user's own audit rows whose action starts with
	// "passkey." at or after since, newest first, at most limit.
	ListPasskeyAudit(ctx context.Context, userID uuid.UUID, since time.Time, limit int) ([]AuditEntry, error)
	// DeleteConsoleSessions deletes every console session of the user and
	// returns their ids. Other session kinds are kept.
	DeleteConsoleSessions(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)
	// ReadEnvSecret returns the sealed material of a secret key with a
	// value, changing nothing (reveal again). A missing project, set or key
	// is ErrNotFound; a plain or needs_value key is ErrConflict.
	ReadEnvSecret(ctx context.Context, projectID uuid.UUID, set, key string) (EnvMaterial, error)
}
