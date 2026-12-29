package memstore

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// A person's own profile (api-v1 v1.123), as db/profile.go. The address of an
// uploaded picture is kept in the user's AvatarURL.

// profileEdits says what the person edited themselves.
type profileEdits struct{ name, avatar bool }

func (m *Mem) SetUserName(_ context.Context, userID uuid.UUID, name string, _ time.Time) (store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[userID]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	u.Name = name
	m.users[userID] = u
	edits := m.profileEdits[userID]
	edits.name = true
	m.profileEdits[userID] = edits
	return u, nil
}

func (m *Mem) PutAvatar(_ context.Context, userID uuid.UUID, a store.Avatar, _ time.Time) error {
	a.Data = bytes.Clone(a.Data)
	return m.editAvatar(userID, store.AvatarPath(userID, a.Version), func() { m.avatars[userID] = a })
}

func (m *Mem) DeleteAvatar(_ context.Context, userID uuid.UUID, _ time.Time) error {
	return m.editAvatar(userID, "", func() { delete(m.avatars, userID) })
}

func (m *Mem) editAvatar(userID uuid.UUID, url string, edit func()) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[userID]
	if !ok {
		return store.ErrNotFound
	}
	u.AvatarURL = url
	m.users[userID] = u
	edits := m.profileEdits[userID]
	edits.avatar = true
	m.profileEdits[userID] = edits
	edit()
	return nil
}

func (m *Mem) GetAvatar(_ context.Context, userID uuid.UUID) (store.Avatar, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.avatars[userID]
	if !ok || m.users[userID].DisabledAt != nil {
		return store.Avatar{}, store.ErrNotFound
	}
	a.Data = bytes.Clone(a.Data)
	return a, nil
}

func (m *Mem) OwnActions(_ context.Context, userID uuid.UUID, since time.Time) ([]store.OwnAction, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	type key struct {
		day                  time.Time
		action, via, project string
	}
	counts := map[key]store.OwnAction{}
	for _, a := range m.audits {
		if a.ActorUserID == nil || *a.ActorUserID != userID || a.At.Before(since) || a.Decision != "allowed" {
			continue
		}
		var detail map[string]any
		if json.Unmarshal(a.Detail, &detail) == nil && detail["late"] != nil {
			continue
		}
		k := key{day: a.At.UTC().Truncate(24 * time.Hour), action: a.Action, via: a.Via}
		if a.ProjectID != nil {
			k.project = a.ProjectID.String()
		}
		c := counts[k]
		c.Day, c.Action, c.Via, c.ProjectID = k.day, k.action, k.via, a.ProjectID
		c.Count++
		counts[k] = c
	}
	out := []store.OwnAction{}
	for _, c := range counts {
		out = append(out, c)
	}
	project := func(a store.OwnAction) string {
		if a.ProjectID == nil {
			return ""
		}
		return a.ProjectID.String()
	}
	slices.SortFunc(out, func(a, b store.OwnAction) int {
		return cmp.Or(b.Day.Compare(a.Day), cmp.Compare(a.Action, b.Action), cmp.Compare(a.Via, b.Via), cmp.Compare(project(a), project(b)))
	})
	return out, nil
}
