package db

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// A person's own profile (api-v1 v1.123, migration 0076).

// avatarURL is the picture of the app.users row u: the address of the
// uploaded one (store.AvatarPath), else the provider's. It never reads the
// picture itself.
const avatarURL = `COALESCE((SELECT '/v1/users/' || a.user_id::text || '/avatar?v=' || a.version FROM app.user_avatars a WHERE a.user_id = u.id), u.avatar_url)`

// userCols are scanUser's columns of the app.users row u.
const userCols = `u.id::text, u.email, u.name, ` + avatarURL + `, u.disabled_at, u.created_at`

func (d *DB) SetUserName(ctx context.Context, userID uuid.UUID, name string, at time.Time) (store.User, error) {
	return scanUser(d.pool.QueryRow(ctx, `
UPDATE app.users u SET name = $2, name_edited_at = $3
WHERE u.id = $1::uuid
RETURNING `+userCols, userID.String(), name, at))
}

func (d *DB) PutAvatar(ctx context.Context, userID uuid.UUID, a store.Avatar, at time.Time) error {
	return d.editAvatar(ctx, userID, at, `
INSERT INTO app.user_avatars (user_id, content_type, image, version, updated_at)
VALUES ($1::uuid, $2, $3, $4, $5)
ON CONFLICT (user_id) DO UPDATE
SET content_type = EXCLUDED.content_type, image = EXCLUDED.image, version = EXCLUDED.version, updated_at = EXCLUDED.updated_at
`, userID.String(), a.ContentType, a.Data, a.Version, at)
}

func (d *DB) DeleteAvatar(ctx context.Context, userID uuid.UUID, at time.Time) error {
	return d.editAvatar(ctx, userID, at, `DELETE FROM app.user_avatars WHERE user_id = $1::uuid`, userID.String())
}

// editAvatar marks the person's picture as their own choice, forgets the
// provider's, and runs one statement on app.user_avatars.
func (d *DB) editAvatar(ctx context.Context, userID uuid.UUID, at time.Time, sql string, args ...any) error {
	return mapErr(pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
UPDATE app.users SET avatar_url = '', avatar_edited_at = $2 WHERE id = $1::uuid
`, userID.String(), at)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		_, err = tx.Exec(ctx, sql, args...)
		return err
	}))
}

func (d *DB) GetAvatar(ctx context.Context, userID uuid.UUID) (store.Avatar, error) {
	var a store.Avatar
	err := d.pool.QueryRow(ctx, `
SELECT a.content_type, a.image, a.version
FROM app.user_avatars a
JOIN app.users u ON u.id = a.user_id
WHERE a.user_id = $1::uuid AND u.disabled_at IS NULL
`, userID.String()).Scan(&a.ContentType, &a.Data, &a.Version)
	return a, mapErr(err)
}

func (d *DB) OwnActions(ctx context.Context, userID uuid.UUID, since time.Time) ([]store.OwnAction, error) {
	// A late result (detail "late") is a second row of the same deploy.
	return listOf(ctx, d, func(row pgx.Rows, a *store.OwnAction) error {
		var project *string
		if err := row.Scan(&a.Day, &a.Action, &a.Via, &project, &a.Count); err != nil {
			return err
		}
		var err error
		a.ProjectID, err = parseOptID(project)
		return err
	}, `
SELECT (a.at AT TIME ZONE 'UTC')::date AS day, a.action, a.via, a.project_id::text AS project, count(*)
FROM app.audit_log a
WHERE a.actor_user_id = $1::uuid AND a.at >= $2 AND a.decision = 'allowed' AND NOT a.detail ? 'late'
GROUP BY day, a.action, a.via, project
ORDER BY day DESC, a.action, a.via, project NULLS FIRST
`, userID.String(), since)
}
