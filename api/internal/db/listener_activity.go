package db

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

func (d *DB) AddListenerLooks(ctx context.Context, hostID uuid.UUID, looks []store.ListenerLook, at time.Time) error {
	if len(looks) == 0 {
		return nil
	}
	ports := make([]int32, len(looks))
	local, private, public := make([]bool, len(looks)), make([]bool, len(looks)), make([]bool, len(looks))
	for i, l := range looks {
		ports[i], local[i], private[i], public[i] = int32(l.Port), l.Local, l.Private, l.Public
	}
	return mapErr(exec(ctx, d.pool, `
INSERT INTO app.host_listener_activity AS a (host_id, port, day, seen_local, seen_private, seen_public)
SELECT $1::uuid, l.port, $2::date, l.seen_local, l.seen_private, l.seen_public
FROM unnest($3::integer[], $4::boolean[], $5::boolean[], $6::boolean[]) AS l (port, seen_local, seen_private, seen_public)
ON CONFLICT (host_id, port, day) DO UPDATE SET
    looks = a.looks + 1,
    seen_local = a.seen_local OR excluded.seen_local,
    seen_private = a.seen_private OR excluded.seen_private,
    seen_public = a.seen_public OR excluded.seen_public
`, hostID.String(), store.UTCDay(at), ports, local, private, public))
}

func (d *DB) ListListenerDays(ctx context.Context, hostID uuid.UUID) ([]store.ListenerDay, error) {
	rows, err := d.pool.Query(ctx, `
SELECT port, day, looks, seen_local, seen_private, seen_public
FROM app.host_listener_activity WHERE host_id = $1::uuid ORDER BY port, day`, hostID.String())
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []store.ListenerDay{}
	for rows.Next() {
		var r store.ListenerDay
		if err := rows.Scan(&r.Port, &r.Day, &r.Looks, &r.Local, &r.Private, &r.Public); err != nil {
			return nil, mapErr(err)
		}
		out = append(out, r)
	}
	return out, mapErr(rows.Err())
}

func (d *DB) PruneListenerDays(ctx context.Context, before time.Time) error {
	return mapErr(exec(ctx, d.pool, `DELETE FROM app.host_listener_activity WHERE day < $1::date`, store.UTCDay(before)))
}
