package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Database backups (api-v1 v1.91, migration 0055).

const storageCols = `id, org_id, endpoint, region, bucket, key_id, nonce, ciphertext, key_version, recovery_recipient, created_at, created_by`

func scanStorage(row pgx.Row) (store.BackupStorage, error) {
	var s store.BackupStorage
	err := row.Scan(&s.ID, &s.OrgID, &s.Endpoint, &s.Region, &s.Bucket, &s.KeyID, &s.Nonce, &s.Ciphertext, &s.KeyVersion,
		&s.RecoveryRecipient, &s.CreatedAt, &s.CreatedBy)
	return s, mapErr(err)
}

func (d *DB) GetBackupStorage(ctx context.Context, orgID uuid.UUID) (store.BackupStorage, error) {
	return scanStorage(d.pool.QueryRow(ctx, `
SELECT `+storageCols+` FROM app.backup_storage WHERE org_id = $1::uuid AND retired_at IS NULL`, orgID.String()))
}

func (d *DB) BackupStorageByID(ctx context.Context, id uuid.UUID) (store.BackupStorage, error) {
	return scanStorage(d.pool.QueryRow(ctx, `
SELECT `+storageCols+` FROM app.backup_storage WHERE id = $1::uuid`, id.String()))
}

func (d *DB) SetBackupStorage(ctx context.Context, in store.BackupStorage) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	// One change at a time per organization, so two never both add a row.
	if err := exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtextextended('backup_storage:' || $1::text, 0))`, in.OrgID.String()); err != nil {
		return mapErr(err)
	}
	if err := exec(ctx, tx, `
UPDATE app.backup_storage SET retired_at = $2 WHERE org_id = $1::uuid AND retired_at IS NULL`, in.OrgID.String(), in.CreatedAt); err != nil {
		return mapErr(err)
	}
	if err := exec(ctx, tx, `
INSERT INTO app.backup_storage (`+storageCols+`)
VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::uuid)`,
		in.ID.String(), in.OrgID.String(), in.Endpoint, in.Region, in.Bucket, in.KeyID, in.Nonce, in.Ciphertext, in.KeyVersion,
		in.RecoveryRecipient, in.CreatedAt, in.CreatedBy.String()); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) RetireBackupStorage(ctx context.Context, orgID uuid.UUID, at time.Time) error {
	return d.oneRow(ctx, `
UPDATE app.backup_storage SET retired_at = $2 WHERE org_id = $1::uuid AND retired_at IS NULL`, orgID.String(), at)
}

// oneRow runs a write that must touch a row: none is ErrNotFound.
func (d *DB) oneRow(ctx context.Context, sql string, args ...any) error {
	tag, err := d.pool.Exec(ctx, sql, args...)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

const databaseSelect = `
SELECT d.id, d.project_id, d.name, d.host_id, d.url_set, d.url_key, d.read_url_set, d.read_url_key, d.network, d.networks, d.schemas,
       d.schedule, d.schedule_at, d.schedule_day, d.keep_hourly_days, d.keep_daily_days, d.test,
       d.recipient, d.nonce, d.ciphertext, d.key_version, d.next_run_at, d.scheduled_since, d.source_changed_at,
       d.created_at, d.created_by, d.updated_at, d.updated_by,
       p.org_id, p.slug, d.removed_at IS NOT NULL OR p.deleted_at IS NOT NULL, p.database_jobs_off_at IS NOT NULL
