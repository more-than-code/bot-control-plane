package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Moves of databases (api-v1 v1.93, migration 0057).

const moveSelect = `
SELECT m.id, m.source_id, m.target_id, m.mode, m.backup_run_id, m.restore_run_id, m.check_run_id, m.source_marks, m.target_marks,
       m.created_at, m.requested_by, m.via, m.state, m.reason, m.finished_at
FROM app.database_moves m
`

func scanMove(row pgx.Row) (store.DatabaseMove, error) {
	var v store.DatabaseMove
	err := row.Scan(&v.ID, &v.SourceID, &v.TargetID, &v.Mode, &v.BackupRunID, &v.RestoreRunID, &v.CheckRunID, &v.SourceMarks, &v.TargetMarks,
		&v.CreatedAt, &v.RequestedBy, &v.Via, &v.State, &v.Reason, &v.FinishedAt)
	return v, mapErr(err)
}

func (d *DB) ApproveMoveRequest(ctx context.Context, hash []byte, userID uuid.UUID, move store.DatabaseMove, backup store.DatabaseRun) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	req, err := answerDatabaseRequest(ctx, tx, hash, userID, store.RequestApproved, move.CreatedAt)
	if err != nil {
		return err
	}
	if req.Kind != store.DatabaseRequestMove || req.Move.SourceID != move.SourceID || req.Move.Mode != move.Mode ||
		backup.ID != move.BackupRunID || backup.DatabaseID != move.SourceID {
		return store.ErrInvalid
	}
	// Both rows, always in the same order: no run and no other move of either
	// can start until this one is in.
	both, err := collect(ctx, tx, scanDatabase, databaseSelect+`
WHERE d.id IN ($1::uuid, $2::uuid) AND `+liveDatabase+` ORDER BY d.id FOR UPDATE OF d`, move.SourceID.String(), move.TargetID.String())
	if err != nil {
		return err
	}
	if len(both) != 2 {
		return store.ErrNotFound
	}
	for _, db := range both {
		if db.ID == move.TargetID && (db.ProjectID != req.ProjectID || db.Name != req.Name) {
			return store.ErrInvalid
		}
	}
	var busy bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM app.database_runs WHERE database_id IN ($1::uuid, $2::uuid) AND state IN ('queued', 'running'))
    OR EXISTS (SELECT 1 FROM app.database_moves WHERE state = 'running' AND (source_id IN ($1::uuid, $2::uuid) OR target_id IN ($1::uuid, $2::uuid)))`,
		move.SourceID.String(), move.TargetID.String()).Scan(&busy); err != nil {
		return mapErr(err)
	}
	if busy {
		return store.ErrConflict
	}
	if err := exec(ctx, tx, `
INSERT INTO app.database_moves (id, source_id, target_id, mode, backup_run_id, restore_run_id, check_run_id, created_at, requested_by, via, state)
VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5::uuid, $6::uuid, $7::uuid, $8, $9::uuid, $10, 'running')`,
		move.ID.String(), move.SourceID.String(), move.TargetID.String(), move.Mode, move.BackupRunID.String(), move.RestoreRunID.String(),
		move.CheckRunID.String(), move.CreatedAt, optID(move.RequestedBy), move.Via); err != nil {
		return mapErr(err)
	}
	if err := queueRunTx(ctx, tx, backup); err != nil {
		return err
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) GetMove(ctx context.Context, id uuid.UUID) (store.DatabaseMove, error) {
	return scanMove(d.pool.QueryRow(ctx, moveSelect+`WHERE m.id = $1::uuid`, id.String()))
}

func (d *DB) MoveOfRun(ctx context.Context, runID uuid.UUID) (store.DatabaseMove, error) {
	return scanMove(d.pool.QueryRow(ctx, moveSelect+`
WHERE m.backup_run_id = $1::uuid OR m.restore_run_id = $1::uuid OR m.check_run_id = $1::uuid`, runID.String()))
}

func (d *DB) LastMoveInto(ctx context.Context, targetID uuid.UUID) (store.DatabaseMove, error) {
	return scanMove(d.pool.QueryRow(ctx, moveSelect+`
WHERE m.target_id = $1::uuid ORDER BY m.created_at DESC, m.id DESC LIMIT 1`, targetID.String()))
}

func (d *DB) ListRunningMoves(ctx context.Context) ([]store.DatabaseMove, error) {
	return collect(ctx, d.pool, scanMove, moveSelect+`WHERE m.state = 'running' ORDER BY m.created_at, m.id`)
}

func (d *DB) MoveMarks(ctx context.Context, sourceID, targetID uuid.UUID) (string, error) {
	var marks string
	err := d.pool.QueryRow(ctx, `
SELECT CASE WHEN mode = 'final' AND state = 'succeeded' THEN '' ELSE target_marks END FROM app.database_moves
WHERE source_id = $1::uuid AND target_id = $2::uuid AND (target_marks <> '' OR (mode = 'final' AND state = 'succeeded'))
ORDER BY created_at DESC, id LIMIT 1`, sourceID.String(), targetID.String()).Scan(&marks)
	if err = mapErr(err); errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	return marks, err
}

func (d *DB) SetMoveMarks(ctx context.Context, runID uuid.UUID, marks string) error {
	return d.oneRow(ctx, `
UPDATE app.database_moves SET source_marks = CASE backup_run_id WHEN $1::uuid THEN $2 ELSE source_marks END,
    target_marks = CASE restore_run_id WHEN $1::uuid THEN $2 ELSE target_marks END
WHERE $1::uuid IN (backup_run_id, restore_run_id) AND state = 'running'`, runID.String(), marks)
}

func (d *DB) FinishMove(ctx context.Context, id uuid.UUID, reason string, at time.Time) error {
	state := store.RunSucceeded
	if reason != "" {
		state = store.RunFailed
	}
	return d.oneRow(ctx, `
UPDATE app.database_moves SET state = $2, reason = $3, finished_at = $4 WHERE id = $1::uuid AND state = 'running'`, id.String(), state, reason, at)
}
