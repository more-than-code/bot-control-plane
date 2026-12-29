package api

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/handle"
	kitorg "github.com/more-than-code/product-kit/server/org"
	"github.com/more-than-code/product-kit/server/ratelimit"
)

// Org route levels (api-v1 v1.24 item 3).
const (
	orgNeedMember = "member"
	orgNeedAdmin  = "admin"
	orgNeedOwner  = "owner"
)

// orgGate loads the caller's org role and checks need. A caller who is not
// an org member gets not_found; one whose role is too low gets forbidden.
// Denied writes are audited with the org.
func (s *Server) orgGate(w http.ResponseWriter, r *http.Request, p principal, need, action string) (uuid.UUID, string, bool) {
	orgID, ok := s.pathID(w, r, "id")
	if !ok {
		return uuid.Nil, "", false
	}
	role, err := s.Store.OrgRole(r.Context(), orgID, p.User.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return uuid.Nil, "", false
	}
	var denied error
	switch {
	case role == "":
		denied = &authz.Denied{Code: "not_found"}
	case need == orgNeedAdmin && !store.OrgAdmin(role):
		denied = &authz.Denied{Code: "forbidden"}
	case need == orgNeedOwner && role != store.OrgRoleOwner:
		denied = &authz.Denied{Code: "forbidden"}
	}
	if denied != nil {
		// A not_found org id may not exist, and the audit foreign key would reject it.
		var org *uuid.UUID
		if role != "" {
			org = idPtr(orgID)
		}
		s.denyRow(w, r, p, org, nil, nil, nil, action, nil, denied)
		return uuid.Nil, "", false
	}
	return orgID, role, true
}

// orgAgentRule and projectAgentRule limit what delegated sessions create per
// user (api-v1 v1.99, docs/spec-mcp-create-org-project.md).
func (s *Server) orgAgentRule() ratelimit.Rule {
	return ratelimit.Rule{Kind: "org-agent", Window: 24 * time.Hour, Limit: limits.Count(s.limitValues(), limits.AgentOrgs)}
}

func (s *Server) projectAgentRule() ratelimit.Rule {
	return ratelimit.Rule{Kind: "project-agent", Window: time.Hour, Limit: limits.Count(s.limitValues(), limits.AgentProjects)}
}

// agentCreateAllowed takes one of a delegated caller's creates. Call it last
// before the write, so a refused body costs nothing. It writes the refusal
// itself. Any other session is not limited.
func (s *Server) agentCreateAllowed(w http.ResponseWriter, r *http.Request, p principal, rule ratelimit.Rule) bool {
	if !p.agent() {
		return true
	}
	ok, wait := s.createLimits.allow(r.Context(), s.now, rule, p.User.ID.String())
	if !ok {
		writeRetryLimited(w, wait)
	}
	return ok
}

func (s *Server) handleOrgCreate(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, audit.ActionOrgCreate, err)
		return
	}
	// handle is the optional unique name (api-v1 v1.85).
	var body struct {
		Name   string  `json:"name"`
		Handle *string `json:"handle"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	name, ok := cleanName(w, body.Name)
	if !ok {
		return
	}
	detail := map[string]any{}
	var uniqueName string
	if body.Handle != nil {
		handles, ok := s.orgHandles(w, r, p)
		if !ok {
			return
		}
		var err error
		if uniqueName, err = handles.Check(r.Context(), handle.Ask{PersonID: p.User.ID.String(), Name: *body.Handle}); err != nil {
			s.failHandle(w, err)
			return
		}
		detail["handle"] = uniqueName
	}
	if !s.agentCreateAllowed(w, r, p, s.orgAgentRule()) {
		return
	}
	org, err := s.Store.CreateOrg(r.Context(), p.User.ID, name, store.OrgSlug(name), uniqueName, s.now())
	if err != nil {
		s.failHandle(w, err)
		return
	}
	detail["slug"] = org.Slug
	s.auditOK(r.Context(), p, store.AuditRow{
		OrgID:  idPtr(org.ID),
		Action: audit.ActionOrgCreate,
		Detail: detail,
	})
	writeOK(w, http.StatusCreated, org)
}

func (s *Server) handleOrgGet(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, role, ok := s.orgGate(w, r, p, orgNeedMember, "")
	if !ok {
		return
	}
	org, err := s.Store.GetOrg(r.Context(), orgID)
	if err != nil {
		s.fail(w, err)
		return
	}
	org.Role = role
	if org, err = s.withACMEEmail(r, org, role); err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, org)
}

func (s *Server) handleOrgPatch(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	// name renames; acme_email (api-v1 v1.35 item 5) sets the org's ACME
	// contact, "" clears it. At least one is required.
	var body struct {
		Name      *string `json:"name"`
		ACMEEmail *string `json:"acme_email"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	action := audit.ActionOrgRename
	if body.Name == nil {
		action = audit.ActionOrgACMEEmail
	}
	orgID, role, ok := s.orgGate(w, r, p, orgNeedAdmin, action)
	if !ok {
		return
	}
	if body.Name == nil && body.ACMEEmail == nil {
		writeCode(w, "bad_request", "send name or acme_email")
		return
	}
	var name string
	if body.Name != nil {
		if name, ok = cleanName(w, *body.Name); !ok {
			return
		}
	}
	if body.ACMEEmail != nil && *body.ACMEEmail != "" && !acmeEmailRe.MatchString(*body.ACMEEmail) {
		writeCode(w, "bad_request", "invalid acme_email")
		return
	}
	org, err := s.Store.GetOrg(r.Context(), orgID)
	if body.Name != nil {
		org, err = s.Store.RenameOrg(r.Context(), orgID, name)
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	if body.ACMEEmail != nil {
		if err := s.Store.SetOrgACMEEmail(r.Context(), orgID, *body.ACMEEmail); err != nil {
			s.fail(w, err)
			return
		}
	}
	org.Role = role
	if body.Name != nil {
		s.auditOK(r.Context(), p, store.AuditRow{OrgID: idPtr(orgID), Action: audit.ActionOrgRename})
	}
	if body.ACMEEmail != nil {
		s.auditOK(r.Context(), p, store.AuditRow{OrgID: idPtr(orgID), Action: audit.ActionOrgACMEEmail, Detail: map[string]any{"set": *body.ACMEEmail != ""}})
		s.kickOrgEdges(r.Context(), orgID)
	}
	if org, err = s.withACMEEmail(r, org, role); err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, org)
}

