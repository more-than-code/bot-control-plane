package memstore

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Value requests (api-v1 v1.28). Every method holds m.mu, so a fill and a
// decline of one request never both succeed.

func (m *Mem) CreateValueRequest(_ context.Context, hash []byte, in store.ValueRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := in.Check(); err != nil {
		return err
	}
	in = copyValueRequest(in)
	if !m.projectAliveLocked(in.ProjectID) {
		return store.ErrNotFound
	}
	if in.EntryID != uuid.Nil {
		e, ok := m.entries[in.EntryID]
		if !ok || e.ProjectID != in.ProjectID {
			return store.ErrNotFound
		}
		if e.Kind != "image" {
			return store.ErrInvalid
		}
	} else if _, ok := m.envSets[envKey(in.ProjectID, in.Set)]; !ok {
		return store.ErrNotFound
	}
	for _, v := range in.Values() {
		if _, err := m.checkValueKeyLocked(in, v); err != nil {
			return &store.ValueKeyError{Key: v.Key, Err: err}
		}
	}
	pruneRequestsLocked(m.valueRequests, in.CreatedAt)
	// The user's open requests for the same place that ask for a key of this
	// one (api-v1 v1.28 rev 3, v1.147) are not counted, and expire only if
	// the create succeeds.
	var replaced []string
	open := 0
	for k, r := range m.valueRequests {
		if r.UserID != in.UserID || r.StateAt(in.CreatedAt) != store.RequestPending {
			continue
		}
		if r.ProjectID == in.ProjectID && m.valueSetLocked(r) == m.valueSetLocked(in) &&
			slices.ContainsFunc(in.Values(), func(v store.ValueItem) bool { return r.HasKey(v.Key) }) {
			replaced = append(replaced, k)
			continue
		}
		open++
	}
	if open >= store.MaxOpenRequests {
		return store.ErrTooManyRequests
	}
	if m.valueRequests == nil {
		m.valueRequests = map[string]store.ValueRequest{}
	}
	if _, dup := m.valueRequests[hashKey(hash)]; dup {
		return store.ErrConflict
	}
	for _, k := range replaced {
		r := m.valueRequests[k]
		r.ExpiresAt = in.CreatedAt
		m.valueRequests[k] = r
	}
	in.State = store.RequestPending
	in.DoneAt = nil
	in.Entry = ""
	m.valueRequests[hashKey(hash)] = in
	return nil
}

func (m *Mem) GetValueRequest(_ context.Context, hash []byte) (store.ValueRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.liveRequestLocked(hash)
	if !ok {
		return store.ValueRequest{}, store.ErrNotFound
	}
	r = copyValueRequest(r)
	if r.EntryID != uuid.Nil {
		r.Entry = m.entries[r.EntryID].Name
	}
	return r, nil
}

func (m *Mem) FillValueRequest(_ context.Context, hash []byte, userID uuid.UUID, at time.Time, in store.EnvKeyPut) (store.EnvKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	req, err := m.openRequestLocked(hash, userID, at)
	if err != nil {
		return store.EnvKey{}, err
	}
	if len(req.Items) > 0 || in.Key != req.Key || req.EntryID != uuid.Nil || in.PlainWrite() != req.Plain {
		return store.EnvKey{}, store.ErrInvalid
	}
	if _, ok := m.envSets[envKey(req.ProjectID, req.Set)]; !ok {
		return store.EnvKey{}, store.ErrNotFound
	}
	idx, err := m.keyOpenLocked(req.ProjectID, req.Set, req.Key, req.Plain)
	if err != nil {
		return store.EnvKey{}, err
	}
	stored := m.writeRequestedKeyLocked(req.ProjectID, req.Set, in, idx, at)
	m.setFilledLocked(req.ProjectID, req.Set, userID, at)
	done := at
	req.State = store.RequestFilled
	req.DoneAt = &done
	m.valueRequests[hashKey(hash)] = req
	return stored, nil
}

// writeRequestedKeyLocked writes one answered key at idx of the set, -1 for a
// new key, as the Postgres store does: secret whatever a placeholder was,
// unless the put is a plain one.
func (m *Mem) writeRequestedKeyLocked(projectID uuid.UUID, set string, in store.EnvKeyPut, idx int, at time.Time) store.EnvKey {
	id := envKey(projectID, set)
	// A key that is not a placeholder gets a new value (v1.33 item 3, v1.128).
	out := store.EnvKey{Key: in.Key, Replaced: idx >= 0 && !m.envValues[id][idx].NeedsValue}
	row := envValueRec{Key: in.Key, Plain: in.Plain}
	if !in.PlainWrite() {
		out.IsSecret, out.RevealPending, out.Generated = true, in.Generated, in.Generated
		row = envValueRec{
			Key:           in.Key,
			IsSecret:      true,
			Nonce:         append([]byte(nil), in.Nonce...),
			Ciphertext:    append([]byte(nil), in.Ciphertext...),
			KeyVersion:    in.KeyVersion,
			RevealPending: in.Generated,
			Generated:     in.Generated,
		}
	}
	values := append([]envValueRec(nil), m.envValues[id]...)
	if idx < 0 {
		values = append(values, row)
	} else {
		values[idx] = row
	}
	m.setEnvValuesLocked(projectID, set, values, at)
	return out
}

