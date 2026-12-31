package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/schedule"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Deploybot's own jobs, read only (api-v1 v1.151, spec
// docs/spec-builtin-jobs.md): the newest backup, restore test, restore and
// move of each database, and the newest copy of each volume. No answer holds
// a connection URL, a file name or a log line.

const (
	jobMove = "move"
	jobCopy = "copy"
	// jobNever is the state of a job that has not run yet.
	jobNever = "never"
	// jobCopiesRead bounds one answer, a guard of memory and not a quota:
	// older copies are left out.
	jobCopiesRead = 100
)

type jobHost struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// jobView is the Job object.
type jobView struct {
	// Kind is backup, test, restore, move or copy.
	Kind      string    `json:"kind"`
	ProjectID uuid.UUID `json:"project_id"`
	// Name is the database, of a move the one that is loaded, of a copy the volume.
	Name string `json:"name"`
	// From is the database that a move reads, "" when it is of another project.
	From string `json:"from"`
	// Mode of a move or a copy is rehearsal or final.
	Mode string `json:"mode"`
	// Host is where the job runs, of a copy the host it reads. ToHost is the
	// host that a copy writes to. null is a host the project may not see.
	Host   *jobHost `json:"host"`
	ToHost *jobHost `json:"to_host"`
	// State is never, queued, running, succeeded or failed.
	State      string     `json:"state"`
	Wait       *noted     `json:"wait"`
	Reason     *noted     `json:"reason"`
	CreatedAt  *time.Time `json:"created_at"`
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	// Bytes is a good backup's size.
	Bytes int64 `json:"bytes"`
	// NextRunAt is when the schedule starts the next one, null without one.
	NextRunAt *time.Time `json:"next_run_at"`
	// Off is true for a database job of a project that turned them off.
	Off bool `json:"off"`
}

// handleProjectJobs is GET /v1/projects/{id}/jobs.
func (s *Server) handleProjectJobs(w http.ResponseWriter, r *http.Request) {
	_, id, ok := s.databaseCaller(w, r, authz.CapRead, "")
	if !ok {
		return
	}
	dbs, err := s.Store.ListDatabases(r.Context(), id)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	s.writeJobs(w, r, dbs, store.VolumeCopyScope{ProjectID: &id})
}

// handleHostJobs is GET /v1/hosts/{id}/jobs, for the projects whose services
// the caller sees on the host.
func (s *Server) handleHostJobs(w http.ResponseWriter, r *http.Request) {
	p, host, ok := s.fetchHost(w, r)
	if !ok {
		return
	}
	rel, ok := s.gateHost(w, r, p, host, authz.CapHostServices, nil, nil, "")
	if !ok {
		return
	}
	projects := authz.ServiceProjectFilter(rel)
	dbs, err := s.Store.ListHostDatabases(r.Context(), host.ID, projects)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	s.writeJobs(w, r, dbs, store.VolumeCopyScope{HostID: &host.ID, Projects: projects})
}

func (s *Server) writeJobs(w http.ResponseWriter, r *http.Request, dbs []store.Database, copies store.VolumeCopyScope) {
	ctx, names := r.Context(), jobHosts{s: s, known: map[[2]uuid.UUID]*jobHost{}}
	items := []jobView{}
	for _, db := range dbs {
		jobs, err := s.databaseJobs(ctx, db, names)
		if err != nil {
			s.writeErr(w, err, false)
			return
		}
		for i := range jobs {
			jobs[i].Off = db.JobsOff
		}
		items = append(items, jobs...)
	}
	list, err := s.Store.ListLastVolumeCopies(ctx, copies, jobCopiesRead)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	for _, c := range list {
		v := jobView{Kind: jobCopy, ProjectID: c.ProjectID, Name: c.Volume, Mode: c.Mode, State: c.State, Wait: note(c.Wait, runWaits),
			CreatedAt: utcPtr(&c.CreatedAt), StartedAt: utcPtr(c.StartedAt), FinishedAt: utcPtr(c.FinishedAt)}
		if c.Reason != "" {
			v.Reason = copyReason(copyFailure(c))
		}
		if v.Host, err = names.of(ctx, c.ProjectID, c.Old.HostID); err == nil {
			v.ToHost, err = names.of(ctx, c.ProjectID, c.New.HostID)
		}
		if err != nil {
			s.writeErr(w, err, false)
			return
		}
		items = append(items, v)
	}
	writeList(w, items, nil)
}

