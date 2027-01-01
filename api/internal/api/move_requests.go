package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Move requests (api-v1 v1.93): database requests of kind move, made for the
// database that is loaded. The person who asked approves on the console page
// /move/<id>, with that database's name typed and a passkey check. Approve
// checks everything again.

const (
	msgMoveSettings  = "a move takes from, from_project_id, mode and services, not settings or run_id"
	msgMoveMode      = "mode must be rehearsal or final"
	msgMoveFrom      = "from must name another database that you may copy, in this project or in from_project_id"
	msgMoveSchemas   = "the two databases must have the same schemas in their settings"
	msgMoveRehearsal = "a rehearsal stops no services"
	msgMoveName      = "type the name of the database that the data moves to"
	msgMoveStepUp    = "confirm with your passkey to move a database"
	msgMoveGoing     = "one of the two databases has a backup, test, restore or move that is waiting or running"
)

// moveAsk is the move part of a request's body.
type moveAsk struct {
	Mode string `json:"mode"`
	// From is the database to move, of FromProject or else of the same project.
	From        string     `json:"from"`
	FromProject *uuid.UUID `json:"from_project_id"`
}

// moveSource is the database id, if caller may copy it into target. msg says
// what is wrong.
func (s *Server) moveSource(ctx context.Context, caller uuid.UUID, project store.Project, target store.Database, id uuid.UUID) (source store.Database, msg string, err error) {
	source, err = s.Store.DatabaseByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return source, msgMoveFrom, nil
	}
	if err != nil {
		return source, "", err
	}
	may, err := mayCopy(ctx, caller, source, project)
	switch {
	case err != nil:
		return source, "", err
	case !may || source.Gone || source.ID == target.ID:
		return source, msgMoveFrom, nil
	case !sameSchemas(source, target):
		return source, msgMoveSchemas, nil
	}
	return source, "", nil
}

// createMoveRequest checks a proposal to move a database into the database
// name. ok is false after it answered.
func (s *Server) createMoveRequest(w http.ResponseWriter, ctx context.Context, p principal, projectID uuid.UUID, name string, in moveAsk, services []string) (*store.DatabaseMoveAsk, bool) {
	refuse := func(msg string, err error) (*store.DatabaseMoveAsk, bool) {
		if err != nil {
			s.writeErr(w, err, false)
		} else {
			writeCode(w, "bad_request", msg)
		}
		return nil, false
	}
	switch {
	case in.Mode != store.MoveRehearsal && in.Mode != store.MoveFinal:
		return refuse(msgMoveMode, nil)
	case in.Mode == store.MoveRehearsal && len(services) > 0:
		return refuse(msgMoveRehearsal, nil)
	}
	target, err := s.Store.GetDatabase(ctx, projectID, name)
	if err != nil {
		return refuse("", err)
	}
	project, err := s.Store.GetProject(ctx, projectID)
	if err != nil {
		return refuse("", err)
	}
	from := projectID
	if in.FromProject != nil {
		from = *in.FromProject
	}
	source, err := s.Store.GetDatabase(ctx, from, in.From)
	if errors.Is(err, store.ErrNotFound) {
		return refuse(msgMoveFrom, nil)
	}
	if err != nil {
		return refuse("", err)
	}
	if _, msg, err := s.moveSource(ctx, p.User.ID, project, target, source.ID); err != nil || msg != "" {
		return refuse(msg, err)
	}
	if !s.databaseJobsOn(w, target, source) {
		return nil, false
	}
	all, err := s.restoreServices(ctx, source, nil)
	if err != nil {
		return refuse("", err)
	}
	if _, msg := heldServices(all, services); msg != "" {
		return refuse(msg, nil)
	}
	return &store.DatabaseMoveAsk{SourceID: source.ID, Mode: in.Mode, Services: nonNilStrings(services)}, true
}

// moveView is the move part of a DatabaseRequest object.
type moveView struct {
	Mode string `json:"mode"`
	// From is empty when that database was removed and its last copy is gone.
	From          string     `json:"from"`
	FromProjectID *uuid.UUID `json:"from_project_id"`
	Services      []string   `json:"services"`
	// Move is null until the request is approved.
	Move *moveStateView `json:"move"`
}

