package db

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Emails about host problems (api-v1 v1.95, migration 0058).

func (d *DB) ProblemEmailsOn(ctx context.Context, userID uuid.UUID) (bool, error) {
	var on bool
	err := d.pool.QueryRow(ctx, `SELECT problem_emails FROM app.users WHERE id = $1::uuid`, userID.String()).Scan(&on)
	return on, mapErr(err)
}

func (d *DB) SetProblemEmails(ctx context.Context, userID uuid.UUID, on bool) error {
	tag, err := d.pool.Exec(ctx, `UPDATE app.users SET problem_emails = $2 WHERE id = $1::uuid`, userID.String(), on)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func uuidTexts(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

func (d *DB) ListProblemRecipients(ctx context.Context, orgIDs []uuid.UUID) ([]store.ProblemRecipient, error) {
	rows, err := d.pool.Query(ctx, `
SELECT m.org_id::text, u.id::text, u.email, COALESCE(u.language, '')
FROM app.org_members m
JOIN app.orgs o ON o.id = m.org_id AND o.deleted_at IS NULL
JOIN app.users u ON u.id = m.user_id
WHERE m.org_id = ANY($1::uuid[]) AND m.role IN ('owner', 'admin')
  AND u.problem_emails AND u.email_verified AND u.disabled_at IS NULL
ORDER BY u.id, m.org_id
`, uuidTexts(orgIDs))
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []store.ProblemRecipient{}
	for rows.Next() {
		var org, user string
		var r store.ProblemRecipient
		if err := rows.Scan(&org, &user, &r.Email, &r.Language); err != nil {
			return nil, mapErr(err)
		}
		r.OrgID, r.UserID = uuid.MustParse(org), uuid.MustParse(user)
		out = append(out, r)
	}
	return out, mapErr(rows.Err())
}

func (d *DB) ListProblemEmails(ctx context.Context, userIDs []uuid.UUID) ([]store.ProblemEmail, error) {
	rows, err := d.pool.Query(ctx, `
SELECT user_id::text, kind, subject, problem_id::text, tries, tried_at, sent_at
FROM app.problem_emails
WHERE user_id = ANY($1::uuid[])
ORDER BY user_id, kind, subject
`, uuidTexts(userIDs))
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []store.ProblemEmail{}
	for rows.Next() {
		var user, problem string
		var e store.ProblemEmail
		if err := rows.Scan(&user, &e.Kind, &e.Subject, &problem, &e.Tries, &e.TriedAt, &e.SentAt); err != nil {
			return nil, mapErr(err)
		}
		e.UserID, e.ProblemID = uuid.MustParse(user), uuid.MustParse(problem)
		e.TriedAt = e.TriedAt.UTC()
		if e.SentAt != nil {
			t := e.SentAt.UTC()
			e.SentAt = &t
		}
		out = append(out, e)
	}
	return out, mapErr(rows.Err())
}

func (d *DB) RecordProblemEmails(ctx context.Context, rows []store.ProblemEmail) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	for _, e := range rows {
		if err := exec(ctx, tx, `
INSERT INTO app.problem_emails (user_id, kind, subject, problem_id, tries, tried_at, sent_at)
VALUES ($1::uuid, $2, $3, $4::uuid, $5, $6, $7)
ON CONFLICT (user_id, kind, subject) DO UPDATE SET
    problem_id = EXCLUDED.problem_id, tries = EXCLUDED.tries,
    tried_at = EXCLUDED.tried_at, sent_at = EXCLUDED.sent_at
`, e.UserID.String(), e.Kind, e.Subject, e.ProblemID.String(), e.Tries, e.TriedAt, optTime(e.SentAt)); err != nil {
			return mapErr(err)
		}
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) PruneProblemEmails(ctx context.Context, before time.Time) error {
	return mapErr(exec(ctx, d.pool, `DELETE FROM app.problem_emails WHERE tried_at < $1`, before))
}
