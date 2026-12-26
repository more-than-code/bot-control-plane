package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Copy requests (api-v1 v1.90, spec docs/spec-secret-copy.md): an agent asks
// to copy named keys of one project's env set to another project's, and the
// person who asked approves in the console. A request holds names only,
// never a value. The request embeds RequestMeta, whose ProjectID is the
// target project.

// CopyRequestTTL is how long a copy request can be approved (D5).
const CopyRequestTTL = 24 * time.Hour

// RequestTypeCopy is a copy request in the open-requests list.
const RequestTypeCopy = "copy"

// Copy key states.
const (
	CopyProposed = "proposed"
	CopyCopied   = "copied"
	CopySkipped  = "skipped"
)

// Why a key cannot be copied now.
const (
	// CopySourceMissing: the source key is gone or has no value.
	CopySourceMissing = "source_missing"
	// CopyTargetHasValue: the target key already has a value (D6, add-only).
	CopyTargetHasValue = "target_has_value"
)

var (
	// ErrTooManyCopyRequests is a create when the user already has
	// MaxOpenRequests open copy requests.
	ErrTooManyCopyRequests = errors.New("too many open copy requests; answer or wait for the ones you have")
	// ErrCopyOrgs is a copy between projects of two organizations (D3).
	ErrCopyOrgs = errors.New("both projects must be in the same organization")
)

// CopyKey is one key of a copy request: its name in the source set, the
// name it gets in the target set, and its state.
type CopyKey struct {
	From  string `json:"from"`
	To    string `json:"to"`
	State string `json:"state"`
}

// CopyRequest is one stored copy request to ProjectID's set Set.
type CopyRequest struct {
	RequestMeta
	Set           string
	FromProjectID uuid.UUID
	FromSet       string
	Keys          []CopyKey
}

// CopyCheck is one key against the two sets as they are now.
type CopyCheck struct {
	CopyKey
	// Source is the stored source value; it is set only when Why is not
	// CopySourceMissing.
	Source EnvMaterial
	// Exists is true when the target key is there as a placeholder.
	Exists bool
	// Secret is whether the copy is stored secret: the source is secret or
	// the target placeholder is. Visibility never gets weaker.
	Secret bool
	// Why is "" when the key can be copied.
	Why string
}

// sealOverhead is the AES-GCM tag a sealed value carries: a ciphertext of
// this length seals an empty value.
const sealOverhead = 16

// HasValue is false for a placeholder and for an empty value.
func (m EnvMaterial) HasValue() bool {
	if m.NeedsValue {
		return false
	}
	if m.IsSecret {
		return len(m.Ciphertext) > sealOverhead
	}
	return m.Plain != ""
}

// CheckCopy checks keys against the values of the source and target sets.
// It opens no value. The API uses it to ask, to show the page and before an
// approval; both stores use it again under the sets' locks.
func CheckCopy(keys []CopyKey, source, target []EnvMaterial) []CopyCheck {
	from, to := materialByKey(source), materialByKey(target)
	out := make([]CopyCheck, len(keys))
	for i, k := range keys {
		c := CopyCheck{CopyKey: k}
		have, exists := to[k.To]
		c.Exists = exists
		src, ok := from[k.From]
		c.Secret = (ok && src.IsSecret) || (exists && have.IsSecret)
		switch {
		case !ok || !src.HasValue():
			c.Why = CopySourceMissing
		case exists && !have.NeedsValue:
			c.Source, c.Why = src, CopyTargetHasValue
		default:
			c.Source = src
		}
		out[i] = c
	}
	return out
}

func materialByKey(mats []EnvMaterial) map[string]EnvMaterial {
	out := make(map[string]EnvMaterial, len(mats))
	for _, m := range mats {
		out[m.Key] = m
	}
	return out
}

// CopyBlockedError is an approval of keys that cannot be copied as the sets
// are now. Nothing was written. It matches ErrConflict and names keys only.
type CopyBlockedError struct {
	Blocked []CopyCheck
}