func (m *Mem) setFilledLocked(projectID uuid.UUID, name string, userID uuid.UUID, at time.Time) {
	set := m.envSets[envKey(projectID, name)]
	set.UpdatedAt, set.UpdatedBy = at, userID
	m.envSets[envKey(projectID, name)] = set
	m.rehashSetLocked(projectID, name, at)
}

func (m *Mem) FillValuesRequest(_ context.Context, hash []byte, userID uuid.UUID, at time.Time, in store.ValuesFill) (store.ValuesFilled, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out store.ValuesFilled
	req, err := m.openRequestLocked(hash, userID, at)
	if err != nil {
		return out, err
	}
	if err := in.Check(req); err != nil {
		return out, err
	}
	if req.EntryID != uuid.Nil {
		e, ok := m.entries[req.EntryID]
		if !ok {
			return out, store.ErrNotFound
		}
		if e.Name != in.Entry.Name {
			return out, store.ErrInvalid
		}
		if e.SpecHash != in.Base {
			return out, store.ErrConflict
		}
	} else if _, ok := m.envSets[envKey(req.ProjectID, req.Set)]; !ok {
		return out, store.ErrNotFound
	}
	for _, v := range req.Items {
		if _, err := m.checkValueKeyLocked(req, v); err != nil {
			if req.EntryID != uuid.Nil && errors.Is(err, store.ErrNotFound) {
				err = store.ErrConflict
			}
			return out, &store.ValueKeyError{Key: v.Key, Err: err}
		}
	}
	set := m.valueSetLocked(req)
	if in.Entry != nil {
		out.OldSpecHash, out.Entry, err = m.replaceCatalogEntryLocked(req.ProjectID, in.Entry.Name, *in.Entry)
		if err != nil {
			return store.ValuesFilled{}, err
		}
	}
	wrote := false
	for _, v := range in.Values {
		if in.Entry != nil && v.PlainWrite() {
			out.Keys = append(out.Keys, store.EnvKey{Key: v.Key})
			continue
		}
		idx, _ := m.keyOpenLocked(req.ProjectID, set, v.Key, v.PlainWrite())
		out.Keys = append(out.Keys, m.writeRequestedKeyLocked(req.ProjectID, set, v, idx, at))
		wrote = true
	}
	if wrote {
		m.setFilledLocked(req.ProjectID, set, userID, at)
	}
	done := at
	req.State = store.RequestFilled
	req.DoneAt = &done
	m.valueRequests[hashKey(hash)] = req
	return out, nil
}

// valueSetLocked is the set of a request: its own, or the private set of the
// entry it is for. An entry and its private set are one place.
func (m *Mem) valueSetLocked(r store.ValueRequest) string {
	if r.EntryID != uuid.Nil {
		return catalog.PrivateSet(m.entries[r.EntryID].Name)
	}
	return r.Set
}

// checkValueKeyLocked is the db store's checkValueKey, with the key's index
// in the set instead of whether it exists.
func (m *Mem) checkValueKeyLocked(req store.ValueRequest, v store.ValueItem) (int, error) {
	if req.EntryID == uuid.Nil {
		return m.keyOpenLocked(req.ProjectID, req.Set, v.Key, v.Plain)
	}
	if v.Plain {
		return -1, m.entryKeyNotSecretLocked(m.entries[req.EntryID], v.Key)
	}
	idx, err := m.keyOpenLocked(req.ProjectID, m.valueSetLocked(req), v.Key, false)
	if err == nil && idx < 0 {
		err = store.ErrNotFound
	}
	return idx, err
}

