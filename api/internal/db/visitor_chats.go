package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// What visitors ask (api-v1 v1.133, migration 0082).

func (d *DB) VisitorKeyMade(ctx context.Context) (*time.Time, error) {
	var at time.Time
	err := d.pool.QueryRow(ctx, `SELECT made_at FROM app.visitor_chat_key`).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return &at, nil
}

func (d *DB) SetVisitorKey(ctx context.Context, hash []byte, at time.Time) error {
	return mapErr(exec(ctx, d.pool, `
INSERT INTO app.visitor_chat_key (key_hash, made_at) VALUES ($1, $2)
ON CONFLICT (one) DO UPDATE SET key_hash = EXCLUDED.key_hash, made_at = EXCLUDED.made_at`, hash, at))
}

func (d *DB) RemoveVisitorKey(ctx context.Context) (bool, error) {
	tag, err := d.pool.Exec(ctx, `DELETE FROM app.visitor_chat_key`)
	return tag.RowsAffected() > 0, mapErr(err)
}

func (d *DB) VisitorKeyIs(ctx context.Context, hash []byte) (bool, error) {
	var is bool
	err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM app.visitor_chat_key WHERE key_hash = $1)`, hash).Scan(&is)
	return is, mapErr(err)
}

func (d *DB) SaveVisitorChat(ctx context.Context, hash []byte, c store.VisitorChat, lim store.VisitorLimits) error {
	turns, err := json.Marshal(c.Turns)
	if err != nil {
		return store.ErrInvalid
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	// The lock holds the key against its removal, and lets one chat at a time
	// through the limits.
	var one bool
	if err := tx.QueryRow(ctx, `SELECT one FROM app.visitor_chat_key WHERE key_hash = $1 FOR UPDATE`, hash).Scan(&one); err != nil {
		return mapErr(err)
	}
	var had, full bool
	if err := tx.QueryRow(ctx, `
SELECT COALESCE(bool_or(id = $1), false),
       count(*) FILTER (WHERE day = $2::date) >= $4 OR count(*) >= $5 OR COALESCE(sum(size), 0) + $3 > $6
FROM app.visitor_chats`, c.ID, c.Day, c.Size(), lim.PerDay, lim.Chats, lim.Bytes).Scan(&had, &full); err != nil {
		return mapErr(err)
	}
	switch {
	case had:
		return nil
	case full:
		return store.ErrConflict
	}
	if err := exec(ctx, tx, `
INSERT INTO app.visitor_chats (id, chat, language, day, turns, size, dropped) VALUES ($1, $2, $3, $4::date, $5::text::jsonb, $6, $7)`,
		c.ID, c.Chat, c.Language, c.Day, string(turns), c.Size(), c.Dropped); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) VisitorChatTotals(ctx context.Context) (n int, last *time.Time, err error) {
	err = d.pool.QueryRow(ctx, `SELECT count(*), max(day) FROM app.visitor_chats`).Scan(&n, &last)
	return n, last, mapErr(err)
}

const visitorChatCols = `c.id, c.chat, c.language, c.day, c.turns, c.dropped`

func scanVisitorChat(row pgx.Row) (c store.VisitorChat, err error) {
	var turns []byte
	if err := row.Scan(&c.ID, &c.Chat, &c.Language, &c.Day, &turns, &c.Dropped); err != nil {
		return c, mapErr(err)
	}
	return c, json.Unmarshal(turns, &c.Turns)
}

func (d *DB) visitorChats(ctx context.Context, maxBytes int, sql string, args ...any) ([]store.VisitorChat, error) {
	rows, err := d.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []store.VisitorChat
	for size := 0; rows.Next(); {
		c, err := scanVisitorChat(rows)
		if err != nil {
			return nil, err
		}
		if size += c.Size(); maxBytes > 0 && size > maxBytes {
			return out, nil
		}
		out = append(out, c)
	}
	return out, mapErr(rows.Err())
}

func (d *DB) SearchVisitorChats(ctx context.Context, q store.VisitorSearch) ([]store.VisitorChat, error) {
	var day, afterDay, afterID any
	if q.Day != nil {
		day = *q.Day
	}
	if q.After != nil {
		afterDay, afterID = q.After.At, q.After.ID
	}
	words := q.Words
	if words == nil {
		words = []string{}
	}
	return d.visitorChats(ctx, 0, `
