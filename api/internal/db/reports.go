package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/feedback"
	"github.com/more-than-code/product-kit/server/oauth/connect"
	"github.com/more-than-code/product-kit/server/pgdb"
)

// Reports about Deploybot itself (api-v1 v1.115, migration 0071). The kit
// states the rules of both stores; its suites run in reports_integration_test.go.

// FeedbackReports is the storage of the kit's feedback.Sender.
func (d *DB) FeedbackReports() feedback.FollowUpStore[pgx.Tx] { return feedbackReports{d} }

// FeedbackConnection is the storage of the one connection to Defect Drainer.
func (d *DB) FeedbackConnection() connect.Store { return feedbackConnection{d} }

type feedbackReports struct{ d *DB }

// Locked holds an advisory lock on the user for the whole transaction, the
// push to Defect Drainer included.
func (s feedbackReports) Locked(ctx context.Context, userID string, fn func(ctx context.Context, tx pgx.Tx) error) error {
	tx, err := s.d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := lockReports(ctx, tx, userID); err != nil {
		return mapErr(err)
	}
	if err := fn(ctx, tx); err != nil {
		return err
	}
	return mapErr(tx.Commit(ctx))
}

func lockReports(ctx context.Context, tx pgx.Tx, userID string) error {
	return exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtextextended('reports:' || $1::text, 0))`, userID)
}

func (feedbackReports) saved(row pgx.Row) (feedback.Saved, bool, error) {
	var userID, reportID string
	var item *string
	var out feedback.Saved
	err := row.Scan(&userID, &reportID, &item, &out.CreatedAt, &out.Deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return feedback.Saved{}, false, nil
	}
	if err != nil {
		return feedback.Saved{}, false, mapErr(err)
	}
	// The report id is unique for its user only.
	out.ID = userID + "/" + reportID
	if item != nil {
		out.ItemID = *item
	}
	return out, true, nil
}

const savedReportSelect = `SELECT user_id::text, report_id, item_id, created_at, deleted_at IS NOT NULL FROM app.reports `

func (s feedbackReports) Filed(ctx context.Context, tx pgx.Tx, userID, reportID string) (feedback.Saved, bool, error) {
	return s.saved(tx.QueryRow(ctx, savedReportSelect+`WHERE user_id = $1::uuid AND report_id = $2`, userID, reportID))
}

func (feedbackReports) Sent(ctx context.Context, tx pgx.Tx, userID string, since time.Time) (user, all int, err error) {
	err = tx.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE user_id = $1::uuid), count(*) FROM app.reports WHERE created_at >= $2`, userID, since).Scan(&user, &all)
	return user, all, mapErr(err)
}

func (s feedbackReports) Save(ctx context.Context, tx pgx.Tx, r feedback.Row) (feedback.Saved, error) {
	out, stored, err := s.saved(tx.QueryRow(ctx, `
INSERT INTO app.reports (user_id, report_id, kind, title, details, client, route, app_version, source, reference, item_id, created_at)
VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10, NULLIF($11, ''), $12)
ON CONFLICT ON CONSTRAINT reports_item_key DO NOTHING
RETURNING user_id::text, report_id, item_id, created_at, deleted_at IS NOT NULL`,
		r.UserID, r.Report.ID, r.Report.Kind, r.Report.Title, r.Report.Details, r.Report.Client, r.Report.Route,
		r.Report.AppVersion, r.Source, r.Reference, r.ItemID, r.CreatedAt))
	if err != nil || stored {
		return out, err
	}
	out, stored, err = s.saved(tx.QueryRow(ctx, savedReportSelect+`WHERE user_id = $1::uuid AND item_id = $2`, r.UserID, r.ItemID))
	if err == nil && !stored {
		return feedback.Saved{}, store.ErrConflict
	}
	return out, err
}

func (feedbackReports) Added(ctx context.Context, tx pgx.Tx, userID, reportID, additionID string) (time.Time, bool, error) {
	var at time.Time
	err := tx.QueryRow(ctx, `
SELECT created_at FROM app.report_additions
WHERE user_id = $1::uuid AND report_id = $2 AND addition_id = $3`, userID, reportID, additionID).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	return at, err == nil, mapErr(err)
}

func (feedbackReports) CountAdded(ctx context.Context, tx pgx.Tx, userID, reportID string, since time.Time) (report, user int, err error) {
	err = tx.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE report_id = $2), count(*) FILTER (WHERE created_at >= $3)
