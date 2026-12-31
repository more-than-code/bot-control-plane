package memstore

import (
	"bytes"
	"cmp"
	"context"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/schedule"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Database backups (api-v1 v1.91). Every method holds m.mu.

type storageRec struct {
	store.BackupStorage
	retired bool
}

type databaseRec struct {
	store.Database
	removed bool
}

// databaseState is keyed by id, the requests by hashKey(id hash).
type databaseState struct {
	storages map[uuid.UUID]storageRec
	rows     map[uuid.UUID]databaseRec
	runs     map[uuid.UUID]store.DatabaseRun
	requests map[string]store.DatabaseRequest
	moves    map[uuid.UUID]store.DatabaseMove
	// See sql.go.
	sqlRuns     map[uuid.UUID]store.SQLRun
	sqlRequests map[string]store.SQLRequest
}

func (m *Mem) databasesLocked() *databaseState {
	if m.databases == nil {
		m.databases = &databaseState{
			storages: map[uuid.UUID]storageRec{}, rows: map[uuid.UUID]databaseRec{},
			runs: map[uuid.UUID]store.DatabaseRun{}, requests: map[string]store.DatabaseRequest{},
			moves: map[uuid.UUID]store.DatabaseMove{}, sqlRuns: map[uuid.UUID]store.SQLRun{}, sqlRequests: map[string]store.SQLRequest{},
		}
	}
	return m.databases
}

func (m *Mem) GetBackupStorage(_ context.Context, orgID uuid.UUID) (store.BackupStorage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.databasesLocked().storages {
		if s.OrgID == orgID && !s.retired {
			return s.BackupStorage, nil
		}
	}
	return store.BackupStorage{}, store.ErrNotFound
}

func (m *Mem) BackupStorageByID(_ context.Context, id uuid.UUID) (store.BackupStorage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.databasesLocked().storages[id]
	if !ok {
		return store.BackupStorage{}, store.ErrNotFound
	}
	return s.BackupStorage, nil
}

func (m *Mem) retireStorageLocked(orgID uuid.UUID) bool {
	for id, s := range m.databasesLocked().storages {
		if s.OrgID == orgID && !s.retired {
			s.retired = true
			m.databases.storages[id] = s
			return true
		}
	}
	return false
}

func (m *Mem) SetBackupStorage(_ context.Context, in store.BackupStorage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.retireStorageLocked(in.OrgID)
	m.databasesLocked().storages[in.ID] = storageRec{BackupStorage: in}
	return nil
}

func (m *Mem) RetireBackupStorage(_ context.Context, orgID uuid.UUID, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.retireStorageLocked(orgID) {
		return store.ErrNotFound
	}
	return nil
}

// databaseLocked is the row as a read returns it.
func (m *Mem) databaseLocked(rec databaseRec) store.Database {
	v := rec.Database
	p := m.projects[v.ProjectID]
	v.OrgID, v.ProjectSlug = p.OrgID, p.Slug
	v.Gone, v.JobsOff = rec.removed || p.DeletedAt != nil, !p.BuiltIn.DatabaseJobs.On()
	v.Networks, v.Schemas = append([]string{}, v.Networks...), append([]string{}, v.Schemas...)
	return v
}

func (m *Mem) listDatabasesLocked(keep func(store.Database) bool) []store.Database {
	out := []store.Database{}
	for _, rec := range m.databasesLocked().rows {
		if v := m.databaseLocked(rec); keep(v) {
			out = append(out, v)
		}
	}
	return out
}

func (m *Mem) ListDatabases(_ context.Context, projectID uuid.UUID) ([]store.Database, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.listDatabasesLocked(func(v store.Database) bool { return v.ProjectID == projectID && !v.Gone })
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (m *Mem) ListHostDatabases(_ context.Context, hostID uuid.UUID, projects []uuid.UUID) ([]store.Database, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.listDatabasesLocked(func(v store.Database) bool {
		return v.HostID == hostID && !v.Gone && (projects == nil || slices.Contains(projects, v.ProjectID))
	})
	slices.SortFunc(out, func(a, b store.Database) int {
		return cmp.Or(bytes.Compare(a.ProjectID[:], b.ProjectID[:]), strings.Compare(a.Name, b.Name))
	})
	return out, nil
}

func (m *Mem) findDatabaseLocked(projectID uuid.UUID, name string) (store.Database, error) {
	got := m.listDatabasesLocked(func(v store.Database) bool { return v.ProjectID == projectID && v.Name == name && !v.Gone })
	if len(got) == 0 {
		return store.Database{}, store.ErrNotFound
	}
	return got[0], nil
}

func (m *Mem) GetDatabase(_ context.Context, projectID uuid.UUID, name string) (store.Database, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.findDatabaseLocked(projectID, name)
}

func (m *Mem) DatabaseByID(_ context.Context, id uuid.UUID) (store.Database, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.databasesLocked().rows[id]
	if !ok {
		return store.Database{}, store.ErrNotFound
	}
	return m.databaseLocked(rec), nil
}

func (m *Mem) ListScheduledDatabases(context.Context) ([]store.Database, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.listDatabasesLocked(func(v store.Database) bool { return !v.Gone && !v.JobsOff && v.Schedule.Every != schedule.Off })
	sort.Slice(out, func(i, j int) bool {
		if !out[i].NextRunAt.Equal(*out[j].NextRunAt) {
			return out[i].NextRunAt.Before(*out[j].NextRunAt)
		}
		return bytes.Compare(out[i].ID[:], out[j].ID[:]) < 0
	})
	return out, nil
}

func (m *Mem) ListGoneDatabases(context.Context) ([]store.Database, error) {
	return m.backedUp(func(v store.Database) bool { return v.Gone })
}

func (m *Mem) ListBackedUpDatabases(context.Context) ([]store.Database, error) {
	return m.backedUp(func(store.Database) bool { return true })
}

func (m *Mem) backedUp(want func(store.Database) bool) ([]store.Database, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.listDatabasesLocked(func(v store.Database) bool {
		return want(v) && len(m.runsLocked(func(r store.DatabaseRun) bool { return r.DatabaseID == v.ID && r.Stored })) > 0
	})
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i].ID[:], out[j].ID[:]) < 0 })
	return out, nil
}