// databaseJobs is the backup, restore test and restore of db, run or not, and
// its last move when there is one.
func (s *Server) databaseJobs(ctx context.Context, db store.Database, names jobHosts) ([]jobView, error) {
	out := []jobView{}
	for _, kind := range []string{store.RunBackup, store.RunTest, store.RunRestore} {
		run, err := s.lastRun(ctx, db.ID, kind)
		if err != nil {
			return nil, err
		}
		v := jobView{Kind: kind, ProjectID: db.ProjectID, Name: db.Name, State: jobNever}
		hostID := db.HostID
		if run != nil {
			hostID = run.HostID
			v.State, v.Wait, v.Reason = run.State, note(run.Wait, runWaits), note(run.Reason, runReasons)
			v.CreatedAt, v.StartedAt, v.FinishedAt = utcPtr(&run.CreatedAt), utcPtr(run.StartedAt), utcPtr(run.FinishedAt)
			if kind == store.RunBackup {
				v.Bytes = run.Bytes
			}
		}
		if v.Host, err = names.of(ctx, db.ProjectID, hostID); err != nil {
			return nil, err
		}
		switch kind {
		case store.RunBackup:
			v.NextRunAt = nextBackup(db)
		case store.RunTest:
			if v.NextRunAt, err = s.nextTest(ctx, db, run); err != nil {
				return nil, err
			}
		}
		out = append(out, v)
	}
	move, err := s.Store.LastMoveInto(ctx, db.ID)
	if errors.Is(err, store.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	v := jobView{Kind: jobMove, ProjectID: db.ProjectID, Name: db.Name, Mode: move.Mode, State: move.State, Reason: note(move.Reason, runReasons),
		CreatedAt: utcPtr(&move.CreatedAt), StartedAt: utcPtr(&move.CreatedAt), FinishedAt: utcPtr(move.FinishedAt)}
	from, err := s.Store.DatabaseByID(ctx, move.SourceID)
	if err != nil {
		return nil, err
	}
	if from.ProjectID == db.ProjectID {
		v.From = from.Name
	}
	if v.Host, err = names.of(ctx, db.ProjectID, db.HostID); err != nil {
		return nil, err
	}
	return append(out, v), nil
}

// lastRun is a database's newest run of kind, or nil. A restore that is part
// of a move is left out: the move shows it.
func (s *Server) lastRun(ctx context.Context, databaseID uuid.UUID, kind string) (*store.DatabaseRun, error) {
	limit := 1
	if kind == store.RunRestore {
		limit = runsRead
	}
	runs, err := s.Store.ListRuns(ctx, databaseID, kind, limit)
	if err != nil {
		return nil, err
	}
	for _, run := range runs {
		if kind != store.RunRestore {
			return &run, nil
		}
		if _, err := s.Store.MoveOfRun(ctx, run.ID); errors.Is(err, store.ErrNotFound) {
			return &run, nil
		} else if err != nil {
			return nil, err
		}
	}
	return nil, nil
}

// nextTest is when queueTests starts the next restore test of db, whose
// newest one is newest, or nil when nothing is planned. A first test, and the
// first after a change of what is backed up, comes with the next backup.
func (s *Server) nextTest(ctx context.Context, db store.Database, newest *store.DatabaseRun) (*time.Time, error) {
	if db.Test == store.TestOff || db.Schedule.Every == schedule.Off || db.JobsOff || newest != nil && newest.FinishedAt == nil {
		return nil, nil
	}
	last, err := s.lastTest(ctx, db.ID)
	if err != nil {
		return nil, err
	}
	changed := db.SourceChangedAt
	if last == nil || changed != nil && last.SourceAt.Before(*changed) {
		return utcPtr(db.NextRunAt), nil
	}
	next := last.FinishedAt.Add(testEvery)
	if testOutcome(last) == testFailed {
		next = last.FinishedAt.Add(testRetry)
	}
	if again := newest.FinishedAt.Add(testAgain); neverRan(*newest) && next.Before(again) {
		next = again
	}
	if db.NextRunAt != nil && next.Before(*db.NextRunAt) {
		backup, err := s.newestBackup(ctx, db.ID)
		if err != nil {
			return nil, err
		}
		if backup != nil && beforeSchedule(db, *backup) {
			next = *db.NextRunAt // only a newer backup is tested
		}
	}
	return utcPtr(&next), nil
}

// nextBackup is when the schedule starts the next backup, or nil.
func nextBackup(db store.Database) *time.Time {
	if db.JobsOff {
		return nil
	}
	return utcPtr(db.NextRunAt)
}

// jobHosts looks a host up once for each project of an answer.
type jobHosts struct {
	s     *Server
	known map[[2]uuid.UUID]*jobHost
}

// of is the host, or nil when it is gone or the project may not see it.
func (j jobHosts) of(ctx context.Context, projectID, hostID uuid.UUID) (*jobHost, error) {
	key := [2]uuid.UUID{projectID, hostID}
	if h, ok := j.known[key]; ok {
		return h, nil
	}
	level, err := j.s.Store.HostProjectAccess(ctx, projectID, hostID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	var out *jobHost
	if level != "" {
		host, err := j.s.Store.GetHost(ctx, hostID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		if err == nil {
			out = &jobHost{ID: host.ID, Name: host.Name}
		}
	}
	j.known[key] = out
	return out, nil
}