// acmeEmailRe is a plain address check for the ACME contact (≤ 254 chars).
var acmeEmailRe = regexp.MustCompile(`^[A-Za-z0-9._%+-]{1,64}@[a-z0-9.-]{1,185}\.[a-z]{2,63}$`)

// withACMEEmail adds acme_email to an org read for its owners and admins.
func (s *Server) withACMEEmail(r *http.Request, org store.Org, role string) (store.Org, error) {
	if !store.OrgAdmin(role) {
		return org, nil
	}
	email, err := s.Store.OrgACMEEmail(r.Context(), org.ID)
	if err != nil {
		return org, err
	}
	org.ACMEEmail = &email
	return org, nil
}

// handleOrgDelete soft-deletes the org: every host credential is revoked
// and every project is deleted, as v1.0 project delete did.
func (s *Server) handleOrgDelete(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedOwner, audit.ActionOrgDelete)
	if !ok {
		return
	}
	if org, err := s.Store.GetOrg(r.Context(), orgID); err != nil {
		s.fail(w, err)
		return
	} else if org.PersonalOf != nil {
		s.refusePeople(w, r, p, idPtr(orgID), nil, audit.ActionOrgDelete, kitorg.ErrPersonal)
		return
	}
	// api-v1 v1.96: every project goes with it, so it asks as a project does.
	row := store.AuditRow{OrgID: idPtr(orgID), Action: audit.ActionOrgDelete}
	protected, err := s.Store.OrgHasProtectedProject(r.Context(), orgID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !s.deleteChecked(w, r, p, &row, protected, msgOrgDeleteStepUp) {
		return
	}
	hosts, err := s.Store.DeleteOrg(r.Context(), orgID, s.now())
	if err != nil {
		s.fail(w, err)
		return
	}
	if s.Hub != nil {
		for _, hostID := range hosts {
			s.Hub.CloseHost(hostID)
		}
	}
	s.auditOK(r.Context(), p, row)
	for _, hostID := range hosts {
		s.auditOK(r.Context(), p, store.AuditRow{OrgID: idPtr(orgID), HostID: idPtr(hostID), Action: audit.ActionHostRevoke})
	}
	writeOK(w, http.StatusOK, nil)
}

