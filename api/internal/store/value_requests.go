package store

import (
	"context"
	"errors"
	"slices"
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
	// Items are the keys of a request for several values (api-v1 v1.147), at
	// least two, in the order the agent asked. Key, Plain and Generate are
	// empty then. The place is Set, or EntryID when an item is plain and the
	// request is for an entry: the plain items go to its own env and the
	// others to its private set.
	Items []ValueItem
}

// ValueItem is one key a value request asks for. Never a value.
type ValueItem struct {
	Key      string
	Plain    bool
	Generate *catalog.Generate
}

// Values are the keys the request asks for, one or several.
func (r ValueRequest) Values() []ValueItem {
	if len(r.Items) > 0 {
		return r.Items
	}
	return []ValueItem{{Key: r.Key, Plain: r.Plain, Generate: r.Generate}}
}

// HasKey reports whether the request asks for key.
func (r ValueRequest) HasKey(key string) bool {
	return slices.ContainsFunc(r.Values(), func(v ValueItem) bool { return v.Key == key })
}

// Check is the shape rules a create refuses with ErrInvalid.
func (r ValueRequest) Check() error {
	forEntry := r.EntryID != uuid.Nil
	if forEntry == (r.Set != "") || r.Set != "" && !catalog.ValidEnvSetName(r.Set) {
		return ErrInvalid
	}
	if len(r.Items) == 1 || len(r.Items) > 0 && (r.Key != "" || r.Plain || r.Generate != nil) {
		return ErrInvalid
	}
	seen := map[string]bool{}
	hasPlain := false
	for _, v := range r.Values() {
		if catalog.ValidateEnvKey(v.Key) != nil || seen[v.Key] || v.Plain && v.Generate != nil {
			return ErrInvalid
		}
		if v.Generate != nil && v.Generate.Validate() != nil {
			return ErrInvalid
		}
		seen[v.Key] = true
		hasPlain = hasPlain || v.Plain
	}
	if forEntry && !hasPlain {
		return ErrInvalid
	}
	return nil
}

// ValueKeyError is the refusal of one key of a value request. errors.Is
// finds its cause.
type ValueKeyError struct {
	Key string
	Err error
}

func (e *ValueKeyError) Error() string { return e.Key + ": " + e.Err.Error() }
func (e *ValueKeyError) Unwrap() error { return e.Err }

// ValuesFill is the answer to a request for several values.
type ValuesFill struct {
	// Values holds one put per key of the request, in its order. For an
	// entry the plain ones only name the key: their values are in Entry.
	Values []EnvKeyPut
	// Entry is the entry with the plain values set, and Base the spec_hash
	// it was made from. Only for a request with EntryID.
	Entry *CatalogWrite
	Base  string
}

// ValuesFilled is what a fill of several values wrote.
type ValuesFilled struct {
	Keys []EnvKey // in the order of the request
	// Entry and OldSpecHash are set for a request with EntryID.
	Entry       CatalogEntry
	OldSpecHash string
}

// Check matches the fill to the locked request.
func (f ValuesFill) Check(req ValueRequest) error {
	if len(req.Items) == 0 || len(f.Values) != len(req.Items) || (req.EntryID != uuid.Nil) != (f.Entry != nil) {
		return ErrInvalid
	}
	if f.Entry != nil && f.Entry.Kind != "image" {
		return ErrInvalid
	}
	for i, v := range f.Values {
		if v.Key != req.Items[i].Key || v.PlainWrite() != req.Items[i].Plain {
			return ErrInvalid
		}
	}
	return nil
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
	//
	// A request with Items (api-v1 v1.147) checks every key and refuses with
	// a ValueKeyError naming the first bad one. For an entry a secret item
	// must be a key of its private set (ErrNotFound). An open request of the
	// user for the same place that shares any key is the one that expires. An
	// entry and its private set are one place.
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
	// FillValuesRequest answers a request with Items (api-v1 v1.147) in one
	// transaction: it locks the entry, then the set, then the request, checks
	// every key again and writes all values or none. Errors as for
	// FillValueRequest and FillEntryValueRequest, a bad key as a
	// ValueKeyError. A private key that is gone is ErrConflict.
	FillValuesRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time, in ValuesFill) (ValuesFilled, error)
	// DeclineValueRequest marks a pending, unexpired request of userID
	// declined. Errors as for FillValueRequest, without ErrKeyExists.
	DeclineValueRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error
}