func (m *Mem) SetNextRun(_ context.Context, id uuid.UUID, next time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.databasesLocked().rows[id]
	if !ok || rec.removed || rec.Schedule.Every == schedule.Off {
		return store.ErrNotFound
	}
	rec.NextRunAt = &next
	m.databases.rows[id] = rec
	return nil
}

func (m *Mem) PutDatabase(_ context.Context, in store.Database) (store.Database, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.putDatabaseLocked(in)
}

func (m *Mem) putDatabaseLocked(in store.Database) (store.Database, bool, error) {
	if !store.ValidDatabaseName(in.Name) {
		return store.Database{}, false, store.ErrInvalid
	}
	if _, ok := m.hosts[in.HostID]; !ok || !m.projectAliveLocked(in.ProjectID) {
		return store.Database{}, false, store.ErrNotFound
	}
	v, created := in.Merged(nil), true
	if old, err := m.findDatabaseLocked(in.ProjectID, in.Name); err == nil {
		v, created = in.Merged(&old), false
	}
	rec := databaseRec{Database: v}
	m.databasesLocked().rows[v.ID] = rec
	return m.databaseLocked(rec), created, nil
}

func (m *Mem) RemoveDatabase(_ context.Context, projectID uuid.UUID, name string, by uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, err := m.findDatabaseLocked(projectID, name)
	if err != nil {
		return err
	}
	v.UpdatedAt, v.UpdatedBy, v.NextRunAt = at, by, nil
	m.databases.rows[v.ID] = databaseRec{Database: v, removed: true}
	for id, r := range m.databases.runs {
		if r.DatabaseID != v.ID || r.State != store.RunQueued {
			continue
		}
		if r.Step != store.StepSettle {
			delete(m.databases.runs, id)
			continue
		}
		r.State, r.Wait, r.FinishedAt, r.Reason = store.RunFailed, "", &at, "unknown"
		m.databases.runs[id] = r
	}
	return nil
}

func cloneRun(r store.DatabaseRun) store.DatabaseRun {
	r.OtherSchemas, r.LogTail = append([]string{}, r.OtherSchemas...), append([]string{}, r.LogTail...)
	r.Names, r.Held = append([]string{}, r.Names...), append([]store.HeldService{}, r.Held...)
	return r
}

// runsLocked is the runs keep accepts, oldest first.
func (m *Mem) runsLocked(keep func(store.DatabaseRun) bool) []store.DatabaseRun {
	out := []store.DatabaseRun{}
	for _, r := range m.databasesLocked().runs {
		if keep(r) {
			out = append(out, cloneRun(r))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return bytes.Compare(out[i].ID[:], out[j].ID[:]) < 0
	})
	return out
}

func runActive(r store.DatabaseRun) bool {
	return r.State == store.RunQueued || r.State == store.RunRunning
}

func (m *Mem) QueueRun(_ context.Context, run store.DatabaseRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.queueRunLocked(run)
}

