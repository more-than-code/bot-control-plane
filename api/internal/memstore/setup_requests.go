package memstore

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Setup requests (api-v1 v1.76). Every method holds m.mu, so an approval
// and a decline of one request never both succeed.

func (m *Mem) CreateSetupRequest(_ context.Context, hash []byte, in store.SetupRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.liveOrgLocked(in.OrgID); !ok {
		return store.ErrNotFound
	}
	pruneRequestsLocked(m.setupRequests, in.CreatedAt)
	subject, hosts := in.SubjectSlugs(), in.SubjectHosts()
	open, replaced := openRequestsLocked(m.setupRequests, in.UserID, in.CreatedAt, func(r store.SetupRequest) bool {
		return r.OrgID == in.OrgID && r.SubjectSlugs() == subject && sameHostID(r.HostID, in.HostID) &&
			slices.Equal(r.SubjectHosts(), hosts)
	})
	if open >= store.MaxOpenRequests {
		return store.ErrTooManySetupRequests
	}
	if m.setupRequests == nil {
		m.setupRequests = map[string]store.SetupRequest{}
	}
	if _, dup := m.setupRequests[hashKey(hash)]; dup {
		return store.ErrConflict
	}
	if replaced != "" {
		r := m.setupRequests[replaced]
		r.ExpiresAt = in.CreatedAt
		m.setupRequests[replaced] = r
	}
	in.State = store.RequestPending
	in.DoneAt = nil
	in.Projects = slices.Clone(in.Projects)
	in.Hosts = append([]store.SetupHost{}, in.Hosts...)
	in.Steps = cloneSteps(in.Steps)
	m.setupRequests[hashKey(hash)] = in
	return nil
}

func (m *Mem) GetSetupRequest(_ context.Context, hash []byte) (store.SetupRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.setupRequests[hashKey(hash)]
	if !ok || !m.setupAliveLocked(r) {
		return store.SetupRequest{}, store.ErrNotFound
	}
	r.Projects = slices.Clone(r.Projects)
	r.Hosts = slices.Clone(r.Hosts)
	r.Steps = cloneSteps(r.Steps)
	return r, nil
}

func (m *Mem) SaveSetupRequest(_ context.Context, hash []byte, userID uuid.UUID, projects []store.SetupProject, steps []store.SetupStep, approved bool, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.setupRequests[hashKey(hash)]
	if !ok || !m.setupAliveLocked(r) || r.UserID != userID {
		return store.ErrNotFound
	}
	if r.State != store.RequestPending {
		return store.ErrRequestUsed
	}
	r.Projects = slices.Clone(projects)
	r.Steps = cloneSteps(steps)
	if approved {
		done := at
		r.State = store.RequestApproved
		r.DoneAt = &done
	}
	m.setupRequests[hashKey(hash)] = r
	return nil
}

func (m *Mem) DeclineSetupRequest(_ context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.setupRequests[hashKey(hash)]
	if !ok || !m.setupAliveLocked(r) || r.UserID != userID {
		return store.ErrNotFound
	}
	if err := r.OpenErr(at); err != nil {
		return err
	}
	done := at
	r.State = store.RequestDeclined
	r.DoneAt = &done
	m.setupRequests[hashKey(hash)] = r
	return nil
}

// setupAliveLocked is false for a request of a deleted org, or for one
// project that is deleted.
func (m *Mem) setupAliveLocked(r store.SetupRequest) bool {
	if _, ok := m.liveOrgLocked(r.OrgID); !ok {
		return false
	}
	return len(r.Projects) != 1 || r.Projects[0].ID == uuid.Nil || m.projectAliveLocked(r.Projects[0].ID)
}

func sameHostID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func cloneSteps(in []store.SetupStep) []store.SetupStep {
	out := make([]store.SetupStep, len(in))
	for i, s := range in {
		s.Images = append([]string(nil), s.Images...)
		if s.HostID != nil {
			id := *s.HostID
			s.HostID = &id
		}
		if s.DomainID != nil {
			id := *s.DomainID
			s.DomainID = &id
		}
		out[i] = s
	}
	return out
}
