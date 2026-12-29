package db

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The Users page (api-v1 v1.98, migration 0059).

func (d *DB) IsServerOwner(ctx context.Context, userID uuid.UUID) (bool, error) {
	var is bool
	err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM app.users WHERE id = $1::uuid AND is_owner)`, userID.String()).Scan(&is)
	return is, mapErr(err)
}

func (d *DB) ServerOwner(ctx context.Context) (store.User, error) {
	var raw string
	if err := d.pool.QueryRow(ctx, `SELECT id::text FROM app.users WHERE is_owner`).Scan(&raw); err != nil {
		return store.User{}, mapErr(err)
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return store.User{}, err
	}
	return d.GetUser(ctx, id)
}

func (d *DB) ListUsers(ctx context.Context, now, problemsSince time.Time, limit int) ([]store.ListedUser, int, error) {
	return d.listUsers(ctx, now, problemsSince, limit, nil)
}

// listUsers is the newest accounts, or the one account only.
func (d *DB) listUsers(ctx context.Context, now, problemsSince time.Time, limit int, only *uuid.UUID) ([]store.ListedUser, int, error) {
	// A session is valid here as GetSession has it.
	rows, err := d.pool.Query(ctx, `
WITH used AS (
    SELECT s.user_id, max(s.last_seen_at) AS at
    FROM app.sessions s
    LEFT JOIN app.oauth_grants g ON g.id = s.grant_id
    WHERE s.expires_at > $1 AND g.revoked_at IS NULL
    GROUP BY s.user_id
)
SELECT u.id::text, u.email, u.name, u.created_at, CASE WHEN u.disabled_at IS NULL THEN used.at END,
       u.is_owner, u.email_verified, u.disabled_at IS NOT NULL, count(*) OVER ()
FROM app.users u
LEFT JOIN used ON used.user_id = u.id
WHERE $3::uuid IS NULL OR u.id = $3::uuid
ORDER BY u.created_at DESC, u.id DESC
LIMIT $2
`, now, limit, optUUID(only))
	if err != nil {
		return nil, 0, mapErr(err)
	}
	defer rows.Close()
	out, total := []store.ListedUser{}, 0
	for rows.Next() {
		var id string
		var u store.ListedUser
		if err := rows.Scan(&id, &u.Email, &u.Name, &u.JoinedAt, &u.LastUsedAt, &u.Owner, &u.Verified, &u.Blocked, &total); err != nil {
			return nil, 0, mapErr(err)
		}
		if u.ID, err = parseID(id); err != nil {
			return nil, 0, err
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, mapErr(err)
	}
	return out, total, d.fillProgress(ctx, out, problemsSince)
}