func (m *Mem) queueRunLocked(run store.DatabaseRun) error {
	rec, ok := m.databasesLocked().rows[run.DatabaseID]
	if !ok || m.databaseLocked(rec).Gone {
		return store.ErrNotFound
	}
	if len(m.runsLocked(func(r store.DatabaseRun) bool { return r.DatabaseID == run.DatabaseID && runActive(r) })) > 0 {
		return store.ErrConflict
	}
	if len(m.movesLocked(func(v store.DatabaseMove) bool { return moveBusy(v, run.DatabaseID) && !v.Has(run.ID) })) > 0 {
		return store.ErrConflict
	}
	for _, h := range run.Held {
		if len(m.holdingLocked(h.EntryID)) > 0 {
			return store.ErrServiceHeld
		}
	}
	m.databases.runs[run.ID] = cloneRun(store.DatabaseRun{
		ID: run.ID, DatabaseID: run.DatabaseID, Kind: run.Kind, Trigger: run.Trigger, State: store.RunQueued, HostID: run.HostID,
		CreatedAt: run.CreatedAt, RequestedBy: run.RequestedBy, Via: run.Via,
		SourceRunID: run.SourceRunID, SourceAt: run.SourceAt, Held: run.Held, Holding: run.Holding,
	})
	return nil
}

func (m *Mem) GetRun(_ context.Context, id uuid.UUID) (store.DatabaseRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.databasesLocked().runs[id]
	if !ok {
		return store.DatabaseRun{}, store.ErrNotFound
	}
	return cloneRun(r), nil
}

func (m *Mem) ListRuns(_ context.Context, databaseID uuid.UUID, kind string, limit int) ([]store.DatabaseRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.runsLocked(func(r store.DatabaseRun) bool { return r.DatabaseID == databaseID && (kind == "" || r.Kind == kind) })
	slices.Reverse(out)
	return out[:min(limit, len(out))], nil
}

func (m *Mem) LastEndedTest(_ context.Context, databaseID uuid.UUID, except []string) (store.DatabaseRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.runsLocked(func(r store.DatabaseRun) bool {
		return r.DatabaseID == databaseID && r.Kind == store.RunTest && r.FinishedAt != nil && !slices.Contains(except, r.Reason)
	})
	if len(out) == 0 {
		return store.DatabaseRun{}, store.ErrNotFound
	}
	return out[len(out)-1], nil
}

func (m *Mem) ListActiveRuns(context.Context) ([]store.DatabaseRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runsLocked(runActive), nil
}

func (m *Mem) ListStoredRuns(_ context.Context, databaseID uuid.UUID) ([]store.DatabaseRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.runsLocked(func(r store.DatabaseRun) bool { return r.DatabaseID == databaseID && r.Stored && r.FinishedAt != nil })
	slices.Reverse(out)
	return out, nil
}

func (m *Mem) CountManualRuns(_ context.Context, databaseID uuid.UUID, since time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.runsLocked(func(r store.DatabaseRun) bool {
		return r.DatabaseID == databaseID && r.Trigger == store.RunByPerson && !r.CreatedAt.Before(since)
	})), nil
}

func (m *Mem) RunByTask(_ context.Context, hostID, taskID uuid.UUID) (store.DatabaseRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	got := m.runsLocked(func(r store.DatabaseRun) bool { return r.TaskID != nil && *r.TaskID == taskID && r.HostID == hostID })
	if len(got) == 0 {
		return store.DatabaseRun{}, store.ErrNotFound
	}
	return got[0], nil
}

// changeRun edits a run that ok accepts. Any other is ErrNotFound.
func (m *Mem) changeRun(id uuid.UUID, ok func(store.DatabaseRun) bool, edit func(*store.DatabaseRun)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, found := m.databasesLocked().runs[id]
	if !found || !ok(r) {
		return store.ErrNotFound
	}
	edit(&r)
	m.databases.runs[id] = r
	return nil
}

func inState(state string) func(store.DatabaseRun) bool {
	return func(r store.DatabaseRun) bool { return r.State == state }
}

func (m *Mem) SetRunWait(_ context.Context, id uuid.UUID, wait string) error {
	return m.changeRun(id, inState(store.RunQueued), func(r *store.DatabaseRun) { r.Wait = wait })
}

func (m *Mem) StartRun(_ context.Context, id, hostID uuid.UUID, in store.RunStart) error {
	return m.changeRun(id, inState(store.RunQueued), func(r *store.DatabaseRun) {
		r.State, r.Wait, r.HostID, r.RunStart, r.Stored, r.Cleanup = store.RunRunning, "", hostID, in, r.Kind != store.RunTest && r.Kind != store.RunCheck, true
	})
}

