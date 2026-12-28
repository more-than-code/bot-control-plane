package api

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The guard of protected projects (api-v1 v1.103,
// docs/spec-protected-projects.md D2 to D5). It runs after the role check,
// where a change is carried out: the console session needs a passkey check of
// the last 5 minutes, an agent an open unlock of its own connection. Every
// route that changes something calls it or is named, with the reason, in
// protected_routes_test.go.

const (
	errProjectProtected = "this project is protected: ask the person to unlock it with request_unlock"
	errProtectedStepUp  = "confirm with your passkey to change a protected project"
)

// guardProjects is the guard for changes to these projects. A project that is
// gone or, when orgID is set, in another organization is left to the write
// itself, which refuses it without saying that it is protected.
func (s *Server) guardProjects(ctx context.Context, p principal, orgID *uuid.UUID, projectIDs ...uuid.UUID) error {
	var protected []uuid.UUID
	for _, id := range projectIDs {
		project, err := s.Store.GetProject(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if orgID != nil && project.OrgID != *orgID {
			continue
		}
		if project.Protected && !slices.Contains(protected, id) {
			protected = append(protected, id)
		}
	}
	// An agent's unlock is for one project, so each needs its own.
	for _, id := range protected {
		if err := s.guard(ctx, p, id); err != nil {
			return err
		}
	}
	return nil
}

// guardHost is the guard for a change to a host on which a protected project
// may deploy. An agent needs an unlock of one of those projects.
func (s *Server) guardHost(ctx context.Context, p principal, hostID uuid.UUID) error {
	protected, err := s.Store.HostProtectedProjects(ctx, hostID)
	if err != nil || len(protected) == 0 {
		return err
	}
	return s.guard(ctx, p, protected...)
}

// guardOrg is the guard for a change to the members or the owner of an
// organization with a protected project.
func (s *Server) guardOrg(ctx context.Context, p principal, orgID uuid.UUID) error {
	protected, err := s.Store.OrgHasProtectedProject(ctx, orgID)
	if err != nil || !protected {
		return err
	}
	return s.guard(ctx, p)
}

// guard decides whether this session may change something protected.
// unlocks are the projects whose unlock lets an agent through.
func (s *Server) guard(ctx context.Context, p principal, unlocks ...uuid.UUID) error {
	if p.Session.Kind == store.KindConsole {
		svc := s.passkeys()
		if svc == nil {
			return &authz.Denied{Code: "unavailable", Msg: errPasskeysOrigin}
		}
		if svc.CheckedUntil(p.Session.ID, p.User.ID).IsZero() {
			return &authz.Denied{Code: "step_up_required", Msg: errProtectedStepUp}
		}
		return nil
	}
	if p.Session.Kind == store.KindAssistant && planning(ctx) {
		// Only a plan is made here. The guard runs when the person confirms it
		// (docs/spec-deploy-agent.md, "Protected projects").
		return nil
	}
	if p.Session.Kind == store.KindDelegated && p.Session.GrantID != nil {
		for _, id := range unlocks {
			open, err := s.Store.OpenUnlock(ctx, id, s.now())
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			if open.UserID == p.User.ID && open.GrantID == *p.Session.GrantID {
				audit.SetUnlock(ctx, auditRequestRef(open.Hash))
				return nil
			}
		}
	}
	return &authz.Denied{Code: "project_protected", Msg: errProjectProtected}
}

// hostChangeAllowed is the guard of the host and of the projects the change
// names, for a route after gateHost. It writes the refusal.
func (s *Server) hostChangeAllowed(w http.ResponseWriter, r *http.Request, p principal, host store.Host, action string, projects ...uuid.UUID) bool {
	err := s.guardProjects(r.Context(), p, idPtr(host.OrgID), projects...)
	if err == nil {
		err = s.guardHost(r.Context(), p, host.ID)
	}
	if err != nil {
		var projectID *uuid.UUID
		if len(projects) == 1 {
			projectID = &projects[0]
		}
		s.denyHost(w, r, p, host, projectID, nil, action, err)
		return false
	}
	return true
}

// orgChangeAllowed is guardOrg for a route after orgGate. It writes the refusal.
func (s *Server) orgChangeAllowed(w http.ResponseWriter, r *http.Request, p principal, orgID uuid.UUID, action string) bool {
	if err := s.guardOrg(r.Context(), p, orgID); err != nil {
		s.denyRow(w, r, p, idPtr(orgID), nil, nil, nil, action, nil, err)
		return false
	}
	return true
}

// orgProjectsChangeAllowed is guardProjects for a route of an organization
// that names projects in it. It writes the refusal.
func (s *Server) orgProjectsChangeAllowed(w http.ResponseWriter, r *http.Request, p principal, orgID uuid.UUID, action string, projectIDs ...uuid.UUID) bool {
	if err := s.guardProjects(r.Context(), p, &orgID, projectIDs...); err != nil {
		s.denyRow(w, r, p, idPtr(orgID), nil, nil, nil, action, nil, err)
		return false
	}
	return true
}

// projectChangeAllowed is guardProjects for a route that already checked the
// caller's rights. It writes the refusal.
func (s *Server) projectChangeAllowed(w http.ResponseWriter, r *http.Request, p principal, action string, projectIDs ...uuid.UUID) bool {
	if err := s.guardProjects(r.Context(), p, nil, projectIDs...); err != nil {
		var projectID *uuid.UUID
		if len(projectIDs) == 1 {
			projectID = &projectIDs[0]
		}
		s.denyRow(w, r, p, nil, projectID, nil, nil, action, nil, err)
		return false
	}
	return true
}

// serviceChangeAllowed is the guard for a change to a service of a project.
// It writes the refusal.
func (s *Server) serviceChangeAllowed(w http.ResponseWriter, r *http.Request, p principal, host store.Host, svc store.Service, action string) bool {
	if svc.ProjectID == nil {
		return true
	}
	if err := s.guardProjects(r.Context(), p, nil, *svc.ProjectID); err != nil {
		s.denyHost(w, r, p, host, svc.ProjectID, idPtr(svc.ID), action, err)
		return false
	}
	return true
}

// setupChangeAllowed is the guard for approving a setup request: the project
// each ticked step names, the hosts they change and the projects a domain is
// assigned to already. It runs before the first step, so a refusal changes
// nothing; each step's own route checks again. It writes the refusal.
func (s *Server) setupChangeAllowed(w http.ResponseWriter, r *http.Request, p principal, req store.SetupRequest, ticked map[string]bool) bool {
	ctx := r.Context()
	var projects, hosts []uuid.UUID
	err := error(nil)
	for _, st := range req.Steps {
		if !ticked[req.StepID(st)] || (st.State != store.StepProposed && st.State != store.StepFailed) {
			continue
		}
		if proj := req.StepProject(st); proj != nil && proj.ID != uuid.Nil {
			projects = append(projects, proj.ID)
		}
		switch st.Step {
		case store.StepHostAccess, store.StepHostPolicy, store.StepHostEdge:
			if host := req.StepHost(st); host != nil && !slices.Contains(hosts, *host) {
				hosts = append(hosts, *host)
			}
		case store.StepDomain:
			d, derr := s.Store.GetOrgDomain(ctx, req.OrgID, *st.DomainID)
			if derr != nil && !errors.Is(derr, store.ErrNotFound) {
				err = derr
			}
			projects = append(projects, assignedProjects(d)...)
		}
	}
	if err == nil {
		err = s.guardProjects(ctx, p, &req.OrgID, projects...)
	}
	denied := req.HostID
	for _, host := range hosts {
		if err != nil {
			break
		}
		if err = s.guardHost(ctx, p, host); err != nil {
			denied = idPtr(host)
		}
	}
	if err != nil {
		s.denyRow(w, r, p, idPtr(req.OrgID), nil, denied, nil, audit.ActionSetupRequestApprove, nil, err)
		return false
	}
	return true
}

// programAuditAction is the audit action of a run, stop, restart, deploy,
// rollback or remove.
func programAuditAction(kind, action string) string {
	if kind == "image" {
		return "catalog." + action
	}
	return "program." + action
}