FROM app.project_databases d
JOIN app.projects p ON p.id = d.project_id
`

const liveDatabase = `d.removed_at IS NULL AND p.deleted_at IS NULL`

func scanDatabase(row pgx.Row) (store.Database, error) {
	var v store.Database
	err := row.Scan(&v.ID, &v.ProjectID, &v.Name, &v.HostID, &v.URLSet, &v.URLKey, &v.ReadURLSet, &v.ReadURLKey, &v.Network, &v.Networks, &v.Schemas,
		&v.Schedule.Every, &v.Schedule.At, &v.Schedule.Day, &v.KeepHourlyDays, &v.KeepDailyDays, &v.Test,
		&v.Recipient, &v.Nonce, &v.Ciphertext, &v.KeyVersion, &v.NextRunAt, &v.ScheduledSince, &v.SourceChangedAt,
		&v.CreatedAt, &v.CreatedBy, &v.UpdatedAt, &v.UpdatedBy,
		&v.OrgID, &v.ProjectSlug, &v.Gone, &v.JobsOff)
	return v, mapErr(err)
}

// collect reads every row with scan.
func collect[T any](ctx context.Context, q queryer, scan func(pgx.Row) (T, error), sql string, args ...any) ([]T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, mapErr(rows.Err())
}

func (d *DB) ListDatabases(ctx context.Context, projectID uuid.UUID) ([]store.Database, error) {
	return collect(ctx, d.pool, scanDatabase, databaseSelect+`
WHERE d.project_id = $1::uuid AND `+liveDatabase+` ORDER BY d.name`, projectID.String())
}

func (d *DB) ListHostDatabases(ctx context.Context, hostID uuid.UUID, projects []uuid.UUID) ([]store.Database, error) {
	return collect(ctx, d.pool, scanDatabase, databaseSelect+`
WHERE d.host_id = $1::uuid AND `+liveDatabase+`
  AND (CAST($2 AS text[]) IS NULL OR d.project_id::text = ANY(CAST($2 AS text[])))
ORDER BY d.project_id, d.name`, hostID.String(), projectIDsArg(projects))
}

func (d *DB) GetDatabase(ctx context.Context, projectID uuid.UUID, name string) (store.Database, error) {
	return scanDatabase(d.pool.QueryRow(ctx, databaseSelect+`
WHERE d.project_id = $1::uuid AND d.name = $2 AND `+liveDatabase, projectID.String(), name))
}

func (d *DB) DatabaseByID(ctx context.Context, id uuid.UUID) (store.Database, error) {
	return scanDatabase(d.pool.QueryRow(ctx, databaseSelect+`WHERE d.id = $1::uuid`, id.String()))
}

func (d *DB) ListScheduledDatabases(ctx context.Context) ([]store.Database, error) {
	return collect(ctx, d.pool, scanDatabase, databaseSelect+`
WHERE d.schedule <> 'off' AND p.database_jobs_off_at IS NULL AND `+liveDatabase+` ORDER BY d.next_run_at, d.id`)
}

func (d *DB) ListGoneDatabases(ctx context.Context) ([]store.Database, error) {
	return collect(ctx, d.pool, scanDatabase, databaseSelect+`
WHERE NOT (`+liveDatabase+`)
  AND EXISTS (SELECT 1 FROM app.database_runs r WHERE r.database_id = d.id AND r.stored)
ORDER BY d.id`)
}

func (d *DB) ListBackedUpDatabases(ctx context.Context) ([]store.Database, error) {
	return collect(ctx, d.pool, scanDatabase, databaseSelect+`
WHERE EXISTS (SELECT 1 FROM app.database_runs r WHERE r.database_id = d.id AND r.stored)
ORDER BY d.id`)
}

func (d *DB) SetNextRun(ctx context.Context, id uuid.UUID, next time.Time) error {
	return d.oneRow(ctx, `
