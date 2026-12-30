package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// SQL runs and requests (api-v1 v1.129, migration 0081).

const sqlRunSelect = `
SELECT r.id, r.database_id, r.user_id, r.grant_id, r.session_id, r.request_hash, r.via, r.kind, r.sql, r.login, r.seen_hash, r.state, r.wait,
       r.host_id, r.created_at, r.job_hash, r.job_read_at, r.task_id, r.started_at, r.deadline_at, r.finished_at,
       r.reason, r.code, r.message, r.error_statement, r.error_position, r.privileged, r.unguarded, r.statements, r.cleanup,
       COALESCE(u.email, ''), COALESCE(u.name, ''), COALESCE(c.name, '')
FROM app.sql_runs r
LEFT JOIN app.users u ON u.id = r.user_id
LEFT JOIN app.oauth_grants g ON g.id = r.grant_id
LEFT JOIN app.oauth_clients c ON c.id = g.client_id
`

func scanSQLRun(row pgx.Row) (store.SQLRun, error) {
	var v store.SQLRun
	var statements []byte
	err := row.Scan(&v.ID, &v.DatabaseID, &v.UserID, &v.GrantID, &v.SessionID, &v.RequestHash, &v.Via, &v.Kind, &v.SQL, &v.Login, &v.SeenHash, &v.State, &v.Wait,
		&v.HostID, &v.CreatedAt, &v.JobHash, &v.JobReadAt, &v.TaskID, &v.StartedAt, &v.DeadlineAt, &v.FinishedAt,
		&v.Reason, &v.Code, &v.Message, &v.Statement, &v.Position, &v.Privileged, &v.Unguarded, &statements, &v.Cleanup,
		&v.UserEmail, &v.UserName, &v.ClientName)
	if err != nil {
		return v, mapErr(err)
	}
	if json.Unmarshal(statements, &v.Statements) != nil {
		return v, store.ErrInvalid
	}
	return v, nil
}

func (d *DB) QueueSQLRun(ctx context.Context, run store.SQLRun) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := queueSQLRunTx(ctx, tx, run); err != nil {
		return err
	}
	return mapErr(tx.Commit(ctx))
}

func queueSQLRunTx(ctx context.Context, tx pgx.Tx, run store.SQLRun) error {
	// The row lock keeps a removal, a restore and a move out until the run is in.
	if _, err := scanDatabase(tx.QueryRow(ctx, databaseSelect+`
WHERE d.id = $1::uuid AND `+liveDatabase+`
FOR UPDATE OF d`, run.DatabaseID.String())); err != nil {
		return err
	}
	var replaced bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM app.database_runs WHERE database_id = $1::uuid AND kind = 'restore' AND state IN ('queued', 'running'))
    OR EXISTS (SELECT 1 FROM app.database_moves WHERE state = 'running' AND $1::uuid IN (source_id, target_id))`,
		run.DatabaseID.String()).Scan(&replaced); err != nil {
		return mapErr(err)
	}
	if replaced {
		return store.ErrDatabaseReplaced
	}
	return mapErr(exec(ctx, tx, `
INSERT INTO app.sql_runs (id, database_id, user_id, grant_id, request_hash, via, kind, sql, login, seen_hash, state, host_id, created_at, session_id)
VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $6, $7, $8, $9, $10, 'queued', $11::uuid, $12, $13::uuid)`,
		run.ID.String(), run.DatabaseID.String(), optID(run.UserID), optID(run.GrantID), run.RequestHash, run.Via, run.Kind, run.SQL,
		run.Login, run.SeenHash, run.HostID.String(), run.CreatedAt, optID(run.SessionID)))
}

func (d *DB) GetSQLRun(ctx context.Context, id uuid.UUID) (store.SQLRun, error) {
	return scanSQLRun(d.pool.QueryRow(ctx, sqlRunSelect+`WHERE r.id = $1::uuid`, id.String()))
}

func (d *DB) ListSQLRuns(ctx context.Context, databaseID uuid.UUID, grantID *uuid.UUID, limit int) ([]store.SQLRun, error) {
	return collect(ctx, d.pool, scanSQLRun, sqlRunSelect+`
