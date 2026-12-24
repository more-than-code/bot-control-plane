package memstore

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/handle"
)

// orgHandleRec is a row of app.org_handles, keyed by name. OrgID uuid.Nil is
// a name held from everyone.
type orgHandleRec struct {
	OrgID   uuid.UUID
	Current bool
	TakenAt time.Time
}

// orgHandles is the kit's handle.Store. Its clock is the real one, as
// Postgres uses now().
type orgHandles struct{ m *Mem }

func (m *Mem) OrgHandles() handle.Store { return orgHandles{m} }

// AgeOrgHandles moves the times the org's names were taken back by d. It is
// a test helper.
func (m *Mem) AgeOrgHandles(orgID uuid.UUID, d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, h := range m.orgHandles {
		if h.OrgID == orgID {
			h.TakenAt = h.TakenAt.Add(-d)
			m.orgHandles[name] = h
		}
	}
}

// withHandleLocked sets the org's current unique name on o.
func (m *Mem) withHandleLocked(o store.Org) store.Org {
	o.Handle = nil
	for name, h := range m.orgHandles {
		if h.OrgID == o.ID && h.Current {
			o.Handle = &name
		}
	}
	return o
}

func (m *Mem) lookHandleLocked(personID, orgID, name string) (state handle.State, current bool, err error) {
	rec, exists := m.orgHandles[name]
	if orgID == "" {
		if exists {
			return handle.Held, false, nil
		}
		return handle.Free, false, nil
	}
	person, perr := uuid.Parse(personID)
	org, oerr := uuid.Parse(orgID)
	if perr != nil || oerr != nil || m.orgRoleLocked(org, person) != store.OrgRoleOwner {
		return handle.Held, false, handle.ErrNotOwner
	}
	own := exists && rec.OrgID == org
	if own && rec.Current {
		return handle.Own, true, nil
	}
	var last time.Time
	names := 0
	for _, h := range m.orgHandles {
		if h.OrgID != org {
			continue
		}
		names++
		if h.TakenAt.After(last) {
			last = h.TakenAt
		}
	}
	// The first name is not a rename, so one row sets no date.
	after := last.Add(handle.RenameInterval)
	switch {
	case names > 1 && after.After(time.Now()):
		return handle.Held, false, &handle.TooSoon{After: after}
	case own:
		return handle.Own, false, nil
	case exists:
		return handle.Held, false, nil
	}
	return handle.Free, false, nil
}

func (h orgHandles) Look(_ context.Context, personID, orgID, name string) (handle.State, error) {
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	state, _, err := h.m.lookHandleLocked(personID, orgID, name)
	return state, err
}

func (h orgHandles) Rename(_ context.Context, personID, orgID, name string) error {
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	state, current, err := h.m.lookHandleLocked(personID, orgID, name)
	if err != nil || current {
		return err
	}
	if state == handle.Held {
		return handle.ErrUnavailable
	}
	org, err := uuid.Parse(orgID)
	if err != nil {
		return handle.ErrNotOwner
	}
	for old, rec := range h.m.orgHandles {
		if rec.OrgID == org && rec.Current {
			rec.Current = false
			h.m.orgHandles[old] = rec
		}
	}
	h.m.orgHandles[name] = orgHandleRec{OrgID: org, Current: true, TakenAt: time.Now()}
	return nil
}

func (h orgHandles) Hold(_ context.Context, name string) error {
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	if _, exists := h.m.orgHandles[name]; !exists {
		h.m.orgHandles[name] = orgHandleRec{TakenAt: time.Now()}
	}
	return nil
}