UPDATE app.project_databases SET next_run_at = $2 WHERE id = $1::uuid AND removed_at IS NULL AND schedule <> 'off'`, id.String(), next)
}

func (d *DB) PutDatabase(ctx context.Context, in store.Database) (store.Database, bool, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return store.Database{}, false, mapErr(err)
	}
	defer tx.Rollback(ctx)
	out, created, err := putDatabaseTx(ctx, tx, in)
	if err != nil {
		return store.Database{}, false, err
	}
	return out, created, mapErr(tx.Commit(ctx))
}

func putDatabaseTx(ctx context.Context, tx pgx.Tx, in store.Database) (store.Database, bool, error) {
	if !store.ValidDatabaseName(in.Name) {
		return store.Database{}, false, store.ErrInvalid
	}
	// Two first writes of one name run one after the other.
	if err := exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtextextended('project_databases:' || $1::text || $2::text, 0))`, in.ProjectID.String(), in.Name); err != nil {
		return store.Database{}, false, mapErr(err)
	}
	if err := requireLiveProject(ctx, tx, in.ProjectID); err != nil {
		return store.Database{}, false, err
	}
	old, err := scanDatabase(tx.QueryRow(ctx, databaseSelect+`
WHERE d.project_id = $1::uuid AND d.name = $2 AND `+liveDatabase+`
FOR UPDATE OF d`, in.ProjectID.String(), in.Name))
	created := errors.Is(err, store.ErrNotFound)
	if err != nil && !created {
		return store.Database{}, false, err
	}
	v := in.Merged(&old)
	if created {
		v = in.Merged(nil)
		err = exec(ctx, tx, `
INSERT INTO app.project_databases (id, project_id, name, host_id, url_set, url_key, network, networks, schemas,
    schedule, schedule_at, schedule_day, keep_hourly_days, keep_daily_days, recipient, nonce, ciphertext, key_version,
    next_run_at, scheduled_since, source_changed_at, created_at, created_by, updated_at, updated_by, test, read_url_set, read_url_key)
VALUES ($1::uuid, $2::uuid, $3, $4::uuid, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23::uuid, $24, $25::uuid, $26, $27, $28)`,
			v.ID.String(), v.ProjectID.String(), v.Name, v.HostID.String(), v.URLSet, v.URLKey, v.Network, textArray(v.Networks), textArray(v.Schemas),
			v.Schedule.Every, v.Schedule.At, v.Schedule.Day, v.KeepHourlyDays, v.KeepDailyDays, v.Recipient, v.Nonce, v.Ciphertext, v.KeyVersion,
			v.NextRunAt, v.ScheduledSince, v.SourceChangedAt, v.CreatedAt, v.CreatedBy.String(), v.UpdatedAt, v.UpdatedBy.String(), v.Test, v.ReadURLSet, v.ReadURLKey)
	} else {
		err = exec(ctx, tx, `
UPDATE app.project_databases SET host_id = $2::uuid, url_set = $3, url_key = $4, network = $5, networks = $6, schemas = $7,
    schedule = $8, schedule_at = $9, schedule_day = $10, keep_hourly_days = $11, keep_daily_days = $12,
    next_run_at = $13, scheduled_since = $14, source_changed_at = $15, updated_at = $16, updated_by = $17::uuid, test = $18,
    read_url_set = $19, read_url_key = $20
WHERE id = $1::uuid`,
			v.ID.String(), v.HostID.String(), v.URLSet, v.URLKey, v.Network, textArray(v.Networks), textArray(v.Schemas),
			v.Schedule.Every, v.Schedule.At, v.Schedule.Day, v.KeepHourlyDays, v.KeepDailyDays,
			v.NextRunAt, v.ScheduledSince, v.SourceChangedAt, v.UpdatedAt, v.UpdatedBy.String(), v.Test, v.ReadURLSet, v.ReadURLKey)
	}
	if err != nil {
		return store.Database{}, false, mapErr(err)
	}
	out, err := scanDatabase(tx.QueryRow(ctx, databaseSelect+`WHERE d.id = $1::uuid`, v.ID.String()))
	return out, created, err
}

