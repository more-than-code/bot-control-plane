package memstore

import (
	"context"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Protected projects and unlocks (api-v1 v1.103). Every method holds m.mu.

func (m *Mem) SetProjectProtected(_ context.Context, projectID uuid.UUID, on bool, at time.Time) (store.ProtectionChange, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.projectAliveLocked(projectID) {
		return store.ProtectionChange{}, store.ErrNotFound
	}
	p := m.projects[projectID]
	if p.Protected == on {
		return store.ProtectionChange{}, nil
	}
	out := store.ProtectionChange{Changed: true, Ended: m.endUnlockLocked(projectID, at)}
	p.Protected = on
	m.projects[projectID] = p
	if on {
		out.Revoked = m.protectionRevokesLocked(projectID, at, true)
		m.voidConfirmationsLocked(projectID, at)
	}
	return out, nil
}

func (m *Mem) CountProtectionRevokes(_ context.Context, projectID uuid.UUID, at time.Time) (store.ProtectionRevokes, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.protectionRevokesLocked(projectID, at, false), nil
}

// protectionRevokesLocked counts the open invites of every project in its
// organization and the project's join tokens, and revokes them when revoke is true.
func (m *Mem) protectionRevokesLocked(projectID uuid.UUID, at time.Time, revoke bool) store.ProtectionRevokes {
	var n store.ProtectionRevokes
	for id, inv := range m.invites {
		if m.projects[inv.ProjectID].OrgID != m.projects[projectID].OrgID || !store.InviteUsable(inv.Invite, at) {
			continue
		}
		n.Invites++
		if revoke {
			inv.RevokedAt = &at
			m.invites[id] = inv
		}
	}
	for id, tok := range m.tokens {
		if tok.Grant == nil || tok.Grant.ProjectID != projectID || tok.RevokedAt != nil || tok.UsedAt != nil || !tok.ExpiresAt.After(at) {
			continue
		}
		n.JoinTokens++
		if revoke {
			tok.RevokedAt = &at
			m.tokens[id] = tok
		}
	}
	return n
}

func (m *Mem) voidConfirmationsLocked(projectID uuid.UUID, at time.Time) {
	void := func(used **time.Time) {
		if *used == nil {
			*used = &at
		}
	}
	for _, a := range m.assistantActions {
		if a.ProjectID == projectID && a.State == store.ActionWaiting {
			a.State, a.DecidedAt = store.ActionWithdrawn, &at
		}
	}
	for k, c := range m.confirmations {
		if c.row.ProjectID == projectID {
			void(&c.row.UsedAt)
			m.confirmations[k] = c
		}
	}
	for k, c := range m.serviceConfirmations {
		if c.row.ProjectID != nil && *c.row.ProjectID == projectID {
			void(&c.row.UsedAt)
			m.serviceConfirmations[k] = c
		}
	}
	for k, c := range m.catalogWriteConfirmations {
		if c.row.ProjectID == projectID {
			void(&c.row.UsedAt)
			m.catalogWriteConfirmations[k] = c
		}
	}
	for k, c := range m.envSetConfirmations {
		if c.row.ProjectID == projectID {
			void(&c.row.UsedAt)
			m.envSetConfirmations[k] = c
		}
	}
	edge := m.edgeLocked()
	for k, c := range edge.confirmations {
		if c.ProjectID != nil && *c.ProjectID == projectID || c.DomainID != nil && slices.ContainsFunc(edge.domains[*c.DomainID].Assignments, func(a store.DomainAssignment) bool {
			return a.ProjectID == projectID
		}) {
			void(&c.UsedAt)
			edge.confirmations[k] = c
		}
	}
}

func (m *Mem) HostProtectedProjects(_ context.Context, hostID uuid.UUID) ([]uuid.UUID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []uuid.UUID
	for _, a := range m.access {
		if a.HostID == hostID && a.Level == "deploy" && m.projectAliveLocked(a.ProjectID) && m.projects[a.ProjectID].Protected {
			out = append(out, a.ProjectID)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out, nil
}

func (m *Mem) OrgHasProtectedProject(_ context.Context, orgID uuid.UUID) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.projects {
		if p.OrgID == orgID && p.DeletedAt == nil && p.Protected {
			return true, nil
		}
	}
	return false, nil
}

func (m *Mem) ListChangeableProtected(_ context.Context, userID uuid.UUID) ([]store.Project, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.changeableProtectedLocked(userID), nil
}

func (m *Mem) changeableProtectedLocked(userID uuid.UUID) []store.Project {
	var out []store.Project
	for _, p := range m.projects {
		if p.DeletedAt == nil && p.Protected && m.changesProjectLocked(p, userID) {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID.String() < out[j].ID.String() })
	return out
}

func (m *Mem) changesProjectLocked(p store.Project, userID uuid.UUID) bool {
	if r := m.orgMembers[orgMemberKey(p.OrgID, userID)].Role; r == store.OrgRoleOwner || r == store.OrgRoleAdmin {
		return true
	}
	rec, _ := m.countedLocked(p.ID, userID)
	role := rec.Role
	if role == "" {
		return false
	}
	if role == "owner" || role == "admin" {
		return true
	}
	for _, e := range m.entries {
		if e.ProjectID != p.ID {
			continue
		}
		for _, g := range m.grants[e.ID] {
			if g.Subject != "role:"+role && g.Subject != "user:"+userID.String() {
				continue
			}
			if slices.ContainsFunc(g.Actions, func(a string) bool { return a == "run" || a == "stop" || a == "restart" || a == "deploy" }) {
				return true
			}
		}
	}
	return false
}

func (m *Mem) ListProjectChangers(_ context.Context, projectID uuid.UUID) ([]store.ProjectChanger, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.projectAliveLocked(projectID) {
		return nil, nil
	}
	p := m.projects[projectID]
	var out []store.ProjectChanger
	for id, u := range m.users {
		if !m.changesProjectLocked(p, id) {
			continue
		}
		rec, _ := m.countedLocked(p.ID, id)
		c := store.ProjectChanger{UserID: id, Email: u.Email, Name: u.Name, Role: rec.Role, HasPasskey: len(m.userPasskeysLocked(id)) > 0}
		if r := m.orgMembers[orgMemberKey(p.OrgID, id)].Role; r == store.OrgRoleOwner || r == store.OrgRoleAdmin {
			c.OrgRole = r
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Email), strings.ToLower(out[j].Email)
		return a < b || a == b && out[i].UserID.String() < out[j].UserID.String()
	})
	return out, nil
}

func (m *Mem) FindProject(_ context.Context, orgName, slug string) (store.Project, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.projects[m.bySlug[slug]]
	if !ok || p.DeletedAt != nil {
		return store.Project{}, store.ErrNotFound
	}
	o, ok := m.liveOrgLocked(p.OrgID)
	if !ok {
		return store.Project{}, store.ErrNotFound
	}
	name := o.Slug
	if h := m.withHandleLocked(o).Handle; h != nil {
		name = *h
	}
	if name != orgName {
		return store.Project{}, store.ErrNotFound
	}
	return p, nil
}

func (m *Mem) CreateUnlockRequest(_ context.Context, hash []byte, in store.UnlockRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.projectAliveLocked(in.ProjectID) {
		return store.ErrNotFound
	}
	if !m.projects[in.ProjectID].Protected {
		return store.ErrConflict
	}
	if _, ok := m.oauthGrants[in.GrantID]; !ok {
		return store.ErrNotFound
	}
	pruneRequestsLocked(m.unlockRequests, in.CreatedAt)
	open, replaced := openRequestsLocked(m.unlockRequests, in.UserID, in.CreatedAt, func(r store.UnlockRequest) bool {
		return r.ProjectID == in.ProjectID && r.GrantID == in.GrantID
	})
	if open >= store.MaxOpenRequests {
		return store.ErrTooManyUnlockRequests
	}
	if m.unlockRequests == nil {
		m.unlockRequests = map[string]store.UnlockRequest{}
	}
	if _, dup := m.unlockRequests[hashKey(hash)]; dup {
		return store.ErrConflict
	}
	if replaced != "" {
		r := m.unlockRequests[replaced]
		r.ExpiresAt = in.CreatedAt
		m.unlockRequests[replaced] = r
	}
	in.Hash = cloneBytes(hash)
	in.State, in.DoneAt, in.UnlockUntil, in.EndedAt = store.RequestPending, nil, nil, nil
	m.unlockRequests[hashKey(hash)] = in
	return nil
}

func (m *Mem) GetUnlockRequest(_ context.Context, hash []byte) (store.UnlockRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.unlockRequestLocked(hashKey(hash))
}

// unlockRequestLocked is a request of a live project, with its connection
// as it is now.
func (m *Mem) unlockRequestLocked(key string) (store.UnlockRequest, error) {
	r, ok := m.unlockRequests[key]
	if !ok || !m.projectAliveLocked(r.ProjectID) {
		return store.UnlockRequest{}, store.ErrNotFound
	}
	g := m.oauthGrants[r.GrantID]
	r.ClientName, r.ConnectedAt, r.LastUsedAt, r.GrantRevoked = m.oauthClients[g.ClientID].Name, g.CreatedAt, cloneTime(g.LastUsedAt), g.RevokedAt != nil
	return r, nil
}

func (m *Mem) ApproveUnlockRequest(_ context.Context, hash []byte, userID uuid.UUID, at time.Time) (store.UnlockRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.answerUnlockLocked(hash, userID, at)
	if err != nil {
		return store.UnlockRequest{}, err
	}
	if !m.projects[r.ProjectID].Protected {
		return store.UnlockRequest{}, store.ErrConflict
	}
	m.endUnlockLocked(r.ProjectID, at)
	until := at.Add(store.UnlockFor)
	r.State, r.DoneAt, r.UnlockUntil = store.RequestApproved, &at, &until
	m.unlockRequests[hashKey(hash)] = r
	return r, nil
}

func (m *Mem) DeclineUnlockRequest(_ context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.answerUnlockLocked(hash, userID, at)
	if err != nil {
		return err
	}
	r.State, r.DoneAt = store.RequestDeclined, &at
	m.unlockRequests[hashKey(hash)] = r
	return nil
}

func (m *Mem) answerUnlockLocked(hash []byte, userID uuid.UUID, at time.Time) (store.UnlockRequest, error) {
	r, err := m.unlockRequestLocked(hashKey(hash))
	if err != nil || r.UserID != userID {
		return store.UnlockRequest{}, store.ErrNotFound
	}
	return r, r.OpenErr(at)
}

func (m *Mem) OpenUnlock(_ context.Context, projectID uuid.UUID, at time.Time) (store.UnlockRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.unlockRequests {
		if r, ok := m.openUnlockLocked(k, at); ok && r.ProjectID == projectID {
			return r, nil
		}
	}
	return store.UnlockRequest{}, store.ErrNotFound
}

// openUnlockLocked is the request under key when it is an unlock that holds at at.
func (m *Mem) openUnlockLocked(key string, at time.Time) (store.UnlockRequest, bool) {
	r, err := m.unlockRequestLocked(key)
	return r, err == nil && r.StateAt(at) == store.RequestApproved && m.projects[r.ProjectID].Protected
}

// endUnlockLocked ends the project's unlock and returns it when it held at at.
func (m *Mem) endUnlockLocked(projectID uuid.UUID, at time.Time) *store.UnlockRequest {
	for k := range m.unlockRequests {
		if r, ok := m.openUnlockLocked(k, at); ok && r.ProjectID == projectID {
			r.EndedAt = &at
			m.unlockRequests[k] = r
			return &r
		}
	}
	return nil
}

func (m *Mem) EndUnlock(_ context.Context, projectID uuid.UUID, at time.Time) (store.UnlockRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.endUnlockLocked(projectID, at); r != nil {
		return *r, nil
	}
	return store.UnlockRequest{}, store.ErrNotFound
}

func (m *Mem) EndUserUnlocks(_ context.Context, userID uuid.UUID, at time.Time) ([]store.UnlockRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.UnlockRequest
	for k := range m.unlockRequests {
		if r, ok := m.openUnlockLocked(k, at); ok && r.UserID == userID {
			r.EndedAt = &at
			m.unlockRequests[k] = r
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ProjectID.String() < out[j].ProjectID.String() })
	return out, nil
}

func (m *Mem) ListProtectionAudit(_ context.Context, userID uuid.UUID, actions []string, since time.Time, limit int) ([]store.AuditEntry, error) {
	m.mu.Lock()
	owned := map[uuid.UUID]bool{}
	for id, p := range m.projects {
		rec, _ := m.countedLocked(id, userID)
		owned[id] = p.DeletedAt == nil && (rec.Role == storeRoleOwner ||
			m.orgMembers[orgMemberKey(p.OrgID, userID)].Role == store.OrgRoleOwner)
	}
	m.mu.Unlock()
	items, _, err := m.listAudit(func(a store.AuditEntry) bool {
		return a.ProjectID != nil && owned[*a.ProjectID] && a.Decision == "allowed" && !a.At.Before(since) && slices.Contains(actions, a.Action)
	}, limit, nil)
	return items, err
}
