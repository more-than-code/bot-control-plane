package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// withdrawTables is every table of requests that a person answers behind a
// link: the SQL of the request's type and of what it is about. A test
// compares it with the schema.
var withdrawTables = []struct{ table, kind, org, project, host, done string }{
	{"env_value_requests", "'value'", "NULL", "project_id", "NULL", "done_at"},
	{"file_requests", "'file'", "NULL", "project_id", "NULL", "done_at"},
	{"registry_connect_requests", "'connect'", "NULL", "project_id", "NULL", "done_at"},
	{"env_copy_requests", "'copy'", "NULL", "to_project_id", "NULL", "done_at"},
	{"database_requests", "CASE kind WHEN 'setup' THEN 'database' ELSE kind END", "NULL", "project_id", "NULL", "done_at"},
	{"volume_copy_requests", "'volume_copy'", "NULL", "project_id", "NULL", "done_at"},
	{"setup_requests", "'setup'", "org_id", "project_id", "NULL", "done_at"},
	{"removal_requests", "'removal'", "org_id", "NULL", "NULL", "done_at"},
	{"host_approval_requests", "'host_approval'", "org_id", "NULL", "NULL", "done_at"},
	{"unlock_requests", "'unlock'", "NULL", "project_id", "NULL", "done_at"},
	{"sql_requests", "'sql_' || kind", "NULL", "project_id", "NULL", "done_at"},
	{"host_sessions", "'host_session'", "org_id", "NULL", "host_id", "answered_at"},
	{"host_commands", "'host_command'", "org_id", "NULL", "host_id", "answered_at"},
}

func (d *DB) WithdrawRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) (store.ClosedRequest, error) {
	for _, t := range withdrawTables {
		out, err := d.withdrawFrom(ctx, t.table, t.done, `
SELECT `+t.kind+`, state, expires_at, `+t.org+`::uuid, `+t.project+`::uuid, `+t.host+`::uuid
FROM app.`+t.table+` WHERE id_hash = $1 AND user_id = $2::uuid FOR UPDATE`, hash, userID, at)
		if !errors.Is(err, store.ErrNotFound) {
			return out, err
		}
	}
	return store.ClosedRequest{}, store.ErrNotFound
}

func (d *DB) withdrawFrom(ctx context.Context, table, done, query string, hash []byte, userID uuid.UUID, at time.Time) (store.ClosedRequest, error) {
	var out store.ClosedRequest
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return out, mapErr(err)
	}
	defer tx.Rollback(ctx)
	var meta store.RequestMeta
	err = tx.QueryRow(ctx, query, hash, userID.String()).Scan(&out.Type, &meta.State, &meta.ExpiresAt, &out.OrgID, &out.ProjectID, &out.HostID)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, store.ErrNotFound
	}
	if err != nil {
		return out, mapErr(err)
	}
	if out.State, out.Withdrawn, err = meta.Withdraw(at); err != nil || !out.Withdrawn {
		return out, err
	}
	if err := exec(ctx, tx, `UPDATE app.`+table+` SET state = $2, `+done+` = $3 WHERE id_hash = $1`, hash, out.State, at); err != nil {
		return store.ClosedRequest{}, mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return store.ClosedRequest{}, mapErr(err)
	}
	return out, nil
}