func (m *Mem) RequeueRun(_ context.Context, id uuid.UUID, wait string) error {
	return m.changeRun(id, inState(store.RunRunning), func(r *store.DatabaseRun) {
		r.State, r.Wait, r.RunStart, r.Stored, r.Cleanup = store.RunQueued, wait, store.RunStart{}, false, false
	})
}

func (m *Mem) UnsettleRun(_ context.Context, id uuid.UUID, reason, wait string) error {
	ok := func(r store.DatabaseRun) bool { return r.State == store.RunRunning && r.Kind == store.RunRestore }
	return m.changeRun(id, ok, func(r *store.DatabaseRun) {
		r.State, r.Step, r.Wait, r.TaskID, r.DeadlineAt = store.RunQueued, store.StepSettle, wait, nil, nil
		if r.Reason == "" {
			r.Reason = reason
		}
	})
}

func (m *Mem) SetRunHeld(_ context.Context, id uuid.UUID, held []store.HeldService, holding bool) error {
	return m.changeRun(id, anyRun, func(r *store.DatabaseRun) { r.Held, r.Holding = slices.Clone(held), holding })
}

func (m *Mem) ListHoldingRuns(context.Context) ([]store.DatabaseRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.runsLocked(func(r store.DatabaseRun) bool { return r.Holding && r.FinishedAt != nil })
	sort.SliceStable(out, func(i, j int) bool { return out[i].FinishedAt.Before(*out[j].FinishedAt) })
	return out, nil
}

// holdingLocked is the runs that hold a catalog entry.
func (m *Mem) holdingLocked(entryID uuid.UUID) []store.DatabaseRun {
	return m.runsLocked(func(r store.DatabaseRun) bool {
		return r.Holding && slices.ContainsFunc(r.Held, func(h store.HeldService) bool { return h.EntryID == entryID })
	})
}

func (m *Mem) EntryHeld(_ context.Context, entryID uuid.UUID) (store.DatabaseRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	got := m.holdingLocked(entryID)
	if len(got) == 0 {
		return store.DatabaseRun{}, store.ErrNotFound
	}
	return got[0], nil
}

func (m *Mem) FinishRun(_ context.Context, id uuid.UUID, in store.RunFinish, at time.Time) error {
	return m.changeRun(id, runActive, func(r *store.DatabaseRun) {
		r.State, r.Wait, r.FinishedAt, r.RunFinish = store.RunSucceeded, "", &at, in
		if in.Reason != "" {
			r.State = store.RunFailed
		}
	})
}

func anyRun(store.DatabaseRun) bool { return true }

func (m *Mem) RunFilesGone(_ context.Context, id uuid.UUID) error {
	return m.changeRun(id, anyRun, func(r *store.DatabaseRun) { r.Stored = false })
}

func (m *Mem) RunCleaned(_ context.Context, id uuid.UUID) error {
	return m.changeRun(id, anyRun, func(r *store.DatabaseRun) { r.Cleanup = false })
}

func (m *Mem) ListRunCleanups(context.Context) ([]store.DatabaseRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.runsLocked(func(r store.DatabaseRun) bool { return r.Cleanup && r.FinishedAt != nil })
	sort.SliceStable(out, func(i, j int) bool { return out[i].FinishedAt.Before(*out[j].FinishedAt) })
	return out, nil
}

// deleteRunLocked also does what the source_run_id foreign key does.
func (m *Mem) deleteRunLocked(id uuid.UUID) {
	delete(m.databases.runs, id)
	for other, r := range m.databases.runs {
		if r.SourceRunID != nil && *r.SourceRunID == id {
			r.SourceRunID = nil
			m.databases.runs[other] = r
		}
	}
}