func (s *Server) handleOrgMemberList(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, role, ok := s.orgGate(w, r, p, orgNeedMember, "")
	if !ok {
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
	items, next, err := s.Store.ListOrgMembers(r.Context(), orgID, limit, cur)
	if err != nil {
		s.fail(w, err)
		return
	}
	// Emails are for the owner and admins, and one's own (api-v1 v1.126).
	if !store.OrgAdmin(role) {
		for i := range items {
			if items[i].UserID != p.User.ID {
				items[i].Email = ""
			}
		}
	}
	writeList(w, items, next)
}

func validOrgMemberRole(role string) bool {
	return role == store.OrgRoleAdmin || role == store.OrgRoleMember
}

func (s *Server) handleOrgMemberAdd(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedAdmin, audit.ActionOrgMemberAdd)
	if !ok {
		return
	}
	if !s.orgChangeAllowed(w, r, p, orgID, audit.ActionOrgMemberAdd) {
		return
	}
	var body struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(body.Email))
	if email == "" || len(email) > 320 || strings.ContainsAny(email, " \t\r\n") {
		writeCode(w, "bad_request", "invalid email")
		return
	}
	if !validOrgMemberRole(body.Role) {
		writeCode(w, "bad_request", "invalid role")
		return
	}
	if body.Role == store.OrgRoleAdmin && !s.passkeyChecked(w, r, p, store.AuditRow{OrgID: idPtr(orgID), Action: audit.ActionOrgMemberAdd}, msgAdminRoleStepUp) {
		return
	}
	user, err := s.Store.UserByEmail(r.Context(), email)
	if err != nil {
		s.fail(w, err)
		return
	}
	member, removed, err := s.Store.AddOrgMember(r.Context(), orgID, user.ID, body.Role, p.User.ID, s.now())
	if err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		OrgID:  idPtr(orgID),
		Action: audit.ActionOrgMemberAdd,
		Detail: map[string]any{"user_id": user.ID.String(), "role": body.Role},
	})
	s.auditPassed(r.Context(), p, orgID, user.ID, removed)
	writeOK(w, http.StatusCreated, member)
}

