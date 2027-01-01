package memstore

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/handle"
	kitorg "github.com/more-than-code/product-kit/server/org"
	"github.com/more-than-code/product-kit/server/project"
)

// Who may open a project, and who changes its people (api-v1 v1.126). The
// Postgres store in db/people.go is the model; every method holds m.mu.

// countedLocked is the person's row on the project when it counts: they are in
// its organization, or the row is marked outside and they are not.
func (m *Mem) countedLocked(projectID, userID uuid.UUID) (memberRec, bool) {
	rec, ok := m.members[memberKey(projectID, userID)]
	if !ok {
		return memberRec{}, false
	}
	_, inOrg := m.orgMembers[orgMemberKey(m.projects[projectID].OrgID, userID)]
	if rec.Outside == inOrg {
		return memberRec{}, false
	}
	return rec, true
}

// SetOutside marks a role on a project, as the operator of the database does
// by hand. It makes the row when there is none. It is a test helper.
func (m *Mem) SetOutside(projectID, userID uuid.UUID, role string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.members[memberKey(projectID, userID)] = memberRec{ProjectID: projectID, UserID: userID, Role: role, AddedBy: userID, CreatedAt: m.projects[projectID].CreatedAt, Outside: true}
}

// LeaveRole writes a role that may not count, as an older server left it. It
// is a test helper.
func (m *Mem) LeaveRole(projectID, userID uuid.UUID, role string) {
	m.SetOutside(projectID, userID, role)
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.members[memberKey(projectID, userID)]
	rec.Outside = false
	m.members[memberKey(projectID, userID)] = rec
}

// PutOrgMember and PutInvite write one row past every rule, as rows from an
// older server. They are test helpers.
func (m *Mem) PutOrgMember(orgID, userID uuid.UUID, role string, at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.orgMembers[orgMemberKey(orgID, userID)] = orgMemberRec{OrgID: orgID, UserID: userID, Role: role, AddedBy: userID, AddedAt: at}
}

func (m *Mem) PutInvite(projectID uuid.UUID, hash []byte, role string, by uuid.UUID, at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inv := store.Invite{ID: uuid.New(), ProjectID: projectID, Role: role, CreatedBy: by, CreatedAt: at, ExpiresAt: at.Add(time.Hour), MaxUses: 5}
	m.invites[inv.ID] = inviteRec{Invite: inv, hash: cloneBytes(hash)}
	m.inviteByHash[hashKey(hash)] = inv.ID
}

// MakeOrg turns the person's account into an ordinary organization without a
// unique name. It is a test helper.
func (m *Mem) MakeOrg(orgID uuid.UUID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o := m.orgs[orgID]
	o.Personal, o.PersonalOf = false, nil
	m.orgs[orgID] = o
}

func accountOf(o store.Org) string {
	if o.PersonalOf == nil {
		return ""
	}
	return o.PersonalOf.String()
}

func (m *Mem) personLocked(p store.Project, userID uuid.UUID) project.Person {
	rec := m.members[memberKey(p.ID, userID)]
	return project.Person{OrgRole: m.orgRoleLocked(p.OrgID, userID), ProjectRole: store.KitRole(rec.Role), Outside: rec.Outside}
}

// factsLocked reads what the kit's rules decide by, for a live project.
func (m *Mem) factsLocked(projectID, actorID, targetID uuid.UUID) (project.Facts, store.Project, error) {
	p, ok := m.projects[projectID]
	if !ok || p.DeletedAt != nil {
		return project.Facts{}, p, store.ErrNotFound
	}
	o, ok := m.liveOrgLocked(p.OrgID)
	if !ok {
		return project.Facts{}, p, store.ErrNotFound
	}
	return project.Facts{ActorID: actorID.String(), TargetID: targetID.String(), Actor: m.personLocked(p, actorID), Target: m.personLocked(p, targetID),
		Visibility: p.Visibility, AccountOf: accountOf(o)}, p, nil
}

// endRolesLocked is endRoles of the Postgres store.
func (m *Mem) endRolesLocked(orgID uuid.UUID, projectID *uuid.UUID, userID uuid.UUID, at time.Time) store.OrgRemoval {
	var out store.OrgRemoval
	for id, p := range m.projects {
		if p.OrgID != orgID || projectID != nil && id != *projectID {
			continue
		}
		for _, e := range m.entries {
			if e.ProjectID == id {
				m.grants[e.ID] = slices.DeleteFunc(slices.Clone(m.grants[e.ID]), func(g store.CatalogGrant) bool { return g.Subject == "user:"+userID.String() })
			}
		}
		rec, ok := m.members[memberKey(id, userID)]
		if !ok {
			continue
		}
		delete(m.members, memberKey(id, userID))
		if rec.Role == storeRoleOwner && p.DeletedAt == nil {
			out.Passed = append(out.Passed, id)
		}
	}
	if len(out.Passed) == 0 {
		return out
	}
	for _, om := range m.orgMembers {
		if om.OrgID == orgID && om.Role == store.OrgRoleOwner {
			out.NewOwner = om.UserID
		}
	}
	for _, id := range out.Passed {
		m.members[memberKey(id, out.NewOwner)] = memberRec{ProjectID: id, UserID: out.NewOwner, Role: storeRoleOwner, AddedBy: userID, CreatedAt: at}
	}
	return out
}

