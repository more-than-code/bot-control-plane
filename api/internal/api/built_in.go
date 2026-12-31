package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Deploybot's own services, on or off for one project (api-v1 v1.152, spec
// docs/spec-builtin-switch.md). Off never touches another project.

// codeBuiltInOff refuses to start or ask for a job that is turned off.
const codeBuiltInOff = "built_in_off"

const (
	msgBuiltInBody = "give one or more of database_jobs, file_copy and web, each true or false"
	msgBuiltInOwn  = "the web server can't be turned off for Deploybot's own project: the console would no longer answer, so nobody could turn it on again"
	msgJobsOff     = "database jobs are turned off for the project, so no backup, restore test, restore or move starts; an owner or admin of the project can turn them on"
	msgCopyOff     = "file copy is turned off for the project; an owner or admin of the project can turn it on"
	msgWebOff      = "the web server is turned off for this project, so its addresses do not answer until an owner or admin of the project turns it on"
)

// writeBuiltInOff refuses with msg and the project's page where an owner or
// admin turns the service on.
func (s *Server) writeBuiltInOff(w http.ResponseWriter, projectID uuid.UUID, msg, tab string) {
	if page, ok := consolePagePrefix(s.ConsoleOrigin, "/projects/"+projectID.String()+"?tab="+tab); ok {
		msg += ": " + page
	}
	writeCode(w, codeBuiltInOff, msg)
}

// databaseJobsOn answers and reports false when the project of one of dbs
// turned database jobs off.
func (s *Server) databaseJobsOn(w http.ResponseWriter, dbs ...store.Database) bool {
	for _, db := range dbs {
		if db.JobsOff {
			s.writeBuiltInOff(w, db.ProjectID, msgJobsOff, "databases")
			return false
		}
	}
	return true
}

// fileCopyOn answers and reports false when the project turned file copy off.
func (s *Server) fileCopyOn(w http.ResponseWriter, ctx context.Context, projectID uuid.UUID) bool {
	project, err := s.Store.GetProject(ctx, projectID)
	if err != nil {
		s.writeErr(w, err, false)
		return false
	}
	if !project.BuiltIn.FileCopy.On() {
		s.writeBuiltInOff(w, projectID, msgCopyOff, "catalog")
		return false
	}
	return true
}

// runTurnedOff reports whether a waiting run may not start because its
// project turned database jobs off. What has begun ends properly: a restore
// that is only settled, and every later run of a move.
func (s *Server) runTurnedOff(ctx context.Context, db store.Database, run store.DatabaseRun, move *store.DatabaseMove) (bool, error) {
	switch {
	case run.Step == store.StepSettle:
		return false, nil
	case move == nil:
		return db.JobsOff, nil
	case move.BackupRunID != run.ID:
		return false, nil
	}
	target, err := s.Store.DatabaseByID(ctx, move.TargetID)
	return db.JobsOff || target.JobsOff, err
}

// handleProjectBuiltIn is PUT /v1/projects/{id}/built-in: {database_jobs,
// file_copy, web}, each optional.
func (s *Server) handleProjectBuiltIn(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok || !requireConsole(w, p) {
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	if err := authz.Authorize(ctx, p.User.ID, id, authz.CapMembers); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionProjectBuiltIn, err)
		return
	}
	if !s.projectChangeAllowed(w, r, p, audit.ActionProjectBuiltIn, id) {
		return
	}
	var body struct {
		DatabaseJobs *bool `json:"database_jobs"`
		FileCopy     *bool `json:"file_copy"`
		Web          *bool `json:"web"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	on := map[string]bool{}
	for name, v := range map[string]*bool{store.BuiltInDatabaseJobs: body.DatabaseJobs, store.BuiltInFileCopy: body.FileCopy, store.BuiltInWeb: body.Web} {
		if v != nil {
			on[name] = *v
		}
	}
	if len(on) == 0 {
		writeCode(w, "bad_request", msgBuiltInBody)
		return
	}
	if body.Web != nil && !*body.Web {
		if own, err := s.ownProject(ctx, id); err != nil {
			s.fail(w, err)
			return
		} else if own {
			writeCode(w, "conflict", msgBuiltInOwn)
			return
		}
	}
	project, changed, err := s.Store.SetBuiltIn(ctx, id, on, s.now())
	if err != nil {
		s.fail(w, err)
		return
	}
	if len(changed) > 0 {
		detail := map[string]any{}
		for _, name := range changed {
			detail[name] = on[name]
		}
		s.auditOK(ctx, p, store.AuditRow{OrgID: idPtr(project.OrgID), ProjectID: idPtr(id), Action: audit.ActionProjectBuiltIn, Detail: detail})
		s.builtInChanged(ctx, p, project, detail)
	}
	if project, err = s.withCallerRole(r, project, p.User.ID); err == nil {
		err = s.builtInPeople(ctx, &project)
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, project)
}

// builtInChanged acts on the switches that changed.
func (s *Server) builtInChanged(ctx context.Context, p principal, project store.Project, changed map[string]any) {
	if _, ok := changed[store.BuiltInWeb]; ok {
		byEntry, err := s.Store.EntryHosts(ctx, project.ID)
		if err != nil {
			s.logger().Error("entry hosts failed") // the edge sweep does it later
		}
		for _, hosts := range byEntry {
			s.kickHosts(hosts)
		}
	}
	if changed[store.BuiltInDatabaseJobs] == false {
		// Backups that are off by mistake must not go unnoticed.
		s.mailLater(ctx, account.ProtectionMail{Kind: account.MailDatabaseJobsOff, Project: project.Name, Path: "/projects/" + project.ID.String() + "?tab=databases",
			Person: p.User.Email}, s.orgManagers(ctx, project.ID)...)
	}
	s.wakeDatabases() // what waits now ends, or goes on
}

// orgManagers is the owners and admins of a project's organization.
func (s *Server) orgManagers(ctx context.Context, projectID uuid.UUID) []recipient {
	people, err := s.Store.ListProjectChangers(ctx, projectID)
	if err != nil {
		s.logger().Error("organization managers not read")
		return nil
	}
	var out []recipient
	for _, c := range people {
		if store.OrgAdmin(c.OrgRole) {
			out = append(out, recipient{c.UserID, c.Email})
		}
	}
	return out
}

// builtInPeople fills in who turned each switch off.
func (s *Server) builtInPeople(ctx context.Context, project *store.Project) error {
	for _, name := range store.BuiltInNames() {
		sw := project.BuiltIn.Switch(name)
		if sw.On() {
			continue
		}
		row, err := s.Store.LastProjectAudit(ctx, project.ID, audit.ActionProjectBuiltIn, name)
		if errors.Is(err, store.ErrNotFound) || err == nil && row.ActorUserID == nil {
			continue
		}
		if err != nil {
			return err
		}
		user, err := s.Store.GetUser(ctx, *row.ActorUserID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		sw.OffBy = user.Name
	}
	return nil
}
