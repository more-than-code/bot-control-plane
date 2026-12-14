package memstore

import (
	"context"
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
	open, replaced := openRequestsLocked(m.setupRequests, in.UserID, in.CreatedAt, func(r store.SetupRequest) bool {
		return r.OrgID == in.OrgID && r.ProjectSlug == in.ProjectSlug && sameHostID(r.HostID, in.HostID)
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
	r.Steps = cloneSteps(r.Steps)
	return r, nil
}

func (m *Mem) SaveSetupRequest(_ context.Context, hash []byte, userID uuid.UUID, projectID uuid.UUID, steps []store.SetupStep, approved bool, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.setupRequests[hashKey(hash)]
	if !ok || !m.setupAliveLocked(r) || r.UserID != userID {
		return store.ErrNotFound
	}
	if r.State != store.RequestPending {
		return store.ErrRequestUsed
	}
	r.ProjectID = projectID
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

// setupAliveLocked is false for a request of a deleted org, or of a deleted
// project once one is set.
func (m *Mem) setupAliveLocked(r store.SetupRequest) bool {
	if _, ok := m.liveOrgLocked(r.OrgID); !ok {
		return false
	}
	return r.ProjectID == uuid.Nil || m.projectAliveLocked(r.ProjectID)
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
		if s.DomainID != nil {
			id := *s.DomainID
			s.DomainID = &id
		}
		out[i] = s
	}
	return out
}