func (s *Server) handleOrgMemberPatch(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedAdmin, audit.ActionOrgMemberUpdate)
	if !ok {
		return
	}
	if !s.orgChangeAllowed(w, r, p, orgID, audit.ActionOrgMemberUpdate) {
		return
	}
	userID, ok := s.pathID(w, r, "user_id")
	if !ok {
		return
	}
	var body struct {
		Role string `json:"role"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if !validOrgMemberRole(body.Role) {
		writeCode(w, "bad_request", "invalid role")
		return
	}
	if body.Role == store.OrgRoleAdmin && !s.passkeyChecked(w, r, p, store.AuditRow{OrgID: idPtr(orgID), Action: audit.ActionOrgMemberUpdate}, msgAdminRoleStepUp) {
		return
	}
	member, err := s.Store.UpdateOrgMemberRole(r.Context(), orgID, userID, body.Role, s.now())
	if err != nil {
		s.orgOwnerErr(w, r, p, orgID, audit.ActionOrgMemberUpdate, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		OrgID:  idPtr(orgID),
		Action: audit.ActionOrgMemberUpdate,
		Detail: map[string]any{"user_id": userID.String(), "role": body.Role},
	})
	writeOK(w, http.StatusOK, member)
}

// handleOrgMemberDelete: admin+, or any member removing themself. The
// owner cannot be removed.
func (s *Server) handleOrgMemberDelete(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	// Gate first (any member), then parse: removing someone else needs
	// admin+, removing yourself does not.
	orgID, role, ok := s.orgGate(w, r, p, orgNeedMember, audit.ActionOrgMemberRemove)
	if !ok {
		return
	}
	userID, ok := s.pathID(w, r, "user_id")
	if !ok {
		return
	}
	if userID != p.User.ID && !store.OrgAdmin(role) {
		s.denyRow(w, r, p, idPtr(orgID), nil, nil, nil, audit.ActionOrgMemberRemove, nil, &authz.Denied{Code: "forbidden"})
		return
	}
	// Leaving ends every project role in the organization, so a protected
	// project asks as it does when they are removed from it (api-v1 v1.126).
	theirs, err := s.protectedRoles(r.Context(), orgID, userID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !s.orgProjectsChangeAllowed(w, r, p, orgID, audit.ActionOrgMemberRemove, theirs...) {
		return
	}
	removed, err := s.Store.RemoveOrgMember(r.Context(), orgID, userID, s.now())
	if err != nil {
		s.orgOwnerErr(w, r, p, orgID, audit.ActionOrgMemberRemove, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		OrgID:  idPtr(orgID),
		Action: audit.ActionOrgMemberRemove,
		Detail: map[string]any{"user_id": userID.String()},
	})
	s.auditPassed(r.Context(), p, orgID, userID, removed)
	writeOK(w, http.StatusOK, nil)
}

// orgOwnerErr is ownerRefusal for an org.
func (s *Server) orgOwnerErr(w http.ResponseWriter, r *http.Request, p principal, orgID uuid.UUID, action string, err error) {
	s.ownerRefusal(w, r, p, idPtr(orgID), nil, action, err)
}

func (s *Server) handleOrgTransfer(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedOwner, audit.ActionOrgTransfer)
	if !ok {
		return
	}
	if !s.orgChangeAllowed(w, r, p, orgID, audit.ActionOrgTransfer) {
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
	if !s.passkeyChecked(w, r, p, store.AuditRow{OrgID: idPtr(orgID), Action: audit.ActionOrgTransfer}, msgOrgTransferStepUp) {
		return
	}
	if err := s.Store.TransferOrgOwnership(r.Context(), orgID, userID); err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		OrgID:  idPtr(orgID),
		Action: audit.ActionOrgTransfer,
		Detail: map[string]any{"user_id": userID.String()},
	})
	writeOK(w, http.StatusOK, nil)
}

// handleOrgProjects lists the org's projects the caller can reach.
func (s *Server) handleOrgProjects(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedMember, "")
	if !ok {
		return
	}
	// The route is not paged, so every page is read here.
	items, err := s.visibleProjects(r.Context(), p.User.ID, &orgID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{"items": nonNilSlice(items)})
}

func (s *Server) handleOrgProjectCreate(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedAdmin, audit.ActionProjectCreate)
	if !ok {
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
	s.createProject(w, r, p, orgID, name)
}

// handleOrgHosts is every host of the org with its access rows (admin+).
func (s *Server) handleOrgHosts(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedAdmin, "")
	if !ok {
		return
	}
	limit, ok := s.limit(w, r)
	if !ok {
		return
	}
	cur, ok := s.hostCursor(w, r)
	if !ok {
		return
	}
	items, next, err := s.Store.ListOrgHosts(r.Context(), orgID, limit, cur)
	if err != nil {
		s.fail(w, err)
		return
	}
	// A delegated (MCP) session never gets access or the allowlist (review A5).
	delegated := p.agent()
	for i := range items {
		items[i] = withAccessLevel(items[i], "")
		items[i].Status = s.hostStatus(items[i])
		items[i] = projectsView(items[i], uuid.Nil, "", !delegated)
		if delegated {
			items[i].Access = nil
		}
		if items[i], err = s.withEdge(r.Context(), items[i]); err != nil {
			s.fail(w, err)
			return
		}
	}
	views, err := s.hostViews(r.Context(), items)
	if err != nil {
		s.fail(w, err)
		return
	}
	relay, err := s.Store.GetRelay(r.Context(), orgID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	for i := range views {
		views[i].SSHAccess = s.sshReach(relay, items[i])
	}
	if !p.agent() && relay.ID != uuid.Nil {
		active, err := s.Store.ListActiveHostSessions(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
		for _, sess := range active {
			if i := slices.IndexFunc(items, func(h store.Host) bool { return h.ID == sess.HostID && h.OrgID == sess.OrgID }); i >= 0 {
				views[i].SSHSession = &sess.ID
			}
		}
	}
	writeList(w, views, next)
}

func (s *Server) handleOrgJoinCreate(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedAdmin, audit.ActionOrgJoinCreate)
	if !ok {
		return
	}
	var body joinTokenBody
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Grant != nil && (body.Grant.ProjectID == uuid.Nil || !store.ValidAccessLevel(body.Grant.Level)) {
		writeCode(w, "bad_request", "invalid grant")
		return
	}
	if body.Grant != nil && !s.orgProjectsChangeAllowed(w, r, p, orgID, audit.ActionOrgJoinCreate, body.Grant.ProjectID) {
		return
	}
	tok, plain, ok := s.newJoinToken(w, r, p, orgID, body)
	if !ok {
		return
	}
	row := store.AuditRow{
		OrgID:  idPtr(orgID),
		Action: audit.ActionOrgJoinCreate,
		Detail: map[string]any{"token_id": tok.ID.String()},
	}
	if tok.Grant != nil {
		row.ProjectID = idPtr(tok.Grant.ProjectID)
		row.Detail["level"] = tok.Grant.Level
	}
	s.auditOK(r.Context(), p, row)
	s.writeJoinToken(w, tok, plain)
}

func (s *Server) handleOrgJoinList(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedAdmin, "")
	if !ok {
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
	items, next, err := s.Store.ListJoinTokens(r.Context(), orgID, nil, limit, cur)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeList(w, items, next)
}

func (s *Server) handleOrgJoinRevoke(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedAdmin, audit.ActionOrgJoinRevoke)
	if !ok {
		return
	}
	tokenID, ok := s.pathID(w, r, "token_id")
	if !ok {
		return
	}
	if err := s.Store.RevokeJoinToken(r.Context(), orgID, nil, tokenID, s.now()); err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		OrgID:  idPtr(orgID),
		Action: audit.ActionOrgJoinRevoke,
		Detail: map[string]any{"token_id": tokenID.String()},
	})
	writeOK(w, http.StatusOK, nil)
}

func (s *Server) handleOrgAudit(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedAdmin, "")
	if !ok {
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
	items, next, err := s.Store.ListOrgAudit(r.Context(), orgID, limit, cur)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeList(w, items, next)
}
