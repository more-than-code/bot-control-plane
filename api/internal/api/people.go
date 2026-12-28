package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/handle"
	kitorg "github.com/more-than-code/product-kit/server/org"
	"github.com/more-than-code/product-kit/server/project"
)

// Accounts, a project's visibility and what leaving an organization ends
// (api-v1 v1.126, docs/spec-personal-spaces.md).

// visibleProjects is every project the caller can open, in every
// organization or in orgID, the ones only their visibility opens included.
func (s *Server) visibleProjects(ctx context.Context, userID uuid.UUID, orgID *uuid.UUID) ([]store.Project, error) {
	out := []store.Project{}
	var cur *store.Cursor
	for {
		page, next, err := s.Store.ListVisibleProjects(ctx, userID, orgID, 200, cur)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if next == nil {
			return out, nil
		}
		cur = next
	}
}

// protectedRoles is the organization's protected projects on which the
// person has a role of their own.
func (s *Server) protectedRoles(ctx context.Context, orgID, userID uuid.UUID) ([]uuid.UUID, error) {
	projects, err := s.Store.ListOrgProjects(ctx, orgID, userID)
	if err != nil {
		return nil, err
	}
	var out []uuid.UUID
	for _, p := range projects {
		if !p.Protected {
			continue
		}
		pa, err := s.Store.ProjectAccess(ctx, p.ID, userID)
		if err != nil {
			return nil, err
		}
		if pa.MemberRole != "" {
			out = append(out, p.ID)
		}
	}
	return out, nil
}

// auditPassed records the projects that went to the organization's owner
// because theirs left it. The two people read it in the bell.
func (s *Server) auditPassed(ctx context.Context, p principal, orgID, from uuid.UUID, removed store.OrgRemoval) {
	if removed.NewOwner == from {
		return // the organization's owner had a role that did not count, and keeps the project
	}
	for _, id := range removed.Passed {
		name := ""
		if project, err := s.Store.GetProject(ctx, id); err == nil {
			name = project.Name
		}
		s.auditOK(ctx, p, store.AuditRow{
			OrgID: idPtr(orgID), ProjectID: idPtr(id),
			Action: audit.ActionProjectPassed,
			Detail: map[string]any{"project": name, "from": from.String(), "to": removed.NewOwner.String()},
		})
	}
}

// passedNotices tell the former and the new owner of a project that it
// changed hands because its owner left the organization.
func (s *Server) passedNotices(ctx context.Context, userID uuid.UUID) ([]notification, error) {
	rows, err := s.Store.ListPassedOwnership(ctx, userID, s.now().Add(-protectionNoticeWindow), maxNotifications)
	if err != nil {
		return nil, err
	}
	var out []notification
	for _, row := range rows {
		var d struct{ Project, To string }
		_ = json.Unmarshal(row.Detail, &d)
		if row.ProjectID == nil {
			continue
		}
		n := notification{Key: "passed:" + row.ID, At: row.At.UTC(), Project: d.Project}
		if d.To == userID.String() {
			n.Kind, n.Href = "project_received", projectPage(*row.ProjectID)
			n.Title = "You now own " + d.Project
			n.Detail = "Its owner left the organization, so it passed to you as the organization's owner."
		} else {
			n.Kind, n.Href = "project_passed", "/projects"
			n.Title = "You no longer own " + d.Project
			n.Detail = "You left its organization, so it passed to the organization's owner."
		}
		out = append(out, n)
	}
	return out, nil
}

func (s *Server) handleProjectVisibility(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapMembers); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionProjectVisibility, err)
		return
	}
	if !s.projectChangeAllowed(w, r, p, audit.ActionProjectVisibility, id) {
		return
	}
	var body struct {
		Visibility string `json:"visibility"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	before, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	after, err := s.Store.SetProjectVisibility(r.Context(), id, body.Visibility, p.User.ID)
	if err != nil {
		s.refusePeople(w, r, p, idPtr(before.OrgID), idPtr(id), audit.ActionProjectVisibility, err)
		return
	}
	if after, err = s.withCallerRole(r, after, p.User.ID); err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		OrgID: idPtr(after.OrgID), ProjectID: idPtr(id),
		Action: audit.ActionProjectVisibility,
		Detail: map[string]any{"from": before.Visibility, "to": after.Visibility},
	})
	writeOK(w, http.StatusOK, after)
}

// refusePeople audits a refusal of the kit's rules, by its code, and answers
// it. Anything else goes to fail.
func (s *Server) refusePeople(w http.ResponseWriter, r *http.Request, p principal, orgID, projectID *uuid.UUID, action string, err error) {
	if _, code, ok := project.Status(err); ok {
		s.denyRow(w, r, p, orgID, projectID, nil, nil, action, nil, &authz.Denied{Code: code})
		return
	}
	s.fail(w, err)
}

// handleMemberCandidates is the people a project admin can add: members of
// the organization without a role on the project, without their emails.
func (s *Server) handleMemberCandidates(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapMembers); err != nil {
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
	items, next, err := s.Store.ListMemberCandidates(r.Context(), id, limit, cur)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeList(w, items, next)
}

// handleOrgConvert makes the caller's account an organization with a unique
// name, and gives them a new, empty account.
func (s *Server) handleOrgConvert(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedOwner, audit.ActionOrgConvert)
	if !ok {
		return
	}
	if !s.orgChangeAllowed(w, r, p, orgID, audit.ActionOrgConvert) {
		return
	}
	var body struct {
		Handle string `json:"handle"`
		Name   string `json:"name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	name := ""
	if body.Name != "" {
		if name, ok = cleanName(w, body.Name); !ok {
			return
		}
	}
	names, ok := s.orgHandles(w, r, p)
	if !ok {
		return
	}
	converter, err := kitorg.NewConverter(s.Store.OrgConverter(name), names)
	if err != nil {
		s.fail(w, err)
		return
	}
	unique, accountID, err := converter.Convert(r.Context(), handle.Ask{PersonID: p.User.ID.String(), OrgID: orgID.String(), Name: body.Handle})
	if err != nil {
		if _, _, ok := handle.Status(err); ok {
			s.failHandle(w, err)
			return
		}
		s.refusePeople(w, r, p, idPtr(orgID), nil, audit.ActionOrgConvert, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		OrgID: idPtr(orgID), Action: audit.ActionOrgConvert,
		Detail: map[string]any{"handle": unique, "account_id": accountID},
	})
	newID, err := uuid.Parse(accountID)
	if err != nil {
		s.fail(w, err)
		return
	}
	var made [2]store.Org
	for i, id := range []uuid.UUID{orgID, newID} {
		if made[i], err = s.Store.GetOrg(r.Context(), id); err != nil {
			s.fail(w, err)
			return
		}
		made[i].Role = store.OrgRoleOwner
	}
	writeOK(w, http.StatusOK, map[string]any{"org": made[0], "account": made[1]})
}
