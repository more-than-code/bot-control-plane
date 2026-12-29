package memstore

import (
	"bytes"
	"context"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// SQL runs and requests (api-v1 v1.129). Every method holds m.mu.

func sqlRunActive(r store.SQLRun) bool {
	return r.State == store.RunQueued || r.State == store.RunRunning
}

// sqlRunLocked is the row as a read returns it: with the names of the person
// and the agent, without the rows.
func (m *Mem) sqlRunLocked(r store.SQLRun) store.SQLRun {
	r.Result = nil
	r.Statements = append([]store.SQLStatement{}, r.Statements...)
	r.RequestHash, r.JobHash = cloneBytes(r.RequestHash), cloneBytes(r.JobHash)
	if r.UserID != nil {
		u := m.users[*r.UserID]
		r.UserEmail, r.UserName = u.Email, u.Name
	}
	if r.GrantID != nil {
		r.ClientName = m.oauthClients[m.oauthGrants[*r.GrantID].ClientID].Name
	}
	return r
}

// sqlRunsLocked is the runs keep accepts, oldest first.
func (m *Mem) sqlRunsLocked(keep func(store.SQLRun) bool) []store.SQLRun {
	out := []store.SQLRun{}
	for _, r := range m.databasesLocked().sqlRuns {
		if keep(r) {
			out = append(out, m.sqlRunLocked(r))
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

func (m *Mem) QueueSQLRun(_ context.Context, run store.SQLRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.queueSQLRunLocked(run)
}

func (m *Mem) queueSQLRunLocked(run store.SQLRun) error {
	st := m.databasesLocked()
	rec, ok := st.rows[run.DatabaseID]
	if !ok || m.databaseLocked(rec).Gone {
		return store.ErrNotFound
	}
	if len(m.runsLocked(func(r store.DatabaseRun) bool {
		return r.DatabaseID == run.DatabaseID && r.Kind == store.RunRestore && runActive(r)
	})) > 0 || len(m.movesLocked(func(v store.DatabaseMove) bool { return moveBusy(v, run.DatabaseID) })) > 0 {
		return store.ErrDatabaseReplaced
	}
	if len(m.sqlRunsLocked(func(r store.SQLRun) bool { return r.DatabaseID == run.DatabaseID && sqlRunActive(r) })) > 0 {
		return store.ErrConflict
	}
	st.sqlRuns[run.ID] = store.SQLRun{
		ID: run.ID, DatabaseID: run.DatabaseID, UserID: run.UserID, GrantID: run.GrantID, SessionID: run.SessionID, RequestHash: cloneBytes(run.RequestHash),
		Via: run.Via, Kind: run.Kind, SQL: run.SQL, Login: run.Login, SeenHash: run.SeenHash, State: store.RunQueued,
		HostID: run.HostID, CreatedAt: run.CreatedAt,
	}
	return nil
}

func (m *Mem) GetSQLRun(_ context.Context, id uuid.UUID) (store.SQLRun, error) {
	return m.oneSQLRun(func(r store.SQLRun) bool { return r.ID == id })
}

func (m *Mem) oneSQLRun(keep func(store.SQLRun) bool) (store.SQLRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	got := m.sqlRunsLocked(keep)
	if len(got) == 0 {
		return store.SQLRun{}, store.ErrNotFound
	}
	return got[0], nil
}

func (m *Mem) ListSQLRuns(_ context.Context, databaseID uuid.UUID, grantID *uuid.UUID, limit int) ([]store.SQLRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.sqlRunsLocked(func(r store.SQLRun) bool {
		return r.DatabaseID == databaseID && r.SQL != "" && (grantID == nil || r.GrantID != nil && *r.GrantID == *grantID)
	})
	slices.Reverse(out)
	return out[:min(limit, len(out))], nil
}

func (m *Mem) ListActiveSQLRuns(context.Context) ([]store.SQLRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sqlRunsLocked(sqlRunActive), nil
}

func (m *Mem) CountSQLRuns(_ context.Context, databaseID uuid.UUID, agents bool, since time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sqlRunsLocked(func(r store.SQLRun) bool {
		return r.DatabaseID == databaseID && r.Agent() == agents && !r.CreatedAt.Before(since)
	})), nil
}

func (m *Mem) LoginPrivileged(_ context.Context, databaseID uuid.UUID, seenHash string) (*bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	got := m.sqlRunsLocked(func(r store.SQLRun) bool {
		return r.DatabaseID == databaseID && r.SeenHash == seenHash && r.Privileged != nil
	})
	if len(got) == 0 {
		return nil, nil
	}
	return got[len(got)-1].Privileged, nil
}

// changeSQLRunLocked edits the run ok accepts.
func (m *Mem) changeSQLRunLocked(id uuid.UUID, ok func(store.SQLRun) bool, edit func(*store.SQLRun)) error {
	r, found := m.databasesLocked().sqlRuns[id]
	if !found || !ok(r) {
		return store.ErrNotFound
	}
	edit(&r)
	m.databases.sqlRuns[id] = r
	return nil
}

func (m *Mem) changeSQLRun(id uuid.UUID, ok func(store.SQLRun) bool, edit func(*store.SQLRun)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.changeSQLRunLocked(id, ok, edit)
}

func sqlRunQueued(r store.SQLRun) bool { return r.State == store.RunQueued }

func (m *Mem) SetSQLRunWait(_ context.Context, id uuid.UUID, wait string) error {
	return m.changeSQLRun(id, sqlRunQueued, func(r *store.SQLRun) { r.Wait = wait })
}

func (m *Mem) StartSQLRun(_ context.Context, id, hostID uuid.UUID, in store.SQLStart) error {
	return m.changeSQLRun(id, sqlRunQueued, func(r *store.SQLRun) {
		in.JobHash = cloneBytes(in.JobHash)
		r.State, r.Wait, r.HostID, r.SQLStart, r.JobReadAt, r.Cleanup = store.RunRunning, "", hostID, in, nil, true
	})
}

func (m *Mem) RequeueSQLRun(_ context.Context, id uuid.UUID, wait string) error {
	return m.changeSQLRun(id, func(r store.SQLRun) bool { return r.State == store.RunRunning && r.JobReadAt == nil }, func(r *store.SQLRun) {
		r.State, r.Wait, r.SQLStart, r.Cleanup = store.RunQueued, wait, store.SQLStart{}, false
	})
}

// sqlJob accepts the running run with this token whose time is not over.
func sqlJob(jobHash []byte, read bool, at time.Time) func(store.SQLRun) bool {
	return func(r store.SQLRun) bool {
		return len(jobHash) > 0 && bytes.Equal(r.JobHash, jobHash) && r.State == store.RunRunning && (r.JobReadAt != nil) == read && r.DeadlineAt.After(at)
	}
}

func (m *Mem) TakeSQLJob(_ context.Context, jobHash []byte, at, deadline time.Time) (store.SQLRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	open := sqlJob(jobHash, false, at)
	for id := range m.databasesLocked().sqlRuns {
		if m.changeSQLRunLocked(id, open, func(r *store.SQLRun) { r.JobReadAt, r.DeadlineAt = &at, &deadline }) == nil {
			return m.sqlRunLocked(m.databases.sqlRuns[id]), nil
		}
	}
	return store.SQLRun{}, store.ErrNotFound
}

func (m *Mem) SQLRunByJob(_ context.Context, jobHash []byte, at time.Time) (store.SQLRun, error) {
	return m.oneSQLRun(sqlJob(jobHash, true, at))
}

func (m *Mem) SQLRunByTask(_ context.Context, hostID, taskID uuid.UUID) (store.SQLRun, error) {
	return m.oneSQLRun(func(r store.SQLRun) bool { return r.HostID == hostID && r.TaskID != nil && *r.TaskID == taskID })
}

func (m *Mem) FinishSQLRun(_ context.Context, id uuid.UUID, jobHash []byte, in store.SQLFinish, at time.Time) error {
	ok := sqlRunActive
	if jobHash != nil {
		ok = sqlJob(jobHash, true, at)
	}
	return m.changeSQLRun(id, ok, func(r *store.SQLRun) {
		if jobHash == nil && r.Kind == "change" && r.JobReadAt != nil {
			in.Reason = store.SQLUnknown
		}
		r.State = store.RunSucceeded
		if in.Reason != "" {
			r.State = store.RunFailed
		}
		r.Wait, r.FinishedAt, r.JobHash, r.SQLFinish = "", &at, nil, in
	})
}

func (m *Mem) TakeSQLResult(_ context.Context, id uuid.UUID, at time.Time) (store.SealedResult, error) {
	var out store.SealedResult
	err := m.changeSQLRun(id, func(r store.SQLRun) bool { return r.Result != nil && r.Result.Until.After(at) }, func(r *store.SQLRun) {
		out, r.Result = *r.Result, nil
	})
	return out, err
}

func (m *Mem) SQLRunCleaned(_ context.Context, id uuid.UUID) error {
	return m.changeSQLRun(id, func(store.SQLRun) bool { return true }, func(r *store.SQLRun) { r.Cleanup = false })
}

func (m *Mem) ListSQLCleanups(context.Context) ([]store.SQLRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.sqlRunsLocked(func(r store.SQLRun) bool { return r.Cleanup && r.FinishedAt != nil })
	sort.SliceStable(out, func(i, j int) bool { return out[i].FinishedAt.Before(*out[j].FinishedAt) })
	return out, nil
}

func (m *Mem) ForgetSQLResults(_ context.Context, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, r := range m.databasesLocked().sqlRuns {
		if r.Result != nil && !r.Result.Until.After(at) {
			r.Result = nil
			m.databases.sqlRuns[id] = r
		}
	}
	return nil
}

func (m *Mem) PruneSQLRuns(_ context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, r := range m.databasesLocked().sqlRuns {
		if r.FinishedAt != nil && r.FinishedAt.Before(before) && !r.Cleanup {
			delete(m.databases.sqlRuns, id)
		}
	}
	return nil
}

func (m *Mem) CreateSQLRequest(_ context.Context, hash []byte, in store.SQLRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.databasesLocked()
	rec, ok := st.rows[in.DatabaseID]
	if !ok || rec.ProjectID != in.ProjectID || m.databaseLocked(rec).Gone {
		return store.ErrNotFound
	}
	if _, ok := m.oauthGrants[in.GrantID]; !ok {
		return store.ErrNotFound
	}
	pruneRequestsLocked(st.sqlRequests, in.CreatedAt)
	open, replaced := openRequestsLocked(st.sqlRequests, in.UserID, in.CreatedAt, func(r store.SQLRequest) bool {
		return r.ProjectID == in.ProjectID && r.GrantID == in.GrantID && r.DatabaseID == in.DatabaseID && r.Kind == in.Kind
	})
	if open >= store.MaxOpenRequests {
		return store.ErrTooManySQLRequests
	}
	if _, dup := st.sqlRequests[hashKey(hash)]; dup {
		return store.ErrConflict
	}
	if replaced != "" {
		r := st.sqlRequests[replaced]
		r.ExpiresAt = in.CreatedAt
		st.sqlRequests[replaced] = r
	}
	in.Hash = cloneBytes(hash)
	in.State, in.DoneAt, in.AllowedUntil, in.EndedAt = store.RequestPending, nil, nil, nil
	st.sqlRequests[hashKey(hash)] = in
	return nil
}

// sqlRequestLocked is a request of a live project, with its database and its
// connection as they are now.
func (m *Mem) sqlRequestLocked(key string) (store.SQLRequest, error) {
	st := m.databasesLocked()
	r, ok := st.sqlRequests[key]
	if !ok || !m.projectAliveLocked(r.ProjectID) {
		return store.SQLRequest{}, store.ErrNotFound
	}
	rec, ok := st.rows[r.DatabaseID]
	if !ok {
		return store.SQLRequest{}, store.ErrNotFound
	}
	g := m.oauthGrants[r.GrantID]
	r.DatabaseName, r.Gone = rec.Name, rec.removed
	r.ClientName, r.ConnectedAt, r.LastUsedAt, r.GrantRevoked = m.oauthClients[g.ClientID].Name, g.CreatedAt, cloneTime(g.LastUsedAt), g.RevokedAt != nil
	return r, nil
}

func (m *Mem) GetSQLRequest(_ context.Context, hash []byte) (store.SQLRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sqlRequestLocked(hashKey(hash))
}

func (m *Mem) answerSQLLocked(hash []byte, userID uuid.UUID, at time.Time) (store.SQLRequest, error) {
	r, err := m.sqlRequestLocked(hashKey(hash))
	if err != nil || r.UserID != userID {
		return store.SQLRequest{}, store.ErrNotFound
	}
	return r, r.OpenErr(at)
}

func (m *Mem) ApproveSQLAccess(_ context.Context, hash []byte, userID uuid.UUID, at time.Time) (store.SQLRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.answerSQLLocked(hash, userID, at)
	if err != nil {
		return store.SQLRequest{}, err
	}
	if r.Kind != store.SQLRequestAccess {
		return store.SQLRequest{}, store.ErrInvalid
	}
	m.endSQLAccessLocked(at, func(o store.SQLRequest) bool { return o.DatabaseID == r.DatabaseID && o.GrantID == r.GrantID })
	until := at.Add(store.SQLAccessFor)
	r.State, r.DoneAt, r.AllowedUntil = store.RequestApproved, &at, &until
	m.databases.sqlRequests[hashKey(hash)] = r
	return r, nil
}

func (m *Mem) ApproveSQLChange(_ context.Context, hash []byte, userID uuid.UUID, run store.SQLRun, at time.Time) (store.SQLRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.answerSQLLocked(hash, userID, at)
	if err != nil {
		return store.SQLRequest{}, err
	}
	if r.Kind != store.SQLRequestChange || run.DatabaseID != r.DatabaseID {
		return store.SQLRequest{}, store.ErrInvalid
	}
	if err := m.queueSQLRunLocked(run); err != nil {
		return store.SQLRequest{}, err
	}
	r.State, r.DoneAt = store.RequestApproved, &at
	m.databases.sqlRequests[hashKey(hash)] = r
	return r, nil
}

func (m *Mem) SQLRunByRequest(_ context.Context, hash []byte) (store.SQLRun, error) {
	return m.oneSQLRun(func(r store.SQLRun) bool { return bytes.Equal(r.RequestHash, hash) && r.Kind == "change" })
}

func (m *Mem) DeclineSQLRequest(_ context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.answerSQLLocked(hash, userID, at)
	if err != nil {
		return err
	}
	r.State, r.DoneAt = store.RequestDeclined, &at
	m.databases.sqlRequests[hashKey(hash)] = r
	return nil
}

// openSQLAccessLocked is the accesses keep accepts that are open at at, the
// first to end first.
func (m *Mem) openSQLAccessLocked(at time.Time, keep func(store.SQLRequest) bool) []store.SQLRequest {
	out := []store.SQLRequest{}
	for k := range m.databasesLocked().sqlRequests {
		r, err := m.sqlRequestLocked(k)
		if err == nil && r.AllowedUntil != nil && r.StateAt(at) == store.RequestApproved && keep(r) {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].AllowedUntil.Equal(*out[j].AllowedUntil) {
			return out[i].AllowedUntil.Before(*out[j].AllowedUntil)
		}
		return bytes.Compare(out[i].Hash, out[j].Hash) < 0
	})
	return out
}

func (m *Mem) endSQLAccessLocked(at time.Time, keep func(store.SQLRequest) bool) []store.SQLRequest {
	out := m.openSQLAccessLocked(at, keep)
	for i := range out {
		out[i].EndedAt = &at
		m.databases.sqlRequests[hashKey(out[i].Hash)] = out[i]
	}
	return out
}

func (m *Mem) OpenSQLAccess(_ context.Context, databaseID, grantID uuid.UUID, at time.Time) (store.SQLRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	got := m.openSQLAccessLocked(at, func(r store.SQLRequest) bool { return r.DatabaseID == databaseID && r.GrantID == grantID })
	if len(got) == 0 {
		return store.SQLRequest{}, store.ErrNotFound
	}
	return got[0], nil
}

func (m *Mem) ListSQLAccess(_ context.Context, databaseID uuid.UUID, at time.Time) ([]store.SQLRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.openSQLAccessLocked(at, func(r store.SQLRequest) bool { return r.DatabaseID == databaseID }), nil
}

func (m *Mem) EndSQLAccess(_ context.Context, hash []byte, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.endSQLAccessLocked(at, func(r store.SQLRequest) bool { return bytes.Equal(r.Hash, hash) })) == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (m *Mem) EndUserSQLAccess(_ context.Context, userID uuid.UUID, at time.Time) ([]store.SQLRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.endSQLAccessLocked(at, func(r store.SQLRequest) bool { return r.UserID == userID }), nil
}