FROM app.report_additions WHERE user_id = $1::uuid`, userID, reportID, since).Scan(&report, &user)
	return report, user, mapErr(err)
}

func (feedbackReports) SaveAddition(ctx context.Context, tx pgx.Tx, a feedback.AdditionRow) error {
	return mapErr(exec(ctx, tx, `
INSERT INTO app.report_additions (user_id, report_id, addition_id, note, created_at)
VALUES ($1::uuid, $2, $3, $4, $5)`, a.UserID, a.ReportID, a.ID, a.Note, a.CreatedAt))
}

func (feedbackReports) Erase(ctx context.Context, tx pgx.Tx, userID, reportID string) error {
	if err := exec(ctx, tx, `
UPDATE app.reports SET title = '', details = '', route = '', app_version = '', deleted_at = COALESCE(deleted_at, now())
WHERE user_id = $1::uuid AND report_id = $2`, userID, reportID); err != nil {
		return mapErr(err)
	}
	if err := exec(ctx, tx, `
UPDATE app.report_additions SET note = '' WHERE user_id = $1::uuid AND report_id = $2`, userID, reportID); err != nil {
		return mapErr(err)
	}
	// Their files go to app.files_to_delete by a trigger.
	return mapErr(exec(ctx, tx, `
DELETE FROM app.report_pictures WHERE user_id = $1::uuid AND report_id = $2`, userID, reportID))
}

const sentReportCols = `r.report_id, r.kind, r.title, r.details, r.client, r.route, r.app_version, r.source, r.reference,
       COALESCE(r.item_id, ''), r.created_at, r.deleted_at IS NOT NULL`

func scanReport(row pgx.Row, more ...any) (store.SentReport, error) {
	var r store.SentReport
	err := row.Scan(append([]any{&r.ID, &r.Kind, &r.Title, &r.Details, &r.Client, &r.Route, &r.AppVersion, &r.Source, &r.Reference,
		&r.ItemID, &r.CreatedAt, &r.Deleted}, more...)...)
	if err != nil {
		return store.SentReport{}, mapErr(err)
	}
	return r, nil
}

func (d *DB) GetReport(ctx context.Context, userID uuid.UUID, id string) (store.SentReport, error) {
	return scanReport(d.pool.QueryRow(ctx, `SELECT `+sentReportCols+` FROM app.reports r
WHERE r.user_id = $1::uuid AND r.report_id = $2`, userID.String(), id))
}

func (d *DB) ListReports(ctx context.Context, userID uuid.UUID, limit int, cursor *store.Cursor) ([]store.SentReport, *store.Cursor, error) {
	var at *time.Time
	var id *string
	if cursor != nil {
		at, id = &cursor.At, &cursor.ID
	}
	rows, err := d.pool.Query(ctx, `SELECT `+sentReportCols+` FROM app.reports r
WHERE r.user_id = $1::uuid AND r.deleted_at IS NULL
  AND ($2::timestamptz IS NULL OR (r.created_at, r.report_id) < ($2::timestamptz, $3::text))
ORDER BY r.created_at DESC, r.report_id DESC
LIMIT $4`, userID.String(), at, id, limit+1)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	defer rows.Close()
	out := []store.SentReport{}
	for rows.Next() {
		r, err := scanReport(rows)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, mapErr(err)
	}
	rows.Close() // its connection serves the next query
	var next *store.Cursor
	if len(out) > limit {
		out = out[:limit]
		last := out[limit-1]
		next = &store.Cursor{At: last.CreatedAt, ID: last.ID}
	}
	if err := d.addAdditions(ctx, userID, out); err != nil {
		return nil, nil, err
	}
	return out, next, nil
}

// addAdditions fills the additions and the pictures of one user's reports.
func (d *DB) addAdditions(ctx context.Context, userID uuid.UUID, reports []store.SentReport) error {
	if len(reports) == 0 {
		return nil
	}
	ids := make([]string, len(reports))
	at := make(map[string]int, len(reports))
	for i, r := range reports {
		ids[i], at[r.ID] = r.ID, i
	}
	pictures, err := d.reportPictures(ctx, userID, ids)
	if err != nil {
		return err
	}
	for i, id := range ids {
		reports[i].Pictures = pictures[[2]string{id, ""}]
	}
	rows, err := d.pool.Query(ctx, `SELECT report_id, addition_id, note, created_at FROM app.report_additions