func (d *DB) RemoveDatabase(ctx context.Context, projectID uuid.UUID, name string, by uuid.UUID, at time.Time) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	v, err := scanDatabase(tx.QueryRow(ctx, databaseSelect+`
WHERE d.project_id = $1::uuid AND d.name = $2 AND `+liveDatabase+`
FOR UPDATE OF d`, projectID.String(), name))
	if err != nil {
		return err
	}
	if err := exec(ctx, tx, `
UPDATE app.project_databases SET removed_at = $2, updated_at = $2, updated_by = $3::uuid, next_run_at = NULL WHERE id = $1::uuid`,
		v.ID.String(), at, by.String()); err != nil {
		return mapErr(err)
	}
	if err := exec(ctx, tx, `
UPDATE app.database_runs SET state = 'failed', wait = '', finished_at = $2, reason = 'unknown'
WHERE database_id = $1::uuid AND state = 'queued' AND step = 'settle'`, v.ID.String(), at); err != nil {
		return mapErr(err)
	}
	if err := exec(ctx, tx, `DELETE FROM app.database_runs WHERE database_id = $1::uuid AND state = 'queued'`, v.ID.String()); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

const runSelect = `
SELECT r.id, r.database_id, r.kind, r.trigger, r.state, r.wait, r.host_id, r.storage_id, r.object_key, r.task_id,
       r.started_at, r.limit_sec, r.deadline_at, r.created_at, r.requested_by, r.via, r.finished_at,
       r.reason, r.code, r.bytes, r.sha256, r.manifest_bytes, r.manifest_sha256, r.server_version, r.tables, r.row_total,
       r.skipped, r.other_schemas, r.other_total, r.large_objects, r.log_tail, r.stored, r.cleanup,
       r.source_run_id, r.source_at, r.step, r.held, r.holding, r.names
FROM app.database_runs r
`

func scanRun(row pgx.Row) (store.DatabaseRun, error) {
	var v store.DatabaseRun
	var held []byte
	err := row.Scan(&v.ID, &v.DatabaseID, &v.Kind, &v.Trigger, &v.State, &v.Wait, &v.HostID, &v.StorageID, &v.ObjectKey, &v.TaskID,
		&v.StartedAt, &v.LimitSec, &v.DeadlineAt, &v.CreatedAt, &v.RequestedBy, &v.Via, &v.FinishedAt,
		&v.Reason, &v.Code, &v.Bytes, &v.SHA256, &v.ManifestBytes, &v.ManifestSHA256, &v.ServerVersion, &v.Tables, &v.Rows,
		&v.Skipped, &v.OtherSchemas, &v.OtherTotal, &v.LargeObjects, &v.LogTail, &v.Stored, &v.Cleanup,
		&v.SourceRunID, &v.SourceAt, &v.Step, &held, &v.Holding, &v.Names)
	if err != nil {
		return v, mapErr(err)
	}
	if json.Unmarshal(held, &v.Held) != nil {
		return v, store.ErrInvalid
	}
	return v, nil
}

func (d *DB) QueueRun(ctx context.Context, run store.DatabaseRun) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := queueRunTx(ctx, tx, run); err != nil {
		return err
	}
	return mapErr(tx.Commit(ctx))
}

func queueRunTx(ctx context.Context, tx pgx.Tx, run store.DatabaseRun) error {
	held, err := heldJSON(run.Held)
	if err != nil {
		return err
	}
	// The row lock keeps a removal out until the run is in.
	db, err := scanDatabase(tx.QueryRow(ctx, databaseSelect+`
WHERE d.id = $1::uuid AND `+liveDatabase+`
FOR UPDATE OF d`, run.DatabaseID.String()))
	if err != nil {
		return err
	}
	// Starting a move locks both of its databases, so none can start unseen.
	var moving bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM app.database_moves WHERE state = 'running' AND $1::uuid IN (source_id, target_id)
    AND $2::uuid NOT IN (backup_run_id, restore_run_id, check_run_id))`, run.DatabaseID.String(), run.ID.String()).Scan(&moving); err != nil {
		return mapErr(err)
	}
	if moving {
		return store.ErrConflict
	}
	if len(run.Held) > 0 {
		if err := requireNotHeld(ctx, tx, db.ProjectID, run.Held); err != nil {
			return err
		}
	}
	return mapErr(exec(ctx, tx, `
