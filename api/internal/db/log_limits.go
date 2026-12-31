package db

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The age limit of logs (api-v1 v1.153, migration 0092).

func logLimitOf(days, hour *int, tz *string) *store.LogLimit {
	if days == nil || hour == nil || tz == nil {
		return nil
	}
	return &store.LogLimit{Days: *days, Hour: *hour, TZ: *tz}
}

func (d *DB) SetLogLimit(ctx context.Context, projectID uuid.UUID, limit *store.LogLimit) (store.Project, *store.LogLimit, error) {
	var before *store.LogLimit
	err := d.onProject(ctx, projectID, func(p projectTx) error {
		var days, hour *int
		var tz *string
		if err := p.QueryRow(ctx, `SELECT log_days, log_hour, log_tz FROM app.projects WHERE id = $1::uuid`, projectID.String()).
			Scan(&days, &hour, &tz); err != nil {
			return mapErr(err)
		}
		before = logLimitOf(days, hour, tz)
		days, hour, tz = nil, nil, nil
		if limit != nil {
			days, hour, tz = &limit.Days, &limit.Hour, &limit.TZ
		} else if err := exec(ctx, p, `
UPDATE app.host_access
SET log_limit_days = NULL, log_limit_at = NULL, log_limit_since = NULL, log_limit_entry = '', log_limit_reason = ''
WHERE project_id = $1::uuid AND log_limit_at IS NOT NULL`, projectID.String()); err != nil {
			return mapErr(err)
		}
		return mapErr(exec(ctx, p, `
UPDATE app.projects SET log_days = $2, log_hour = $3, log_tz = $4 WHERE id = $1::uuid`, projectID.String(), days, hour, tz))
	})
	if err != nil {
		return store.Project{}, nil, err
	}
	out, err := d.GetProject(ctx, projectID)
	return out, before, err
}

func (d *DB) ListHostLogLimits(ctx context.Context, hostID uuid.UUID) ([]store.HostLogLimit, error) {
	rows, err := d.pool.Query(ctx, `
SELECT p.id::text, p.slug, p.log_days, p.log_hour, p.log_tz
FROM app.host_access a
JOIN app.projects p ON p.id = a.project_id AND p.deleted_at IS NULL AND p.log_days IS NOT NULL
WHERE a.host_id = $1::uuid AND a.level = 'deploy'
ORDER BY p.slug COLLATE "C"`, hostID.String())
	if err != nil {
		return nil, mapErr(err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.HostLogLimit, error) {
		var v store.HostLogLimit
		var id string
		if err := row.Scan(&id, &v.Slug, &v.Days, &v.Hour, &v.TZ); err != nil {
			return v, err
		}
		var err error
		v.ProjectID, err = parseID(id)
		return v, err
	})
	return out, mapErr(err)
}

// logCheckCols are the columns of a check in host_access and host_edges.
func logCheckCols(alias string) string {
	return "COALESCE(" + alias + ".log_limit_days, 0), " + alias + ".log_limit_at, " + alias + ".log_limit_since, COALESCE(" +
		alias + ".log_limit_entry, ''), COALESCE(" + alias + ".log_limit_reason, '')"
}

func logCheckDest(c *store.LogCheck) []any {
	return []any{&c.Days, &c.At, &c.Since, &c.Entry, &c.Reason}
}

func (d *DB) SaveLogCheck(ctx context.Context, hostID uuid.UUID, slug string, in store.LogCheck) (*uuid.UUID, bool, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return nil, false, mapErr(err)
	}
	defer tx.Rollback(ctx)
	var projectID *uuid.UUID
	var kept store.LogCheck
	args := []any{hostID.String()}
	table, where := "app.host_edges", "host_id = $1::uuid"
	if slug == "" {
		err = tx.QueryRow(ctx, `SELECT `+logCheckCols("e")+` FROM app.host_edges e WHERE e.host_id = $1::uuid FOR UPDATE`, hostID.String()).
			Scan(logCheckDest(&kept)...)
	} else {
		var id string
		err = tx.QueryRow(ctx, `
SELECT p.id::text, `+logCheckCols("a")+`
FROM app.host_access a
JOIN app.projects p ON p.id = a.project_id AND p.deleted_at IS NULL AND p.log_days IS NOT NULL
WHERE a.host_id = $1::uuid AND a.level = 'deploy' AND p.slug = $2
FOR UPDATE OF a`, hostID.String(), slug).Scan(append([]any{&id}, logCheckDest(&kept)...)...)
		if err == nil {
			projectID, err = parseOptID(&id)
		}
		table, where, args = "app.host_access", "host_id = $1::uuid AND project_id = $7::uuid", append(args, id)
	}
	if err != nil {
		return nil, false, mapErr(err)
	}
	next, newer := kept.Next(in)
	if !newer {
		return projectID, false, nil
	}
	set := append([]any{args[0], next.Days, next.At, next.Since, next.Entry, next.Reason}, args[1:]...)
	if err := exec(ctx, tx, `
UPDATE `+table+` SET log_limit_days = $2, log_limit_at = $3, log_limit_since = $4, log_limit_entry = $5, log_limit_reason = $6
WHERE `+where, set...); err != nil {
		return nil, false, mapErr(err)
	}
	return projectID, true, mapErr(tx.Commit(ctx))
}

func (d *DB) ListLogChecks(ctx context.Context, projectID uuid.UUID) ([]store.HostLogChecks, error) {
	rows, err := d.pool.Query(ctx, `
SELECT h.id::text, `+logCheckCols("a")+`, `+logCheckCols("e")+`
FROM app.host_access a
JOIN app.hosts h ON h.id = a.host_id AND h.revoked_at IS NULL
JOIN app.projects p ON p.id = a.project_id AND p.deleted_at IS NULL
LEFT JOIN app.host_edges e ON e.host_id = h.id
WHERE a.project_id = $1::uuid AND a.level = 'deploy'
ORDER BY h.name COLLATE "C", h.id`, projectID.String())
	if err != nil {
		return nil, mapErr(err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.HostLogChecks, error) {
		var v store.HostLogChecks
		var id string
		if err := row.Scan(append(append([]any{&id}, logCheckDest(&v.Apps)...), logCheckDest(&v.Web)...)...); err != nil {
			return v, err
		}
		var err error
		v.HostID, err = parseID(id)
		return v, err
	})
	return out, mapErr(err)
}

func (d *DB) ForgetLogTails(ctx context.Context, now time.Time, keepDays int) (int64, error) {
	tag, err := d.pool.Exec(ctx, `
UPDATE app.image_deploys d
SET log_tail = NULL, log_tail_since = NULL
FROM app.catalog_entries e
JOIN app.projects p ON p.id = e.project_id
WHERE e.id = d.entry_id AND d.log_tail IS NOT NULL
  AND LEAST(d.started_at, d.log_tail_since) < $1::timestamptz - make_interval(days => LEAST($2::integer, p.log_days))`, now, keepDays)
	return tag.RowsAffected(), mapErr(err)
}
