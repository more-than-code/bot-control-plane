package memstore

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

func (m *Mem) CreateInvite(_ context.Context, projectID uuid.UUID, hash []byte, role string, createdBy uuid.UUID, expiresAt, at time.Time, maxUses int) (store.Invite, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, _, err := m.factsLocked(projectID, createdBy, uuid.Nil)
	if err != nil {
		return store.Invite{}, err
	}
	if err := f.Invite(role); err != nil {
		return store.Invite{}, err
	}
	if err := offeredRole(role); err != nil {
		return store.Invite{}, err
	}
	inv := store.Invite{
		ID:        uuid.New(),
		ProjectID: projectID,
		Role:      role,
		CreatedBy: createdBy,
		CreatedAt: at,
		ExpiresAt: expiresAt,
		MaxUses:   maxUses,
	}
	m.invites[inv.ID] = inviteRec{Invite: inv, hash: cloneBytes(hash)}
	m.inviteByHash[hashKey(hash)] = inv.ID
	return inv, nil
}

func (m *Mem) ListInvites(_ context.Context, projectID uuid.UUID, limit int, cursor *store.Cursor) ([]store.Invite, *store.Cursor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.projects[projectID]; !ok || p.DeletedAt != nil {
		return nil, nil, store.ErrNotFound
	}
	var items []store.Invite
	for _, inv := range m.invites {
		if inv.ProjectID == projectID {
			items = append(items, inv.Invite)
		}
	}
	out, next := pageBy(items, limit, cursor, func(inv store.Invite) time.Time { return inv.CreatedAt }, func(inv store.Invite) string { return inv.ID.String() }, true)
	return out, next, nil
}

func (m *Mem) RevokeInvite(_ context.Context, projectID, inviteID uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	inv, ok := m.invites[inviteID]
	if !ok || inv.ProjectID != projectID {
		return store.ErrNotFound
	}
	if inv.RevokedAt == nil {
		inv.RevokedAt = &at
		m.invites[inviteID] = inv
	}
	return nil
}

func (m *Mem) LookupInvite(_ context.Context, tokenHash []byte, userID uuid.UUID, at time.Time) (store.InviteLookup, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inv, ok := m.inviteByHashLocked(tokenHash)
	if !ok || !store.InviteUsable(inv.Invite, at) {
		return store.InviteLookup{}, store.ErrNotFound
	}
	p, ok := m.projects[inv.ProjectID]
	if !ok || p.DeletedAt != nil {
		return store.InviteLookup{}, store.ErrNotFound
	}
	f, _, err := m.factsLocked(inv.ProjectID, inv.CreatedBy, userID)
	if err != nil {
		return store.InviteLookup{}, err
	}
	if f.Invite(inv.Role) != nil {
		return store.InviteLookup{}, store.ErrNotFound
	}
	_, member := m.countedLocked(inv.ProjectID, userID)
	return store.InviteLookup{
		OrgID:         p.OrgID,
		OrgName:       m.orgs[p.OrgID].Name,
		JoinsOrg:      f.Target.OrgRole == "",
		ProjectID:     inv.ProjectID,
		ProjectName:   p.Name,
		Role:          inv.Role,
		AlreadyMember: member,
	}, nil
}

func (m *Mem) AcceptInvite(_ context.Context, tokenHash []byte, userID uuid.UUID, at time.Time) (store.InviteAccept, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inv, ok := m.inviteByHashLocked(tokenHash)
	if !ok || !store.InviteUsable(inv.Invite, at) {
		return store.InviteAccept{}, store.ErrNotFound
	}
	f, p, err := m.factsLocked(inv.ProjectID, inv.CreatedBy, userID)
	if err != nil {
		return store.InviteAccept{}, err
	}
	orgRole, role, err := f.Join(inv.Role)
	if _, known := m.users[userID]; err != nil || !known {
		return store.InviteAccept{}, store.ErrNotFound
	}
	out := store.InviteAccept{InviteID: inv.ID, ProjectID: p.ID, OrgID: p.OrgID, Role: role}
	rec, counts := m.countedLocked(p.ID, userID)
	if counts {
		out.Before = rec.Role
		if !rec.Outside && store.KitRole(rec.Role) == role {
			out.Role = rec.Role // the owner stays the owner
			return out, nil
		}
	}
	if f.Target.OrgRole == "" {
		if out.Removed, err = m.joinOrgLocked(m.orgs[p.OrgID], userID, orgRole, inv.CreatedBy, at); err != nil {
			return store.InviteAccept{}, err
		}
		out.JoinedOrg = true
	}
	if counts && !rec.Outside {
		rec.Role = role
		m.members[memberKey(p.ID, userID)] = rec
	} else {
		_, removed := m.giveLocked(p, userID, role, inv.CreatedBy, at)
		out.Removed = out.Removed.And(removed)
	}
	inv.Uses++
	m.invites[inv.ID] = inv
	return out, nil
}

func (m *Mem) inviteByHashLocked(tokenHash []byte) (inviteRec, bool) {
	id, ok := m.inviteByHash[hashKey(tokenHash)]
	if !ok || !secret.Equal(tokenHash, m.invites[id].hash) {
		secret.Equal(tokenHash, dummyHash)
		return inviteRec{}, false
	}
	return m.invites[id], true
}

func (m *Mem) deleteInvitesLocked(projectID uuid.UUID) {
	for id, inv := range m.invites {
		if inv.ProjectID != projectID {
			continue
		}
		delete(m.inviteByHash, hashKey(inv.hash))
		delete(m.invites, id)
	}
}
