package store

import (
	"context"
	"net/netip"
	"time"

	"github.com/google/uuid"
)

// Enrol request states (api-v1 v1.70). Stored rows are pending, approved,
// denied or consumed; expired is derived (EnrollRequestStatus).
const (
	EnrollPending  = "pending"
	EnrollApproved = "approved"
	EnrollDenied   = "denied"
	EnrollExpired  = "expired"
	EnrollConsumed = "consumed"
)

// EnrollCollectGrace is how long an approved request stays collectable past
// its expiry (spec-host-enroll-approve, Limits and expiry).
const EnrollCollectGrace = 5 * time.Minute

// EnrollRequest is a host asking to be enrolled by approval (api-v1 v1.70).
// Hash is the SHA-256 of the host-made request secret, which is never stored.
type EnrollRequest struct {
	ID           uuid.UUID    `json:"-"`
	Hash         []byte       `json:"-"`
	UserCode     string       `json:"user_code"`
	Hostname     string       `json:"hostname"`
	OS           string       `json:"os"`
	Arch         string       `json:"arch"`
	AgentVersion string       `json:"agent_version"`
	AlwaysOn     bool         `json:"always_on"`
	RemoteAddr   string       `json:"remote_addr"`
	CreatedAt    time.Time    `json:"created_at"`
	ExpiresAt    time.Time    `json:"expires_at"`
	Status       string       `json:"status"`
	DecidedBy    *uuid.UUID   `json:"-"`
	DecidedAt    *time.Time   `json:"-"`
	OrgID        *uuid.UUID   `json:"org_id"`
	Name         *string      `json:"name"`
	Grants       []TokenGrant `json:"grants"`
	HostID       *uuid.UUID   `json:"host_id"`
}

// EnrollRequestStatus is r's state at now: a pending request past its
// expiry, or an approved one past expiry plus EnrollCollectGrace, is expired.
func EnrollRequestStatus(r EnrollRequest, now time.Time) string {
	switch r.Status {
	case EnrollPending:
		if !now.Before(r.ExpiresAt) {
			return EnrollExpired
		}
	case EnrollApproved:
		if !now.Before(r.ExpiresAt.Add(EnrollCollectGrace)) {
			return EnrollExpired
		}
	}
	return r.Status
}

// EnrollApproval is what an org owner or admin chose on the approval page.
type EnrollApproval struct {
	OrgID  uuid.UUID
	Name   *string
	Grants []TokenGrant
	By     uuid.UUID
}

// EnrollRequestStore is the persistence of enrol requests (api-v1 v1.70).
type EnrollRequestStore interface {
	// OpenEnrollRequest returns the request whose hash is in.Hash, or, when
	// none exists, inserts in (status pending) and returns it with created
	// true. A user code already taken is ErrConflict; the caller retries
	// with a new code.
	OpenEnrollRequest(ctx context.Context, in EnrollRequest) (EnrollRequest, bool, error)
	// EnrollRequestByHash returns the request with that secret hash, or
	// ErrNotFound.
	EnrollRequestByHash(ctx context.Context, hash []byte) (EnrollRequest, error)
	// CountEnrollRequests is the number of requests created at or after
	// since from addr's rate group (EnrollRateGroup), and the number pending
	// and unexpired at now in all.
	CountEnrollRequests(ctx context.Context, addr string, since, now time.Time) (fromAddr, pending int, err error)
	// EnrollRequestByCode returns the request with that user code
	// (XXXX-XXXX), or ErrNotFound.
	EnrollRequestByCode(ctx context.Context, code string) (EnrollRequest, error)
	// ApproveEnrollRequest stores the approval on a request pending and
	// unexpired at at. Unknown is ErrNotFound; any other state ErrState. A
	// grant whose project is not a live project of the org is ErrNotFound,
	// and then nothing is approved.
	ApproveEnrollRequest(ctx context.Context, code string, in EnrollApproval, at time.Time) (EnrollRequest, error)
	// DenyEnrollRequest denies a request pending and unexpired at at.
	// Errors as for ApproveEnrollRequest.
	DenyEnrollRequest(ctx context.Context, code string, by uuid.UUID, at time.Time) error
	// ConsumeEnrollRequest creates the host and credential for an approved
	// request, collectable at at, in the transaction that marks it consumed,
	// with the same rules as ConsumeJoinToken: the name (the approval's, else
	// the request's hostname) unique among the org's live hosts, each
	// grant dropped if its project is gone. A missing or uncollectable request, a
	// deleted org, or an approver no longer the org's owner or admin is
	// ErrUnauthorized. Host facts other than the name come from in.
	ConsumeEnrollRequest(ctx context.Context, hash []byte, in EnrollInput, credentialID uuid.UUID, credentialHash []byte, at time.Time) (Host, EnrollRequest, error)
	// DeleteOldEnrollRequests deletes requests that expired, were denied or
	// were consumed before the cutoff.
	DeleteOldEnrollRequests(ctx context.Context, before time.Time) error
}

// EnrollRateGroup is the group whose new enrol requests count together
// against the per-address limit: an IPv4 address itself (also when written
// as IPv4-mapped IPv6), an IPv6 address's /64, or the text as given when it
// is not an address. One holder of a /64 is one group (DD hdf3).
func EnrollRateGroup(addr string) string {
	a, err := netip.ParseAddr(addr)
	if err != nil {
		return addr
	}
	a = a.Unmap()
	if a.Is4() {
		return a.String()
	}
	return netip.PrefixFrom(a.WithZone(""), 64).Masked().String()
}
