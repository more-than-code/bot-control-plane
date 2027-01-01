package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/backup"
)

// Restore requests (api-v1 v1.92): database requests of kind restore. A
// person makes one on the Databases page, or an agent proposes it. Either
// way the person approves on the console page /restore/<id>, with the
// database's name typed and a passkey check. Approve checks everything again.

const (
	maxHeldServices = 50

	msgRestoreRun      = "run_id must be the id of a stored backup"
	msgRestoreGone     = "this backup is no longer stored"
	msgRestoreSettings = "a restore takes run_id and services, not settings"
	msgRestoreServices = "services must list different services of this project that run on a host"
	msgRestoreName     = "type the name of the database that will be replaced"
	msgRestoreStepUp   = "confirm with your passkey to replace a database with a backup"
	msgRestoreHost     = "the database's host is offline"
	msgRestoreStorage  = "the organization has no backup storage, so the database could not be backed up first"
	msgRestoreHeld     = "another restore or move has already stopped the service "
)

// restoreRunID is the run that approving a request starts. It is made from the
// request, so that the request's page finds its run.
func restoreRunID(requestHash []byte) uuid.UUID {
	return uuid.NewSHA1(uuid.Nil, append([]byte("restore:"), requestHash...))
}

// mayCopy reports whether caller may copy db into a database of project
// target. Reading another project's database is at least as much as reading
// its secrets, so that needs the same right.
func mayCopy(ctx context.Context, caller uuid.UUID, db store.Database, target store.Project) (bool, error) {
	if db.OrgID != target.OrgID {
		return false, nil
	}
	if db.ProjectID == target.ID {
		return true, nil
	}
	for _, capability := range []string{authz.CapMembers, authz.CapSecretReveal} {
		err := authz.Authorize(ctx, caller, db.ProjectID, capability)
		var denied *authz.Denied
		if errors.As(err, &denied) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	return true, nil
}

// restoreFrom is the backup runID, if caller may restore it into a database
// of project target. msg says what is wrong.
func (s *Server) restoreFrom(ctx context.Context, caller uuid.UUID, target store.Project, runID uuid.UUID) (run store.DatabaseRun, db store.Database, msg string, err error) {
	run, err = s.Store.GetRun(ctx, runID)
	if errors.Is(err, store.ErrNotFound) {
		return run, db, msgRestoreRun, nil
	}
	if err != nil {
		return run, db, "", err
	}
	if db, err = s.Store.DatabaseByID(ctx, run.DatabaseID); err != nil {
		return run, db, "", err
	}
	if ok, err := mayCopy(ctx, caller, db, target); err != nil {
		return run, db, "", err
	} else if !ok {
		return run, db, msgRestoreRun, nil
	}
	if !usable(run) {
		return run, db, msgRestoreGone, nil
	}
	return run, db, "", nil
}

// restoreService is a container that a restore can stop.
type restoreService struct {
	Name     string `json:"name"`
	HostName string `json:"host_name"`
	// Uses: the entry takes values from the set that holds the database URL.
	Uses bool `json:"uses"`
	// Suggested: whoever asked for the restore named it.
	Suggested bool `json:"suggested"`

	entryID, hostID uuid.UUID
}

// restoreServices is every container of the project that a host reports,
// those that take the database's URL first.
func (s *Server) restoreServices(ctx context.Context, db store.Database, suggested []string) ([]restoreService, error) {
	entries, err := s.Store.ListCatalogEntries(ctx, db.ProjectID)
	if err != nil {
		return nil, err
	}
	out := []restoreService{}
	for _, entry := range entries {
		if entry.Kind != "image" {
			continue
		}
		img, err := catalog.ParseStored(entry.ImageRaw)
		if err != nil {
			return nil, err
		}
		hosts, err := s.Store.EntryContainerHosts(ctx, db.ProjectID, entry.Name, "")
		if err != nil {
			return nil, err
		}
		for _, host := range hosts {
			out = append(out, restoreService{Name: entry.Name, HostName: host.Name, Uses: img.EnvRefs().Uses(db.URLSet),
				Suggested: slices.Contains(suggested, entry.Name), entryID: entry.ID, hostID: host.ID})
		}
	}
	slices.SortStableFunc(out, func(a, b restoreService) int {
		switch {
		case a.Uses == b.Uses:
			return strings.Compare(a.Name, b.Name)
		case a.Uses:
			return -1
		}
		return 1
	})
	return out, nil
}

// heldServices is the containers of the named services, or a message.
func heldServices(all []restoreService, names []string) (held []store.HeldService, msg string) {
	if len(names) > maxHeldServices {
		return nil, msgRestoreServices
	}
	for i, name := range names {
		found := false
		for _, v := range all {
			if v.Name == name {
				found = true
				held = append(held, store.HeldService{EntryID: v.entryID, Name: v.Name, HostID: v.hostID, HostName: v.HostName})
			}
		}
		if !found || slices.Contains(names[:i], name) {
			return nil, msgRestoreServices
		}
	}
	return held, ""
}

// createRestoreRequest checks a proposal to restore run raw, or the newest
// backup when raw is empty, into the database name. ok is false after it answered.
func (s *Server) createRestoreRequest(w http.ResponseWriter, ctx context.Context, p principal, projectID uuid.UUID, name, raw string, services []string) (*store.DatabaseRestore, bool) {
	db, err := s.Store.GetDatabase(ctx, projectID, name)
	if err != nil {
		s.writeErr(w, err, false)
		return nil, false
	}
	if !s.databaseJobsOn(w, db) {
		return nil, false
	}
	project, err := s.Store.GetProject(ctx, projectID)
	if err != nil {
		s.writeErr(w, err, false)
		return nil, false
	}
	var id uuid.UUID
	if raw == "" {
		newest, err := s.newestBackup(ctx, db.ID)
		if err != nil {
			s.writeErr(w, err, false)
			return nil, false
		}
		if newest == nil {
			writeCode(w, "conflict", msgNothingToTest)
			return nil, false
		}
		id = newest.ID
	} else if id, err = uuid.Parse(raw); err != nil {
		writeCode(w, "bad_request", msgRestoreRun)
		return nil, false
	}
	if _, _, msg, err := s.restoreFrom(ctx, p.User.ID, project, id); err != nil || msg != "" {
		s.restoreRefused(w, msg, err)
		return nil, false
	}
	all, err := s.restoreServices(ctx, db, nil)
	if err != nil {
		s.writeErr(w, err, false)
		return nil, false
	}
	if _, msg := heldServices(all, services); msg != "" {
		writeCode(w, "bad_request", msg)
		return nil, false
	}
	return &store.DatabaseRestore{RunID: id, Services: nonNilStrings(services)}, true
}

func (s *Server) restoreRefused(w http.ResponseWriter, msg string, err error) {
	switch {
	case err != nil:
		s.writeErr(w, err, false)
	case msg == msgRestoreGone:
		writeCode(w, "conflict", msg)
	default:
		writeCode(w, "bad_request", msg)
	}
}

// restoreRequestView is the restore part of a DatabaseRequest object.
type restoreRequestView struct {
	RunID    uuid.UUID `json:"run_id"`
	Services []string  `json:"services"`
	// Run is the restore, once the request is approved.
	Run *databaseRunView `json:"run"`
}

func (s *Server) viewRestoreRequest(ctx context.Context, hash []byte, req store.DatabaseRequest) (*restoreRequestView, error) {
	v := &restoreRequestView{RunID: req.Restore.RunID, Services: nonNilStrings(req.Restore.Services)}
	run, err := s.Store.GetRun(ctx, restoreRunID(hash))
	if errors.Is(err, store.ErrNotFound) {
		return v, nil
	}
	if err != nil {
		return nil, err
	}
	v.Run = viewRun(run)
	return v, nil
}

// restorePage is GET /v1/database-requests/{request_id}/page of a restore.
func (s *Server) restorePage(w http.ResponseWriter, ctx context.Context, own ownedRequest[store.DatabaseRequest]) {
	req := own.req
	view, err := s.viewDatabaseRequest(ctx, own, req.StateAt(s.now()), req.DoneAt)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	project, err := s.Store.GetProject(ctx, req.ProjectID)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	org, err := s.Store.GetOrg(ctx, project.OrgID)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	page := struct {
		databaseRequestView
		ProjectName string `json:"project_name"`
		OrgName     string `json:"org_name"`
		HostName    string `json:"host_name"`
		Reason      string `json:"reason"`
		// Target is the settings of the database that is replaced, null when
		// it was removed meanwhile.
		Target *databaseBody `json:"target"`
		// Backup is null when it is no longer stored or the caller may no
		// longer restore it.
		Backup      *databaseRunView `json:"backup"`
		FromProject string           `json:"from_project"`
		// FromID and FromSlug tell two projects with one name apart.
		FromID       *uuid.UUID `json:"from_project_id"`
		FromSlug     string     `json:"from_slug"`
		FromDatabase string     `json:"from_database"`
		// Services is every container that the restore can stop.
		Services []restoreService `json:"service_choices"`
		// Missing is what the restore needs and does not have.
		Missing      []noted `json:"missing"`
		NeedsPasskey bool    `json:"needs_passkey"`
		requestVia
	}{requestVia: viaOf(req.RequestMeta), databaseRequestView: view, ProjectName: project.Name, OrgName: org.Name, Reason: req.Reason, Services: []restoreService{}, Missing: []noted{}, NeedsPasskey: true}
	run, from, msg, err := s.restoreFrom(ctx, own.p.User.ID, project, req.Restore.RunID)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	if msg == "" {
		source, err := s.Store.GetProject(ctx, from.ProjectID)
		if err != nil {
			s.writeErr(w, err, false)
			return
		}
		page.Backup, page.FromProject, page.FromDatabase = viewRun(run), source.Name, from.Name
		page.FromID, page.FromSlug = &source.ID, source.Slug
	}
	db, err := s.Store.GetDatabase(ctx, req.ProjectID, req.Name)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.writeErr(w, err, false)
		return
	}
	if err == nil {
		target := viewSettings(db.DatabaseSettings)
		page.Target = &target
		if page.Services, err = s.restoreServices(ctx, db, req.Restore.Services); err != nil {
			s.writeErr(w, err, false)
			return
		}
		if page.HostName, page.Missing, err = s.databaseMissing(ctx, project.OrgID, project.ID, project.Slug, db.DatabaseSettings); err != nil {
			s.writeErr(w, err, false)
			return
		}
		if db.JobsOff {
			page.Missing = append(page.Missing, noted{Code: codeBuiltInOff, Msg: msgJobsOff})
		}
	}
	writeOK(w, http.StatusOK, page)
}

