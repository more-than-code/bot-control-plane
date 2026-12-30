package db

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Settings of the server saved in the console (api-v1 v1.118, migration 0074).

const settingRows = `SELECT name, sealed, key_version, saved_at FROM app.server_settings`

func (d *DB) ServerSettings(ctx context.Context) (map[string]store.SealedSetting, error) {
	rows, err := d.pool.Query(ctx, settingRows)
	if err != nil {
		return nil, mapErr(err)
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[store.SealedSetting])
	out := make(map[string]store.SealedSetting, len(all))
	for _, r := range all {
		out[r.Name] = r
	}
	return out, mapErr(err)
}

func (d *DB) ServerSettingRows(ctx context.Context, names []string) ([]store.SealedSetting, error) {
	rows, err := d.pool.Query(ctx, settingRows+` WHERE name = ANY($1::text[])`, names)
	if err != nil {
		return nil, mapErr(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[store.SealedSetting])
	return out, mapErr(err)
}

func (d *DB) SwapServerSettings(ctx context.Context, swaps []store.SettingSwap, by uuid.UUID, at time.Time, audit *store.AuditRow) error {
	var byID *string // the server itself is nobody
	if by != uuid.Nil {
		id := by.String()
		byID = &id
	}
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		// In the order of the names, so that two saves at once don't wait on each other.
		swaps := slices.SortedFunc(slices.Values(swaps), func(a, b store.SettingSwap) int { return strings.Compare(a.Name, b.Name) })
		for _, w := range swaps {
			var tag pgconn.CommandTag
			var err error
			switch {
			case w.Old == nil:
				tag, err = tx.Exec(ctx, `
INSERT INTO app.server_settings (name, sealed, saved_by, saved_at, key_version) VALUES ($1, $2, $3::uuid, $4, $5)
ON CONFLICT (name) DO NOTHING`, w.Name, w.New.Join(), byID, at, w.New.KeyVersion)
			case w.New == nil:
				tag, err = tx.Exec(ctx, `DELETE FROM app.server_settings WHERE name = $1 AND sealed = $2`, w.Name, w.Old)
			default:
				tag, err = tx.Exec(ctx, `
UPDATE app.server_settings SET sealed = $3, saved_by = $4::uuid, saved_at = $5, key_version = $6
WHERE name = $1 AND sealed = $2`, w.Name, w.Old, w.New.Join(), byID, at, w.New.KeyVersion)
			}
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return store.ErrSettingChanged
			}
		}
		if audit != nil {
			return insertAudit(ctx, tx, *audit)
		}
		return nil
	})
	if errors.Is(err, store.ErrSettingChanged) {
		return store.ErrSettingChanged
	}
	return mapErr(err)
}

func (d *DB) SaveServerSettings(ctx context.Context, sealed map[string]seal.Sealed, by uuid.UUID, at time.Time) error {
	var names []string
	var values [][]byte
	var versions []int
	for name, v := range sealed {
		names, values, versions = append(names, name), append(values, v.Join()), append(versions, v.KeyVersion)
	}
	// One statement, so a pair is never half saved. The order keeps two saves
	// at once from waiting on each other.
	_, err := d.pool.Exec(ctx, `
INSERT INTO app.server_settings (name, sealed, saved_by, saved_at, key_version)
SELECT v.name, v.sealed, $3::uuid, $4, v.key_version FROM unnest($1::text[], $2::bytea[], $5::integer[]) AS v (name, sealed, key_version) ORDER BY v.name
ON CONFLICT (name) DO UPDATE SET sealed = EXCLUDED.sealed, key_version = EXCLUDED.key_version, saved_by = EXCLUDED.saved_by, saved_at = EXCLUDED.saved_at`,
		names, values, by.String(), at, versions)
	return mapErr(err)
}

func (d *DB) ClearServerSettings(ctx context.Context, names []string) (bool, error) {
	tag, err := d.pool.Exec(ctx, `DELETE FROM app.server_settings WHERE name = ANY($1::text[])`, names)
	if err != nil {
		return false, mapErr(err)
	}
	return tag.RowsAffected() > 0, nil
}

func (d *DB) ListServerSettingsAudit(ctx context.Context, userID uuid.UUID, since time.Time, limit int) ([]store.AuditEntry, error) {
	return d.listActorAudit(ctx, `action IN ('server_settings.save', 'server_settings.clear')`, userID, since, limit)
}