WHERE r.database_id = $1::uuid AND r.kind <> 'tables' AND ($2::uuid IS NULL OR r.grant_id = $2::uuid)
ORDER BY r.created_at DESC, r.id LIMIT $3`, databaseID.String(), optID(grantID), limit)
}

func (d *DB) ListActiveSQLRuns(ctx context.Context) ([]store.SQLRun, error) {
	return collect(ctx, d.pool, scanSQLRun, sqlRunSelect+`
WHERE r.state IN ('queued', 'running') ORDER BY r.created_at, r.id`)
}

func (d *DB) CountSQLRuns(ctx context.Context, databaseID uuid.UUID, agents bool, since time.Time) (int, error) {
	var n int
	err := d.pool.QueryRow(ctx, `
SELECT count(*) FROM app.sql_runs WHERE database_id = $1::uuid AND (via <> 'console') = $2 AND created_at >= $3`, databaseID.String(), agents, since).Scan(&n)
	return n, mapErr(err)
}

func (d *DB) LoginPrivileged(ctx context.Context, databaseID uuid.UUID, seenHash string) (*bool, error) {
	var out *bool
	err := d.pool.QueryRow(ctx, `
SELECT privileged FROM app.sql_runs WHERE database_id = $1::uuid AND seen_hash = $2 AND privileged IS NOT NULL
ORDER BY created_at DESC, id LIMIT 1`, databaseID.String(), seenHash).Scan(&out)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return out, mapErr(err)
}

func (d *DB) SetSQLRunWait(ctx context.Context, id uuid.UUID, wait string) error {
	return d.oneRow(ctx, `UPDATE app.sql_runs SET wait = $2 WHERE id = $1::uuid AND state = 'queued'`, id.String(), wait)
}

func (d *DB) StartSQLRun(ctx context.Context, id, hostID uuid.UUID, in store.SQLStart) error {
	return d.oneRow(ctx, `
UPDATE app.sql_runs SET state = 'running', wait = '', host_id = $2::uuid, job_hash = $3, job_read_at = NULL, task_id = $4::uuid,
    started_at = $5, deadline_at = $6, cleanup = true
WHERE id = $1::uuid AND state = 'queued'`, id.String(), hostID.String(), in.JobHash, optID(in.TaskID), in.StartedAt, in.DeadlineAt)
}

func (d *DB) RequeueSQLRun(ctx context.Context, id uuid.UUID, wait string) error {
	return d.oneRow(ctx, `
UPDATE app.sql_runs SET state = 'queued', wait = $2, job_hash = NULL, task_id = NULL, started_at = NULL, deadline_at = NULL, cleanup = false
WHERE id = $1::uuid AND state = 'running' AND job_read_at IS NULL`, id.String(), wait)
}

func (d *DB) TakeSQLJob(ctx context.Context, jobHash []byte, at, deadline time.Time) (store.SQLRun, error) {
	// One statement, so two reads at once can not both find it unread.
	var id uuid.UUID
	if err := d.pool.QueryRow(ctx, `
UPDATE app.sql_runs SET job_read_at = $2, deadline_at = $3
WHERE job_hash = $1 AND state = 'running' AND job_read_at IS NULL AND deadline_at > $2
RETURNING id`, jobHash, at, deadline).Scan(&id); err != nil {
		return store.SQLRun{}, mapErr(err)
	}
	return d.GetSQLRun(ctx, id)
}

func (d *DB) SQLRunByJob(ctx context.Context, jobHash []byte, at time.Time) (store.SQLRun, error) {
	return scanSQLRun(d.pool.QueryRow(ctx, sqlRunSelect+`
