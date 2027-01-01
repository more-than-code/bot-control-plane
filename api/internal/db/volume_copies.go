package db

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Copies of volumes between hosts (api-v1 v1.141, migration 0085).

var volumeCopyRequestTable = requestTable{name: "app.volume_copy_requests", lockPrefix: "volume_copy_requests:", subject: []string{"entry", "volume"}}

const volumeCopyRequestSelect = `
SELECT r.user_id, r.project_id, r.entry, r.volume, r.to_volume, r.from_host_id, r.to_host_id, r.mode, r.reason, r.state, r.created_at, r.expires_at, r.done_at, coalesce(r.via, '')
FROM app.volume_copy_requests r JOIN app.projects p ON p.id = r.project_id
WHERE r.id_hash = $1 AND p.deleted_at IS NULL`

func scanVolumeCopyRequest(row pgx.Row) (store.VolumeCopyRequest, error) {
	var v store.VolumeCopyRequest
	err := row.Scan(&v.UserID, &v.ProjectID, &v.Entry, &v.Volume, &v.ToVolume, &v.FromHostID, &v.ToHostID, &v.Mode, &v.Reason, &v.State,
		&v.CreatedAt, &v.ExpiresAt, &v.DoneAt, &v.Via)
	return v, mapErr(err)
}

func (d *DB) CreateVolumeCopyRequest(ctx context.Context, hash []byte, in store.VolumeCopyRequest) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := volumeCopyRequestTable.lockCreates(ctx, tx, in.UserID); err != nil {
		return err
	}
	if err := requireLiveProject(ctx, tx, in.ProjectID); err != nil {
		return err
	}
	if err := volumeCopyRequestTable.openSlot(ctx, tx, in.RequestMeta, store.ErrTooManyVolumeCopyRequests, in.Entry, in.Volume); err != nil {
		return err
	}
	if err := exec(ctx, tx, `
INSERT INTO app.volume_copy_requests (id_hash, user_id, project_id, entry, volume, to_volume, from_host_id, to_host_id, mode, reason, state, created_at, expires_at, via)
VALUES ($1, $2::uuid, $3::uuid, $4, $5, $6, $7::uuid, $8::uuid, $9, $10, 'pending', $11, $12, nullif($13, ''))`,
		hash, in.UserID.String(), in.ProjectID.String(), in.Entry, in.Volume, in.ToVolume, in.FromHostID.String(), in.ToHostID.String(),
		in.Mode, in.Reason, in.CreatedAt, in.ExpiresAt, in.Via); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) GetVolumeCopyRequest(ctx context.Context, hash []byte) (store.VolumeCopyRequest, error) {
	return scanVolumeCopyRequest(d.pool.QueryRow(ctx, volumeCopyRequestSelect, hash))
}

// answerVolumeCopyRequest is answerDatabaseRequest for a copy.
func answerVolumeCopyRequest(ctx context.Context, tx pgx.Tx, hash []byte, userID uuid.UUID, state string, at time.Time) (store.VolumeCopyRequest, error) {
	req, err := scanVolumeCopyRequest(tx.QueryRow(ctx, volumeCopyRequestSelect+`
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
UPDATE app.volume_copy_requests SET state = $2, done_at = $3 WHERE id_hash = $1`, hash, state, at))
}

func (d *DB) DeclineVolumeCopyRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if _, err := answerVolumeCopyRequest(ctx, tx, hash, userID, store.RequestDeclined, at); err != nil {
		return err
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) ApproveVolumeCopyRequest(ctx context.Context, hash []byte, userID uuid.UUID, in store.VolumeCopy) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	req, err := answerVolumeCopyRequest(ctx, tx, hash, userID, store.RequestApproved, in.CreatedAt)
	if err != nil {
		return err
	}
	if !in.Asked(req) {
		return store.ErrInvalid
	}
	// Its lock also keeps a second copy of the project from being approved now.
	if err := requireNotHeld(ctx, tx, in.ProjectID, in.Held); err != nil {
		return err
	}
	open, err := collect(ctx, tx, scanVolumeCopy, volumeCopySelect+`WHERE c.open AND c.project_id = $1::uuid`, in.ProjectID.String())
	if err != nil {
		return err
	}
	for _, c := range open {
		if c.Overlaps(in) {
			return store.ErrConflict
		}
	}
	held, err := heldJSON(in.Held)
	if err != nil {
		return err
	}
	if err := exec(ctx, tx, `
INSERT INTO app.volume_copies (id, project_id, entry, volume, to_volume, mode, from_host_id, to_host_id, created_at, requested_by, via, held, state, step, old_side, new_side)
VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7::uuid, $8::uuid, $9, $10::uuid, $11, $12, 'queued', 'check', '{}', '{}')`,
		in.ID.String(), in.ProjectID.String(), in.Entry, in.Volume, in.ToVolume, in.Mode, in.Old.HostID.String(), in.New.HostID.String(),
		in.CreatedAt, optID(in.RequestedBy), in.Via, held); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

