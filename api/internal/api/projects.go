package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

func (s *Server) handleProjectCreate(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, audit.ActionProjectCreate, err)
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	name, ok := cleanName(w, body.Name)
	if !ok {
		return
	}
	orgs, err := s.Store.ListUserOrgs(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	orgID, err := s.defaultOrg(r.Context(), p.User.ID, orgs)
	if err != nil {
		s.fail(w, err)
		return
	}
	if orgID == uuid.Nil {
		writeCode(w, "bad_request", "choose an organization")
		return
	}
	s.createProject(w, r, p, orgID, name)
}

// defaultOrg is where a project without org_id goes: the caller's only
// ordinary organization as owner or admin while their account is empty, their
// account when there is none, and uuid.Nil otherwise (api-v1 v1.24 item 3,
// v1.126).
func (s *Server) defaultOrg(ctx context.Context, userID uuid.UUID, orgs []store.Org) (uuid.UUID, error) {
	var account, only uuid.UUID
	ordinary := 0
	for _, o := range orgs {
		switch {
		case !store.OrgAdmin(o.Role):
		case o.Personal:
			account = o.ID
		default:
			only = o.ID
			ordinary++
		}
	}
	if ordinary == 0 {
		return account, nil
	}
	if ordinary > 1 {
		return uuid.Nil, nil
	}
	if account == uuid.Nil {
		return only, nil
	}
	inAccount, err := s.Store.ListOrgProjects(ctx, account, userID)
	if err != nil || len(inAccount) > 0 {
		return uuid.Nil, err
	}
	return only, nil
}

// createProject creates the project in orgID with the caller as owner.
func (s *Server) createProject(w http.ResponseWriter, r *http.Request, p principal, orgID uuid.UUID, name string) {
	if store.Slug(name) == reservedProjectSlug {
		writeCode(w, "bad_request", msgReservedProject)
		return
	}
	if !s.agentCreateAllowed(w, r, p, s.projectAgentRule()) {
		return
	}
	project, err := s.Store.CreateProject(r.Context(), orgID, p.User.ID, name, store.Slug(name), s.now())
	if err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		OrgID:     idPtr(orgID),
		ProjectID: idPtr(project.ID),
		Action:    audit.ActionProjectCreate,
		Detail:    map[string]any{"slug": project.Slug},
	})
	writeOK(w, http.StatusCreated, project)
}

func (s *Server) handleProjectList(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	limit, ok := s.limit(w, r)
	if !ok {
		return
	}
	cur, ok := s.cursor(w, r)
	if !ok {
		return
	}
	items, next, err := s.Store.ListVisibleProjects(r.Context(), p.User.ID, nil, limit, cur)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeList(w, items, next)
}

func (s *Server) handleProjectGet(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapProjectView); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, "", err)
		return
	}
	project, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	project, err = s.withCallerRole(r, project, p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	var unlock *projectUnlock
	if project.Via != store.ViaVisibility {
		if unlock, err = s.projectUnlock(r.Context(), project); err == nil {
			err = s.builtInPeople(r.Context(), &project)
		}
		if err != nil {
			s.fail(w, err)
			return
		}
	}
	writeOK(w, http.StatusOK, struct {
		store.Project
		Unlock *projectUnlock `json:"unlock"`
	}{project, unlock})
}

func (s *Server) handleProjectPatch(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapProjectWrite); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionProjectRename, err)
		return
	}
	if !s.projectChangeAllowed(w, r, p, audit.ActionProjectRename, id) {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	name, ok := cleanName(w, body.Name)
	if !ok {
		return
	}
	project, err := s.Store.RenameProject(r.Context(), id, name)
	if err != nil {
		s.fail(w, err)
		return
	}
	project, err = s.withCallerRole(r, project, p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{OrgID: idPtr(project.OrgID), ProjectID: idPtr(id), Action: audit.ActionProjectRename})
	writeOK(w, http.StatusOK, project)
}

// Refusals of a delete without a passkey check (api-v1 v1.96).
const (
	msgProjectDeleteStepUp = "confirm with your passkey to delete a project"
	msgOrgDeleteStepUp     = "confirm with your passkey to delete an organization"
)

// Refusals of a handover, or of giving the admin role, without a passkey
// check (api-v1 v1.109). Without them a stolen session gives the role to an
// account of its own, which then passes the other checks with its own passkey.
const (
	msgProjectTransferStepUp = "confirm with your passkey to hand over a project"
	msgOrgTransferStepUp     = "confirm with your passkey to hand over an organization"
	msgAdminRoleStepUp       = "confirm with your passkey to make someone an admin"
)