WHERE r.job_hash = $1 AND r.state = 'running' AND r.job_read_at IS NOT NULL AND r.deadline_at > $2`, jobHash, at))
}

func (d *DB) SQLRunByTask(ctx context.Context, hostID, taskID uuid.UUID) (store.SQLRun, error) {
	return scanSQLRun(d.pool.QueryRow(ctx, sqlRunSelect+`WHERE r.task_id = $1::uuid AND r.host_id = $2::uuid`, taskID.String(), hostID.String()))
}

func (d *DB) FinishSQLRun(ctx context.Context, id uuid.UUID, jobHash []byte, in store.SQLFinish, at time.Time) error {
	state := store.RunSucceeded
	if in.Reason != "" {
		state = store.RunFailed
	}
	statements := in.Statements
	if statements == nil {
		statements = []store.SQLStatement{}
	}
	counts, err := json.Marshal(statements)
	if err != nil {
		return err
	}
	var nonce, ciphertext []byte
	var until *time.Time
	version := seal.KeyVersion
	if in.Result != nil {
		nonce, ciphertext, version, until = in.Result.Nonce, in.Result.Ciphertext, in.Result.KeyVersion, &in.Result.Until
	}
	where := `state IN ('queued', 'running') AND $15::bytea IS NULL`
	if jobHash != nil {
		where = `state = 'running' AND job_hash = $15 AND job_read_at IS NOT NULL AND deadline_at > $3`
	}
	return d.oneRow(ctx, `
UPDATE app.sql_runs SET state = $2, wait = '', finished_at = $3, job_hash = NULL,
    reason = CASE WHEN $15::bytea IS NULL AND kind = 'change' AND job_read_at IS NOT NULL THEN '`+store.SQLUnknown+`' ELSE $4 END, code = $5, message = $6,
    error_statement = $7, error_position = $8, privileged = $9, unguarded = $10, statements = $11,
    result_nonce = $12, result_ciphertext = $13, result_until = $14, result_key_version = $16
WHERE id = $1::uuid AND `+where,
		id.String(), state, at, in.Reason, in.Code, in.Message, in.Statement, in.Position, in.Privileged, in.Unguarded, counts,
		nonce, ciphertext, until, jobHash, version)
}

func (d *DB) TakeSQLResult(ctx context.Context, id uuid.UUID, at time.Time) (store.SealedResult, error) {
	var out store.SealedResult
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return out, mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := tx.QueryRow(ctx, `
SELECT result_nonce, result_ciphertext, result_key_version, result_until FROM app.sql_runs WHERE id = $1::uuid AND result_until > $2 FOR UPDATE`,
		id.String(), at).Scan(&out.Nonce, &out.Ciphertext, &out.KeyVersion, &out.Until); err != nil {
		return out, mapErr(err)
	}
	if err := exec(ctx, tx, `
UPDATE app.sql_runs SET result_nonce = NULL, result_ciphertext = NULL, result_until = NULL WHERE id = $1::uuid`, id.String()); err != nil {
		return out, mapErr(err)
	}
	return out, mapErr(tx.Commit(ctx))
}

func (d *DB) SQLRunCleaned(ctx context.Context, id uuid.UUID) error {
	return d.oneRow(ctx, `UPDATE app.sql_runs SET cleanup = false WHERE id = $1::uuid`, id.String())
}

func (d *DB) ListSQLCleanups(ctx context.Context) ([]store.SQLRun, error) {
	return collect(ctx, d.pool, scanSQLRun, sqlRunSelect+`
WHERE r.cleanup AND r.finished_at IS NOT NULL ORDER BY r.finished_at, r.id`)
}

func (d *DB) ForgetSQLResults(ctx context.Context, at time.Time) error {
	return mapErr(exec(ctx, d.pool, `
UPDATE app.sql_runs SET result_nonce = NULL, result_ciphertext = NULL, result_until = NULL WHERE result_until <= $1`, at))
}

func (d *DB) PruneSQLRuns(ctx context.Context, before time.Time) error {
	return mapErr(exec(ctx, d.pool, `DELETE FROM app.sql_runs WHERE finished_at < $1 AND NOT cleanup`, before))
}

var sqlRequestTable = requestTable{name: "app.sql_requests", lockPrefix: "sql_requests:", subject: []string{"grant_id", "database_id", "kind"}}

const sqlRequestSelect = `
SELECT r.id_hash, r.user_id, r.project_id, r.database_id, r.grant_id, r.kind, r.sql, r.reason, r.login, r.seen_hash, r.state,
       r.created_at, r.expires_at, r.done_at, r.allowed_until, r.ended_at, d.name, d.removed_at IS NOT NULL,
       c.name, g.created_at, g.last_used_at, g.revoked_at IS NOT NULL