func (e *CopyBlockedError) Error() string {
	var gone, taken []string
	for _, c := range e.Blocked {
		if c.Why == CopySourceMissing {
			gone = append(gone, c.From)
		} else {
			taken = append(taken, c.To)
		}
	}
	var parts []string
	if len(gone) > 0 {
		parts = append(parts, "no value to copy any more: "+strings.Join(gone, ", "))
	}
	if len(taken) > 0 {
		parts = append(parts, "already set in the target: "+strings.Join(taken, ", "))
	}
	return "nothing was copied; " + strings.Join(parts, "; ")
}

func (e *CopyBlockedError) Is(target error) bool { return target == ErrConflict }

// BlockedCopies is a CopyBlockedError of the checks that cannot be copied,
// or nil when all can.
func BlockedCopies(checks []CopyCheck) error {
	var blocked []CopyCheck
	for _, c := range checks {
		if c.Why != "" {
			blocked = append(blocked, c)
		}
	}
	if blocked == nil {
		return nil
	}
	return &CopyBlockedError{Blocked: blocked}
}

// TickedCopies splits a request's keys for an approval of the target names
// in to: keys with every state final, and the ticked rows. A name that is
// not in the request, a repeated one, or none at all is ErrInvalid.
func TickedCopies(keys []CopyKey, to []string) (final, ticked []CopyKey, err error) {
	want := make(map[string]bool, len(to))
	for _, name := range to {
		if want[name] {
			return nil, nil, ErrInvalid
		}
		want[name] = true
	}
	final = append([]CopyKey(nil), keys...)
	for i := range final {
		if !want[final[i].To] {
			final[i].State = CopySkipped
			continue
		}
		final[i].State = CopyCopied
		ticked = append(ticked, final[i])
	}
	if len(ticked) == 0 || len(ticked) != len(want) {
		return nil, nil, ErrInvalid
	}
	return final, ticked, nil
}

// EnvCopySealer turns a stored source value into the target's value for
// ApproveCopyRequest, which calls it while holding both sets' locks: sealed
// for the target when c.Secret, otherwise Plain. It must be pure CPU work
// and must not call the Store. Its Key is ignored.
type EnvCopySealer func(c CopyCheck) (EnvSecret, error)

// CopyRequestStore is the persistence of copy requests. A request with a
// deleted project on either side is missing.
type CopyRequestStore interface {
	// CreateCopyRequest stores a pending request. Both sets must exist in
	// live projects (ErrNotFound) of one organization (ErrCopyOrgs). A
	// pending, unexpired request of in.UserID for the same pair of sets
	// expires at in.CreatedAt. in.UserID must have fewer than
	// MaxOpenRequests other open copy requests (ErrTooManyCopyRequests).
	// Rows RequestKeep past their expiry are removed. It writes no env value.
	CreateCopyRequest(ctx context.Context, hash []byte, in CopyRequest) error
	// GetCopyRequest returns one request. An unknown hash is ErrNotFound.
	GetCopyRequest(ctx context.Context, hash []byte) (CopyRequest, error)
	// ApproveCopyRequest copies the keys whose target names are in to, in
	// one transaction: it locks both set rows in one fixed order, then the
	// request, checks the projects and every named key again (CheckCopy),
	// writes each target key only where it is absent or a needs_value
	// placeholder, re-hashes the target's entries and marks the request
	// approved. It never replaces a saved value. The copy is not generated
	// and not reveal_pending. The source is unchanged. Errors, with nothing
	// written and the request still pending: *CopyBlockedError, ErrCopyOrgs,
	// ErrInvalid (see TickedCopies), or the sealer's own. Another user's or
	// a missing request is ErrNotFound; a done or expired one ErrRequestUsed
	// or ErrRequestExpired.
	ApproveCopyRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time, to []string, seal EnvCopySealer) (CopyRequest, error)
	// DeclineCopyRequest marks a pending, unexpired request of userID
	// declined, as DeclineValueRequest does.
	DeclineCopyRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error
}
