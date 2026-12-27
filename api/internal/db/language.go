package db

import (
	"context"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The language of the emails to a person (api-v1 v1.106, migration 0066).

func (d *DB) UserLanguage(ctx context.Context, userID uuid.UUID) (string, error) {
	var language string
	err := d.pool.QueryRow(ctx, `SELECT COALESCE(language, '') FROM app.users WHERE id = $1::uuid`, userID.String()).Scan(&language)
	return language, mapErr(err)
}

func (d *DB) SetUserLanguage(ctx context.Context, userID uuid.UUID, language string) error {
	tag, err := d.pool.Exec(ctx, `UPDATE app.users SET language = $2 WHERE id = $1::uuid`, userID.String(), language)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}
