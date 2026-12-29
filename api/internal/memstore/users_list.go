package memstore

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The Users page (api-v1 v1.98), as db/users_list.go.

func (m *Mem) IsServerOwner(_ context.Context, userID uuid.UUID) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return userID != uuid.Nil && m.serverOwner == userID, nil
}

func (m *Mem) ServerOwner(ctx context.Context) (store.User, error) {
	m.mu.Lock()
	id := m.serverOwner
	m.mu.Unlock()
	return m.GetUser(ctx, id)
}

// SetServerOwner is the statement a person runs by hand, for tests: an error
// when another account is the owner. uuid.Nil leaves the server with none.
func (m *Mem) SetServerOwner(userID uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if userID != uuid.Nil {
		if _, ok := m.users[userID]; !ok {
			return nil
		}
		if m.serverOwner != uuid.Nil && m.serverOwner != userID {
			return errors.New("memstore: there is an owner already")
		}
	}
	m.serverOwner = userID
	return nil
}

func (m *Mem) ListUsers(_ context.Context, now, problemsSince time.Time, limit int) ([]store.ListedUser, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.listUsersLocked(now)
	total := len(out)
	out = out[:min(limit, total)]
	for i := range out {
		out[i].Progress = m.progressLocked(out[i], problemsSince)
	}
	return out, total, nil
}

func (m *Mem) listUsersLocked(now time.Time) []store.ListedUser {
	used := map[uuid.UUID]time.Time{}
	for _, s := range m.sessions {
		if !now.Before(s.ExpiresAt) || grantRevoked(m, s.Session) {
			continue
		}
		if s.LastSeenAt.After(used[s.UserID]) {
			used[s.UserID] = s.LastSeenAt
		}
	}
	out := make([]store.ListedUser, 0, len(m.users))
	for id, u := range m.users {
		row := store.ListedUser{ID: id, Email: u.Email, Name: u.Name, JoinedAt: u.CreatedAt, Owner: id == m.serverOwner, Verified: m.secrets[id].verified, Blocked: u.DisabledAt != nil}
		if at, ok := used[id]; ok && !row.Blocked {
			row.LastUsedAt = &at
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].JoinedAt.Equal(out[j].JoinedAt) {
			return out[i].JoinedAt.After(out[j].JoinedAt)
		}
		return out[i].ID.String() > out[j].ID.String()
	})
	return out
}