INSERT INTO app.database_runs (id, database_id, kind, trigger, state, host_id, created_at, requested_by, via, source_run_id, source_at, held, holding)
VALUES ($1::uuid, $2::uuid, $3, $4, 'queued', $5::uuid, $6, $7::uuid, $8, $9::uuid, $10, $11, $12)`,
		run.ID.String(), run.DatabaseID.String(), run.Kind, run.Trigger, run.HostID.String(), run.CreatedAt, optID(run.RequestedBy), run.Via,
		optID(run.SourceRunID), run.SourceAt, held, run.Holding))
}

// requireNotHeld refuses services that another run holds. The lock lets one
// transaction of the project at a time see and take them.
func requireNotHeld(ctx context.Context, tx pgx.Tx, projectID uuid.UUID, held []store.HeldService) error {
	if err := exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtextextended('database_held:' || $1::text, 0))`, projectID.String()); err != nil {
		return mapErr(err)
	}
	ids := make([]string, len(held))
	for i, h := range held {
		ids[i] = h.EntryID.String()
	}
	var taken bool
	err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM app.database_runs r, jsonb_array_elements(r.held) h WHERE r.holding AND h->>'entry_id' = ANY($1::text[]))`, ids).Scan(&taken)
	if err != nil {
		return mapErr(err)
	}
	if taken {
		return store.ErrServiceHeld
	}
	return nil
}

func heldJSON(held []store.HeldService) ([]byte, error) {
	if held == nil {
		held = []store.HeldService{}
	}
	return json.Marshal(held)
}

func (d *DB) GetRun(ctx context.Context, id uuid.UUID) (store.DatabaseRun, error) {
	return scanRun(d.pool.QueryRow(ctx, runSelect+`WHERE r.id = $1::uuid`, id.String()))
}

func (d *DB) ListRuns(ctx context.Context, databaseID uuid.UUID, kind string, limit int) ([]store.DatabaseRun, error) {
	return collect(ctx, d.pool, scanRun, runSelect+`
WHERE r.database_id = $1::uuid AND ($2 = '' OR r.kind = $2) ORDER BY r.created_at DESC, r.id LIMIT $3`, databaseID.String(), kind, limit)
}

func (d *DB) LastEndedTest(ctx context.Context, databaseID uuid.UUID, except []string) (store.DatabaseRun, error) {
	return scanRun(d.pool.QueryRow(ctx, runSelect+`
WHERE r.database_id = $1::uuid AND r.kind = 'test' AND r.finished_at IS NOT NULL AND NOT (r.reason = ANY($2::text[]))
ORDER BY r.created_at DESC, r.id LIMIT 1`, databaseID.String(), textArray(except)))
}

func (d *DB) ListActiveRuns(ctx context.Context) ([]store.DatabaseRun, error) {
	return collect(ctx, d.pool, scanRun, runSelect+`
WHERE r.state IN ('queued', 'running') ORDER BY r.created_at, r.id`)
}

func (d *DB) ListStoredRuns(ctx context.Context, databaseID uuid.UUID) ([]store.DatabaseRun, error) {
	return collect(ctx, d.pool, scanRun, runSelect+`
WHERE r.database_id = $1::uuid AND r.stored AND r.finished_at IS NOT NULL ORDER BY r.created_at DESC, r.id`, databaseID.String())
}

func (d *DB) CountManualRuns(ctx context.Context, databaseID uuid.UUID, since time.Time) (int, error) {
	var n int
	err := d.pool.QueryRow(ctx, `
SELECT count(*) FROM app.database_runs WHERE database_id = $1::uuid AND trigger = 'manual' AND created_at >= $2`, databaseID.String(), since).Scan(&n)
	return n, mapErr(err)
}

func (d *DB) RunByTask(ctx context.Context, hostID, taskID uuid.UUID) (store.DatabaseRun, error) {
	return scanRun(d.pool.QueryRow(ctx, runSelect+`WHERE r.task_id = $1::uuid AND r.host_id = $2::uuid`, taskID.String(), hostID.String()))
}

func (d *DB) SetRunWait(ctx context.Context, id uuid.UUID, wait string) error {
	return d.oneRow(ctx, `UPDATE app.database_runs SET wait = $2 WHERE id = $1::uuid AND state = 'queued'`, id.String(), wait)
}

func (d *DB) StartRun(ctx context.Context, id, hostID uuid.UUID, in store.RunStart) error {
	return d.oneRow(ctx, `