FROM app.sql_requests r
JOIN app.projects p ON p.id = r.project_id AND p.deleted_at IS NULL
JOIN app.project_databases d ON d.id = r.database_id
JOIN app.oauth_grants g ON g.id = r.grant_id
JOIN app.oauth_clients c ON c.id = g.client_id
`

// openSQLAccessWhere is an access that holds at $1.
const openSQLAccessWhere = `r.allowed_until > $1 AND r.ended_at IS NULL AND g.revoked_at IS NULL AND d.removed_at IS NULL`

func scanSQLRequest(row pgx.Row) (store.SQLRequest, error) {
	var r store.SQLRequest
	err := row.Scan(&r.Hash, &r.UserID, &r.ProjectID, &r.DatabaseID, &r.GrantID, &r.Kind, &r.SQL, &r.Reason, &r.Login, &r.SeenHash, &r.State,
		&r.CreatedAt, &r.ExpiresAt, &r.DoneAt, &r.AllowedUntil, &r.EndedAt, &r.DatabaseName, &r.Gone,
		&r.ClientName, &r.ConnectedAt, &r.LastUsedAt, &r.GrantRevoked)
	return r, mapErr(err)
}

func (d *DB) CreateSQLRequest(ctx context.Context, hash []byte, in store.SQLRequest) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := sqlRequestTable.lockCreates(ctx, tx, in.UserID); err != nil {
		return err
	}
	if _, err := scanDatabase(tx.QueryRow(ctx, databaseSelect+`
WHERE d.id = $1::uuid AND d.project_id = $2::uuid AND `+liveDatabase, in.DatabaseID.String(), in.ProjectID.String())); err != nil {
		return err
	}
	if err := sqlRequestTable.openSlot(ctx, tx, in.RequestMeta, store.ErrTooManySQLRequests, in.GrantID.String(), in.DatabaseID.String(), in.Kind); err != nil {
		return err
	}
	if err := exec(ctx, tx, `
INSERT INTO app.sql_requests (id_hash, user_id, project_id, database_id, grant_id, kind, sql, reason, login, seen_hash, state, created_at, expires_at)
VALUES ($1, $2::uuid, $3::uuid, $4::uuid, $5::uuid, $6, $7, $8, $9, $10, 'pending', $11, $12)`,
		hash, in.UserID.String(), in.ProjectID.String(), in.DatabaseID.String(), in.GrantID.String(), in.Kind, in.SQL, in.Reason,
		in.Login, in.SeenHash, in.CreatedAt, in.ExpiresAt); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) GetSQLRequest(ctx context.Context, hash []byte) (store.SQLRequest, error) {
	return scanSQLRequest(d.pool.QueryRow(ctx, sqlRequestSelect+`WHERE r.id_hash = $1`, hash))
}

// answerSQLRequest runs write on userID's open request with its row locked.
// The lock on the person comes first, so that EndUserSQLAccess misses no
// access that is being approved.
func (d *DB) answerSQLRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time, write func(pgx.Tx, *store.SQLRequest) error) (store.SQLRequest, error) {
	var none store.SQLRequest
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return none, mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := sqlRequestTable.lockCreates(ctx, tx, userID); err != nil {
		return none, err
	}
	req, err := scanSQLRequest(tx.QueryRow(ctx, sqlRequestSelect+`WHERE r.id_hash = $1 FOR UPDATE OF r`, hash))
	if err != nil {
		return none, err
	}
	if req.UserID != userID {
		return none, store.ErrNotFound
	}
	if err := req.OpenErr(at); err != nil {
		return none, err
	}
	if err := write(tx, &req); err != nil {
		return none, err
	}
	return req, mapErr(tx.Commit(ctx))
}

func (d *DB) ApproveSQLAccess(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) (store.SQLRequest, error) {
	until := at.Add(store.SQLAccessFor)
	return d.answerSQLRequest(ctx, hash, userID, at, func(tx pgx.Tx, req *store.SQLRequest) error {
		if req.Kind != store.SQLRequestAccess {
			return store.ErrInvalid
		}
		if err := exec(ctx, tx, `
