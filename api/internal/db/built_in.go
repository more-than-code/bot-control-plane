package db

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

func (d *DB) SetBuiltIn(ctx context.Context, projectID uuid.UUID, on map[string]bool, at time.Time) (store.Project, []string, error) {
	var changed []string
	err := d.onProject(ctx, projectID, func(p projectTx) error {
		var now store.BuiltIn
		if err := p.QueryRow(ctx, `SELECT database_jobs_off_at, file_copy_off_at, web_off_at FROM app.projects WHERE id = $1::uuid`, projectID.String()).
			Scan(&now.DatabaseJobs.OffAt, &now.FileCopy.OffAt, &now.Web.OffAt); err != nil {
			return mapErr(err)
		}
		for _, name := range store.BuiltInNames() {
			want, asked := on[name]
			sw := now.Switch(name)
			if !asked || want == sw.On() {
				continue
			}
			changed = append(changed, name)
			sw.OffAt = nil
			if !want {
				sw.OffAt = &at
			}
			if name == store.BuiltInDatabaseJobs && want {
				if err := p.resumeSchedules(ctx, at); err != nil {
					return err
				}
			}
		}
		if len(changed) == 0 {
			return nil
		}
		return mapErr(exec(ctx, p, `
UPDATE app.projects SET database_jobs_off_at = $2, file_copy_off_at = $3, web_off_at = $4 WHERE id = $1::uuid`,
			projectID.String(), now.DatabaseJobs.OffAt, now.FileCopy.OffAt, now.Web.OffAt))
	})
	if err != nil {
		return store.Project{}, nil, err
	}
	out, err := d.GetProject(ctx, projectID)
	return out, changed, err
}

// resumeSchedules lets every schedule of the project go on after at. A missed
// time is not made up.
func (p projectTx) resumeSchedules(ctx context.Context, at time.Time) error {
	dbs, err := collect(ctx, p, scanDatabase, databaseSelect+`
WHERE d.project_id = $1::uuid AND d.schedule <> 'off' AND `+liveDatabase+` ORDER BY d.id FOR UPDATE OF d`, p.id.String())
	if err != nil {
		return err
	}
	for _, v := range dbs {
		if err := exec(ctx, p, `
UPDATE app.project_databases SET next_run_at = $2, scheduled_since = $3 WHERE id = $1::uuid`,
			v.ID.String(), v.Schedule.Next(at, v.ID.String()), at); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (d *DB) LastProjectAudit(ctx context.Context, projectID uuid.UUID, action, key string) (store.AuditEntry, error) {
	rows, err := d.pool.Query(ctx, `
SELECT a.id, a.at, a.actor_user_id, a.project_id, a.via, a.action, a.decision, a.error_code, a.detail
FROM app.audit_log a
WHERE a.project_id = $1::uuid AND a.action = $2 AND a.decision = 'allowed' AND a.detail ? $3
ORDER BY a.at DESC, a.id DESC
LIMIT 1`, projectID.String(), action, key)
	if err != nil {
		return store.AuditEntry{}, mapErr(err)
	}
	list, err := collectAudit(rows)
	if err != nil {
		return store.AuditEntry{}, err
	}
	if len(list) == 0 {
		return store.AuditEntry{}, store.ErrNotFound
	}
	return list[0], nil
}