func (m *Mem) joinOrgLocked(o store.Org, userID uuid.UUID, role string, by uuid.UUID, at time.Time) (store.OrgRemoval, error) {
	if err := (kitorg.Facts{AccountOf: accountOf(o)}).Join(role); err != nil {
		return store.OrgRemoval{}, err
	}
	removed := m.endRolesLocked(o.ID, nil, userID, at)
	m.orgMembers[orgMemberKey(o.ID, userID)] = orgMemberRec{OrgID: o.ID, UserID: userID, Role: role, AddedBy: by, AddedAt: at}
	return removed, nil
}

func (m *Mem) revokeInvitesLocked(orgID, makerID uuid.UUID, at time.Time) {
	for id, inv := range m.invites {
		if inv.CreatedBy == makerID && inv.RevokedAt == nil && m.projects[inv.ProjectID].OrgID == orgID {
			inv.RevokedAt = &at
			m.invites[id] = inv
		}
	}
}

func (m *Mem) giveLocked(p store.Project, userID uuid.UUID, role string, by uuid.UUID, at time.Time) (store.Member, store.OrgRemoval) {
	removed := m.endRolesLocked(p.OrgID, &p.ID, userID, at)
	if removed.NewOwner != userID {
		m.members[memberKey(p.ID, userID)] = memberRec{ProjectID: p.ID, UserID: userID, Role: role, AddedBy: by, CreatedAt: at}
	}
	return m.memberLocked(m.members[memberKey(p.ID, userID)]), removed
}

func (m *Mem) memberLocked(rec memberRec) store.Member {
	u := m.users[rec.UserID]
	return store.Member{UserID: rec.UserID, Email: u.Email, Name: u.Name, AvatarURL: &u.AvatarURL, Role: rec.Role, CreatedAt: rec.CreatedAt, Outside: rec.Outside}
}

func offeredRole(role string) error {
	if role != project.Admin && role != project.Viewer {
		return project.ErrInvalidRole
	}
	return nil
}

func (m *Mem) ListMembers(_ context.Context, projectID uuid.UUID, limit int, cursor *store.Cursor) ([]store.Member, *store.Cursor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.projectAliveLocked(projectID) {
		return nil, nil, store.ErrNotFound
	}
	var items []store.Member
	for _, mem := range m.members {
		if rec, ok := m.countedLocked(projectID, mem.UserID); ok && mem.ProjectID == projectID {
			items = append(items, m.memberLocked(rec))
		}
	}
	out, next := pageBy(items, limit, cursor, func(it store.Member) time.Time { return it.CreatedAt }, func(it store.Member) string { return it.UserID.String() }, false)
	return out, next, nil
}

func (m *Mem) ListMemberCandidates(_ context.Context, projectID uuid.UUID, limit int, cursor *store.Cursor) ([]store.Candidate, *store.Cursor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.projectAliveLocked(projectID) {
		return nil, nil, store.ErrNotFound
	}
	orgID := m.projects[projectID].OrgID
	var items []store.Candidate
	for _, om := range m.orgMembers {
		if om.OrgID != orgID || m.orgs[orgID].PersonalOf != nil {
			continue
		}
		if _, has := m.countedLocked(projectID, om.UserID); !has {
			u := m.users[om.UserID]
			items = append(items, store.Candidate{UserID: u.ID, Name: u.Name, AvatarURL: &u.AvatarURL})
		}
	}
	out, next := pageBy(items, limit, cursor, func(store.Candidate) time.Time { return time.Unix(0, 0).UTC() }, func(c store.Candidate) string { return c.UserID.String() }, false)
	return out, next, nil
}

func (m *Mem) AddMember(_ context.Context, projectID, userID uuid.UUID, role string, actorID uuid.UUID, at time.Time) (store.PersonAdded, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out store.PersonAdded
	f, p, err := m.factsLocked(projectID, actorID, userID)
	if err != nil {
		return out, err
	}
	if err := f.Add(role); err != nil {
		return out, err
	}
	if err := offeredRole(role); err != nil {
		return out, err
	}
	out.Member, out.Removed = m.giveLocked(p, userID, role, actorID, at)
	return out, nil
}

