package memstore

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// api-v1 v1.70: enrol requests, as db/enroll_requests.go.

func cloneEnrollRequest(r store.EnrollRequest) store.EnrollRequest {
	r.Hash = cloneBytes(r.Hash)
	r.Grants = slices.Clone(r.Grants)
	if r.Name != nil {
		n := *r.Name
		r.Name = &n
	}
	return r
}

func (m *Mem) OpenEnrollRequest(_ context.Context, in store.EnrollRequest) (store.EnrollRequest, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id, ok := m.enrollByHash[hashKey(in.Hash)]; ok {
		return cloneEnrollRequest(m.enrollRequests[id]), false, nil
	}
	if _, ok := m.enrollByCode[in.UserCode]; ok {
		return store.EnrollRequest{}, false, store.ErrConflict
	}
	in = cloneEnrollRequest(in)
	in.Status = store.EnrollPending
	in.DecidedBy, in.DecidedAt, in.OrgID, in.Name, in.Grants, in.HostID = nil, nil, nil, nil, nil, nil
	m.enrollRequests[in.ID] = in
	m.enrollByHash[hashKey(in.Hash)] = in.ID
	m.enrollByCode[in.UserCode] = in.ID
	return cloneEnrollRequest(in), true, nil
}

func (m *Mem) CountEnrollRequests(_ context.Context, addr string, since, now time.Time) (int, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var fromAddr, pending int
	group := store.EnrollRateGroup(addr)
	for _, r := range m.enrollRequests {
		if !r.CreatedAt.Before(since) && store.EnrollRateGroup(r.RemoteAddr) == group {
			fromAddr++
		}
		if r.Status == store.EnrollPending && r.ExpiresAt.After(now) {
			pending++
		}
	}
	return fromAddr, pending, nil
}

func (m *Mem) EnrollRequestByHash(_ context.Context, hash []byte) (store.EnrollRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.enrollByHash[hashKey(hash)]
	if !ok {
		return store.EnrollRequest{}, store.ErrNotFound
	}
	return cloneEnrollRequest(m.enrollRequests[id]), nil
}

func (m *Mem) EnrollRequestByCode(_ context.Context, code string) (store.EnrollRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.enrollByCode[code]
	if !ok {
		return store.EnrollRequest{}, store.ErrNotFound
	}
	return cloneEnrollRequest(m.enrollRequests[id]), nil
}

func (m *Mem) decideEnrollLocked(code string, at time.Time) (store.EnrollRequest, error) {
	id, ok := m.enrollByCode[code]
	if !ok {
		return store.EnrollRequest{}, store.ErrNotFound
	}
	r := m.enrollRequests[id]
	if store.EnrollRequestStatus(r, at) != store.EnrollPending {
		return store.EnrollRequest{}, store.ErrState
	}
	return r, nil
}

func (m *Mem) ApproveEnrollRequest(_ context.Context, code string, in store.EnrollApproval, at time.Time) (store.EnrollRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.decideEnrollLocked(code, at)
	if err != nil {
		return store.EnrollRequest{}, err
	}
	if !m.liveGrantsLocked(in.OrgID, in.Grants) {
		return store.EnrollRequest{}, store.ErrNotFound
	}
	r.Grants = slices.Clone(in.Grants)
	by, org := in.By, in.OrgID
	r.Status = store.EnrollApproved
	r.DecidedBy, r.DecidedAt, r.OrgID = &by, &at, &org
	if in.Name != nil {
		n := *in.Name
		r.Name = &n
	}
	m.enrollRequests[r.ID] = r
	return cloneEnrollRequest(r), nil
}

// liveGrantsLocked reports whether every grant's project is a live project
// of the org.
func (m *Mem) liveGrantsLocked(orgID uuid.UUID, grants []store.TokenGrant) bool {
	for _, g := range grants {
		if !m.liveOrgProjectLocked(orgID, g.ProjectID) {
			return false
		}
	}
	return true
}

func (m *Mem) liveOrgProjectLocked(orgID, id uuid.UUID) bool {
	p, ok := m.projects[id]
	return ok && p.DeletedAt == nil && p.OrgID == orgID
}

func (m *Mem) DenyEnrollRequest(_ context.Context, code string, by uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.decideEnrollLocked(code, at)
	if err != nil {
		return err
	}
	r.Status = store.EnrollDenied
	r.DecidedBy, r.DecidedAt = &by, &at
	m.enrollRequests[r.ID] = r
	return nil
}

func (m *Mem) ConsumeEnrollRequest(_ context.Context, hash []byte, in store.EnrollInput, credentialID uuid.UUID, credentialHash []byte, at time.Time) (store.Host, store.EnrollRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.enrollByHash[hashKey(hash)]
	if !ok {
		secret.Equal(hash, dummyHash)
		return store.Host{}, store.EnrollRequest{}, store.ErrUnauthorized
	}
	r := m.enrollRequests[id]
	if !secret.Equal(hash, r.Hash) || store.EnrollRequestStatus(r, at) != store.EnrollApproved || r.OrgID == nil || r.DecidedBy == nil {
		return store.Host{}, store.EnrollRequest{}, store.ErrUnauthorized
	}
	in.Name = r.Hostname
	if r.Name != nil && *r.Name != "" {
		in.Name = *r.Name
	}
	host, err := m.enrolHostLocked(*r.OrgID, *r.DecidedBy, in, r.Grants, credentialID, credentialHash, at)
	if err != nil {
		return store.Host{}, store.EnrollRequest{}, err
	}
	hostID := host.ID
	r.Status = store.EnrollConsumed
	r.HostID = &hostID
	m.enrollRequests[id] = r
	return host, cloneEnrollRequest(r), nil
}

func (m *Mem) DeleteOldEnrollRequests(_ context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, r := range m.enrollRequests {
		old := false
		switch r.Status {
		case store.EnrollPending, store.EnrollApproved:
			old = r.ExpiresAt.Before(before.Add(-store.EnrollCollectGrace))
		default:
			at := r.CreatedAt
			if r.DecidedAt != nil {
				at = *r.DecidedAt
			}
			old = at.Before(before)
		}
		if old {
			delete(m.enrollRequests, id)
			delete(m.enrollByHash, hashKey(r.Hash))
			delete(m.enrollByCode, r.UserCode)
		}
	}
	return nil
}
