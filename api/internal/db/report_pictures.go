package db

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The small copies of the pictures people sent (api-v1 v1.136, migration 0084,
// docs/spec-report-picture-copies.md). The files are in storage; the rows and
// the list of files to delete are here.

func (d *DB) SaveReportPictures(ctx context.Context, userID uuid.UUID, reportID, additionID string, pictures []store.NewReportPicture, limits store.ReportPictureLimits, at time.Time) error {
	user := userID.String()
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		// The person's lock is the one their deletes take. The server's comes
		// after it, always, so that the sums below hold until the commit.
		if err := lockReports(ctx, tx, user); err != nil {
			return err
		}
		if err := exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtextextended('report-pictures', 0))`); err != nil {
			return err
		}
		var open bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM app.reports WHERE user_id = $1::uuid AND report_id = $2 AND deleted_at IS NULL)
   AND ($3 = '' OR EXISTS (SELECT 1 FROM app.report_additions WHERE user_id = $1::uuid AND report_id = $2 AND addition_id = $3))
   AND NOT EXISTS (SELECT 1 FROM app.report_pictures WHERE user_id = $1::uuid AND report_id = $2 AND addition_id IS NOT DISTINCT FROM NULLIF($3, ''))`,
			user, reportID, additionID).Scan(&open); err != nil {
			return err
		}
		if !open {
			return store.ErrPicturesKept
		}
		var person, all int64
		if err := tx.QueryRow(ctx, `
SELECT COALESCE(sum(size) FILTER (WHERE user_id = $1::uuid), 0), COALESCE(sum(size), 0) FROM app.report_pictures`, user).Scan(&person, &all); err != nil {
			return err
		}
		for _, p := range pictures {
			person, all = person+int64(p.Size), all+int64(p.Size)
		}
		switch {
		case person > limits.Person:
			return store.ErrPicturesPersonFull
		case all > limits.All:
			return store.ErrPicturesFull
		}
		for i, p := range pictures {
			if err := exec(ctx, tx, `
INSERT INTO app.report_pictures (id, user_id, report_id, addition_id, position, size, file_key, created_at)
VALUES ($1::uuid, $2::uuid, $3, NULLIF($4, ''), $5, $6, $7, $8)`, p.ID.String(), user, reportID, additionID, i, p.Size, p.FileKey, at); err != nil {
				return err
			}
		}
		return nil
	})
	return mapErr(err)
}

// reportPictures are the ids of the pictures of one user's reports, in order,
// by report and addition; the addition is "" for the report's own.
func (d *DB) reportPictures(ctx context.Context, userID uuid.UUID, reports []string) (map[[2]string][]uuid.UUID, error) {
	rows, err := d.pool.Query(ctx, `SELECT id::text, report_id, COALESCE(addition_id, '') FROM app.report_pictures
WHERE user_id = $1::uuid AND report_id = ANY($2::text[]) ORDER BY position`, userID.String(), reports)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := map[[2]string][]uuid.UUID{}
	for rows.Next() {
		var raw string
		var place [2]string
		if err := rows.Scan(&raw, &place[0], &place[1]); err != nil {
			return nil, mapErr(err)
		}
		id, err := parseID(raw)
		if err != nil {
			return nil, err
		}
		out[place] = append(out[place], id)
	}
	return out, mapErr(rows.Err())
}

func (d *DB) ReportPictureKey(ctx context.Context, userID uuid.UUID, reportID string, id uuid.UUID) (string, error) {
	var key string
	err := d.pool.QueryRow(ctx, `SELECT file_key FROM app.report_pictures
WHERE id = $1::uuid AND user_id = $2::uuid AND report_id = $3`, id.String(), userID.String(), reportID).Scan(&key)
	return key, mapErr(err)
}

func (d *DB) DropReportPicture(ctx context.Context, id uuid.UUID, since time.Time) error {
	return mapErr(pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		// Before the row: the trigger leaves a file that is on the list alone.
		if err := exec(ctx, tx, `INSERT INTO app.files_to_delete (id, since) VALUES ($1::uuid, $2) ON CONFLICT DO NOTHING`, id.String(), since); err != nil {
			return err
		}
		return exec(ctx, tx, `DELETE FROM app.report_pictures WHERE id = $1::uuid`, id.String())
	}))
}

func (d *DB) FilesToDelete(ctx context.Context, now time.Time, limit int) ([]uuid.UUID, error) {
	rows, err := d.pool.Query(ctx, `SELECT id::text FROM app.files_to_delete WHERE since <= $1 ORDER BY since, id LIMIT $2`, now, limit)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, mapErr(err)
		}
		id, err := parseID(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, mapErr(rows.Err())
}

func (d *DB) FilesDeleted(ctx context.Context, ids []uuid.UUID) error {
	raw := make([]string, len(ids))
	for i, id := range ids {
		raw[i] = id.String()
	}
	_, err := d.pool.Exec(ctx, `DELETE FROM app.files_to_delete WHERE id = ANY($1::uuid[])`, raw)
	return mapErr(err)
}
