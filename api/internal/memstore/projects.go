package memstore

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/project"
)

func (m *Mem) CreateProject(_ context.Context, orgID, ownerID uuid.UUID, name, baseSlug string, at time.Time) (store.Project, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[ownerID]; !ok {
		return store.Project{}, store.ErrNotFound
	}
	if m.orgRoleLocked(orgID, ownerID) == "" {
		return store.Project{}, store.ErrNotFound
	}
	slug, err := store.Unique(baseSlug, 80, func(s string) bool {
		_, taken := m.bySlug[s]
		return taken
	})
	if err != nil {
		return store.Project{}, err
	}
	p := store.Project{
		ID:         uuid.New(),
		OrgID:      orgID,
		Name:       name,
		Slug:       slug,
		Role:       storeRoleOwner,
		Via:        store.ViaMember,
		Visibility: project.Private,
		CreatedBy:  ownerID,
		CreatedAt:  at,
	}
	stored := p
	stored.Role, stored.Via = "", ""
	m.projects[p.ID] = stored
	m.bySlug[slug] = p.ID
	m.members[memberKey(p.ID, ownerID)] = memberRec{
		ProjectID: p.ID,
		UserID:    ownerID,
		Role:      storeRoleOwner,
		AddedBy:   ownerID,
		CreatedAt: at,
	}
	return p, nil
}

const storeRoleOwner = "owner"

func (m *Mem) projectAccessLocked(p store.Project, userID uuid.UUID) store.ProjectAccess {
	rec, _ := m.countedLocked(p.ID, userID)
	return store.ProjectAccess{OrgID: p.OrgID, MemberRole: rec.Role, Outside: rec.Outside, OrgRole: m.orgRoleLocked(p.OrgID, userID), Visibility: p.Visibility}
}

// reachableProjectsLocked is the projects the person has a role in, and with
// visible also those that only their visibility opens.
func (m *Mem) reachableProjectsLocked(userID uuid.UUID, orgID *uuid.UUID, visible bool) []store.Project {
	var items []store.Project
	for _, p := range m.projects {
		if p.DeletedAt != nil || (orgID != nil && p.OrgID != *orgID) {
			continue
		}
		p.Role, p.Via = m.projectAccessLocked(p, userID).Standing()
		if p.Role == "" || p.Via == store.ViaVisibility && !visible {
			continue
		}
		p.OrgName = m.orgs[p.OrgID].Name
		items = append(items, p)
	}
	return items
}

func (m *Mem) ListVisibleProjects(_ context.Context, userID uuid.UUID, orgID *uuid.UUID, limit int, cursor *store.Cursor) ([]store.Project, *store.Cursor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out, next := pageProjects(m.reachableProjectsLocked(userID, orgID, true), limit, cursor)
	return out, next, nil
}

func (m *Mem) ListAllProjects(_ context.Context, userID uuid.UUID) ([]store.Project, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out, _ := pageProjects(m.reachableProjectsLocked(userID, nil, false), 10000, nil)
	return out, nil
}

func (m *Mem) ListOrgProjects(_ context.Context, orgID, userID uuid.UUID) ([]store.Project, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.liveOrgLocked(orgID); !ok {
		return nil, store.ErrNotFound
	}
	out, _ := pageProjects(m.reachableProjectsLocked(userID, &orgID, false), 10000, nil)
	if out == nil {
		out = []store.Project{}
	}
	return out, nil
}

func (m *Mem) GetProject(_ context.Context, id uuid.UUID) (store.Project, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.projects[id]
	if !ok || p.DeletedAt != nil {
		return store.Project{}, store.ErrNotFound
	}
	return p, nil
}

func (m *Mem) Role(_ context.Context, projectID, userID uuid.UUID) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.projects[projectID]
	if !ok || p.DeletedAt != nil {
		return "", store.ErrNotFound
	}
	mem, ok := m.countedLocked(projectID, userID)
	if !ok {
		return "", store.ErrNotFound
	}
	return mem.Role, nil
}

func (m *Mem) ProjectAccess(_ context.Context, projectID, userID uuid.UUID) (store.ProjectAccess, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.projects[projectID]
	if !ok || p.DeletedAt != nil {
		return store.ProjectAccess{}, store.ErrNotFound
	}
	return m.projectAccessLocked(p, userID), nil
}

func (m *Mem) RenameProject(_ context.Context, id uuid.UUID, name string) (store.Project, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.projects[id]
	if !ok || p.DeletedAt != nil {
		return store.Project{}, store.ErrNotFound
	}
	p.Name = name
	m.projects[id] = p
	return p, nil
}

func (m *Mem) DeleteProject(_ context.Context, id uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.projects[id]
	if !ok || p.DeletedAt != nil {
		return store.ErrNotFound
	}
	m.deleteProjectLocked(id, at)
	return nil
}

// deleteProjectLocked is api-v1 v1.24 item 7: no host is revoked. The
// project's access rows go, join tokens granting it are revoked, and its
// services are marked gone (a gone row keeps its time).
func (m *Mem) deleteProjectLocked(id uuid.UUID, at time.Time) {
	p := m.projects[id]
	p.DeletedAt = &at
	m.projects[id] = p
	for key, a := range m.access {
		if a.ProjectID == id {
			delete(m.access, key)
			delete(m.logChecks, key)
		}
	}
	for tid, tok := range m.tokens {
		if tok.Grant != nil && tok.Grant.ProjectID == id && tok.RevokedAt == nil && tok.UsedAt == nil {
			t := at
			tok.RevokedAt = &t
			m.tokens[tid] = tok
		}
	}
	for sid, svc := range m.services {
		if svc.ProjectID != nil && *svc.ProjectID == id && svc.GoneAt == nil {
			t := at
			svc.GoneAt = &t
			m.services[sid] = svc
		}
	}
	m.deleteInvitesLocked(id)
	m.dropProjectEdgeLocked(id)
	m.deleteCatalogLocked(id)
	m.deleteSecretsLocked(id)
}

func (m *Mem) revokeCredsLocked(hostID uuid.UUID, at time.Time) {
	for id, c := range m.creds {
		if c.HostID == hostID && c.RevokedAt == nil {
			t := at
			c.RevokedAt = &t
			m.creds[id] = c
		}
	}
}

// markHostServicesGoneLocked sets gone_at to the host's revoke time on rows
// that are still present. An already-gone row keeps its time. The caller holds m.mu.
func (m *Mem) markHostServicesGoneLocked(hostID uuid.UUID) {
	h, ok := m.hosts[hostID]
	if !ok || h.RevokedAt == nil {
		return
	}
	for id, s := range m.services {
		if s.HostID != hostID || s.GoneAt != nil {
			continue
		}
		gone := *h.RevokedAt
		s.GoneAt = &gone
		m.services[id] = s
	}
}

func pageProjects(items []store.Project, limit int, cursor *store.Cursor) ([]store.Project, *store.Cursor) {
	return pageBy(items, limit, cursor, func(p store.Project) time.Time { return p.CreatedAt }, func(p store.Project) string { return p.ID.String() }, false)
}