func (m *Mem) FillEntryValueRequest(_ context.Context, hash []byte, userID uuid.UUID, base string, in store.CatalogWrite) (string, store.CatalogEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	req, err := m.openRequestLocked(hash, userID, in.At)
	if err != nil {
		return "", store.CatalogEntry{}, err
	}
	if len(req.Items) > 0 || req.EntryID == uuid.Nil || in.Kind != "image" {
		return "", store.CatalogEntry{}, store.ErrInvalid
	}
	e, ok := m.entries[req.EntryID]
	if !ok {
		return "", store.CatalogEntry{}, store.ErrNotFound
	}
	if e.Kind != "image" || e.Name != in.Name {
		return "", store.CatalogEntry{}, store.ErrInvalid
	}
	if e.SpecHash != base {
		return "", store.CatalogEntry{}, store.ErrConflict
	}
	if err := m.entryKeyNotSecretLocked(e, req.Key); err != nil {
		return "", store.CatalogEntry{}, err
	}
	old, entry, err := m.replaceCatalogEntryLocked(req.ProjectID, e.Name, in)
	if err != nil {
		return "", store.CatalogEntry{}, err
	}
	done := in.At
	req.State = store.RequestFilled
	req.DoneAt = &done
	m.valueRequests[hashKey(hash)] = req
	return old, entry, nil
}

// entryKeyNotSecretLocked is the db store's entryKeyNotSecret.
func (m *Mem) entryKeyNotSecretLocked(e store.CatalogEntry, key string) error {
	img, err := catalog.ParseStored(e.ImageRaw)
	if err != nil {
		return err
	}
	for _, set := range img.EnvSets {
		for _, v := range m.envValues[envKey(e.ProjectID, set)] {
			if v.Key == key && v.IsSecret {
				return store.ErrKeySecret
			}
		}
	}
	return nil
}

func (m *Mem) DeclineValueRequest(_ context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	req, err := m.openRequestLocked(hash, userID, at)
	if err != nil {
		return err
	}
	done := at
	req.State = store.RequestDeclined
	req.DoneAt = &done
	m.valueRequests[hashKey(hash)] = req
	return nil
}

// SetNeedsValue marks an existing key as a needs_value placeholder. It is
// for store-level tests that need a placeholder without going through the
// v1.27 item 4 create route.
func (m *Mem) SetNeedsValue(projectID uuid.UUID, set, key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	values := m.envValues[envKey(projectID, set)]
	for i := range values {
		if values[i].Key == key {
			values[i].NeedsValue = true
			return true
		}
	}
	return false
}

// dropValueRequestsLocked removes the requests of a deleted set, as the
// Postgres foreign key cascade does (api-v1 v1.28 item 7).
func (m *Mem) dropValueRequestsLocked(projectID uuid.UUID, set string) {
	for k, r := range m.valueRequests {
		if r.ProjectID == projectID && r.Set == set {
			delete(m.valueRequests, k)
		}
	}
}

// liveRequestLocked is a request of a project that is not deleted.
func (m *Mem) liveRequestLocked(hash []byte) (store.ValueRequest, bool) {
	r, ok := m.valueRequests[hashKey(hash)]
	if !ok || !m.projectAliveLocked(r.ProjectID) {
		return store.ValueRequest{}, false
	}
	return r, true
}

// openRequestLocked is a request of userID that is pending and unexpired.
func (m *Mem) openRequestLocked(hash []byte, userID uuid.UUID, at time.Time) (store.ValueRequest, error) {
	req, found := m.valueRequests[hashKey(hash)]
	if err := m.answerableLocked(req.RequestMeta, found, userID, at); err != nil {
		return store.ValueRequest{}, err
	}
	return req, nil
}

// keyOpenLocked returns the key's index in the set, -1 when absent. A plain
// key with a value is ErrKeyExists; a secret key with a value may be
// replaced (api-v1 v1.33 item 3). For a plain request (v1.128) a plain value
// may be replaced and a secret key is ErrKeySecret.
func (m *Mem) keyOpenLocked(projectID uuid.UUID, set, key string, plain bool) (int, error) {
	for i, v := range m.envValues[envKey(projectID, set)] {
		if v.Key != key {
			continue
		}
		if plain && v.IsSecret {
			return i, store.ErrKeySecret
		}
		if !plain && !v.NeedsValue && !v.IsSecret {
			return i, store.ErrKeyExists
		}
		return i, nil
	}
	return -1, nil
}

// copyValueRequest is r with its own items and lengths.
func copyValueRequest(r store.ValueRequest) store.ValueRequest {
	r.Generate = copyGenerate(r.Generate)
	r.Items = slices.Clone(r.Items)
	for i := range r.Items {
		r.Items[i].Generate = copyGenerate(r.Items[i].Generate)
	}
	return r
}

// copyGenerate is g with its own length, so a caller never shares the
// stored request's pointers.
func copyGenerate(g *catalog.Generate) *catalog.Generate {
	if g == nil {
		return nil
	}
	out := catalog.Generate{Kind: g.Kind}
	if g.Length != nil {
		n := *g.Length
		out.Length = &n
	}
	return &out
}
