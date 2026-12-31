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

// Removal requests (api-v1 v1.101, migration 0062). The items are one jsonb
// array: the hosts asked for and each one's result.

// removalRequestTable is the shared request SQL for this table. Its subject
// is the org, which CreateRemovalRequest matches itself: there is no
// project_id.
var removalRequestTable = requestTable{name: "app.removal_requests", lockPrefix: "removal_requests:"}

const removalRequestSelect = `
SELECT r.user_id, r.org_id, r.reason, r.state, r.items, r.created_at, r.expires_at, r.done_at, coalesce(r.via, '')
FROM app.removal_requests r
JOIN app.orgs o ON o.id = r.org_id AND o.deleted_at IS NULL
WHERE r.id_hash = $1`

func (d *DB) CreateRemovalRequest(ctx context.Context, hash []byte, in store.RemovalRequest) error {
	items, err := json.Marshal(in.Items)
	if err != nil {
		return store.ErrInvalid
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := removalRequestTable.lockCreates(ctx, tx, in.UserID); err != nil {
		return err
	}
	if err := removalRequestTable.prune(ctx, tx, in.CreatedAt); err != nil {
		return err
	}
	// One open request per user and org: the earlier one expires now.
	if err := exec(ctx, tx, `
UPDATE app.removal_requests SET expires_at = $3
WHERE user_id = $1::uuid AND org_id = $2::uuid AND state = 'pending' AND expires_at > $3`,
		in.UserID.String(), in.OrgID.String(), in.CreatedAt); err != nil {
		return mapErr(err)
	}
	open, err := removalRequestTable.openCount(ctx, tx, in.UserID, in.CreatedAt)
	if err != nil {
		return err
	}
	if open >= store.MaxOpenRequests {
		return store.ErrTooManyRemovalRequests
	}
	if err := exec(ctx, tx, `
INSERT INTO app.removal_requests (id_hash, user_id, org_id, reason, state, items, created_at, expires_at, via)
VALUES ($1, $2::uuid, $3::uuid, $4, 'pending', $5, $6, $7, nullif($8, ''))
`, hash, in.UserID.String(), in.OrgID.String(), in.Reason, items, in.CreatedAt, in.ExpiresAt, in.Via); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) GetRemovalRequest(ctx context.Context, hash []byte) (store.RemovalRequest, error) {
	return scanRemovalRequest(d.pool.QueryRow(ctx, removalRequestSelect, hash))
}

func (d *DB) ApproveRemovalRequest(ctx context.Context, hash []byte, userID uuid.UUID, items []store.RemovalItem, at time.Time) error {
	raw, err := json.Marshal(items)
	if err != nil {
		return store.ErrInvalid
	}
	return d.endRemovalRequest(ctx, hash, userID, func(tx pgx.Tx, req store.RemovalRequest) error {
		if req.State != store.RequestPending {
			return store.ErrRequestUsed
		}
		return mapErr(exec(ctx, tx, `
UPDATE app.removal_requests SET items = $2, state = 'approved', done_at = $3 WHERE id_hash = $1
`, hash, raw, at))
	})
}

func (d *DB) DeclineRemovalRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	return d.endRemovalRequest(ctx, hash, userID, func(tx pgx.Tx, req store.RemovalRequest) error {
		if err := req.OpenErr(at); err != nil {
			return err
		}
		return mapErr(exec(ctx, tx, `
UPDATE app.removal_requests SET state = 'declined', done_at = $2 WHERE id_hash = $1
`, hash, at))
	})
}

// endRemovalRequest runs write on userID's request with its row locked.
func (d *DB) endRemovalRequest(ctx context.Context, hash []byte, userID uuid.UUID, write func(pgx.Tx, store.RemovalRequest) error) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	req, err := scanRemovalRequest(tx.QueryRow(ctx, removalRequestSelect+` FOR UPDATE OF r`, hash))
	if err != nil {
		return err
	}
	if req.UserID != userID {
		return store.ErrNotFound
	}
	if err := write(tx, req); err != nil {
		return err
	}
	return mapErr(tx.Commit(ctx))
}

func scanRemovalRequest(row pgx.Row) (store.RemovalRequest, error) {
	var (
		r     store.RemovalRequest
		items []byte
	)
	err := row.Scan(&r.UserID, &r.OrgID, &r.Reason, &r.State, &items, &r.CreatedAt, &r.ExpiresAt, &r.DoneAt, &r.Via)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.RemovalRequest{}, store.ErrNotFound
	}
	if err != nil {
		return store.RemovalRequest{}, mapErr(err)
	}
	if err := json.Unmarshal(items, &r.Items); err != nil {
		return store.RemovalRequest{}, store.ErrInvalid
	}
	return r, nil
}

func (d *DB) HostsWithDatabases(ctx context.Context, hostIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	ids := make([]string, len(hostIDs))
	for i, id := range hostIDs {
		ids[i] = id.String()
	}
	rows, err := d.pool.Query(ctx, `
SELECT DISTINCT d.host_id::text
FROM app.project_databases d
JOIN app.projects p ON p.id = d.project_id
WHERE d.host_id = ANY($1::uuid[]) AND `+liveDatabase, ids)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := map[uuid.UUID]bool{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, mapErr(err)
		}
		id, err := parseID(raw)
		if err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, mapErr(rows.Err())
}

// RemoveHost locks the host's row before it looks for databases: a database
// whose insert came first holds the row through its foreign key, so this
// waits for it and then sees it. When this holds the lock first, the insert
// waits and then succeeds on the removed host: the database routes check
// revoked_at before they write. The host's own revoke route has the same gap.
func (d *DB) RemoveHost(ctx context.Context, hostID uuid.UUID, at time.Time) (bool, bool, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return false, false, mapErr(err)
	}
	defer tx.Rollback(ctx)
	var revoked, archived *time.Time
	if err := tx.QueryRow(ctx, `
SELECT revoked_at, archived_at FROM app.hosts WHERE id = $1::uuid FOR UPDATE
`, hostID.String()).Scan(&revoked, &archived); err != nil {
		return false, false, mapErr(err)
	}
	if archived != nil {
		return false, false, nil
	}
	var database bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM app.project_databases d
    JOIN app.projects p ON p.id = d.project_id
    WHERE d.host_id = $1::uuid AND `+liveDatabase+`
)`, hostID.String()).Scan(&database); err != nil {
		return false, false, mapErr(err)
	}
	if database {
		return false, false, store.ErrHostHasDatabase
	}
	if revoked == nil {
		if err := revokeHostTx(ctx, tx, hostID, at); err != nil {
			return false, false, err
		}
	}
	if err := exec(ctx, tx, `UPDATE app.hosts SET archived_at = $2 WHERE id = $1::uuid`, hostID.String(), at); err != nil {
		return false, false, mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, false, mapErr(err)
	}
	return revoked == nil, true, nil
}
