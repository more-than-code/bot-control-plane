package memstore

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

func (m *Mem) SetLogLimit(_ context.Context, projectID uuid.UUID, limit *store.LogLimit) (store.Project, *store.LogLimit, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.projectAliveLocked(projectID) {
		return store.Project{}, nil, store.ErrNotFound
	}
	p := m.projects[projectID]
	before := p.LogLimit
	p.LogLimit = nil
	if limit != nil {
		v := *limit
		p.LogLimit = &v
	} else {
		for _, a := range m.access {
			if a.ProjectID == projectID {
				delete(m.logChecks, accessKey(a.HostID, projectID))
			}
		}
	}
	m.projects[projectID] = p
	return p, before, nil
}

func (m *Mem) ListHostLogLimits(_ context.Context, hostID uuid.UUID) ([]store.HostLogLimit, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.HostLogLimit{}
	for _, a := range m.access {
		p := m.projects[a.ProjectID]
		if a.HostID == hostID && a.Level == "deploy" && p.DeletedAt == nil && p.LogLimit != nil {
			out = append(out, store.HostLogLimit{ProjectID: p.ID, Slug: p.Slug, LogLimit: *p.LogLimit})
		}
	}
	slices.SortFunc(out, func(a, b store.HostLogLimit) int { return cmp.Compare(a.Slug, b.Slug) })
	return out, nil
}

func (m *Mem) SaveLogCheck(_ context.Context, hostID uuid.UUID, slug string, in store.LogCheck) (*uuid.UUID, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := hostID.String()
	var projectID *uuid.UUID
	if slug == "" {
		if _, ok := m.edgeLocked().hostEdges[hostID]; !ok {
			return nil, false, store.ErrNotFound
		}
	} else {
		for _, a := range m.access {
			p := m.projects[a.ProjectID]
			if a.HostID == hostID && a.Level == "deploy" && p.Slug == slug && p.DeletedAt == nil && p.LogLimit != nil {
				id := p.ID
				projectID, key = &id, accessKey(hostID, id)
			}
		}
		if projectID == nil {
			return nil, false, store.ErrNotFound
		}
	}
	next, newer := m.logChecks[key].Next(in)
	if newer {
		if m.logChecks == nil {
			m.logChecks = map[string]store.LogCheck{}
		}
		m.logChecks[key] = next
	}
	return projectID, newer, nil
}

func (m *Mem) ListLogChecks(_ context.Context, projectID uuid.UUID) ([]store.HostLogChecks, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.HostLogChecks{}
	for _, a := range m.access {
		if h := m.hosts[a.HostID]; a.ProjectID == projectID && a.Level == "deploy" && h.RevokedAt == nil && m.projectAliveLocked(projectID) {
			out = append(out, store.HostLogChecks{HostID: a.HostID, Apps: m.logChecks[accessKey(a.HostID, projectID)], Web: m.logChecks[a.HostID.String()]})
		}
	}
	slices.SortFunc(out, func(a, b store.HostLogChecks) int {
		return cmp.Or(cmp.Compare(m.hosts[a.HostID].Name, m.hosts[b.HostID].Name), cmp.Compare(a.HostID.String(), b.HostID.String()))
	})
	return out, nil
}

func (m *Mem) ForgetLogTails(_ context.Context, now time.Time, keepDays int) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for id, row := range m.imageDeploys {
		if row.LogTail == nil {
			continue
		}
		days, oldest := keepDays, row.StartedAt
		if limit := m.projects[m.entries[row.EntryID].ProjectID].LogLimit; limit != nil {
			days = min(days, limit.Days)
		}
		if since, ok := m.logTailSince[id]; ok && since.Before(oldest) {
			oldest = since
		}
		if oldest.Before(now.AddDate(0, 0, -days)) {
			row.LogTail = nil
			m.imageDeploys[id] = row
			n++
		}
	}
	return n, nil
}