WHERE user_id = $1::uuid AND report_id = ANY($2::text[])
ORDER BY created_at, addition_id`, userID.String(), ids)
	if err != nil {
		return mapErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, addition string
		var a store.ReportAddition
		if err := rows.Scan(&id, &addition, &a.Note, &a.CreatedAt); err != nil {
			return mapErr(err)
		}
		a.Pictures = pictures[[2]string{id, addition}]
		r := &reports[at[id]]
		r.Additions = append(r.Additions, a)
	}
	return mapErr(rows.Err())
}

func (d *DB) ReportsByCode(ctx context.Context, code string) ([]store.FoundReport, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+sentReportCols+`, u.id::text, u.name, u.email
FROM app.reports r JOIN app.users u ON u.id = r.user_id
WHERE r.reference = $1 AND r.reference <> ''
ORDER BY r.created_at DESC, r.report_id DESC`, code)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []store.FoundReport{}
	for rows.Next() {
		var f store.FoundReport
		var userID string
		if f.SentReport, err = scanReport(rows, &userID, &f.UserName, &f.UserEmail); err != nil {
			return nil, err
		}
		if f.UserID, err = parseID(userID); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, mapErr(rows.Err())
}

type feedbackConnection struct{ d *DB }

const theConnection = ` WHERE name = 'defect_drainer'`

func (s feedbackConnection) SavePending(ctx context.Context, p connect.Pending) error {
	_, err := s.d.pool.Exec(ctx, `UPDATE app.feedback_connection SET state_hash = $1, attempt_client_id = $2,
  sealed_verifier = $3, attempt_expires_at = $4`+theConnection, p.StateHash, p.ClientID, p.SealedVerifier, p.ExpiresAt)
	return mapErr(err)
}

func (s feedbackConnection) TakePending(ctx context.Context, stateHash []byte) (*connect.Pending, error) {
	var p connect.Pending
	err := pgx.BeginFunc(ctx, s.d.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT state_hash, attempt_client_id, sealed_verifier, attempt_expires_at
FROM app.feedback_connection`+theConnection+` AND state_hash = $1 FOR UPDATE`, stateHash).
			Scan(&p.StateHash, &p.ClientID, &p.SealedVerifier, &p.ExpiresAt); err != nil {
			return err
		}
		return exec(ctx, tx, `UPDATE app.feedback_connection SET state_hash = NULL, attempt_client_id = NULL,
  sealed_verifier = NULL, attempt_expires_at = NULL`+theConnection)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return &p, nil
}

func readConnection(row pgx.Row) (*connect.Connection, error) {
	var c connect.Connection
	err := row.Scan(&c.ID, &c.ClientID, &c.SealedToken, &c.Fields, &c.ConnectedAt, &c.Ended)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return &c, nil
}

const connectionSelect = `SELECT id, client_id, sealed_token, fields, connected_at, ended
FROM app.feedback_connection` + theConnection + ` AND id IS NOT NULL`

func (s feedbackConnection) Connection(ctx context.Context) (*connect.Connection, error) {
	return readConnection(s.d.pool.QueryRow(ctx, connectionSelect))
}

func (s feedbackConnection) Connect(ctx context.Context, c connect.Connection) (previous *connect.Connection, err error) {
	fields, err := pgdb.JSON(c.Fields)
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, s.d.pool, func(tx pgx.Tx) error {
		// The row is there with or without a connection: lock it first.
		if err := exec(ctx, tx, `SELECT 1 FROM app.feedback_connection`+theConnection+` FOR UPDATE`); err != nil {
			return err
		}
		if previous, err = readConnection(tx.QueryRow(ctx, connectionSelect)); err != nil {
			return err
		}
		return exec(ctx, tx, `UPDATE app.feedback_connection SET id = $1, client_id = $2, sealed_token = $3,
  fields = $4, connected_at = $5, ended = $6`+theConnection, c.ID, c.ClientID, c.SealedToken, fields, c.ConnectedAt, c.Ended)
	})
	if err != nil {
		return nil, mapErr(err)
	}
	return previous, nil
}

func (s feedbackConnection) End(ctx context.Context, id string) error {
	_, err := s.d.pool.Exec(ctx, `UPDATE app.feedback_connection SET ended = true`+theConnection+` AND id = $1`, id)
	return mapErr(err)
}

func (s feedbackConnection) Delete(ctx context.Context, id string) error {
	_, err := s.d.pool.Exec(ctx, `UPDATE app.feedback_connection SET id = NULL, client_id = NULL, sealed_token = NULL,
  fields = NULL, connected_at = NULL, ended = false`+theConnection+` AND id = $1`, id)
	return mapErr(err)
}