func (m *Mem) PruneDatabases(_ context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.databasesLocked()
	for id, r := range st.runs {
		if r.FinishedAt == nil || !r.FinishedAt.Before(before) {
			continue
		}
		if !r.Stored && !r.Cleanup && !r.Holding {
			m.deleteRunLocked(id)
			continue
		}
		r.LogTail = nil
		st.runs[id] = r
	}
	holds := func(v store.DatabaseMove) bool { return st.runs[v.BackupRunID].Holding }
	for id, v := range st.moves {
		if v.FinishedAt != nil && v.FinishedAt.Before(before) && !holds(v) {
			delete(st.moves, id)
		}
	}
	for id, rec := range st.rows {
		moves := func(v store.DatabaseMove) bool { return id == v.SourceID || id == v.TargetID }
		mine := func(r store.DatabaseRun) bool { return r.DatabaseID == id }
		needed := func(r store.DatabaseRun) bool {
			return mine(r) && (r.Stored || r.Cleanup || r.Holding || r.FinishedAt == nil)
		}
		if !m.databaseLocked(rec).Gone || len(m.runsLocked(needed)) > 0 ||
			len(m.movesLocked(func(v store.DatabaseMove) bool { return moves(v) && (v.State == store.RunRunning || holds(v)) })) > 0 ||
			len(m.sqlRunsLocked(func(r store.SQLRun) bool { return r.DatabaseID == id && (r.Cleanup || r.FinishedAt == nil) })) > 0 {
			continue
		}
		for _, r := range m.sqlRunsLocked(func(r store.SQLRun) bool { return r.DatabaseID == id }) {
			delete(st.sqlRuns, r.ID)
		}
		maps.DeleteFunc(st.sqlRequests, func(_ string, r store.SQLRequest) bool { return r.DatabaseID == id })
		for _, v := range m.movesLocked(moves) {
			delete(st.moves, v.ID)
		}
		for _, r := range m.runsLocked(mine) {
			m.deleteRunLocked(r.ID)
		}
		delete(st.rows, id)
	}
	for id, s := range st.storages {
		if s.retired && len(m.runsLocked(func(r store.DatabaseRun) bool { return r.StorageID != nil && *r.StorageID == id })) == 0 {
			delete(st.storages, id)
		}
	}
	return nil
}

func (m *Mem) CreateDatabaseRequest(_ context.Context, hash []byte, in store.DatabaseRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !store.ValidDatabaseName(in.Name) {
		return store.ErrInvalid
	}
	if !m.projectAliveLocked(in.ProjectID) {
		return store.ErrNotFound
	}
	rows := m.databasesLocked().requests
	pruneRequestsLocked(rows, in.CreatedAt)
	open, replaced := openRequestsLocked(rows, in.UserID, in.CreatedAt, func(r store.DatabaseRequest) bool {
		return r.ProjectID == in.ProjectID && r.Kind == in.Kind && r.Name == in.Name
	})
	if open >= store.MaxOpenRequests {
		return store.ErrTooManyDatabaseRequests
	}
	if replaced != "" {
		r := rows[replaced]
		r.ExpiresAt = in.CreatedAt
		rows[replaced] = r
	}
	in.State, in.DoneAt = store.RequestPending, nil
	rows[hashKey(hash)] = in
	return nil
}

func (m *Mem) GetDatabaseRequest(_ context.Context, hash []byte) (store.DatabaseRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.databasesLocked().requests[hashKey(hash)]
	if !ok || !m.projectAliveLocked(r.ProjectID) {
		return store.DatabaseRequest{}, store.ErrNotFound
	}
	return r, nil
}

func (m *Mem) ApproveDatabaseRequest(_ context.Context, hash []byte, userID uuid.UUID, in store.Database) (store.Database, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows, key := m.databasesLocked().requests, hashKey(hash)
	r, ok := rows[key]
	if err := m.answerableLocked(r.RequestMeta, ok, userID, in.UpdatedAt); err != nil {
		return store.Database{}, false, err
	}
	if r.Kind != store.DatabaseRequestSetup || r.ProjectID != in.ProjectID || r.Name != in.Name {
		return store.Database{}, false, store.ErrInvalid
	}
	out, created, err := m.putDatabaseLocked(in)
	if err != nil {
		return store.Database{}, false, err
	}
	r.State, r.DoneAt = store.RequestApproved, &in.UpdatedAt
	rows[key] = r
	return out, created, nil
}

func (m *Mem) ApproveRestoreRequest(_ context.Context, hash []byte, userID uuid.UUID, run store.DatabaseRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows, key := m.databasesLocked().requests, hashKey(hash)
	r, ok := rows[key]
	if err := m.answerableLocked(r.RequestMeta, ok, userID, run.CreatedAt); err != nil {
		return err
	}
	if r.Kind != store.DatabaseRequestRestore || run.Kind != store.RunRestore || run.SourceRunID == nil || *run.SourceRunID != r.Restore.RunID {
		return store.ErrInvalid
	}
	if err := m.queueRunLocked(run); err != nil {
		return err
	}
	r.State, r.DoneAt = store.RequestApproved, &run.CreatedAt
	rows[key] = r
	return nil
}

func (m *Mem) DeclineDatabaseRequest(_ context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows, key := m.databasesLocked().requests, hashKey(hash)
	r, ok := rows[key]
	if err := m.answerableLocked(r.RequestMeta, ok, userID, at); err != nil {
		return err
	}
	r.State, r.DoneAt = store.RequestDeclined, &at
	rows[key] = r
	return nil
}