UPDATE app.sql_requests SET ended_at = LEAST($3, allowed_until)
WHERE database_id = $1::uuid AND grant_id = $2::uuid AND allowed_until IS NOT NULL AND ended_at IS NULL`,
			req.DatabaseID.String(), req.GrantID.String(), at); err != nil {
			return mapErr(err)
		}
		req.State, req.DoneAt, req.AllowedUntil = store.RequestApproved, &at, &until
		return mapErr(exec(ctx, tx, `
UPDATE app.sql_requests SET state = 'approved', done_at = $2, allowed_until = $3 WHERE id_hash = $1`, hash, at, until))
	})
}

func (d *DB) ApproveSQLChange(ctx context.Context, hash []byte, userID uuid.UUID, run store.SQLRun, at time.Time) (store.SQLRequest, error) {
	return d.answerSQLRequest(ctx, hash, userID, at, func(tx pgx.Tx, req *store.SQLRequest) error {
		if req.Kind != store.SQLRequestChange || run.DatabaseID != req.DatabaseID {
			return store.ErrInvalid
		}
		if err := queueSQLRunTx(ctx, tx, run); err != nil {
			return err
		}
		req.State, req.DoneAt = store.RequestApproved, &at
		return mapErr(exec(ctx, tx, `UPDATE app.sql_requests SET state = 'approved', done_at = $2 WHERE id_hash = $1`, hash, at))
	})
}

func (d *DB) SQLRunByRequest(ctx context.Context, hash []byte) (store.SQLRun, error) {
	return scanSQLRun(d.pool.QueryRow(ctx, sqlRunSelect+`WHERE r.request_hash = $1 AND r.kind = 'change'`, hash))
}

func (d *DB) DeclineSQLRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	_, err := d.answerSQLRequest(ctx, hash, userID, at, func(tx pgx.Tx, _ *store.SQLRequest) error {
		return mapErr(exec(ctx, tx, `UPDATE app.sql_requests SET state = 'declined', done_at = $2 WHERE id_hash = $1`, hash, at))
	})
	return err
}

func (d *DB) OpenSQLAccess(ctx context.Context, databaseID, grantID uuid.UUID, at time.Time) (store.SQLRequest, error) {
	return scanSQLRequest(d.pool.QueryRow(ctx, sqlRequestSelect+`
WHERE r.database_id = $2::uuid AND r.grant_id = $3::uuid AND `+openSQLAccessWhere, at, databaseID.String(), grantID.String()))
}

func (d *DB) ListSQLAccess(ctx context.Context, databaseID uuid.UUID, at time.Time) ([]store.SQLRequest, error) {
	return collect(ctx, d.pool, scanSQLRequest, sqlRequestSelect+`
WHERE r.database_id = $2::uuid AND `+openSQLAccessWhere+` ORDER BY r.allowed_until, r.id_hash`, at, databaseID.String())
}

func (d *DB) EndSQLAccess(ctx context.Context, hash []byte, at time.Time) error {
	return d.oneRow(ctx, `
UPDATE app.sql_requests SET ended_at = $2 WHERE id_hash = $1 AND allowed_until > $2 AND ended_at IS NULL`, hash, at)
}

func (d *DB) EndUserSQLAccess(ctx context.Context, userID uuid.UUID, at time.Time) ([]store.SQLRequest, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := sqlRequestTable.lockCreates(ctx, tx, userID); err != nil {
		return nil, err
	}
	open, err := collect(ctx, tx, scanSQLRequest, sqlRequestSelect+`
WHERE r.user_id = $2::uuid AND `+openSQLAccessWhere+` ORDER BY r.allowed_until, r.id_hash`, at, userID.String())
	if err != nil {
		return nil, err
	}
	if err := exec(ctx, tx, `
UPDATE app.sql_requests SET ended_at = $2 WHERE user_id = $1::uuid AND allowed_until > $2 AND ended_at IS NULL`, userID.String(), at); err != nil {
		return nil, mapErr(err)
	}
	for i := range open {
		open[i].EndedAt = &at
	}
	return open, mapErr(tx.Commit(ctx))
}
