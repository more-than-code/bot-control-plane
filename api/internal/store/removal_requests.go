package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Removal requests (api-v1 v1.101, spec docs/spec-removal-requests.md): an
// agent names hosts that are gone for good, and the person who asked removes
// the ticked ones on one console page. The request embeds RequestMeta;
// ProjectID is always uuid.Nil, since a request belongs to an org. The done
// state is RequestApproved.

const (
	// RemovalRequestTTL is how long a removal request can be approved (D4).
	RemovalRequestTTL = 24 * time.Hour
	// MaxRemovalItems is the most hosts in one request (D3).
	MaxRemovalItems = 20
	// RequestTypeRemoval is a removal request in the open-requests list.
	RequestTypeRemoval = "removal"
	// RemovalHost is the only item kind (D5).
	RemovalHost = "host"
)

// Removal item states.
const (
	RemovalProposed = "proposed"
	RemovalAlready  = "already"
	RemovalDone     = "done"
	RemovalSkipped  = "skipped"
	RemovalRefused  = "refused"
)

var (
	// ErrTooManyRemovalRequests is a create when the user already has
	// MaxOpenRequests open removal requests.
	ErrTooManyRemovalRequests = errors.New("too many open removal requests; finish or wait for the ones you have")
	// ErrHostHasDatabase is a removal of a host with a database in backups.
	ErrHostHasDatabase = errors.New("the host has database backups")
)

// RemovalItem is one host: its name when the request was made and, once
// approved, its result. ErrorCode and Message are set on a refused item.
type RemovalItem struct {
	Kind      string    `json:"kind"`
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	State     string    `json:"state"`
	ErrorCode string    `json:"error_code,omitempty"`
	Message   string    `json:"message,omitempty"`
}

// RemovalRequest is one stored removal request.
type RemovalRequest struct {
	RequestMeta
	OrgID uuid.UUID
	Items []RemovalItem
}

// RemovalRequestStore is the persistence of removal requests, and the
// removal itself. A request of a deleted org is missing.
type RemovalRequestStore interface {
	// CreateRemovalRequest stores a pending request. The pending, unexpired
	// request of in.UserID for the same org expires at in.CreatedAt.
	// in.UserID must have fewer than MaxOpenRequests other open removal
	// requests (ErrTooManyRemovalRequests). Rows RequestKeep past their
	// expiry are removed.
	CreateRemovalRequest(ctx context.Context, hash []byte, in RemovalRequest) error
	// GetRemovalRequest returns one request. An unknown hash is ErrNotFound.
	GetRemovalRequest(ctx context.Context, hash []byte) (RemovalRequest, error)
	// ApproveRemovalRequest writes the results of userID's pending request
	// and moves it to RequestApproved. Expiry is not checked: an approval
	// that started in time is recorded. Another user's request is
	// ErrNotFound; one no longer pending is ErrRequestUsed.
	ApproveRemovalRequest(ctx context.Context, hash []byte, userID uuid.UUID, items []RemovalItem, at time.Time) error
	// DeclineRemovalRequest marks a pending, unexpired request of userID
	// declined.
	DeclineRemovalRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error
	// HostsWithDatabases is which of hostIDs a live database in backups
	// lives on.
	HostsWithDatabases(ctx context.Context, hostIDs []uuid.UUID) (map[uuid.UUID]bool, error)
	// RemoveHost revokes a host if it is not revoked yet and archives it, in
	// one transaction that holds the host's row. revoked and archived say
	// what this call wrote; both are false for a host already archived.
	// ErrNotFound for an unknown host, ErrHostHasDatabase when a live
	// database in backups lives on it (nothing is written).
	RemoveHost(ctx context.Context, hostID uuid.UUID, at time.Time) (revoked, archived bool, err error)
}