UPDATE app.database_runs SET state = 'running', wait = '', host_id = $2::uuid, storage_id = $3::uuid, object_key = $4, task_id = $5::uuid,
    started_at = $6, limit_sec = $7, deadline_at = $8, stored = kind NOT IN ('test', 'check'), cleanup = true
WHERE id = $1::uuid AND state = 'queued'`,
		id.String(), hostID.String(), optID(in.StorageID), in.ObjectKey, optID(in.TaskID), in.StartedAt, in.LimitSec, in.DeadlineAt)
}

func (d *DB) RequeueRun(ctx context.Context, id uuid.UUID, wait string) error {
	return d.oneRow(ctx, `
UPDATE app.database_runs SET state = 'queued', wait = $2, storage_id = NULL, object_key = '', task_id = NULL,
    started_at = NULL, limit_sec = 0, deadline_at = NULL, stored = false, cleanup = false
WHERE id = $1::uuid AND state = 'running'`, id.String(), wait)
}

func (d *DB) UnsettleRun(ctx context.Context, id uuid.UUID, reason, wait string) error {
	return d.oneRow(ctx, `
UPDATE app.database_runs SET state = 'queued', step = 'settle', wait = $3, task_id = NULL, deadline_at = NULL,
    reason = CASE reason WHEN '' THEN $2 ELSE reason END
WHERE id = $1::uuid AND state = 'running' AND kind = 'restore'`, id.String(), reason, wait)
}

func (d *DB) SetRunHeld(ctx context.Context, id uuid.UUID, held []store.HeldService, holding bool) error {
	raw, err := heldJSON(held)
	if err != nil {
		return err
	}
	return d.oneRow(ctx, `UPDATE app.database_runs SET held = $2, holding = $3 WHERE id = $1::uuid`, id.String(), raw, holding)
}

func (d *DB) ListHoldingRuns(ctx context.Context) ([]store.DatabaseRun, error) {
	return collect(ctx, d.pool, scanRun, runSelect+`
WHERE r.holding AND r.finished_at IS NOT NULL ORDER BY r.finished_at, r.id`)
}

func (d *DB) EntryHeld(ctx context.Context, entryID uuid.UUID) (store.DatabaseRun, error) {
	return scanRun(d.pool.QueryRow(ctx, runSelect+`
WHERE r.holding AND r.held @> jsonb_build_array(jsonb_build_object('entry_id', $1::text)) ORDER BY r.created_at LIMIT 1`, entryID.String()))
}

func (d *DB) FinishRun(ctx context.Context, id uuid.UUID, in store.RunFinish, at time.Time) error {
	state := store.RunSucceeded
	if in.Reason != "" {
		state = store.RunFailed
	}
	return d.oneRow(ctx, `
UPDATE app.database_runs SET state = $2, wait = '', finished_at = $3, reason = $4, code = $5, bytes = $6, sha256 = $7,
    manifest_bytes = $8, manifest_sha256 = $9, server_version = $10, tables = $11, row_total = $12, skipped = $13,
    other_schemas = $14, other_total = $15, large_objects = $17, log_tail = $16, names = $18
