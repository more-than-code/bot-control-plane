package memstore

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

type catalogWriteConfirmationRec struct {
	hash []byte
	row  store.CatalogWriteConfirmation
}

func (m *Mem) PutCatalogWriteConfirmation(_ context.Context, hash []byte, c store.CatalogWriteConfirmation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c.Via = audit.PlanVia(c.Via)
	for key, rec := range m.catalogWriteConfirmations {
		if rec.row.ExpiresAt.Before(c.CreatedAt.Add(-store.RequestKeep)) {
			delete(m.catalogWriteConfirmations, key)
		}
	}
	key := hashKey(hash)
	if _, ok := m.catalogWriteConfirmations[key]; ok {
		return store.ErrConflict
	}
	m.catalogWriteConfirmations[key] = catalogWriteConfirmationRec{hash: cloneBytes(hash), row: cloneCatalogWriteConfirmation(c)}
	return nil
}

func (m *Mem) GetCatalogWriteConfirmation(_ context.Context, hash []byte) (store.CatalogWriteConfirmation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.catalogWriteConfirmations[hashKey(hash)]
	if !ok || !secret.Equal(hash, rec.hash) {
		return store.CatalogWriteConfirmation{}, store.ErrNotFound
	}
	return cloneCatalogWriteConfirmation(rec.row), nil
}

// CommitCatalogWrite holds the memstore mutex across the re-check, the
// catalog write, and the plan mark. A conflict leaves the plan unused.
func (m *Mem) CommitCatalogWrite(_ context.Context, hash []byte, userID uuid.UUID, at time.Time, in store.CatalogWrite) (string, store.CatalogEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := hashKey(hash)
	rec, ok := m.catalogWriteConfirmations[key]
	if !ok || !secret.Equal(hash, rec.hash) || rec.row.UserID != userID || rec.row.UsedAt != nil || !rec.row.ExpiresAt.After(at) {
		return "", store.CatalogEntry{}, store.ErrNotFound
	}
	c := rec.row
	if in.Name != c.EntryName {
		return "", store.CatalogEntry{}, store.ErrConflict
	}
	var old string
	var entry store.CatalogEntry
	var err error
	switch c.Action {
	case "create":
		if in.Kind != "image" || !store.SameJSON(c.Body, in.PlanJSON()) {
			return "", store.CatalogEntry{}, store.ErrConflict
		}
		entry, err = m.createCatalogEntryLocked(c.ProjectID, in)
		if errors.Is(err, store.ErrConflict) {
			return "", store.CatalogEntry{}, store.ErrConflict
		}
	case "clone":
		if in.Kind != "image" || !store.SameJSON(c.Body, in.PlanJSON()) {
			return "", store.CatalogEntry{}, store.ErrConflict
		}
		id, found := m.entryByName[entryKey(c.ProjectID, store.CloneSource(c.Body))]
		if !found || m.entries[id].SpecHash != c.BaseSpecHash {
			return "", store.CatalogEntry{}, store.ErrConflict
		}
		entry, err = m.createCatalogEntryLocked(c.ProjectID, in)
		if errors.Is(err, store.ErrConflict) {
			return "", store.CatalogEntry{}, store.ErrConflict
		}
	case "update":
		if in.Kind != "image" || !store.SameJSON(c.Body, in.PlanJSON()) {
			return "", store.CatalogEntry{}, store.ErrConflict
		}
		id, found := m.entryByName[entryKey(c.ProjectID, c.EntryName)]
		if !found || m.entries[id].SpecHash != c.BaseSpecHash {
			return "", store.CatalogEntry{}, store.ErrConflict
		}
		old, entry, err = m.replaceCatalogEntryLocked(c.ProjectID, c.EntryName, in)
		if errors.Is(err, store.ErrNotFound) {
			return "", store.CatalogEntry{}, store.ErrConflict
		}
	case "delete":
		id, found := m.entryByName[entryKey(c.ProjectID, c.EntryName)]
		if !found || m.entries[id].SpecHash != c.BaseSpecHash {
			return "", store.CatalogEntry{}, store.ErrConflict
		}
		entry, err = m.deleteCatalogEntryLocked(c.ProjectID, c.EntryName)
		if errors.Is(err, store.ErrNotFound) {
			return "", store.CatalogEntry{}, store.ErrConflict
		}
	default:
		return "", store.CatalogEntry{}, errors.New("catalog write action")
	}
	if err != nil {
		return "", store.CatalogEntry{}, err
	}
	used := at
	rec.row.UsedAt = &used
	m.catalogWriteConfirmations[key] = rec
	return old, entry, nil
}

// MarkCatalogWriteConfirmationUsed mirrors the db method (api-v1 v1.79).
func (m *Mem) MarkCatalogWriteConfirmationUsed(_ context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := hashKey(hash)
	rec, ok := m.catalogWriteConfirmations[key]
	if !ok || !secret.Equal(hash, rec.hash) || rec.row.Action != "remove_leftover" || rec.row.UserID != userID ||
		rec.row.UsedAt != nil || !rec.row.ExpiresAt.After(at) {
		return store.ErrNotFound
	}
	used := at
	rec.row.UsedAt = &used
	m.catalogWriteConfirmations[key] = rec
	return nil
}

func cloneCatalogWriteConfirmation(c store.CatalogWriteConfirmation) store.CatalogWriteConfirmation {
	c.RequestHash = cloneBytes(c.RequestHash)
	if c.HostID != nil {
		id := *c.HostID
		c.HostID = &id
	}
	if c.Body != nil {
		c.Body = append([]byte(nil), c.Body...)
	}
	if c.UsedAt != nil {
		used := *c.UsedAt
		c.UsedAt = &used
	}
	return c
}