const volumeCopySelect = `
SELECT c.id, c.project_id, p.slug, p.deleted_at IS NOT NULL, c.entry, c.volume, c.to_volume, c.mode, c.from_host_id, f.name, c.to_host_id, t.name,
       c.created_at, c.requested_by, c.via, c.held, c.state, c.step, c.wait, c.reason, c.started_at, c.deadline_at, c.finished_at, c.limit_sec,
       c.old_side, c.old_token_hash, c.old_task_id, c.new_side, c.new_token_hash, c.new_task_id,
       c.signing_key, c.certificate, c.listens, c.hostname, c.path, c.port, c.route, c.target, c.open
FROM app.volume_copies c
JOIN app.projects p ON p.id = c.project_id
JOIN app.hosts f ON f.id = c.from_host_id
JOIN app.hosts t ON t.id = c.to_host_id
`

func scanVolumeCopy(row pgx.Row) (store.VolumeCopy, error) {
	var c store.VolumeCopy
	var held, oldSide, newSide []byte
	if err := row.Scan(&c.ID, &c.ProjectID, &c.ProjectSlug, &c.Gone, &c.Entry, &c.Volume, &c.ToVolume, &c.Mode,
		&c.Old.HostID, &c.Old.HostName, &c.New.HostID, &c.New.HostName,
		&c.CreatedAt, &c.RequestedBy, &c.Via, &held, &c.State, &c.Step, &c.Wait, &c.Reason, &c.StartedAt, &c.DeadlineAt, &c.FinishedAt, &c.LimitSec,
		&oldSide, &c.Old.TokenHash, &c.Old.TaskID, &newSide, &c.New.TokenHash, &c.New.TaskID,
		&c.SigningKey, &c.Certificate, &c.Listens, &c.Hostname, &c.Path, &c.Port, &c.Route, &c.Target, &c.Open); err != nil {
		return store.VolumeCopy{}, mapErr(err)
	}
	// The columns that are read into the sides are not in their JSON.
	if json.Unmarshal(held, &c.Held) != nil || json.Unmarshal(oldSide, &c.Old) != nil || json.Unmarshal(newSide, &c.New) != nil {
		return store.VolumeCopy{}, store.ErrInvalid
	}
	return c, nil
}

func (d *DB) GetVolumeCopy(ctx context.Context, id uuid.UUID) (store.VolumeCopy, error) {
	return scanVolumeCopy(d.pool.QueryRow(ctx, volumeCopySelect+`WHERE c.id = $1::uuid`, id.String()))
}

func (d *DB) VolumeCopyByToken(ctx context.Context, hash []byte) (store.VolumeCopy, error) {
	return scanVolumeCopy(d.pool.QueryRow(ctx, volumeCopySelect+`WHERE c.open AND (c.old_token_hash = $1 OR c.new_token_hash = $1)`, hash))
}

func (d *DB) VolumeCopyByTask(ctx context.Context, taskID uuid.UUID) (store.VolumeCopy, error) {
	return scanVolumeCopy(d.pool.QueryRow(ctx, volumeCopySelect+`WHERE c.old_task_id = $1::uuid OR c.new_task_id = $1::uuid`, taskID.String()))
}

func (d *DB) ListOpenVolumeCopies(ctx context.Context) ([]store.VolumeCopy, error) {
	return collect(ctx, d.pool, scanVolumeCopy, volumeCopySelect+`WHERE c.open ORDER BY c.created_at, c.id`)
}

