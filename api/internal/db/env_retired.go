package db

import (
	"context"

	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Retired secret values (api-v1 v1.74, migration 0048). The trigger
// app.env_values_retire writes the rows; these read and prune them.

// lastSwapSQL is, per host, the newest row of entry e.id (the outer query
// names it e) that put a container in place: a successful deploy or
// rollback, or an agent rollback. fresh is true for a deploy, whose
// container has the values stored when it started.
const lastSwapSQL = `
SELECT DISTINCT ON (d.host_id) d.host_id, d.started_at,
       (d.outcome = 'succeeded' AND d.task_action IS DISTINCT FROM 'rollback') AS fresh
FROM app.image_deploys d
WHERE d.entry_id = e.id AND d.outcome IN ('succeeded', 'auto_rolled_back')
ORDER BY d.host_id, d.started_at DESC`

// ListLiveRetired implements store.Store.ListLiveRetired.
func (d *DB) ListLiveRetired(ctx context.Context, projectID, entryID uuid.UUID) ([]store.RetiredValue, error) {
	rows, err := d.pool.Query(ctx, `
SELECT r.set_name, r.key, r.nonce, r.ciphertext, r.key_version, r.generated, r.retired_at
FROM app.env_retired_values r
JOIN app.catalog_entries e ON e.id = $2::uuid AND e.project_id = r.project_id
WHERE r.project_id = $1::uuid
  AND EXISTS (SELECT 1 FROM (`+lastSwapSQL+`) l WHERE NOT (l.fresh AND l.started_at > r.retired_at + make_interval(secs => $3)))
ORDER BY r.id
`, projectID.String(), entryID.String(), store.RetiredFreshMargin.Seconds())
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []store.RetiredValue{}
	for rows.Next() {
		var v store.RetiredValue
		if err := rows.Scan(&v.SetName, &v.Key, &v.Nonce, &v.Ciphertext, &v.KeyVersion, &v.Generated, &v.RetiredAt); err != nil {
			return nil, mapErr(err)
		}
		out = append(out, v)
	}
	return out, mapErr(rows.Err())
}

// PruneRetired implements store.Store.PruneRetired.
func (d *DB) PruneRetired(ctx context.Context, projectID *uuid.UUID) (int, error) {
	var pid *string
	if projectID != nil {
		s := projectID.String()
		pid = &s
	}
	tag, err := d.pool.Exec(ctx, `
DELETE FROM app.env_retired_values r
WHERE ($1::uuid IS NULL OR r.project_id = $1::uuid)
  AND NOT EXISTS (
    SELECT 1 FROM app.catalog_entries e
    WHERE e.project_id = r.project_id AND e.kind = 'image'
      AND EXISTS (SELECT 1 FROM (`+lastSwapSQL+`) l WHERE NOT (l.fresh AND l.started_at > r.retired_at + make_interval(secs => $2)))
  )
`, pid, store.RetiredFreshMargin.Seconds())
	if err != nil {
		return 0, mapErr(err)
	}
	return int(tag.RowsAffected()), nil
}
