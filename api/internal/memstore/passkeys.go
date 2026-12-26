package memstore

import (
	"bytes"
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Passkeys and pending passkey removals (api-v1 v1.81, migration 0049).

func clonePasskey(p store.Passkey) store.Passkey {
	p.CredentialID = cloneBytes(p.CredentialID)
	p.PublicKey = cloneBytes(p.PublicKey)
	p.Transports = append([]string{}, p.Transports...)
	if p.LastUsedAt != nil {
		t := *p.LastUsedAt
		p.LastUsedAt = &t
	}
	return p
}

// userPasskeysLocked is the user's passkeys, oldest first. The caller holds m.mu.
func (m *Mem) userPasskeysLocked(userID uuid.UUID) []store.Passkey {
	var out []store.Passkey
	for _, p := range m.passkeys {
		if p.UserID == userID {
			out = append(out, clonePasskey(p))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID.String() < out[j].ID.String()
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

func (m *Mem) ListPasskeys(_ context.Context, userID uuid.UUID) ([]store.Passkey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.userPasskeysLocked(userID), nil
}

func (m *Mem) CreatePasskey(_ context.Context, p store.Passkey) (store.Passkey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[p.UserID]; !ok {
		return store.Passkey{}, store.ErrNotFound
	}
	if len(p.CredentialID) < 1 || len(p.CredentialID) > 1023 || p.Name == "" || len([]rune(p.Name)) > 40 {
		return store.Passkey{}, store.ErrInvalid
	}
	n := 0
	for _, have := range m.passkeys {
		if bytes.Equal(have.CredentialID, p.CredentialID) {
			return store.Passkey{}, store.ErrConflict
		}
		if have.UserID == p.UserID {
			n++
		}
	}
	if n >= store.MaxPasskeys {
		return store.Passkey{}, store.ErrConflict
	}
	p = clonePasskey(p)
	p.ID = uuid.New()
	p.LastUsedAt = nil
	m.passkeys[p.ID] = p
	return clonePasskey(p), nil
}

func (m *Mem) DeletePasskey(_ context.Context, userID, id uuid.UUID) (store.Passkey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.passkeys[id]
	if !ok || p.UserID != userID {
		return store.Passkey{}, store.ErrNotFound
	}
	delete(m.passkeys, id)
	return clonePasskey(p), nil
}

func (m *Mem) TouchPasskey(_ context.Context, id uuid.UUID, signCount int64, backedUp bool, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.passkeys[id]
	if !ok {
		return store.ErrNotFound
	}
	p.SignCount = signCount
	p.BackedUp = backedUp
	t := at
	p.LastUsedAt = &t
	m.passkeys[id] = p
	return nil
}

func (m *Mem) RequestPasskeyRemoval(_ context.Context, userID uuid.UUID, at time.Time) (store.PasskeyRemoval, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[userID]; !ok {
		return store.PasskeyRemoval{}, false, store.ErrNotFound
	}
	if r, ok := m.passkeyRemovals[userID]; ok {
		return m.heldRemovalLocked(r), false, nil
	}
	// Postgres keeps microseconds; so does the memstore, for parity.
	at = at.Truncate(time.Microsecond)
	r := store.PasskeyRemoval{UserID: userID, RequestedAt: at, EffectiveAt: at.Add(store.PasskeyRemovalHold)}
	r = m.heldRemovalLocked(r)
	m.passkeyRemovals[userID] = r
	return r, true, nil
}

// heldRemovalLocked is r with the wait of a person who can change a
// protected project, judged now.
func (m *Mem) heldRemovalLocked(r store.PasskeyRemoval) store.PasskeyRemoval {
	if until := r.RequestedAt.Add(store.ProtectedRemovalHold); until.After(r.EffectiveAt) && len(m.changeableProtectedLocked(r.UserID)) > 0 {
		r.EffectiveAt = until
	}
	return r
}

func (m *Mem) GetPasskeyRemoval(_ context.Context, userID uuid.UUID) (store.PasskeyRemoval, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.passkeyRemovals[userID]
	if !ok {
		return store.PasskeyRemoval{}, store.ErrNotFound
	}
	return m.heldRemovalLocked(r), nil
}

func (m *Mem) CancelPasskeyRemoval(_ context.Context, userID uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.passkeyRemovals[userID]; !ok {
		return store.ErrNotFound
	}
	delete(m.passkeyRemovals, userID)
	return nil
}

func (m *Mem) ApplyPasskeyRemovals(_ context.Context, at time.Time, userID *uuid.UUID) ([]store.AppliedPasskeyRemoval, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var due []uuid.UUID
	for id, r := range m.passkeyRemovals {
		if userID != nil && id != *userID {
			continue
		}
		if !m.heldRemovalLocked(r).EffectiveAt.After(at) {
			due = append(due, id)
		}
	}
	sort.Slice(due, func(i, j int) bool { return due[i].String() < due[j].String() })
	var out []store.AppliedPasskeyRemoval
	for _, id := range due {
		keys := m.userPasskeysLocked(id)
		for _, p := range keys {
			delete(m.passkeys, p.ID)
		}
		delete(m.passkeyRemovals, id)
		out = append(out, store.AppliedPasskeyRemoval{UserID: id, Passkeys: keys})
	}
	return out, nil
}

func (m *Mem) ListPasskeyAudit(_ context.Context, userID uuid.UUID, since time.Time, limit int) ([]store.AuditEntry, error) {
	items, _, err := m.listAudit(func(a store.AuditEntry) bool {
		return a.ActorUserID != nil && *a.ActorUserID == userID &&
			strings.HasPrefix(a.Action, "passkey.") && !a.At.Before(since)
	}, limit, nil)
	return items, err
}

func (m *Mem) DeleteConsoleSessions(_ context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []uuid.UUID
	for id, rec := range m.sessions {
		if rec.UserID != userID || rec.Kind != store.KindConsole {
			continue
		}
		delete(m.sessionByHash, hashKey(rec.hash))
		delete(m.sessions, id)
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out, nil
}

func (m *Mem) ReadEnvSecret(_ context.Context, projectID uuid.UUID, set, key string) (store.EnvMaterial, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.projectAliveLocked(projectID) {
		return store.EnvMaterial{}, store.ErrNotFound
	}
	id := envKey(projectID, set)
	if _, ok := m.envSets[id]; !ok {
		return store.EnvMaterial{}, store.ErrNotFound
	}
	for _, v := range m.envValues[id] {
		if v.Key != key {
			continue
		}
		if !v.IsSecret || v.NeedsValue {
			return store.EnvMaterial{}, store.ErrConflict
		}
		return store.EnvMaterial{
			Key: v.Key, IsSecret: true,
			Nonce: cloneBytes(v.Nonce), Ciphertext: cloneBytes(v.Ciphertext),
			KeyVersion: v.KeyVersion, Generated: v.Generated,
		}, nil
	}
	return store.EnvMaterial{}, store.ErrNotFound
}
