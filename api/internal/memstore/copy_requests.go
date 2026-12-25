package memstore

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Copy requests (api-v1 v1.90). Every method holds m.mu, so an approval and
// a decline of one request never both succeed.

func (m *Mem) CreateCopyRequest(_ context.Context, hash []byte, in store.CopyRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !catalog.ValidName(in.Set) || !catalog.ValidName(in.FromSet) || in.FromProjectID == in.ProjectID {
		return store.ErrInvalid
	}
	if _, ok := m.envSets[envKey(in.ProjectID, in.Set)]; !ok {
		return store.ErrNotFound
	}
	if _, ok := m.envSets[envKey(in.FromProjectID, in.FromSet)]; !ok {
		return store.ErrNotFound
	}
	if err := m.copyProjectsLocked(in); err != nil {
		return err
	}
	pruneRequestsLocked(m.copyRequests, in.CreatedAt)
	open, replaced := openRequestsLocked(m.copyRequests, in.UserID, in.CreatedAt, func(r store.CopyRequest) bool {
		return r.ProjectID == in.ProjectID && r.Set == in.Set && r.FromProjectID == in.FromProjectID && r.FromSet == in.FromSet
	})
	if open >= store.MaxOpenRequests {
		return store.ErrTooManyCopyRequests
	}
	if m.copyRequests == nil {
		m.copyRequests = map[string]store.CopyRequest{}
	}
	if _, dup := m.copyRequests[hashKey(hash)]; dup {
		return store.ErrConflict
	}
	if replaced != "" {
		r := m.copyRequests[replaced]
		r.ExpiresAt = in.CreatedAt
		m.copyRequests[replaced] = r
	}
	in.State = store.RequestPending
	in.DoneAt = nil
	in.Keys = append([]store.CopyKey(nil), in.Keys...)
	m.copyRequests[hashKey(hash)] = in
	return nil
}

func (m *Mem) GetCopyRequest(_ context.Context, hash []byte) (store.CopyRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.copyRequests[hashKey(hash)]
	if !ok || !m.copyAliveLocked(r) {
		return store.CopyRequest{}, store.ErrNotFound
	}
	r.Keys = append([]store.CopyKey(nil), r.Keys...)
	return r, nil
}

func (m *Mem) ApproveCopyRequest(_ context.Context, hash []byte, userID uuid.UUID, at time.Time, to []string, seal store.EnvCopySealer) (store.CopyRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	req, err := m.openCopyLocked(hash, userID, at)
	if err != nil {
		return store.CopyRequest{}, err
	}
	final, ticked, err := store.TickedCopies(req.Keys, to)
	if err != nil {
		return store.CopyRequest{}, err
	}
	if err := m.copyProjectsLocked(req); err != nil {
		return store.CopyRequest{}, err
	}
	id := envKey(req.ProjectID, req.Set)
	checks := store.CheckCopy(ticked, m.envMaterialLocked(envKey(req.FromProjectID, req.FromSet)), m.envMaterialLocked(id))
	if err := store.BlockedCopies(checks); err != nil {
		return store.CopyRequest{}, err
	}
	values := append([]envValueRec(nil), m.envValues[id]...)
	for _, c := range checks {
		v, err := seal(c)
		if err != nil {
			return store.CopyRequest{}, err
		}
		row := envValueRec{Key: c.To, IsSecret: c.Secret}
		if c.Secret {
			row.Nonce = append([]byte(nil), v.Nonce...)
			row.Ciphertext = append([]byte(nil), v.Ciphertext...)
			row.KeyVersion = v.KeyVersion
		} else {
			row.Plain = v.Plain
		}
		if !c.Exists {
			values = append(values, row)
			continue
		}
		for i := range values {
			if values[i].Key == c.To {
				values[i] = row
			}
		}
	}
	m.setEnvValuesLocked(req.ProjectID, req.Set, values, at)
	set := m.envSets[id]
	set.UpdatedAt = at
	set.UpdatedBy = userID
	m.envSets[id] = set
	m.rehashSetLocked(req.ProjectID, req.Set, at)
	done := at
	req.State, req.DoneAt, req.Keys = store.RequestApproved, &done, final
	m.copyRequests[hashKey(hash)] = req
	req.Keys = append([]store.CopyKey(nil), final...)
	return req, nil
}

func (m *Mem) DeclineCopyRequest(_ context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	req, err := m.openCopyLocked(hash, userID, at)
	if err != nil {
		return err
	}
	done := at
	req.State = store.RequestDeclined
	req.DoneAt = &done
	m.copyRequests[hashKey(hash)] = req
	return nil
}

// dropCopyRequestsLocked removes the requests of a deleted set on either
// side, as the Postgres foreign key cascades do.
func (m *Mem) dropCopyRequestsLocked(projectID uuid.UUID, set string) {
	for k, r := range m.copyRequests {
		if (r.ProjectID == projectID && r.Set == set) || (r.FromProjectID == projectID && r.FromSet == set) {
			delete(m.copyRequests, k)
		}
	}
}

// openCopyLocked is a request of userID that is pending and unexpired, with
// both projects live.
func (m *Mem) openCopyLocked(hash []byte, userID uuid.UUID, at time.Time) (store.CopyRequest, error) {
	req, ok := m.copyRequests[hashKey(hash)]
	if err := m.answerableLocked(req.RequestMeta, ok && m.copyAliveLocked(req), userID, at); err != nil {
		return store.CopyRequest{}, err
	}
	return req, nil
}

func (m *Mem) copyAliveLocked(r store.CopyRequest) bool {
	return m.projectAliveLocked(r.ProjectID) && m.projectAliveLocked(r.FromProjectID)
}

func (m *Mem) copyProjectsLocked(r store.CopyRequest) error {
	if !m.copyAliveLocked(r) {
		return store.ErrNotFound
	}
	if m.projects[r.ProjectID].OrgID != m.projects[r.FromProjectID].OrgID {
		return store.ErrCopyOrgs
	}
	return nil
}

// SetProjectOrg moves a project to another organization. No route does this
// today. It is for tests of the same-organization check of an approval.
func (m *Mem) SetProjectOrg(projectID, orgID uuid.UUID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[projectID]
	p.OrgID = orgID
	m.projects[projectID] = p
}
