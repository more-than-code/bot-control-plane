package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Protected projects (api-v1 v1.103, migration 0063). A change to one needs
// a passkey check in the console, or for an agent an unlock its person
// approved (docs/spec-protected-projects.md).
const (
	// UnlockRequestTTL is how long an unlock request can be answered.
	UnlockRequestTTL = time.Hour
	// UnlockFor is how long an approved unlock lasts. It is never extended.
	UnlockFor = 30 * time.Minute
	// ProtectedRemovalHold replaces PasskeyRemovalHold for a person who can
	// change a protected project (Q4, Joe 2026-12-26).
	ProtectedRemovalHold = 7 * 24 * time.Hour
)

// UnlockEnded is an approved unlock that is over. It is computed, never stored.
const UnlockEnded = "ended"

// UnlockRequest is one agent connection asking to change one protected project.
type UnlockRequest struct {
	RequestMeta
	// Hash is the stored SHA-256 of the request id.
	Hash    []byte
	GrantID uuid.UUID
	// ClientName, ConnectedAt and LastUsedAt describe the connection;
	// GrantRevoked is true once the person removed it.
	ClientName   string
	ConnectedAt  time.Time
	LastUsedAt   *time.Time
	GrantRevoked bool
	// UnlockUntil is set by the approval; EndedAt when it ended before that.
	UnlockUntil *time.Time
	EndedAt     *time.Time
}

// StateAt is the request's state at a time. A connection that was removed
// can neither be unlocked nor stay unlocked.
func (r UnlockRequest) StateAt(at time.Time) string {
	switch {
	case r.State == RequestApproved && (r.GrantRevoked || r.EndedAt != nil || r.UnlockUntil == nil || !at.Before(*r.UnlockUntil)):
		return UnlockEnded
	case r.State == RequestPending && r.GrantRevoked:
		return RequestExpired
	}
	return r.RequestMeta.StateAt(at)
}

// OpenErr is nil for a request that can be answered at at.
func (r UnlockRequest) OpenErr(at time.Time) error {
	switch r.StateAt(at) {
	case RequestPending:
		return nil
	case RequestExpired:
		return ErrRequestExpired
	default:
		return ErrRequestUsed
	}
}

// ProtectionRevokes counts what turning protection on revokes (D15).
type ProtectionRevokes struct {
	Invites    int `json:"invites"`
	JoinTokens int `json:"join_tokens"`
}

// ProtectionChange is the result of SetProjectProtected.
type ProtectionChange struct {
	// Changed is false when the project already was as asked; nothing was written.
	Changed bool
	Revoked ProtectionRevokes
	// Ended is the unlock the change ended, if one was open.
	Ended *UnlockRequest
}

// ProjectChanger is someone who can change a project: its owner and admins,
// its organization's owner and admins, and a viewer with a run, stop,
// restart or deploy permission on one of its entries.
type ProjectChanger struct {
	UserID uuid.UUID
	Email  string
	Name   string
	// Role is the project membership role, "" when they reach it by the organization.
	Role string
	// OrgRole is "owner" or "admin", "" otherwise.
	OrgRole    string
	HasPasskey bool
}

// Owner reports whether this person may turn protection on and off.
func (c ProjectChanger) Owner() bool { return c.Role == "owner" || c.OrgRole == "owner" }

// ErrTooManyUnlockRequests is a create when the user already has
// MaxOpenRequests pending unlock requests.
var ErrTooManyUnlockRequests = errors.New("too many open unlock requests; finish or wait for the ones you have")

// ProtectionStore is the persistence of protection and unlocks.
type ProtectionStore interface {
	// SetProjectProtected switches the flag and ends the project's open
	// unlock. Turning it on also revokes the project's open invites and the
	// open join tokens that grant it, and voids every confirmation waiting
	// for it. All in one transaction. A missing project is ErrNotFound.
	SetProjectProtected(ctx context.Context, projectID uuid.UUID, on bool, at time.Time) (ProtectionChange, error)
	// CountProtectionRevokes is what turning protection on would revoke at at.
	CountProtectionRevokes(ctx context.Context, projectID uuid.UUID, at time.Time) (ProtectionRevokes, error)
	// HostProtectedProjects is the protected projects with deploy access to the host.
	HostProtectedProjects(ctx context.Context, hostID uuid.UUID) ([]uuid.UUID, error)
	// OrgHasProtectedProject reports whether a live project of the org is protected.
	OrgHasProtectedProject(ctx context.Context, orgID uuid.UUID) (bool, error)
	// ListChangeableProtected is the protected projects the user can change, by id.
	ListChangeableProtected(ctx context.Context, userID uuid.UUID) ([]Project, error)
	// ListProjectChangers is everyone who can change the project, by email.
	ListProjectChangers(ctx context.Context, projectID uuid.UUID) ([]ProjectChanger, error)
	// FindProject is the live project with the slug in the organization with
	// the unique name, or, when that organization has none, its slug.
	FindProject(ctx context.Context, orgName, slug string) (Project, error)

	// CreateUnlockRequest stores a pending request under its id hash. An
	// earlier pending one of the same connection for the project expires. A
	// project that is missing is ErrNotFound, one that is not protected
	// ErrConflict, and MaxOpenRequests pending ones ErrTooManyUnlockRequests.
	CreateUnlockRequest(ctx context.Context, hash []byte, in UnlockRequest) error
	GetUnlockRequest(ctx context.Context, hash []byte) (UnlockRequest, error)
	// ApproveUnlockRequest unlocks the project for the request's connection
	// from at for UnlockFor, and ends the unlock that was open. Someone
	// else's request is ErrNotFound; one that cannot be answered is OpenErr;
	// a project no longer protected is ErrConflict.
	ApproveUnlockRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) (UnlockRequest, error)
	DeclineUnlockRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error
	// OpenUnlock is the project's unlock that is open at at, or ErrNotFound.
	OpenUnlock(ctx context.Context, projectID uuid.UUID, at time.Time) (UnlockRequest, error)
	// EndUnlock ends the project's open unlock and returns it, or ErrNotFound.
	EndUnlock(ctx context.Context, projectID uuid.UUID, at time.Time) (UnlockRequest, error)
	// EndUserUnlocks ends every open unlock of the user and returns them.
	EndUserUnlocks(ctx context.Context, userID uuid.UUID, at time.Time) ([]UnlockRequest, error)

	// ListProtectionAudit is the allowed audit rows with one of the actions
	// at or after since, in projects the user owns (or whose organization
	// they own), newest first, at most limit.
	ListProtectionAudit(ctx context.Context, userID uuid.UUID, actions []string, since time.Time, limit int) ([]AuditEntry, error)
}