func (d *DB) ListLastVolumeCopies(ctx context.Context, of store.VolumeCopyScope, max int) ([]store.VolumeCopy, error) {
	return collect(ctx, d.pool, scanVolumeCopy, volumeCopySelect+`
WHERE c.id IN (
    SELECT DISTINCT ON (l.project_id, l.volume, l.from_host_id, l.to_host_id) l.id FROM app.volume_copies l
    WHERE ($1::uuid IS NULL OR l.project_id = $1::uuid)
      AND ($2::uuid IS NULL OR $2::uuid IN (l.from_host_id, l.to_host_id))
      AND (CAST($3 AS text[]) IS NULL OR l.project_id::text = ANY(CAST($3 AS text[])))
    ORDER BY l.project_id, l.volume, l.from_host_id, l.to_host_id, l.created_at DESC, l.id DESC
) AND p.deleted_at IS NULL
ORDER BY c.created_at DESC, c.id DESC LIMIT $4`, optID(of.ProjectID), optID(of.HostID), projectIDsArg(of.Projects), max)
}

func (d *DB) LastVolumeRehearsal(ctx context.Context, projectID, fromHostID, toHostID uuid.UUID, volume string) (store.VolumeCopy, error) {
	return scanVolumeCopy(d.pool.QueryRow(ctx, volumeCopySelect+`
WHERE c.project_id = $1::uuid AND c.from_host_id = $2::uuid AND c.to_host_id = $3::uuid AND c.volume = $4 AND c.mode = 'rehearsal' AND c.state = 'succeeded'
ORDER BY c.finished_at DESC, c.id LIMIT 1`, projectID.String(), fromHostID.String(), toHostID.String(), volume))
}

func (d *DB) UpdateVolumeCopy(ctx context.Context, id uuid.UUID, change func(*store.VolumeCopy) error) (store.VolumeCopy, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return store.VolumeCopy{}, mapErr(err)
	}
	defer tx.Rollback(ctx)
	old, err := scanVolumeCopy(tx.QueryRow(ctx, volumeCopySelect+`WHERE c.id = $1::uuid FOR UPDATE OF c`, id.String()))
	if err != nil {
		return store.VolumeCopy{}, err
	}
	next := old.Clone()
	if err := change(&next); err != nil {
		return old, err
	}
	if err := store.VolumeCopyChange(old, next); err != nil {
		return old, err
	}
	held, err := heldJSON(next.Held)
	if err != nil {
		return old, err
	}
	oldSide, err := json.Marshal(next.Old)
	if err != nil {
		return old, err
	}
	newSide, err := json.Marshal(next.New)
	if err != nil {
		return old, err
	}
	// The outcome is final in the statement as well as in VolumeCopyChange.
	tag, err := tx.Exec(ctx, `
UPDATE app.volume_copies SET held = $2, state = $3, step = $4, wait = $5, reason = $6, started_at = $7, deadline_at = $8, finished_at = $9, limit_sec = $10,
    old_side = $11, old_token_hash = $12, old_task_id = $13::uuid, new_side = $14, new_token_hash = $15, new_task_id = $16::uuid,
    signing_key = $17, certificate = $18, listens = $19, hostname = $20, path = $21, port = $22, route = $23, target = $24, open = $25
WHERE id = $1::uuid AND open AND (state IN ('queued', 'running') OR state = $3)`,
		id.String(), held, next.State, next.Step, next.Wait, next.Reason, next.StartedAt, next.DeadlineAt, next.FinishedAt, next.LimitSec,
		oldSide, next.Old.TokenHash, optID(next.Old.TaskID), newSide, next.New.TokenHash, optID(next.New.TaskID),
		next.SigningKey, next.Certificate, next.Listens, next.Hostname, next.Path, next.Port, next.Route, next.Target, next.Open)
	if err != nil {
		return old, mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return old, store.ErrVolumeCopyFinal
	}
	return next, mapErr(tx.Commit(ctx))
}

func (d *DB) PruneVolumeCopies(ctx context.Context, before time.Time) error {
	return mapErr(exec(ctx, d.pool, `DELETE FROM app.volume_copies WHERE NOT open AND finished_at < $1`, before))
}

func (d *DB) ListDeployedVolumes(ctx context.Context, entryID, hostID uuid.UUID, max int) ([]store.DeployedVolumes, error) {
	return collect(ctx, d.pool, func(row pgx.Row) (store.DeployedVolumes, error) {
		var v store.DeployedVolumes
		err := row.Scan(&v.Action, &v.Outcome, &v.InFlight, &v.SpecHash, &v.Volumes, &v.Known)
		return v, mapErr(err)
	}, `
SELECT COALESCE(task_action, ''), outcome, in_flight, spec_hash, volumes, volumes IS NOT NULL
FROM app.image_deploys WHERE entry_id = $1::uuid AND host_id = $2::uuid
ORDER BY started_at DESC, id DESC LIMIT $3`, entryID.String(), hostID.String(), max)
}