func (s *Server) handleProjectDelete(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapProjectWrite); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionProjectDelete, err)
		return
	}
	project, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	// api-v1 v1.96: this ends the project's database backups, so it asks for
	// the same check as removing one database, except of someone without a passkey.
	row := store.AuditRow{OrgID: idPtr(project.OrgID), ProjectID: idPtr(id), Action: audit.ActionProjectDelete}
	if !s.deleteChecked(w, r, p, &row, project.Protected, msgProjectDeleteStepUp) {
		return
	}
	// api-v1 v1.24 item 7: hosts stay in the org; nothing is revoked or stopped.
	if err := s.Store.DeleteProject(r.Context(), id, s.now()); err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, row)
	// api-v1 v1.35: the project's routes stop on the org's edges.
	s.kickOrgEdges(r.Context(), project.OrgID)
	writeOK(w, http.StatusOK, nil)
}

func (s *Server) handleMemberList(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapProjectView); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, "", err)
		return
	}
	limit, ok := s.limit(w, r)
	if !ok {
		return
	}
	cur, ok := s.cursor(w, r)
	if !ok {
		return
	}
	items, next, err := s.Store.ListMembers(r.Context(), id, limit, cur)
	if err != nil {
		s.fail(w, err)
		return
	}
	// Emails are for those who manage the project's people, and one's own (api-v1 v1.126).
	if authz.Authorize(r.Context(), p.User.ID, id, authz.CapMembers) != nil {
		for i := range items {
			if items[i].UserID != p.User.ID {
				items[i].Email = ""
			}
		}
	}
	if p.agent() {
		for i := range items {
			items[i].AvatarURL = nil // pictures are for the console (docs/spec-profile-page.md D9)
		}
	}
	if p.Session.Kind == store.KindConsole && authz.Authorize(r.Context(), p.User.ID, id, authz.CapProjectWrite) == nil {
		views, admins, err := s.membersWithPasskeys(r.Context(), id, items)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeOK(w, http.StatusOK, map[string]any{"items": views, "next_cursor": encodeCursor(next), "org_admins": admins})
		return
	}
	writeList(w, items, next)
}

