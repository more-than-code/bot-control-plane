package memstore

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/schedule"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

func (m *Mem) SetBuiltIn(_ context.Context, projectID uuid.UUID, on map[string]bool, at time.Time) (store.Project, []string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.projectAliveLocked(projectID) {
		return store.Project{}, nil, store.ErrNotFound
	}
	p := m.projects[projectID]
	var changed []string
	for _, name := range store.BuiltInNames() {
		want, asked := on[name]
		sw := p.BuiltIn.Switch(name)
		if !asked || want == sw.On() {
			continue
		}
		changed = append(changed, name)
		sw.OffAt = nil
		if !want {
			sw.OffAt = &at
		}
		if name == store.BuiltInDatabaseJobs && want {
			m.resumeSchedulesLocked(projectID, at)
		}
	}
	m.projects[projectID] = p
	return p, changed, nil
}

func (m *Mem) resumeSchedulesLocked(projectID uuid.UUID, at time.Time) {
	rows := m.databasesLocked().rows
	for id, rec := range rows {
		if rec.ProjectID != projectID || rec.removed || rec.Schedule.Every == schedule.Off {
			continue
		}
		next := rec.Schedule.Next(at, id.String())
		rec.NextRunAt, rec.ScheduledSince = &next, &at
		rows[id] = rec
	}
}

func (m *Mem) LastProjectAudit(_ context.Context, projectID uuid.UUID, action, key string) (store.AuditEntry, error) {
	list, _, err := m.listAudit(func(a store.AuditEntry) bool {
		var detail map[string]any
		if a.ProjectID == nil || *a.ProjectID != projectID || a.Action != action || a.Decision != "allowed" || json.Unmarshal(a.Detail, &detail) != nil {
			return false
		}
		_, ok := detail[key]
		return ok
	}, 1, nil)
	if err != nil {
		return store.AuditEntry{}, err
	}
	if len(list) == 0 {
		return store.AuditEntry{}, store.ErrNotFound
	}
	return list[0], nil
}