SELECT `+visitorChatCols+` FROM app.visitor_chats c
WHERE ($1 = '' OR c.chat = $1) AND ($2::date IS NULL OR c.day = $2::date)
  AND ($3::date IS NULL OR c.day < $3::date OR c.day = $3::date AND c.id > $4::text)
  AND NOT EXISTS (
    SELECT 1 FROM unnest($5::text[]) AS w (word) WHERE NOT EXISTS (
      SELECT 1 FROM jsonb_array_elements(c.turns) AS t (turn)
      WHERE strpos(lower(t.turn->>'question'), lower(w.word)) > 0 OR strpos(lower(t.turn->>'answer'), lower(w.word)) > 0))
ORDER BY c.day DESC, c.id LIMIT $6`, q.Chat, day, afterDay, afterID, words, q.Limit)
}

func (d *DB) DeleteVisitorChat(ctx context.Context, id string) error {
	tag, err := d.pool.Exec(ctx, `DELETE FROM app.visitor_chats WHERE id = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return mapErr(err)
}

func (d *DB) DeleteVisitorChats(ctx context.Context) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	for _, table := range []string{"visitor_chats", "visitor_summaries"} {
		if err := exec(ctx, tx, `DELETE FROM app.`+table); err != nil {
			return mapErr(err)
		}
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) CountVisitorChats(ctx context.Context, from, to time.Time) ([]store.VisitorCount, error) {
	rows, err := d.pool.Query(ctx, `
SELECT chat, count(*), COALESCE(sum(jsonb_array_length(turns)), 0)::bigint, COALESCE(sum(dropped), 0)::bigint
FROM app.visitor_chats WHERE day BETWEEN $1::date AND $2::date GROUP BY chat ORDER BY chat`, from, to)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []store.VisitorCount
	for rows.Next() {
		var c store.VisitorCount
		if err := rows.Scan(&c.Chat, &c.Chats, &c.Questions, &c.Dropped); err != nil {
			return nil, mapErr(err)
		}
		out = append(out, c)
	}
	return out, mapErr(rows.Err())
}

func (d *DB) VisitorChatsBetween(ctx context.Context, from, to time.Time, maxBytes int) ([]store.VisitorChat, error) {
	return d.visitorChats(ctx, maxBytes, `
SELECT `+visitorChatCols+` FROM app.visitor_chats c WHERE c.day BETWEEN $1::date AND $2::date ORDER BY c.id`, from, to)
}

func (d *DB) ClaimVisitorSummary(ctx context.Context, week, at time.Time) (bool, error) {
	tag, err := d.pool.Exec(ctx, `INSERT INTO app.visitor_summaries (week, started_at) VALUES ($1::date, $2) ON CONFLICT DO NOTHING`, week, at)
	return tag.RowsAffected() > 0, mapErr(err)
}

func (d *DB) ReleaseVisitorSummary(ctx context.Context, week time.Time) error {
	return mapErr(exec(ctx, d.pool, `DELETE FROM app.visitor_summaries WHERE week = $1::date AND result IS NULL`, week))
}

func (d *DB) FinishVisitorSummary(ctx context.Context, week time.Time, result json.RawMessage) error {
	tag, err := d.pool.Exec(ctx, `UPDATE app.visitor_summaries SET result = $2::text::jsonb WHERE week = $1::date`, week, string(result))
	if err == nil && tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return mapErr(err)
}

func (d *DB) MailVisitorSummary(ctx context.Context, week time.Time, at *time.Time) (bool, error) {
	tag, err := d.pool.Exec(ctx, `
UPDATE app.visitor_summaries SET mailed_at = $2::timestamptz
WHERE week = $1::date AND result IS NOT NULL AND (mailed_at IS NULL) = ($2::timestamptz IS NOT NULL)`, week, optTime(at))
	return tag.RowsAffected() > 0, mapErr(err)
}

func (d *DB) ListVisitorSummaries(ctx context.Context, limit int) ([]store.VisitorSummary, error) {
	rows, err := d.pool.Query(ctx, `SELECT week, started_at, result, mailed_at FROM app.visitor_summaries ORDER BY week DESC LIMIT $1`, limit)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []store.VisitorSummary
	for rows.Next() {
		var v store.VisitorSummary
		var result []byte
		if err := rows.Scan(&v.Week, &v.StartedAt, &result, &v.MailedAt); err != nil {
			return nil, mapErr(err)
		}
		v.Result = result
		out = append(out, v)
	}
	return out, mapErr(rows.Err())
}

func (d *DB) PruneVisitorChats(ctx context.Context, chats, summaries time.Time) error {
	if err := exec(ctx, d.pool, `DELETE FROM app.visitor_chats WHERE day <= $1::date`, chats); err != nil {
		return mapErr(err)
	}
	return mapErr(exec(ctx, d.pool, `DELETE FROM app.visitor_summaries WHERE week <= $1::date`, summaries))
}
