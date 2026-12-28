package memstore

import (
	"context"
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
	forEntry := in.EntryID != uuid.Nil
	if forEntry && (!in.Plain || in.Set != "") || !forEntry && !catalog.ValidEnvSetName(in.Set) || in.Plain && in.Generate != nil {
		return store.ErrInvalid
	}
	if err := catalog.ValidateEnvKey(in.Key); err != nil {
		return store.ErrInvalid
	}
	if in.Generate != nil {
		if in.Generate.Validate() != nil {
			return store.ErrInvalid
		}
		in.Generate = copyGenerate(in.Generate)
	}
	if !m.projectAliveLocked(in.ProjectID) {
		return store.ErrNotFound
	}
	if forEntry {
		e, ok := m.entries[in.EntryID]
		if !ok || e.ProjectID != in.ProjectID {
			return store.ErrNotFound
		}
		if e.Kind != "image" {
			return store.ErrInvalid
		}
		if err := m.entryKeyNotSecretLocked(e, in.Key); err != nil {
			return err
		}
	} else {
		if _, ok := m.envSets[envKey(in.ProjectID, in.Set)]; !ok {
			return store.ErrNotFound
		}
		if _, err := m.keyOpenLocked(in.ProjectID, in.Set, in.Key, in.Plain); err != nil {
			return err
		}
	}
	pruneRequestsLocked(m.valueRequests, in.CreatedAt)
	// At most one open request per user and key (api-v1 v1.28 rev 3): the
	// one this replaces is not counted, and expires only if the create succeeds.
	open, replaced := openRequestsLocked(m.valueRequests, in.UserID, in.CreatedAt, func(r store.ValueRequest) bool {
		return r.ProjectID == in.ProjectID && r.Set == in.Set && r.EntryID == in.EntryID && r.Key == in.Key
	})
	if open >= store.MaxOpenRequests {
		return store.ErrTooManyRequests
	}
	if m.valueRequests == nil {
		m.valueRequests = map[string]store.ValueRequest{}
	}
	if _, dup := m.valueRequests[hashKey(hash)]; dup {
		return store.ErrConflict
	}
	if replaced != "" {
		r := m.valueRequests[replaced]
		r.ExpiresAt = in.CreatedAt
		m.valueRequests[replaced] = r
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
	r.Generate = copyGenerate(r.Generate)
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
	if in.Key != req.Key || req.EntryID != uuid.Nil || in.PlainWrite() != req.Plain {
		return store.EnvKey{}, store.ErrInvalid
	}
	id := envKey(req.ProjectID, req.Set)
	set, ok := m.envSets[id]
	if !ok {
		return store.EnvKey{}, store.ErrNotFound
	}
	idx, err := m.keyOpenLocked(req.ProjectID, req.Set, req.Key, req.Plain)
	if err != nil {
		return store.EnvKey{}, err
	}
	// A key that is not a placeholder gets a new value (v1.33 item 3, v1.128).
	replaced := idx >= 0 && !m.envValues[id][idx].NeedsValue
	// Written secret whatever a placeholder was, unless the request is a
	// plain one, as in the Postgres store.
	row := envValueRec{
		Key:           req.Key,
		IsSecret:      true,
		Nonce:         append([]byte(nil), in.Nonce...),
		Ciphertext:    append([]byte(nil), in.Ciphertext...),
		KeyVersion:    in.KeyVersion,
		RevealPending: in.Generated,
		Generated:     in.Generated,
	}
	if req.Plain {
		row = envValueRec{Key: req.Key, Plain: in.Plain}
	}
	values := append([]envValueRec(nil), m.envValues[id]...)
	if idx < 0 {
		values = append(values, row)
	} else {
		values[idx] = row
	}
	m.setEnvValuesLocked(req.ProjectID, req.Set, values, at)
	set.UpdatedAt = at
	set.UpdatedBy = userID
	m.envSets[id] = set
	m.rehashSetLocked(req.ProjectID, req.Set, at)
	done := at
	req.State = store.RequestFilled
	req.DoneAt = &done
	m.valueRequests[hashKey(hash)] = req
	if req.Plain {
		return store.EnvKey{Key: req.Key, Replaced: replaced}, nil
	}
	return store.EnvKey{Key: req.Key, IsSecret: true, RevealPending: in.Generated, Generated: in.Generated, Replaced: replaced}, nil
}

func (m *Mem) FillEntryValueRequest(_ context.Context, hash []byte, userID uuid.UUID, base string, in store.CatalogWrite) (string, store.CatalogEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	req, err := m.openRequestLocked(hash, userID, in.At)
	if err != nil {
		return "", store.CatalogEntry{}, err
	}
	if req.EntryID == uuid.Nil || in.Kind != "image" {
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
