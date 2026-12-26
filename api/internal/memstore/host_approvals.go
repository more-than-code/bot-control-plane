package memstore

import (
	"context"
	"encoding/hex"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Host approval requests (api-v1 v1.104), as db/host_approvals.go. Every
// method holds m.mu, so an approval is one step here too.

func cloneHostApproval(r store.HostApprovalRequest) store.HostApprovalRequest {
	r.Items = slices.Clone(r.Items)
	r.Grant = cloneTokenGrant(r.Grant)
	return r
}

func cloneTokenGrant(g *store.TokenGrant) *store.TokenGrant {
	if g == nil {
		return nil
	}
	c := *g
	return &c
}

func (m *Mem) CreateHostApproval(_ context.Context, hash []byte, in store.HostApprovalRequest) (store.HostApprovalRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	none := store.HostApprovalRequest{}
	if _, ok := m.liveOrgLocked(in.OrgID); !ok {
		return none, store.ErrNotFound
	}
	open, same := openRequestsLocked(m.hostApprovals, in.UserID, in.CreatedAt, func(r store.HostApprovalRequest) bool {
		return r.OrgID == in.OrgID
	})
	if same != "" {
		return none, store.ErrHostApprovalOpen
	}
	if open >= store.MaxOpenRequests {
		return none, store.ErrTooManyHostApprovals
	}
	in.ExpiresAt = in.CreatedAt
	moved := map[uuid.UUID]store.EnrollRequest{}
	for _, it := range in.Items {
		if it.State != store.HostApprovalWaiting {
			continue
		}
		r, ok := m.enrollRequests[it.EnrollID]
		if !ok || store.EnrollRequestStatus(r, in.CreatedAt) != store.EnrollPending {
			return none, store.ErrState
		}
		if until := r.CreatedAt.Add(store.HostApprovalWait); until.After(r.ExpiresAt) {
			r.ExpiresAt = until
		}
		moved[it.EnrollID] = r
		if r.ExpiresAt.After(in.ExpiresAt) {
			in.ExpiresAt = r.ExpiresAt
		}
	}
	for id, r := range moved {
		m.enrollRequests[id] = r
	}
	if m.hostApprovals == nil {
		m.hostApprovals = map[string]store.HostApprovalRequest{}
	}
	in.State, in.DoneAt = store.RequestPending, nil
	m.hostApprovals[hashKey(hash)] = cloneHostApproval(in)
	return cloneHostApproval(in), nil
}

func (m *Mem) GetHostApproval(_ context.Context, hash []byte) (store.HostApprovalRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hostApprovalLocked(hash)
}

// hostApprovalLocked is a request of a live org.
func (m *Mem) hostApprovalLocked(hash []byte) (store.HostApprovalRequest, error) {
	r, ok := m.hostApprovals[hashKey(hash)]
	if !ok {
		return store.HostApprovalRequest{}, store.ErrNotFound
	}
	if _, live := m.liveOrgLocked(r.OrgID); !live {
		return store.HostApprovalRequest{}, store.ErrNotFound
	}
	return cloneHostApproval(r), nil
}

// openHostApprovalLocked is userID's request, still open at at.
func (m *Mem) openHostApprovalLocked(hash []byte, userID uuid.UUID, at time.Time) (store.HostApprovalRequest, error) {
	r, err := m.hostApprovalLocked(hash)
	if err != nil || r.UserID != userID {
		return store.HostApprovalRequest{}, store.ErrNotFound
	}
	return r, r.OpenErr(at)
}

func (m *Mem) ApproveHostApproval(_ context.Context, hash []byte, userID uuid.UUID, codes []string, grant *store.TokenGrant, at time.Time) (store.HostApprovalRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	req, err := m.openHostApprovalLocked(hash, userID, at)
	if err != nil {
		return store.HostApprovalRequest{}, err
	}
	if grant != nil {
		p, ok := m.projects[grant.ProjectID]
		if !ok || p.DeletedAt != nil || p.OrgID != req.OrgID {
			return store.HostApprovalRequest{}, store.ErrNotFound
		}
	}
	for i := range req.Items {
		it := &req.Items[i]
		if it.State != store.HostApprovalWaiting {
			continue
		}
		ticked := slices.Contains(codes, it.Code)
		var block store.HostApprovalBlock
		if ticked {
			r, found := m.enrollRequests[it.EnrollID]
			block = store.HostApprovalCheck(r, found, req.OrgID, at)
			if block.Code == "" {
				by, org := userID, req.OrgID
				r.Status = store.EnrollApproved
				r.DecidedBy, r.DecidedAt, r.OrgID, r.Grant = &by, &at, &org, cloneTokenGrant(grant)
				m.enrollRequests[r.ID] = r
			}
		}
		it.Settle(ticked, block)
	}
	req.Grant, req.State, req.DoneAt = grant, store.RequestApproved, &at
	m.hostApprovals[hashKey(hash)] = cloneHostApproval(req)
	return cloneHostApproval(req), nil
}

func (m *Mem) DeclineHostApproval(_ context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	req, err := m.openHostApprovalLocked(hash, userID, at)
	if err != nil {
		return err
	}
	req.State, req.DoneAt = store.RequestDeclined, &at
	m.hostApprovals[hashKey(hash)] = req
	return nil
}

func (m *Mem) EnrollRequestByID(_ context.Context, id uuid.UUID) (store.EnrollRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.enrollRequests[id]
	if !ok {
		return store.EnrollRequest{}, store.ErrNotFound
	}
	return cloneEnrollRequest(r), nil
}

func (m *Mem) HostApprovalOf(_ context.Context, enrollID uuid.UUID) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, r := range m.hostApprovals {
		for _, it := range r.Items {
			if it.EnrollID == enrollID && it.State == store.HostApprovalApproved {
				return hex.DecodeString(key)
			}
		}
	}
	return nil, store.ErrNotFound
}

func (m *Mem) DeleteOldHostApprovals(_ context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, r := range m.hostApprovals {
		ended := r.ExpiresAt
		if r.DoneAt != nil {
			ended = *r.DoneAt
		}
		if ended.Before(before) {
			delete(m.hostApprovals, key)
		}
	}
	return nil
}