// approveRestore is POST /v1/database-requests/{request_id}/approve of a
// restore: {name, services}, where name is the database's name as the person
// typed it and services what to stop.
func (s *Server) approveRestore(w http.ResponseWriter, r *http.Request, own ownedRequest[store.DatabaseRequest]) {
	var body struct {
		Name     string   `json:"name"`
		Services []string `json:"services"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ctx, p, req := r.Context(), own.p, own.req
	if body.Name != req.Name {
		writeCode(w, "bad_request", msgRestoreName)
		return
	}
	db, err := s.Store.GetDatabase(ctx, req.ProjectID, req.Name)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	if !s.databaseJobsOn(w, db) {
		return
	}
	project, err := s.Store.GetProject(ctx, req.ProjectID)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	source, from, msg, err := s.restoreFrom(ctx, p.User.ID, project, req.Restore.RunID)
	if err != nil || msg != "" {
		s.restoreRefused(w, msg, err)
		return
	}
	all, err := s.restoreServices(ctx, db, nil)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	held, msg := heldServices(all, body.Services)
	if msg != "" {
		writeCode(w, "bad_request", msg)
		return
	}
	if msg, err := s.restoreBlocked(ctx, db, held); err != nil {
		s.writeErr(w, err, false)
		return
	} else if msg != "" {
		writeCode(w, "conflict", msg)
		return
	}
	run := store.DatabaseRun{ID: restoreRunID(own.hash), DatabaseID: db.ID, Kind: store.RunRestore, Trigger: store.RunByPerson, HostID: db.HostID,
		CreatedAt: s.now(), RequestedBy: idPtr(p.User.ID), Via: viaKind(p.Session.Kind),
		SourceRunID: &source.ID, SourceAt: &source.CreatedAt, Held: held, Holding: len(held) > 0}
	row := store.AuditRow{ProjectID: idPtr(db.ProjectID), HostID: idPtr(db.HostID), Action: audit.ActionDatabaseRestore, Detail: map[string]any{
		"name": db.Name, "run": run.ID.String(), "backup": source.ID.String(), "backup_at": source.CreatedAt.UTC(), "services": nonNilStrings(body.Services),
		"request": auditRequestRef(own.hash)}}
	if !s.passkeyChecked(w, r, p, row, msgRestoreStepUp) {
		return
	}
	err = s.Store.ApproveRestoreRequest(ctx, own.hash, p.User.ID, run)
	switch {
	case errors.Is(err, store.ErrConflict):
		writeCode(w, "conflict", msgBackupGoing)
		return
	case errors.Is(err, store.ErrServiceHeld):
		writeCode(w, "conflict", err.Error())
		return
	}
	if !s.requestWriteErr(w, err, "") {
		return
	}
	s.auditOK(ctx, p, row)
	if from.ProjectID != db.ProjectID {
		// The project whose data was read hears of it too.
		s.auditOK(ctx, p, store.AuditRow{ProjectID: idPtr(from.ProjectID), Action: audit.ActionDatabaseRestore, Detail: map[string]any{
			"name": from.Name, "backup": source.ID.String(), "to_project": db.ProjectSlug, "to": db.Name}})
	}
	s.wakeDatabases()
	view, err := s.viewDatabaseRequest(ctx, own, store.RequestApproved, &run.CreatedAt)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	writeOK(w, http.StatusOK, view)
}

// isOwnDatabase reports whether db is the database of this Deploybot. The
// program refuses that one too, but only after the services were stopped, and
// the API that would start them again can be one of them. A host has many
// names for one Postgres, so on the server's own host the database's name
// decides alone. Elsewhere only a full host name says the same everywhere.
func (s *Server) isOwnDatabase(ctx context.Context, db store.Database) (bool, error) {
	own, _, err := s.ownDatabase(ctx, db)
	return own, err
}

// ownDatabase is isOwnDatabase, and known is false when the address has no value.
func (s *Server) ownDatabase(ctx context.Context, db store.Database) (own, known bool, err error) {
	value, reason, err := s.databaseURL(ctx, db)
	if err != nil || reason != "" { // the run itself says what is wrong with the secret
		return false, false, err
	}
	u, err := url.Parse(value)
	if err != nil || s.OwnDatabase.Name == "" || strings.TrimPrefix(u.Path, "/") != s.OwnDatabase.Name {
		return false, true, nil
	}
	if db.HostID == s.ServerHostID {
		return true, true, nil
	}
	host := strings.ToLower(u.Hostname())
	return host == strings.ToLower(s.OwnDatabase.Host) && (s.ServerHostID == uuid.Nil || strings.Contains(host, ".") && !strings.HasPrefix(host, "127.")), true, nil
}

// restoreBlocked is what would keep a restore into db from starting now, or
// "". The person is there to put it right, and a queue is not.
func (s *Server) restoreBlocked(ctx context.Context, db store.Database, held []store.HeldService) (string, error) {
	_, missing, err := s.databaseMissing(ctx, db.OrgID, db.ProjectID, db.ProjectSlug, db.DatabaseSettings)
	if err != nil {
		return "", err
	}
	if len(missing) > 0 {
		if missing[0].Code == waitStorage {
			return msgRestoreStorage, nil
		}
		return missing[0].Msg, nil
	}
	host, err := s.Store.GetHost(ctx, db.HostID)
	if err != nil {
		return "", err
	}
	if s.hostStatus(host) != "online" {
		return msgRestoreHost, nil
	}
	if own, err := s.isOwnDatabase(ctx, db); err != nil || own {
		return runReasons[string(backup.ReasonDeploybot)], err
	}
	for _, h := range held {
		_, err := s.Store.EntryHeld(ctx, h.EntryID)
		if err == nil {
			return msgRestoreHeld + h.Name, nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
		entry, err := s.Store.GetCatalogEntry(ctx, db.ProjectID, h.Name)
		if err != nil {
			return "", err
		}
		if msg, err := s.copyHolds(ctx, entry, h.HostID); err != nil || msg != "" {
			return msg, err
		}
	}
	return "", nil
}