WHERE id = $1::uuid AND state IN ('queued', 'running')`,
		id.String(), state, at, in.Reason, in.Code, in.Bytes, in.SHA256, in.ManifestBytes, in.ManifestSHA256, in.ServerVersion,
		in.Tables, in.Rows, in.Skipped, textArray(in.OtherSchemas), in.OtherTotal, textArray(in.LogTail), in.LargeObjects, textArray(in.Names))
}

func (d *DB) RunFilesGone(ctx context.Context, id uuid.UUID) error {
	return d.oneRow(ctx, `UPDATE app.database_runs SET stored = false WHERE id = $1::uuid`, id.String())
}

func (d *DB) RunCleaned(ctx context.Context, id uuid.UUID) error {
	return d.oneRow(ctx, `UPDATE app.database_runs SET cleanup = false WHERE id = $1::uuid`, id.String())
}

func (d *DB) ListRunCleanups(ctx context.Context) ([]store.DatabaseRun, error) {
	return collect(ctx, d.pool, scanRun, runSelect+`
WHERE r.cleanup AND r.finished_at IS NOT NULL ORDER BY r.finished_at, r.id`)
}

func (d *DB) PruneDatabases(ctx context.Context, before time.Time) error {
	for _, sql := range []string{
		`DELETE FROM app.database_runs WHERE finished_at < $1 AND NOT stored AND NOT cleanup AND NOT holding`,
		`DELETE FROM app.database_moves m WHERE m.finished_at < $1 AND NOT EXISTS (SELECT 1 FROM app.database_runs r WHERE r.id = m.backup_run_id AND r.holding)`,
		`UPDATE app.database_runs SET log_tail = '{}' WHERE finished_at < $1 AND log_tail <> '{}'`,
	} {
		if err := exec(ctx, d.pool, sql, before); err != nil {
			return mapErr(err)
		}
	}
	for _, sql := range []string{
		`DELETE FROM app.project_databases d USING app.projects p WHERE p.id = d.project_id AND NOT (` + liveDatabase + `)
    AND NOT EXISTS (SELECT 1 FROM app.database_runs r WHERE r.database_id = d.id AND (r.stored OR r.cleanup OR r.holding OR r.finished_at IS NULL))
    AND NOT EXISTS (SELECT 1 FROM app.database_moves m LEFT JOIN app.database_runs r ON r.id = m.backup_run_id
        WHERE d.id IN (m.source_id, m.target_id) AND (m.state = 'running' OR r.holding))
    AND NOT EXISTS (SELECT 1 FROM app.sql_runs r WHERE r.database_id = d.id AND (r.cleanup OR r.finished_at IS NULL))`,
		`DELETE FROM app.backup_storage s WHERE s.retired_at IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM app.database_runs r WHERE r.storage_id = s.id)`,
	} {
		if err := exec(ctx, d.pool, sql); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

var databaseRequestTable = requestTable{name: "app.database_requests", lockPrefix: "database_requests:", subject: []string{"kind", "name"}}

const databaseRequestSelect = `
SELECT r.user_id, r.project_id, r.kind, r.name, r.settings, r.reason, r.state, r.created_at, r.expires_at, r.done_at, coalesce(r.via, '')
FROM app.database_requests r JOIN app.projects p ON p.id = r.project_id
WHERE r.id_hash = $1 AND p.deleted_at IS NULL`

func scanDatabaseRequest(row pgx.Row) (store.DatabaseRequest, error) {
	var v store.DatabaseRequest
	var settings []byte
	if err := row.Scan(&v.UserID, &v.ProjectID, &v.Kind, &v.Name, &settings, &v.Reason, &v.State, &v.CreatedAt, &v.ExpiresAt, &v.DoneAt, &v.Via); err != nil {
		return store.DatabaseRequest{}, mapErr(err)
	}
	into := any(&v.Settings)
	switch v.Kind {
	case store.DatabaseRequestRestore:
		v.Restore = &store.DatabaseRestore{}
		into = v.Restore
	case store.DatabaseRequestMove:
		v.Move = &store.DatabaseMoveAsk{}
		into = v.Move
	}
	if err := json.Unmarshal(settings, into); err != nil {
		return store.DatabaseRequest{}, store.ErrInvalid
	}
	if v.Settings.Test == "" {
		v.Settings.Test = store.TestWeekly // a setup request from before v1.92
	}
	return v, nil
}

func (d *DB) CreateDatabaseRequest(ctx context.Context, hash []byte, in store.DatabaseRequest) error {
	if !store.ValidDatabaseName(in.Name) {
		return store.ErrInvalid
	}
	body := any(in.Settings)
	switch in.Kind {
	case store.DatabaseRequestRestore:
		body = in.Restore
	case store.DatabaseRequestMove:
		body = in.Move
	}
	settings, err := json.Marshal(body)
	if err != nil {
		return store.ErrInvalid
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := databaseRequestTable.lockCreates(ctx, tx, in.UserID); err != nil {
		return err
	}
	if err := requireLiveProject(ctx, tx, in.ProjectID); err != nil {
		return err
	}
	if err := databaseRequestTable.openSlot(ctx, tx, in.RequestMeta, store.ErrTooManyDatabaseRequests, in.Kind, in.Name); err != nil {
		return err
	}
	if err := exec(ctx, tx, `
