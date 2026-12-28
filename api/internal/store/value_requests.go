package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
)

// Value requests (api-v1 v1.28): an agent asks for an env value, and the
// user who asked fills it in the console. A request never holds a value.
// Lifetime, limit, states and retention are the shared ones (requests.go);
// the done state is RequestFilled.

// ErrTooManyRequests is a create when the user already has MaxOpenRequests
// open value requests.
var ErrTooManyRequests = errors.New("too many open value requests; fill or wait for the ones you have")

// ErrKeySecret is a plain value request for a key that is secret, a secret
// placeholder included (api-v1 v1.128): a secret never becomes plain.
var ErrKeySecret = errors.New("the key is a secret")

// ValueRequest is one stored value request: the shared part, the place and
// the key. The place is Set, or EntryID for a plain value that goes to an
// image entry's own env (api-v1 v1.128).
type ValueRequest struct {
	RequestMeta
	Set string
	Key string
	// Plain asks for a value that is saved as readable text (v1.128). It is
	// fixed when the request is made.
	Plain bool
	// EntryID is the entry whose own env gets the value, uuid.Nil when Set
	// names the place. Only a plain request has one. Entry is that entry's
	// name, set by GetValueRequest and ignored by CreateValueRequest.
	EntryID uuid.UUID
	Entry   string
	// Generate is the kind the fill page opens on (api-v1 v1.78), nil
	// when the request did not ask for a generated value. Never a value.
	Generate *catalog.Generate
}

// ValueRequestStore is the persistence of value requests. Every method
// treats a request of a deleted project as missing.
type ValueRequestStore interface {
	// CreateValueRequest stores a pending request in one transaction. The
	// set must exist (ErrNotFound). The key must be absent from the set or a
	// needs_value placeholder (ErrKeyExists). A pending, unexpired request of
	// in.UserID for the same project, set and key expires at in.CreatedAt
	// (one open request per user and key). in.UserID must have fewer than
	// MaxOpenRequests other pending requests unexpired at in.CreatedAt
	// (ErrTooManyRequests). It writes no env value.
	//
	// A plain request (api-v1 v1.128) also takes a key that already has a
	// plain value, and a secret key is ErrKeySecret. With in.EntryID the
	// place is that entry of the project (ErrNotFound; not an image entry is
	// ErrInvalid) and in.Set is empty; the caller checks the key against the
	// entry's spec.
	CreateValueRequest(ctx context.Context, hash []byte, in ValueRequest) error
	// GetValueRequest returns one request. An unknown hash is ErrNotFound.
	GetValueRequest(ctx context.Context, hash []byte) (ValueRequest, error)
	// FillValueRequest locks the request and, in one transaction, writes
	// in as a secret key (sealed; in.Plain is not stored), clears
	// needs_value, sets reveal_pending and generated from in.Generated,
	// re-hashes referencing entries, and marks the request filled at at.
	// For a plain request it writes in.Plain as readable text instead, and
	// in.Secret must say false: a caller that took the request for the other
	// kind is ErrInvalid. A key that is secret by then is ErrKeySecret and
	// leaves the request pending. A request for an entry is ErrInvalid here.
	// in.Key must be the request's key. A request of another user is
	// ErrNotFound; filled or declined is ErrRequestUsed; pending past its
	// expiry is ErrRequestExpired; a key that now has a value is
	// ErrKeyExists and leaves the request pending.
	FillValueRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time, in EnvKeyPut) (EnvKey, error)
	// FillEntryValueRequest answers a plain request for an entry's own env
	// (api-v1 v1.128). In one transaction it locks the entry, then the
	// request, replaces the entry with in, and marks the request filled at
	// in.At. An entry whose spec_hash is no longer base is ErrConflict and
	// leaves the request pending. It returns the old spec_hash and the entry.
	// Errors as for FillValueRequest, without ErrKeyExists and ErrKeySecret.
	FillEntryValueRequest(ctx context.Context, hash []byte, userID uuid.UUID, base string, in CatalogWrite) (string, CatalogEntry, error)
	// DeclineValueRequest marks a pending, unexpired request of userID
	// declined. Errors as for FillValueRequest, without ErrKeyExists.
	DeclineValueRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error
}