func (s *Server) handleMemberAdd(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapMembers); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionMemberAdd, err)
		return
	}
	if !s.projectChangeAllowed(w, r, p, audit.ActionMemberAdd, id) {
		return
	}
	// email or user_id: only an owner or admin of the organization brings in
	// people by email, who then join it (api-v1 v1.126).
	var body struct {
		Email  string  `json:"email"`
		UserID *string `json:"user_id"`
		Role   string  `json:"role"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.UserID != nil && body.Email != "" {
		writeCode(w, "bad_request", "send email or user_id, not both")
		return
	}
	if body.Role != authz.RoleAdmin && body.Role != authz.RoleViewer {
		writeCode(w, "bad_request", "invalid role")
		return
	}
	var userID uuid.UUID
	joins := false
	if body.UserID != nil {
		var err error
		if userID, err = uuid.Parse(*body.UserID); err != nil {
			writeCode(w, "bad_request", "invalid id")
			return
		}
	} else {
		pa, err := s.Store.ProjectAccess(r.Context(), id, p.User.ID)
		if err != nil {
			s.fail(w, err)
			return
		}
		if !store.OrgAdmin(pa.OrgRole) {
			// The same for every address, so none can be tested here.
			s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionMemberAdd, &authz.Denied{Code: "forbidden"})
			return
		}
		email := strings.ToLower(strings.TrimSpace(body.Email))
		if email == "" || len(email) > 320 || strings.ContainsAny(email, " \t\r\n") {
			writeCode(w, "bad_request", "invalid email")
			return
		}
		user, err := s.Store.UserByEmail(r.Context(), email)
		if err != nil {
			s.fail(w, err)
			return
		}
		userID = user.ID
		role, err := s.Store.OrgRole(r.Context(), pa.OrgID, userID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.fail(w, err)
			return
		}
		// A new member is a step closer to every project of the organization.
		if joins = role == ""; joins && !s.orgChangeAllowed(w, r, p, pa.OrgID, audit.ActionMemberAdd) {
			return
		}
	}
	if body.Role == authz.RoleAdmin && !s.passkeyChecked(w, r, p, store.AuditRow{ProjectID: idPtr(id), Action: audit.ActionMemberAdd}, msgAdminRoleStepUp) {
		return
	}
	target, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	var added store.PersonAdded
	if !joins {
		// Refused when they left the organization since it was asked above.
		added, err = s.Store.AddMember(r.Context(), id, userID, body.Role, p.User.ID, s.now())
	} else {
		added, err = s.Store.AddPerson(r.Context(), id, userID, body.Role, p.User.ID, s.now())
	}
	if err != nil {
		s.ownerErr(w, r, p, idPtr(id), audit.ActionMemberAdd, err)
		return
	}
	if added.JoinedOrg {
		s.auditOK(r.Context(), p, store.AuditRow{
			OrgID:  idPtr(target.OrgID),
			Action: audit.ActionOrgMemberAdd,
			Detail: map[string]any{"user_id": userID.String(), "role": store.OrgRoleMember, "project_id": id.String()},
		})
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		ProjectID: idPtr(id),
		Action:    audit.ActionMemberAdd,
		Detail:    map[string]any{"user_id": userID.String(), "role": added.Role},
	})
	s.auditPassed(r.Context(), p, target.OrgID, userID, added.Removed)
	writeOK(w, http.StatusCreated, added.Member)
}

func (s *Server) handleMemberPatch(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := s.pathID(w, r, "user_id")
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapMembers); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionMemberUpdate, err)
		return
	}
	if !s.projectChangeAllowed(w, r, p, audit.ActionMemberUpdate, id) {
		return
	}
	var body struct {
		Role string `json:"role"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Role != authz.RoleAdmin && body.Role != authz.RoleViewer {
		writeCode(w, "bad_request", "invalid role")
		return
	}
	if body.Role == authz.RoleAdmin && !s.passkeyChecked(w, r, p, store.AuditRow{ProjectID: idPtr(id), Action: audit.ActionMemberUpdate}, msgAdminRoleStepUp) {
		return
	}
	member, err := s.Store.UpdateMemberRole(r.Context(), id, userID, body.Role, p.User.ID)
	if err != nil {
		s.ownerErr(w, r, p, idPtr(id), audit.ActionMemberUpdate, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		ProjectID: idPtr(id),
		Action:    audit.ActionMemberUpdate,
		Detail:    map[string]any{"user_id": userID.String(), "role": body.Role},
	})
	writeOK(w, http.StatusOK, member)
}

func (s *Server) handleMemberDelete(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := s.pathID(w, r, "user_id")
	if !ok {
		return
	}
	err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapMembers)
	if err != nil && userID == p.User.ID {
		err = authz.Authorize(r.Context(), p.User.ID, id, authz.CapRead)
	}
	if err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionMemberRemove, err)
		return
	}
	if !s.projectChangeAllowed(w, r, p, audit.ActionMemberRemove, id) {
		return
	}
	target, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	removed, err := s.Store.RemoveMember(r.Context(), id, userID, p.User.ID)
	if err != nil {
		s.ownerErr(w, r, p, idPtr(id), audit.ActionMemberRemove, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		ProjectID: idPtr(id),
		Action:    audit.ActionMemberRemove,
		Detail:    map[string]any{"user_id": userID.String()},
	})
	s.auditPassed(r.Context(), p, target.OrgID, userID, removed)
	writeOK(w, http.StatusOK, nil)
}

func (s *Server) handleTransfer(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapProjectWrite); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionProjectTransfer, err)
		return
	}
	if !s.projectChangeAllowed(w, r, p, audit.ActionProjectTransfer, id) {
		return
	}
	var body struct {
		UserID string `json:"user_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	userID, err := uuid.Parse(body.UserID)
	if err != nil {
		writeCode(w, "bad_request", "invalid id")
		return
	}
	if !s.passkeyChecked(w, r, p, store.AuditRow{ProjectID: idPtr(id), Action: audit.ActionProjectTransfer}, msgProjectTransferStepUp) {
		return
	}
	if err := s.Store.TransferOwnership(r.Context(), id, userID); err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		ProjectID: idPtr(id),
		Action:    audit.ActionProjectTransfer,
		Detail:    map[string]any{"user_id": userID.String()},
	})
	writeOK(w, http.StatusOK, nil)
}

func cleanName(w http.ResponseWriter, name string) (string, bool) {
	name = strings.TrimSpace(name)
	if !store.ValidName(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		writeCode(w, "bad_request", "invalid name")
		return "", false
	}
	if utf8.RuneCountInString(name) < 1 {
		writeCode(w, "bad_request", "invalid name")
		return "", false
	}
	return name, true
}
