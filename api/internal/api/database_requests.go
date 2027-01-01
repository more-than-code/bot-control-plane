package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Database requests (api-v1 v1.91; kind restore, v1.92, is in
// restore_requests.go and kind move, v1.93, in move_requests.go): an agent proposes to add a database or change its
// settings, and the person who asked approves on the console page
// /database/<id>. Approve checks everything again; nothing stored is trusted
// because it was stored.

// databaseRequestView is the DatabaseRequest object. It has no reason.
type databaseRequestView struct {
	RequestID string    `json:"request_id"`
	Kind      string    `json:"kind"`
	State     string    `json:"state"`
	ProjectID uuid.UUID `json:"project_id"`
	Name      string    `json:"name"`
	// Settings is what a setup proposes, Restore what a restore does and Move
	// what a move does.
	Settings  *databaseBody       `json:"settings,omitempty"`
	Restore   *restoreRequestView `json:"restore,omitempty"`
	Move      *moveView           `json:"move,omitempty"`
	CreatedAt time.Time           `json:"created_at"`
	ExpiresAt time.Time           `json:"expires_at"`
	DoneAt    *time.Time          `json:"done_at"`
}

func (s *Server) viewDatabaseRequest(ctx context.Context, own ownedRequest[store.DatabaseRequest], state string, done *time.Time) (databaseRequestView, error) {
	req := own.req
	v := databaseRequestView{RequestID: own.id, Kind: req.Kind, State: state, ProjectID: req.ProjectID, Name: req.Name,
		CreatedAt: req.CreatedAt.UTC(), ExpiresAt: req.ExpiresAt.UTC(), DoneAt: utcPtr(done)}
	var err error
	switch req.Kind {
	case store.DatabaseRequestRestore:
		v.Restore, err = s.viewRestoreRequest(ctx, own.hash, req)
		return v, err
	case store.DatabaseRequestMove:
		v.Move, err = s.viewMove(ctx, own.hash, req)
		return v, err
	}
	settings := viewSettings(req.Settings)
	v.Settings = &settings
	return v, nil
}

// writeDatabaseRequest answers with the request in state.
func (s *Server) writeDatabaseRequest(w http.ResponseWriter, r *http.Request, own ownedRequest[store.DatabaseRequest], state string, done *time.Time) {
	v, err := s.viewDatabaseRequest(r.Context(), own, state, done)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	writeOK(w, http.StatusOK, v)
}

// handleDatabaseRequestCreate is POST /v1/projects/{id}/database-requests. A
// delegated session may call it: it only stores a proposal.
func (s *Server) handleDatabaseRequestCreate(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.databaseCaller(w, r, authz.CapMembers, audit.ActionDatabaseRequested)
	if !ok {
		return
	}
	var body struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
		databaseBody
		// RunID and Services are a restore's: the backup, the newest one
		// when empty, and the services suggested to be stopped. A final move
		// names services too.
		RunID    string   `json:"run_id"`
		Services []string `json:"services"`
		moveAsk
		Reason string `json:"reason"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if !slices.Contains([]string{store.DatabaseRequestSetup, store.DatabaseRequestRestore, store.DatabaseRequestMove}, body.Kind) {
		writeCode(w, "bad_request", "kind must be setup, restore or move")
		return
	}
	if !reasonOK(body.Reason) {
		writeCode(w, "bad_request", msgReason)
		return
	}
	req := store.DatabaseRequest{Kind: body.Kind, Name: body.Name}
	page := "/database/"
	settings := body.URLRef != "" || body.HostID != uuid.Nil || len(body.Schemas) > 0
	switch body.Kind {
	case store.DatabaseRequestMove:
		if settings || body.RunID != "" {
			writeCode(w, "bad_request", msgMoveSettings)
			return
		}
		page = "/move/"
		req.Move, ok = s.createMoveRequest(w, r.Context(), p, id, body.Name, body.moveAsk, body.Services)
	case store.DatabaseRequestRestore:
		if settings {
			writeCode(w, "bad_request", msgRestoreSettings)
			return
		}
		page = "/restore/"
		req.Restore, ok = s.createRestoreRequest(w, r.Context(), p, id, body.Name, body.RunID, body.Services)
	default:
		req.Settings, ok = s.databaseSettings(w, r.Context(), id, body.Name, body.databaseBody)
	}
	if !ok {
		return
	}
	prefix, ok := consolePagePrefix(s.ConsoleOrigin, page)
	if !ok {
		writeCode(w, "unavailable", "the console address is not configured, so a link cannot be made")
		return
	}
	plain, hash, err := secret.NewToken()
	if err != nil {
		s.logger().Error("database request id failed")
		writeCode(w, "error", "internal error")
		return
	}
	now := s.now()
	req.RequestMeta = store.RequestMeta{UserID: p.User.ID, ProjectID: id, Reason: body.Reason, CreatedAt: now, ExpiresAt: now.Add(store.DatabaseRequestTTL), Via: viaKind(p.Session.Kind)}
	switch err := s.Store.CreateDatabaseRequest(r.Context(), hash, req); {
	case errors.Is(err, store.ErrTooManyDatabaseRequests):
		writeCode(w, "conflict", err.Error())
		return
	case err != nil:
		s.writeErr(w, err, false)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{ProjectID: idPtr(id), Action: audit.ActionDatabaseRequested,
		Detail: map[string]any{"kind": req.Kind, "name": req.Name, "via": viaKind(p.Session.Kind), "request": auditRequestRef(hash)}})
	writeOK(w, http.StatusCreated, map[string]any{"request_id": plain, "url": prefix + plain, "expires_at": req.ExpiresAt.UTC()})
}

func (s *Server) loadOwnDatabaseRequest(w http.ResponseWriter, r *http.Request, consoleOnly bool) (ownedRequest[store.DatabaseRequest], bool) {
	return loadOwnRequest(s, w, r, s.Store.GetDatabaseRequest, authz.CapMembers, consoleOnly)
}

// handleDatabaseRequestGet is GET /v1/database-requests/{request_id}.
func (s *Server) handleDatabaseRequestGet(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnDatabaseRequest(w, r, false)
	if !ok {
		return
	}
	s.writeDatabaseRequest(w, r, own, own.req.StateAt(s.now()), own.req.DoneAt)
}

// handleDatabaseRequestPage is GET /v1/database-requests/{request_id}/page:
// the request beside the settings it would replace. Console only.
func (s *Server) handleDatabaseRequestPage(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnDatabaseRequest(w, r, true)
	if !ok {
		return
	}
	ctx, req := r.Context(), own.req
	switch req.Kind {
	case store.DatabaseRequestRestore:
		s.restorePage(w, ctx, own)
		return
	case store.DatabaseRequestMove:
		s.movePage(w, ctx, own)
		return
	}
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
		// Current is the settings now, null for a new database.
		Current *databaseBody `json:"current"`
		// CurrentHostName is empty for a new database, and by HostName's rule:
		// the host is gone or the project may not use it any more.
		CurrentHostName string `json:"current_host_name"`
		// Missing is what a backup would still need after approval.
		Missing      []noted `json:"missing"`
		NeedsPasskey bool    `json:"needs_passkey"`
		requestVia
	}{databaseRequestView: view, ProjectName: project.Name, OrgName: org.Name, Reason: req.Reason, requestVia: viaOf(req.RequestMeta)}
	old, err := s.Store.GetDatabase(ctx, req.ProjectID, req.Name)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.writeErr(w, err, false)
		return
	}
	if err == nil {
		current := viewSettings(old.DatabaseSettings)
		page.Current, page.NeedsPasskey = &current, keepsLess(old.DatabaseSettings, req.Settings)
		if page.CurrentHostName, _, err = s.databaseMissing(ctx, project.OrgID, project.ID, project.Slug, old.DatabaseSettings); err != nil {
			s.writeErr(w, err, false)
			return
		}
	}
	if page.HostName, page.Missing, err = s.databaseMissing(ctx, project.OrgID, project.ID, project.Slug, req.Settings); err != nil {
		s.writeErr(w, err, false)
		return
	}
	writeOK(w, http.StatusOK, page)
}

// handleDatabaseRequestApprove is POST /v1/database-requests/{request_id}/approve.
// The route refuses delegated sessions.
func (s *Server) handleDatabaseRequestApprove(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnDatabaseRequest(w, r, true)
	if !ok || !s.requestOpen(w, own.req.RequestMeta) {
		return
	}
	switch own.req.Kind {
	case store.DatabaseRequestRestore:
		s.approveRestore(w, r, own)
		return
	case store.DatabaseRequestMove:
		s.approveMove(w, r, own)
		return
	}
	p, req := own.p, own.req
	if !s.projectChangeAllowed(w, r, p, audit.ActionDatabasePut, req.ProjectID) {
		return
	}
	settings, ok := s.databaseSettings(w, r.Context(), req.ProjectID, req.Name, viewSettings(req.Settings))
	if !ok || !s.keepAllowed(w, r, p, req.ProjectID, req.Name, settings) {
		return
	}
	in, err := s.newDatabase(r.Context(), p, req.ProjectID, req.Name, settings)
	if err != nil {
		s.secretWriteErr(w, err)
		return
	}
	db, created, err := s.Store.ApproveDatabaseRequest(r.Context(), own.hash, p.User.ID, in)
	if !s.requestWriteErr(w, err, "") {
		return
	}
	s.databaseSaved(r.Context(), p, db, created, auditRequestRef(own.hash))
	s.writeDatabaseRequest(w, r, own, store.RequestApproved, &in.UpdatedAt)
}

// handleDatabaseRequestDecline is POST /v1/database-requests/{request_id}/decline.
func (s *Server) handleDatabaseRequestDecline(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnDatabaseRequest(w, r, true)
	if !ok || !s.requestOpen(w, own.req.RequestMeta) {
		return
	}
	if !s.requestWriteErr(w, s.Store.DeclineDatabaseRequest(r.Context(), own.hash, own.p.User.ID, s.now()), "") {
		return
	}
	s.auditOK(r.Context(), own.p, store.AuditRow{ProjectID: idPtr(own.req.ProjectID), Action: audit.ActionDatabaseDeclined,
		Detail: map[string]any{"name": own.req.Name, "request": auditRequestRef(own.hash)}})
	writeOK(w, http.StatusOK, map[string]any{"state": store.RequestDeclined})
}