func (m *Mem) AddPerson(_ context.Context, projectID, userID uuid.UUID, role string, actorID uuid.UUID, at time.Time) (store.PersonAdded, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, p, err := m.factsLocked(projectID, actorID, userID)
	if err != nil {
		return store.PersonAdded{}, err
	}
	if err := f.Invite(role); err != nil {
		return store.PersonAdded{}, err
	}
	if err := offeredRole(role); err != nil {
		return store.PersonAdded{}, err
	}
	if _, ok := m.users[userID]; !ok {
		return store.PersonAdded{}, store.ErrNotFound
	}
	var out store.PersonAdded
	if f.Target.OrgRole == "" {
		if out.Removed, err = m.joinOrgLocked(m.orgs[p.OrgID], userID, store.OrgRoleMember, actorID, at); err != nil {
			return out, err
		}
		out.JoinedOrg = true
	} else if _, has := m.countedLocked(projectID, userID); has {
		return out, project.ErrAlready
	}
	member, removed := m.giveLocked(p, userID, role, actorID, at)
	out.Member, out.Removed = member, out.Removed.And(removed)
	return out, nil
}

func (m *Mem) UpdateMemberRole(_ context.Context, projectID, userID uuid.UUID, role string, actorID uuid.UUID) (store.Member, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, _, err := m.factsLocked(projectID, actorID, userID)
	if err != nil {
		return store.Member{}, err
	}
	if err := f.SetRole(role); err != nil {
		return store.Member{}, err
	}
	if err := offeredRole(role); err != nil {
		return store.Member{}, err
	}
	key := memberKey(projectID, userID)
	rec := m.members[key]
	if rec.Role == storeRoleOwner {
		return store.Member{}, store.ErrOwner
	}
	rec.Role = role
	m.members[key] = rec
	return m.memberLocked(rec), nil
}

func (m *Mem) RemoveMember(_ context.Context, projectID, userID, actorID uuid.UUID) (store.OrgRemoval, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, p, err := m.factsLocked(projectID, actorID, userID)
	if err != nil {
		return store.OrgRemoval{}, err
	}
	if err := f.Remove(); err != nil {
		return store.OrgRemoval{}, err
	}
	if rec, ok := m.countedLocked(projectID, userID); ok && rec.Role == storeRoleOwner {
		return store.OrgRemoval{}, store.ErrOwner
	}
	return m.endRolesLocked(p.OrgID, &projectID, userID, time.Now().UTC()), nil
}

func (m *Mem) SetProjectVisibility(_ context.Context, projectID uuid.UUID, visibility string, actorID uuid.UUID) (store.Project, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, p, err := m.factsLocked(projectID, actorID, uuid.Nil)
	if err != nil {
		return store.Project{}, err
	}
	if err := f.SetVisibility(visibility, store.Visibilities); err != nil {
		return store.Project{}, err
	}
	p.Visibility = visibility
	m.projects[projectID] = p
	return p, nil
}

func (m *Mem) TransferOwnership(_ context.Context, projectID, newOwner uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.projectAliveLocked(projectID) {
		return store.ErrNotFound
	}
	if m.orgs[m.projects[projectID].OrgID].PersonalOf != nil {
		return kitorg.ErrPersonal
	}
	target, ok := m.countedLocked(projectID, newOwner)
	if !ok || target.Outside {
		return store.ErrNotFound
	}
	if target.Role == storeRoleOwner {
		return nil
	}
	demoted := false
	for k, mem := range m.members {
		if mem.ProjectID == projectID && mem.Role == storeRoleOwner {
			mem.Role = "admin"
			m.members[k] = mem
			demoted = true
		}
	}
	if !demoted {
		return store.ErrState
	}
	target.Role = storeRoleOwner
	m.members[memberKey(projectID, newOwner)] = target
	return nil
}

func (m *Mem) ownedOrgsLocked(userID uuid.UUID) int {
	n := 0
	for _, om := range m.orgMembers {
		if _, live := m.liveOrgLocked(om.OrgID); live && om.UserID == userID && om.Role == store.OrgRoleOwner {
			n++
		}
	}
	return n
}

// accountLocked is the person's account, or uuid.Nil.
func (m *Mem) accountLocked(userID uuid.UUID) uuid.UUID {
	for id, o := range m.orgs {
		if o.DeletedAt == nil && o.PersonalOf != nil && *o.PersonalOf == userID {
			return id
		}
	}
	return uuid.Nil
}