INSERT INTO app.database_requests (id_hash, user_id, project_id, kind, name, settings, reason, state, created_at, expires_at, via)
VALUES ($1, $2::uuid, $3::uuid, $4, $5, $6, $7, 'pending', $8, $9, nullif($10, ''))`,
		hash, in.UserID.String(), in.ProjectID.String(), in.Kind, in.Name, settings, in.Reason, in.CreatedAt, in.ExpiresAt, in.Via); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) GetDatabaseRequest(ctx context.Context, hash []byte) (store.DatabaseRequest, error) {
	return scanDatabaseRequest(d.pool.QueryRow(ctx, databaseRequestSelect, hash))
}

// answerDatabaseRequest locks a request of userID that is still open and sets
// its state. A caller's other writes join the same transaction.
func answerDatabaseRequest(ctx context.Context, tx pgx.Tx, hash []byte, userID uuid.UUID, state string, at time.Time) (store.DatabaseRequest, error) {
	req, err := scanDatabaseRequest(tx.QueryRow(ctx, databaseRequestSelect+`
FOR UPDATE OF r`, hash))
	if err != nil {
		return req, err
	}
	if req.UserID != userID {
		return req, store.ErrNotFound
	}
	if err := req.OpenErr(at); err != nil {
		return req, err
	}
	return req, mapErr(exec(ctx, tx, `
UPDATE app.database_requests SET state = $2, done_at = $3 WHERE id_hash = $1`, hash, state, at))
}

func (d *DB) ApproveDatabaseRequest(ctx context.Context, hash []byte, userID uuid.UUID, in store.Database) (store.Database, bool, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return store.Database{}, false, mapErr(err)
	}
	defer tx.Rollback(ctx)
	req, err := answerDatabaseRequest(ctx, tx, hash, userID, store.RequestApproved, in.UpdatedAt)
	if err != nil {
		return store.Database{}, false, err
	}
	if req.Kind != store.DatabaseRequestSetup || req.ProjectID != in.ProjectID || req.Name != in.Name {
		return store.Database{}, false, store.ErrInvalid
	}
	out, created, err := putDatabaseTx(ctx, tx, in)
	if err != nil {
		return store.Database{}, false, err
	}
	return out, created, mapErr(tx.Commit(ctx))
}

func (d *DB) ApproveRestoreRequest(ctx context.Context, hash []byte, userID uuid.UUID, run store.DatabaseRun) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	req, err := answerDatabaseRequest(ctx, tx, hash, userID, store.RequestApproved, run.CreatedAt)
	if err != nil {
		return err
	}
	if req.Kind != store.DatabaseRequestRestore || run.Kind != store.RunRestore || run.SourceRunID == nil || *run.SourceRunID != req.Restore.RunID {
		return store.ErrInvalid
	}
	if err := queueRunTx(ctx, tx, run); err != nil {
		return err
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) DeclineDatabaseRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if _, err := answerDatabaseRequest(ctx, tx, hash, userID, store.RequestDeclined, at); err != nil {
		return err
	}
	return mapErr(tx.Commit(ctx))
}
