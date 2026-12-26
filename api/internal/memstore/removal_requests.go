package memstore

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Removal requests (api-v1 v1.101). Every method holds m.mu, so an approval
// and a decline of one request never both succeed.

func (m *Mem) CreateRemovalRequest(_ context.Context, hash []byte, in store.RemovalRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.liveOrgLocked(in.OrgID); !ok {
		return store.ErrNotFound
	}
	pruneRequestsLocked(m.removalRequests, in.CreatedAt)
	open, replaced := openRequestsLocked(m.removalRequests, in.UserID, in.CreatedAt, func(r store.RemovalRequest) bool {
		return r.OrgID == in.OrgID
	})
	if open >= store.MaxOpenRequests {
		return store.ErrTooManyRemovalRequests
	}
	if m.removalRequests == nil {
		m.removalRequests = map[string]store.RemovalRequest{}
	}
	if _, dup := m.removalRequests[hashKey(hash)]; dup {
		return store.ErrConflict
	}
	if replaced != "" {
		r := m.removalRequests[replaced]
		r.ExpiresAt = in.CreatedAt
		m.removalRequests[replaced] = r
	}
	in.State = store.RequestPending
	in.DoneAt = nil
	in.Items = slices.Clone(in.Items)
	m.removalRequests[hashKey(hash)] = in
	return nil
}

func (m *Mem) GetRemovalRequest(_ context.Context, hash []byte) (store.RemovalRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.removalRequestLocked(hash)
}

func (m *Mem) ApproveRemovalRequest(_ context.Context, hash []byte, userID uuid.UUID, items []store.RemovalItem, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.removalRequestLocked(hash)
	if err != nil || r.UserID != userID {
		return store.ErrNotFound
	}
	if r.State != store.RequestPending {
		return store.ErrRequestUsed
	}
	r.Items = slices.Clone(items)
	r.State, r.DoneAt = store.RequestApproved, &at
	m.removalRequests[hashKey(hash)] = r
	return nil
}

func (m *Mem) DeclineRemovalRequest(_ context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.removalRequestLocked(hash)
	if err != nil || r.UserID != userID {
		return store.ErrNotFound
	}
	if err := r.OpenErr(at); err != nil {
		return err
	}
	r.State, r.DoneAt = store.RequestDeclined, &at
	m.removalRequests[hashKey(hash)] = r
	return nil
}

// removalRequestLocked is a request of a live org.
func (m *Mem) removalRequestLocked(hash []byte) (store.RemovalRequest, error) {
	r, ok := m.removalRequests[hashKey(hash)]
	if !ok {
		return store.RemovalRequest{}, store.ErrNotFound
	}
	if _, live := m.liveOrgLocked(r.OrgID); !live {
		return store.RemovalRequest{}, store.ErrNotFound
	}
	r.Items = slices.Clone(r.Items)
	return r, nil
}

func (m *Mem) HostsWithDatabases(_ context.Context, hostIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[uuid.UUID]bool{}
	for _, v := range m.listDatabasesLocked(func(v store.Database) bool { return !v.Gone && slices.Contains(hostIDs, v.HostID) }) {
		out[v.HostID] = true
	}
	return out, nil
}

func (m *Mem) RemoveHost(_ context.Context, hostID uuid.UUID, at time.Time) (bool, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	h, ok := m.hosts[hostID]
	if !ok {
		return false, false, store.ErrNotFound
	}
	if h.ArchivedAt != nil {
		return false, false, nil
	}
	if len(m.listDatabasesLocked(func(v store.Database) bool { return !v.Gone && v.HostID == hostID })) > 0 {
		return false, false, store.ErrHostHasDatabase
	}
	revoked := h.RevokedAt == nil
	if revoked {
		m.revokeHostLocked(hostID, at)
		h = m.hosts[hostID]
	}
	h.ArchivedAt = &at
	m.hosts[hostID] = h
	return revoked, true, nil
}