// moveStateView is an approved move.
type moveStateView struct {
	// State is running, succeeded or failed; Step is backup, restore or
	// check: the one that is going on or was the last.
	State      string     `json:"state"`
	Step       string     `json:"step"`
	Reason     *noted     `json:"reason"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
	// The runs, null before their turn. Services of Backup are what the move
	// stopped.
	Backup  *databaseRunView `json:"backup"`
	Restore *databaseRunView `json:"restore"`
	Check   *databaseRunView `json:"check"`
}

func (s *Server) viewMove(ctx context.Context, hash []byte, req store.DatabaseRequest) (*moveView, error) {
	v := &moveView{Mode: req.Move.Mode, Services: nonNilStrings(req.Move.Services)}
	source, err := s.Store.DatabaseByID(ctx, req.Move.SourceID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if err == nil {
		v.From, v.FromProjectID = source.Name, &source.ProjectID
	}
	move, err := s.Store.GetMove(ctx, newMove(hash).ID)
	if errors.Is(err, store.ErrNotFound) {
		return v, nil
	}
	if err != nil {
		return nil, err
	}
	state := &moveStateView{State: move.State, Step: store.RunBackup, Reason: note(move.Reason, runReasons), CreatedAt: move.CreatedAt.UTC(), FinishedAt: utcPtr(move.FinishedAt)}
	for _, part := range []struct {
		id uuid.UUID
		to **databaseRunView
	}{{move.BackupRunID, &state.Backup}, {move.RestoreRunID, &state.Restore}, {move.CheckRunID, &state.Check}} {
		run, err := s.runIfAny(ctx, part.id)
		if err != nil {
			return nil, err
		}
		if run != nil {
			*part.to, state.Step = viewRun(*run), run.Kind
		}
	}
	v.Move = state
	return v, nil
}

// moveSide is one of the two databases on the page of a move.
type moveSide struct {
	Database    string    `json:"database"`
	ProjectID   uuid.UUID `json:"project_id"`
	ProjectName string    `json:"project_name"`
	ProjectSlug string    `json:"project_slug"`
	HostName    string    `json:"host_name"`
	// Settings is where the database is.
	Settings databaseBody `json:"settings"`
	// Missing is what a run there needs and does not have.
	Missing []noted `json:"missing"`
}

func (s *Server) viewMoveSide(ctx context.Context, db store.Database) (*moveSide, error) {
	project, err := s.Store.GetProject(ctx, db.ProjectID)
	if err != nil {
		return nil, err
	}
	v := &moveSide{Database: db.Name, ProjectID: project.ID, ProjectName: project.Name, ProjectSlug: project.Slug, Settings: viewSettings(db.DatabaseSettings)}
	v.HostName, v.Missing, err = s.databaseMissing(ctx, db.OrgID, db.ProjectID, db.ProjectSlug, db.DatabaseSettings)
	if db.JobsOff {
		v.Missing = append(v.Missing, noted{Code: codeBuiltInOff, Msg: msgJobsOff})
	}
	return v, err
}

// movePage is GET /v1/database-requests/{request_id}/page of a move.
func (s *Server) movePage(w http.ResponseWriter, ctx context.Context, own ownedRequest[store.DatabaseRequest]) {
	req := own.req
	page := struct {
		databaseRequestView
		ProjectName string `json:"project_name"`
		OrgName     string `json:"org_name"`
		Reason      string `json:"reason"`
		// Target is null when it was removed meanwhile; Source also when the
		// caller may no longer copy it.
		Source *moveSide `json:"source"`
		Target *moveSide `json:"target"`
		// Problem says why the two cannot be a move, or is empty.
		Problem string `json:"problem"`
		// Reload: the target holds what an earlier move from the source loaded.
		Reload bool `json:"reload"`
		// Services is every container that a final move can stop.
		Services     []restoreService `json:"service_choices"`
		NeedsPasskey bool             `json:"needs_passkey"`
		requestVia
	}{requestVia: viaOf(req.RequestMeta), Reason: req.Reason, Services: []restoreService{}, NeedsPasskey: true}
	err := func() (err error) {
		if page.databaseRequestView, err = s.viewDatabaseRequest(ctx, own, req.StateAt(s.now()), req.DoneAt); err != nil {
			return err
		}
		project, err := s.Store.GetProject(ctx, req.ProjectID)
		if err != nil {
			return err
		}
		org, err := s.Store.GetOrg(ctx, project.OrgID)
		if err != nil {
			return err
		}
		page.ProjectName, page.OrgName = project.Name, org.Name
		target, err := s.Store.GetDatabase(ctx, req.ProjectID, req.Name)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if page.Target, err = s.viewMoveSide(ctx, target); err != nil {
			return err
		}
		source, msg, err := s.moveSource(ctx, own.p.User.ID, project, target, req.Move.SourceID)
		page.Problem = msg
		if err != nil || msg == msgMoveFrom {
			return err
		}
		if page.Source, err = s.viewMoveSide(ctx, source); err != nil {
			return err
		}
		marks, err := s.Store.MoveMarks(ctx, source.ID, target.ID)
		if err != nil {
			return err
		}
		page.Reload = marks != ""
		if req.Move.Mode == store.MoveFinal {
			page.Services, err = s.restoreServices(ctx, source, req.Move.Services)
		}
		return err
	}()
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	writeOK(w, http.StatusOK, page)
}

// approveMove is POST /v1/database-requests/{request_id}/approve of a move:
// {name, services}, where name is the target's name as the person typed it
// and services what to stop.
func (s *Server) approveMove(w http.ResponseWriter, r *http.Request, own ownedRequest[store.DatabaseRequest]) {
	var body struct {
		Name     string   `json:"name"`
		Services []string `json:"services"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ctx, p, req := r.Context(), own.p, own.req
	switch {
	case body.Name != req.Name:
		writeCode(w, "bad_request", msgMoveName)
		return
	case req.Move.Mode == store.MoveRehearsal && len(body.Services) > 0:
		writeCode(w, "bad_request", msgMoveRehearsal)
		return
	}
	target, err := s.Store.GetDatabase(ctx, req.ProjectID, req.Name)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	project, err := s.Store.GetProject(ctx, req.ProjectID)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	source, msg, err := s.moveSource(ctx, p.User.ID, project, target, req.Move.SourceID)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	if msg != "" {
		writeCode(w, "conflict", msg)
		return
	}
	if !s.databaseJobsOn(w, target, source) {
		return
	}
	all, err := s.restoreServices(ctx, source, nil)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	held, msg := heldServices(all, body.Services)
	if msg != "" {
		writeCode(w, "bad_request", msg)
		return
	}
	for _, side := range []struct {
		db   store.Database
		held []store.HeldService
	}{{source, held}, {target, nil}} {
		msg, err := s.restoreBlocked(ctx, side.db, side.held)
		if err != nil {
			s.writeErr(w, err, false)
			return
		}
		if msg != "" {
			writeCode(w, "conflict", side.db.Name+": "+msg)
			return
		}
	}
	move := newMove(own.hash)
	move.SourceID, move.TargetID, move.Mode = source.ID, target.ID, req.Move.Mode
	move.CreatedAt, move.RequestedBy, move.Via = s.now(), idPtr(p.User.ID), viaKind(p.Session.Kind)
	rows := moveAudit(audit.ActionDatabaseMove, move, source, target)
	for _, row := range rows {
		row.Detail["services"], row.Detail["request"] = nonNilStrings(body.Services), auditRequestRef(own.hash)
	}
	if !s.passkeyChecked(w, r, p, rows[0], msgMoveStepUp) {
		return
	}
	err = s.Store.ApproveMoveRequest(ctx, own.hash, p.User.ID, move, store.DatabaseRun{
		ID: move.BackupRunID, DatabaseID: source.ID, Kind: store.RunBackup, Trigger: store.RunByPerson, HostID: source.HostID,
		CreatedAt: move.CreatedAt, RequestedBy: move.RequestedBy, Via: move.Via, Held: held, Holding: len(held) > 0})
	switch {
	case errors.Is(err, store.ErrConflict):
		writeCode(w, "conflict", msgMoveGoing)
		return
	case errors.Is(err, store.ErrServiceHeld):
		writeCode(w, "conflict", err.Error())
		return
	}
	if !s.requestWriteErr(w, err, "") {
		return
	}
	for _, row := range rows {
		s.auditOK(ctx, p, row)
	}
	s.wakeDatabases()
	s.writeDatabaseRequest(w, r, own, store.RequestApproved, &move.CreatedAt)
}