// ensureAccountLocked gives a person whose email is confirmed their account,
// when they have none.
func (m *Mem) ensureAccountLocked(userID uuid.UUID, at time.Time) error {
	if !m.secrets[userID].verified || m.accountLocked(userID) != uuid.Nil {
		return nil
	}
	u := m.users[userID]
	slug := store.PersonalOrgSlug(userID)
	if _, taken := m.orgBySlug[slug]; taken {
		slug = store.PersonalOrgSlug(uuid.New())
	}
	made, err := m.createOrgLocked(userID, store.PersonalOrgName(u.Name, u.Email), slug, "", at)
	if err != nil {
		return err
	}
	o := m.orgs[made.ID]
	o.Personal, o.PersonalOf = true, &userID
	m.orgs[made.ID] = o
	return nil
}

type orgConverter struct {
	m    *Mem
	name string
}

func (m *Mem) OrgConverter(name string) kitorg.ConvertStore { return orgConverter{m, name} }

func (c orgConverter) Convert(_ context.Context, personID, orgID, uniqueName string) (string, error) {
	m := c.m
	m.mu.Lock()
	defer m.mu.Unlock()
	person, perr := uuid.Parse(personID)
	id, oerr := uuid.Parse(orgID)
	o, live := m.liveOrgLocked(id)
	if _, known := m.users[person]; perr != nil || oerr != nil || !live || !known {
		return "", kitorg.ErrForbidden
	}
	if err := (kitorg.ConvertFacts{PersonID: person.String(), Role: m.orgRoleLocked(id, person), AccountOf: accountOf(o), Owned: m.ownedOrgsLocked(person)}).Convert(); err != nil {
		return "", err
	}
	if err := m.renameHandleLocked(person.String(), id, uniqueName); err != nil {
		return "", err
	}
	o.Personal, o.PersonalOf, o.Name = false, nil, c.name
	if o.Name == "" {
		o.Name = uniqueName
	}
	m.orgs[id] = o
	if err := m.ensureAccountLocked(person, time.Now().UTC()); err != nil {
		return "", err
	}
	return m.accountLocked(person).String(), nil
}

func (m *Mem) renameHandleLocked(personID string, org uuid.UUID, name string) error {
	state, current, err := m.lookHandleLocked(personID, org.String(), name)
	if err != nil || current {
		return err
	}
	if state == handle.Held {
		return handle.ErrUnavailable
	}
	for old, rec := range m.orgHandles {
		if rec.OrgID == org && rec.Current {
			rec.Current = false
			m.orgHandles[old] = rec
		}
	}
	m.orgHandles[name] = orgHandleRec{OrgID: org, Current: true, TakenAt: time.Now()}
	return nil
}

// AdoptAccounts has nothing to do: memory never held an older server's people.
func (m *Mem) AdoptAccounts(context.Context, bool, time.Time) (store.Adoption, error) {
	return store.Adoption{}, nil
}

// AddAdoptionMail makes ListAdoptionMails return the mail until both halves
// are marked. It is a test helper.
func (m *Mem) AddAdoptionMail(a store.AdoptionMail) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.adoptionMails = append(m.adoptionMails, a)
}

func (m *Mem) ListAdoptionMails(context.Context) ([]store.AdoptionMail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.AdoptionMail
	for _, a := range m.adoptionMails {
		if a.Person || a.Owner {
			out = append(out, a)
		}
	}
	slices.SortStableFunc(out, func(a, b store.AdoptionMail) int { return strings.Compare(a.OrgID.String(), b.OrgID.String()) })
	return out, nil
}

func (m *Mem) MarkAdoptionMail(_ context.Context, orgID, userID uuid.UUID, owner bool, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, a := range m.adoptionMails {
		if a.OrgID != orgID || a.UserID != userID {
			continue
		}
		if owner {
			m.adoptionMails[i].Owner = false
		} else {
			m.adoptionMails[i].Person = false
		}
	}
	return nil
}

func (m *Mem) ListPassedOwnership(_ context.Context, userID uuid.UUID, since time.Time, limit int) ([]store.AuditEntry, error) {
	items, _, err := m.listAudit(func(a store.AuditEntry) bool {
		var d struct{ From, To string }
		_ = json.Unmarshal(a.Detail, &d)
		return a.Action == "project.owner_passed" && !a.At.Before(since) && (d.From == userID.String() || d.To == userID.String())
	}, limit, nil)
	return items, err
}

func (m *Mem) HasOutsideRole(_ context.Context, userID uuid.UUID) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, rec := range m.members {
		if rec.UserID == userID && rec.Outside {
			return true, nil
		}
	}
	return false, nil
}
