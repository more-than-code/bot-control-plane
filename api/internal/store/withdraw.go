package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// RequestWithdrawn is a request that the person's agent took back before it
// was answered (api-v1 v1.148).
const RequestWithdrawn = "withdrawn"

// Request types that the open-requests list does not hold.
const (
	RequestTypeUnlock      = "unlock"
	RequestTypeSQLAccess   = "sql_access"
	RequestTypeSQLChange   = "sql_change"
	RequestTypeHostSession = "host_session"
	RequestTypeHostCommand = "host_command"
)

// ErrRequestWithdrawn is an answer to a request that the agent took back.
var ErrRequestWithdrawn = errors.New("Your AI agent took this link back before you answered. Nothing was changed.")

// ClosedRequest is a request after WithdrawRequest.
type ClosedRequest struct {
	Type  string
	State string
	// Withdrawn is true when this call took the request back.
	Withdrawn bool
	// What the request was about, for the audit row.
	OrgID, ProjectID, HostID *uuid.UUID
}

// WithdrawStore closes a request for the agent that made it.
type WithdrawStore interface {
	// WithdrawRequest takes back userID's request of any type. One that is
	// already withdrawn, declined or expired is returned as it is. A request
	// that the person answered is ErrRequestUsed, with its type and state;
	// an unknown one, or another person's, is ErrNotFound. The request's row
	// is locked, so of an answer and a withdrawal at once only one counts.
	WithdrawRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) (ClosedRequest, error)
}

// Withdraw is the state a stored request gets when it is taken back at at,
// and whether that changes it. A request that was answered is ErrRequestUsed.
func (r RequestMeta) Withdraw(at time.Time) (state string, changed bool, err error) {
	switch state = r.StateAt(at); state {
	case RequestPending:
		return RequestWithdrawn, true, nil
	case RequestWithdrawn, RequestDeclined, RequestExpired:
		return state, false, nil
	default:
		return state, false, ErrRequestUsed
	}
}

// requestOpenErr is nil for a pending state, and why it cannot be answered
// otherwise.
func requestOpenErr(state string) error {
	switch state {
	case RequestPending:
		return nil
	case RequestExpired:
		return ErrRequestExpired
	case RequestWithdrawn:
		return ErrRequestWithdrawn
	default:
		return ErrRequestUsed
	}
}
