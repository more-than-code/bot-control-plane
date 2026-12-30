package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Host approval requests (api-v1 v1.104, spec
// docs/spec-host-approval-requests.md): an agent names the enrol codes its
// machines printed, and the person who asked approves the ticked ones on one
// console page. The request embeds RequestMeta; ProjectID is always uuid.Nil,
// since a request belongs to an org. The done state is RequestApproved.

const (
	// HostApprovalWait is how long after it first asked a listed machine may
	// be approved (D3). It counts from the enrol request's CreatedAt, so
	// listing a machine again never moves it further.
	HostApprovalWait = 60 * time.Minute
	// MaxHostApprovalItems is the most machines in one request (D5).
	MaxHostApprovalItems = 20
	// RequestTypeHostApproval is a host approval request in the
	// open-requests list.
	RequestTypeHostApproval = "host_approval"
)

// Host approval item states. HostApprovalEnrolled is read from the enrol
// request and never stored.
const (
	HostApprovalWaiting  = "waiting"
	HostApprovalAlready  = "already"
	HostApprovalApproved = "approved"
	HostApprovalEnrolled = "enrolled"
	HostApprovalSkipped  = "skipped"
	HostApprovalRefused  = "refused"
)

var (
	// ErrTooManyHostApprovals is a create when the user already has
	// MaxOpenRequests open host approval requests.
	ErrTooManyHostApprovals = errors.New("too many open host approval requests; finish or wait for the ones you have")
	// ErrHostApprovalOpen is a create while the user has an open request for
	// the same org. It is not replaced: the new list would hold other
	// machines behind the same heading.
	ErrHostApprovalOpen = errors.New("a host approval request for this organization is already waiting; approve or decline it first")
)

// HostApprovalItem is one machine: its enrol code, the enrol request it is
// approved by, and the result. ErrorCode and Message are set on a refused
// item.
type HostApprovalItem struct {
	Code      string    `json:"code"`
	EnrollID  uuid.UUID `json:"enroll_id"`
	State     string    `json:"state"`
	ErrorCode string    `json:"error_code,omitempty"`
	Message   string    `json:"message,omitempty"`
}

// HostApprovalRequest is one stored host approval request. Grants are what the
// agent proposed and, once approved, what was approved. ClientName and
// ClientHost name the connection that asked, empty when it was the console.
type HostApprovalRequest struct {
	RequestMeta
	OrgID      uuid.UUID
	Grants     []TokenGrant
	ClientName string
	ClientHost string
	Items      []HostApprovalItem
}

// HostApprovalBlock is why a listed machine cannot be approved; the zero
// value is that it can.
type HostApprovalBlock struct{ Code, Message string }

// Why a machine cannot be approved: error_code of a refused item and
// reason_code on the page.
const (
	HostApprovalExpired = "expired"
	HostApprovalDenied  = "denied"
	HostApprovalTaken   = "approved_elsewhere"
)

var hostApprovalExpired = HostApprovalBlock{HostApprovalExpired, "the enrol request expired; run the enrol command on that machine again"}

// HostApprovalCheck is what holds for the enrol request r of a listed
// machine at at. found is false when the row is gone, which happens only
// after it expired.
func HostApprovalCheck(r EnrollRequest, found bool, orgID uuid.UUID, at time.Time) HostApprovalBlock {
	if !found {
		return hostApprovalExpired
	}
	switch EnrollRequestStatus(r, at) {
	case EnrollPending:
		return HostApprovalBlock{}
	case EnrollDenied:
		return HostApprovalBlock{HostApprovalDenied, "the enrol request was denied"}
	case EnrollExpired:
		return hostApprovalExpired
	}
	if r.OrgID != nil && *r.OrgID == orgID {
		return HostApprovalBlock{HostApprovalAlready, "already approved into this organization"}
	}
	return HostApprovalBlock{HostApprovalTaken, "the enrol request was already approved into another organization; if that was not you, run install.sh remove on that machine and enrol again"}
}

// Settle records on a waiting item what an approval did with it.
func (it *HostApprovalItem) Settle(ticked bool, block HostApprovalBlock) {
	switch {
	case !ticked:
		it.State = HostApprovalSkipped
	case block.Code == "":
		it.State = HostApprovalApproved
	case block.Code == HostApprovalAlready:
		it.State = HostApprovalAlready
	default:
		it.State, it.ErrorCode, it.Message = HostApprovalRefused, block.Code, block.Message
	}
}

// HostApprovalStore is the persistence of host approval requests. A request
// of a deleted org is missing.
type HostApprovalStore interface {
	// CreateHostApproval stores a pending request and returns it. Each
	// waiting item's enrol request, which must still be pending and unexpired
	// at in.CreatedAt (ErrState), may then be approved until HostApprovalWait
	// after it was created, and the request expires with the last of them:
	// in.ExpiresAt is ignored. An open request of in.UserID for the same org
	// is ErrHostApprovalOpen, MaxOpenRequests others ErrTooManyHostApprovals.
	CreateHostApproval(ctx context.Context, hash []byte, in HostApprovalRequest) (HostApprovalRequest, error)
	// GetHostApproval returns one request. An unknown hash is ErrNotFound.
	GetHostApproval(ctx context.Context, hash []byte) (HostApprovalRequest, error)
	// ApproveHostApproval approves the waiting items named by codes into the
	// request's org with grants, as userID, and ends the request, in one
	// transaction. Each machine is checked again: one that can no longer be
	// approved is refused and the others go on; items not named are skipped.
	// Another user's request, or a grant whose project is not a live project
	// of the org, is ErrNotFound; a request no longer open is
	// ErrRequestUsed or ErrRequestExpired.
	ApproveHostApproval(ctx context.Context, hash []byte, userID uuid.UUID, codes []string, grants []TokenGrant, at time.Time) (HostApprovalRequest, error)
	// DeclineHostApproval marks a pending, unexpired request of userID
	// declined. Its machines stay as they are.
	DeclineHostApproval(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error
	// EnrollRequestByID returns the enrol request with that id, or ErrNotFound.
	EnrollRequestByID(ctx context.Context, id uuid.UUID) (EnrollRequest, error)
	// HostApprovalOf returns the hash of the request that approved the enrol
	// request, or ErrNotFound when it was approved through its own link.
	HostApprovalOf(ctx context.Context, enrollID uuid.UUID) ([]byte, error)
	// DeleteOldHostApprovals deletes requests that ended or expired before
	// the cutoff.
	DeleteOldHostApprovals(ctx context.Context, before time.Time) error
}
