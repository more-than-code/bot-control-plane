package memstore

import (
	"bytes"
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Moves of databases (api-v1 v1.93). Every method holds m.mu.

// movesLocked is the moves keep accepts, oldest first.
func (m *Mem) movesLocked(keep func(store.DatabaseMove) bool) []store.DatabaseMove {
	out := []store.DatabaseMove{}
	for _, v := range m.databasesLocked().moves {
		if keep(v) {
			out = append(out, v)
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

// moveBusy reports whether v is running and moves databaseID out or in.
func moveBusy(v store.DatabaseMove, databaseID uuid.UUID) bool {
	return v.State == store.RunRunning && (v.SourceID == databaseID || v.TargetID == databaseID)
}

func (m *Mem) ApproveMoveRequest(_ context.Context, hash []byte, userID uuid.UUID, move store.DatabaseMove, backup store.DatabaseRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, key := m.databasesLocked(), hashKey(hash)
	r, ok := st.requests[key]
	if err := m.answerableLocked(r.RequestMeta, ok, userID, move.CreatedAt); err != nil {
		return err
	}
	if r.Kind != store.DatabaseRequestMove || r.Move.SourceID != move.SourceID || r.Move.Mode != move.Mode ||
		backup.ID != move.BackupRunID || backup.DatabaseID != move.SourceID {
		return store.ErrInvalid
	}
	for _, id := range []uuid.UUID{move.SourceID, move.TargetID} {
		if rec, ok := st.rows[id]; !ok || m.databaseLocked(rec).Gone {
			return store.ErrNotFound
		}
	}
	if target := st.rows[move.TargetID]; target.ProjectID != r.ProjectID || target.Name != r.Name {
		return store.ErrInvalid
	}
	for _, id := range []uuid.UUID{move.SourceID, move.TargetID} {
		if len(m.runsLocked(func(run store.DatabaseRun) bool { return run.DatabaseID == id && runActive(run) })) > 0 ||
			len(m.movesLocked(func(v store.DatabaseMove) bool { return moveBusy(v, id) })) > 0 {
			return store.ErrConflict
		}
	}
	if err := m.queueRunLocked(backup); err != nil {
		return err
	}
	move.State, move.Reason, move.FinishedAt, move.SourceMarks, move.TargetMarks = store.RunRunning, "", nil, "", ""
	st.moves[move.ID] = move
	r.State, r.DoneAt = store.RequestApproved, &move.CreatedAt
	st.requests[key] = r
	return nil
}

func (m *Mem) GetMove(_ context.Context, id uuid.UUID) (store.DatabaseMove, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.databasesLocked().moves[id]
	if !ok {
		return v, store.ErrNotFound
	}
	return v, nil
}

func (m *Mem) MoveOfRun(_ context.Context, runID uuid.UUID) (store.DatabaseMove, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	got := m.movesLocked(func(v store.DatabaseMove) bool { return v.Has(runID) })
	if len(got) == 0 {
		return store.DatabaseMove{}, store.ErrNotFound
	}
	return got[0], nil
}

func (m *Mem) LastMoveInto(_ context.Context, targetID uuid.UUID) (store.DatabaseMove, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	got := m.movesLocked(func(v store.DatabaseMove) bool { return v.TargetID == targetID })
	if len(got) == 0 {
		return store.DatabaseMove{}, store.ErrNotFound
	}
	return got[len(got)-1], nil
}

func (m *Mem) ListRunningMoves(context.Context) ([]store.DatabaseMove, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.movesLocked(func(v store.DatabaseMove) bool { return v.State == store.RunRunning }), nil
}

func (m *Mem) MoveMarks(_ context.Context, sourceID, targetID uuid.UUID) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	done := func(v store.DatabaseMove) bool { return v.Mode == store.MoveFinal && v.State == store.RunSucceeded }
	got := m.movesLocked(func(v store.DatabaseMove) bool {
		return v.SourceID == sourceID && v.TargetID == targetID && (v.TargetMarks != "" || done(v))
	})
	if len(got) == 0 || done(got[len(got)-1]) {
		return "", nil
	}
	return got[len(got)-1].TargetMarks, nil
}

func (m *Mem) SetMoveMarks(_ context.Context, runID uuid.UUID, marks string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, v := range m.databasesLocked().moves {
		if v.State != store.RunRunning {
			continue
		}
		switch runID {
		case v.BackupRunID:
			v.SourceMarks = marks
		case v.RestoreRunID:
			v.TargetMarks = marks
		default:
			continue
		}
		m.databases.moves[id] = v
		return nil
	}
	return store.ErrNotFound
}

func (m *Mem) FinishMove(_ context.Context, id uuid.UUID, reason string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.databasesLocked().moves[id]
	if !ok || v.State != store.RunRunning {
		return store.ErrNotFound
	}
	v.State, v.Reason, v.FinishedAt = store.RunSucceeded, reason, &at
	if reason != "" {
		v.State = store.RunFailed
	}
	m.databases.moves[id] = v
	return nil
}
