package db

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/turns"
	"github.com/more-than-code/product-kit/server/usage"
)

// Chats with the support agent (api-v1 v1.116, migration 0072).

func (d *DB) EmailConfirmed(ctx context.Context, userID uuid.UUID) (bool, error) {
	var ok bool
	err := d.pool.QueryRow(ctx, `SELECT email_verified FROM app.users WHERE id = $1::uuid`, userID.String()).Scan(&ok)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return ok, mapErr(err)
}

func (d *DB) StartAssistantChat(ctx context.Context, userID, chatID uuid.UUID, title string, at time.Time) error {
	return mapErr(exec(ctx, d.pool, `
INSERT INTO app.assistant_chats (user_id, id, title, created_at, updated_at) VALUES ($1::uuid, $2::uuid, $3, $4, $4)
ON CONFLICT DO NOTHING`, userID.String(), chatID.String(), title, at))
}

const assistantChatCols = `c.id::text, c.title, c.created_at, c.updated_at`

func scanAssistantChat(row pgx.Row) (store.AssistantChat, error) {
	var c store.AssistantChat
	var id string
	if err := row.Scan(&id, &c.Title, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return store.AssistantChat{}, mapErr(err)
	}
	var err error
	c.ID, err = uuid.Parse(id)
	return c, err
}

func (d *DB) ListAssistantChats(ctx context.Context, userID uuid.UUID, limit int) ([]store.AssistantChat, error) {
	rows, err := d.pool.Query(ctx, `
SELECT `+assistantChatCols+` FROM app.assistant_chats c
WHERE c.user_id = $1::uuid AND EXISTS (SELECT 1 FROM app.assistant_messages m WHERE m.user_id = c.user_id AND m.chat_id = c.id)
ORDER BY c.updated_at DESC, c.id LIMIT $2`, userID.String(), limit)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []store.AssistantChat
	for rows.Next() {
		c, err := scanAssistantChat(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, mapErr(rows.Err())
}

func (d *DB) GetAssistantChat(ctx context.Context, userID, chatID uuid.UUID, limit int) (store.AssistantChat, []store.AssistantMessage, error) {
	c, err := scanAssistantChat(d.pool.QueryRow(ctx, `
SELECT `+assistantChatCols+` FROM app.assistant_chats c WHERE c.user_id = $1::uuid AND c.id = $2::uuid`, userID.String(), chatID.String()))
	if err != nil {
		return store.AssistantChat{}, nil, err
	}
	rows, err := d.pool.Query(ctx, `
SELECT turn_id::text, role, body, parts::text, ended, follow_up::text, created_at FROM app.assistant_messages
WHERE user_id = $1::uuid AND chat_id = $2::uuid ORDER BY seq DESC LIMIT $3`, userID.String(), chatID.String(), limit)
	if err != nil {
		return store.AssistantChat{}, nil, mapErr(err)
	}
	defer rows.Close()
	var out []store.AssistantMessage
	for rows.Next() {
		var m store.AssistantMessage
		var turn, parts string
		var followUp *string
		if err := rows.Scan(&turn, &m.Role, &m.Text, &parts, &m.Ended, &followUp, &m.CreatedAt); err != nil {
			return store.AssistantChat{}, nil, mapErr(err)
		}
		if m.TurnID, err = uuid.Parse(turn); err != nil {
			return store.AssistantChat{}, nil, err
		}
		if m.FollowUp, err = parseOptID(followUp); err != nil {
			return store.AssistantChat{}, nil, err
		}
		m.Parts = json.RawMessage(parts)
		out = append(out, m)
	}
	slices.Reverse(out)
	return c, out, mapErr(rows.Err())
}

func (d *DB) SaveAssistantTurn(ctx context.Context, userID, chatID, replaces uuid.UUID, messages []store.AssistantMessage) error {
	if len(messages) == 0 {
		return store.ErrInvalid
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	user, chat := userID.String(), chatID.String()
	// This also holds the chat against a delete at the same moment.
	tag, err := tx.Exec(ctx, `UPDATE app.assistant_chats SET updated_at = $3 WHERE user_id = $1::uuid AND id = $2::uuid`,
		user, chat, messages[len(messages)-1].CreatedAt)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	if replaces != uuid.Nil {
		if err := exec(ctx, tx, `DELETE FROM app.assistant_messages WHERE user_id = $1::uuid AND chat_id = $2::uuid AND turn_id = $3::uuid`,
			user, chat, replaces.String()); err != nil {
			return mapErr(err)
		}
	}
	for _, m := range messages {
		if err := exec(ctx, tx, `
INSERT INTO app.assistant_messages (user_id, chat_id, seq, turn_id, role, body, parts, ended, follow_up, created_at)
SELECT $1::uuid, $2::uuid, COALESCE(max(seq), 0) + 1, $3::uuid, $4, $5, $6::text::jsonb, $7, $8::uuid, $9
FROM app.assistant_messages WHERE user_id = $1::uuid AND chat_id = $2::uuid`,
			user, chat, m.TurnID.String(), m.Role, m.Text, string(m.Parts), m.Ended, optUUID(m.FollowUp), m.CreatedAt); err != nil {
			return mapErr(err)
		}
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) DeleteAssistantChat(ctx context.Context, userID, chatID uuid.UUID) error {
	tag, err := d.pool.Exec(ctx, `DELETE FROM app.assistant_chats WHERE user_id = $1::uuid AND id = $2::uuid`, userID.String(), chatID.String())
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (d *DB) PruneAssistant(ctx context.Context, messages, stops, usage time.Time) error {
	for _, step := range []struct {
		sql    string
		before time.Time
	}{
		{`DELETE FROM app.assistant_messages WHERE created_at < $1`, messages},
		{`DELETE FROM app.assistant_actions WHERE created_at < $1`, messages},
		{`DELETE FROM app.assistant_chats c WHERE c.updated_at < $1
  AND NOT EXISTS (SELECT 1 FROM app.assistant_messages m WHERE m.user_id = c.user_id AND m.chat_id = c.id)`, messages},
		{`DELETE FROM app.assistant_turn_stops WHERE stopped_at < $1`, stops},
		{`DELETE FROM app.ai_usage WHERE at < $1`, usage},
	} {
		if err := exec(ctx, d.pool, step.sql, step.before); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (d *DB) AssistantStops() turns.Store { return assistantStops{d} }

type assistantStops struct{ d *DB }

func (s assistantStops) RecordStop(ctx context.Context, user, turn string) error {
	return mapErr(exec(ctx, s.d.pool, `
INSERT INTO app.assistant_turn_stops (user_id, turn_id) VALUES ($1::uuid, $2::uuid) ON CONFLICT DO NOTHING`, user, turn))
}

func (s assistantStops) Stopped(ctx context.Context, user, turn string) (bool, error) {
	var stopped bool
	err := s.d.pool.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM app.assistant_turn_stops WHERE user_id = $1::uuid AND turn_id = $2::uuid)`, user, turn).Scan(&stopped)
	return stopped, mapErr(err)
}

func (d *DB) AIUsage() usage.Store { return aiUsage{d} }

type aiUsage struct{ d *DB }

// Record bounds its own time: the kit calls it without a deadline.
func (s aiUsage) Record(ctx context.Context, r usage.Row) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return mapErr(exec(ctx, s.d.pool, `
INSERT INTO app.ai_usage (account, plan, surface, model, call_site, action, run_key, input_tokens, output_tokens,
    cache_read_tokens, cache_write_5m_tokens, cache_write_1h_tokens, web_searches, estimated, cost_micro_usd, at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)`,
		r.Account, r.Plan, r.Surface, r.Model, r.CallSite, r.Action, r.RunKey, r.Counts.Input, r.Counts.Output,
		r.Counts.CacheRead, r.Counts.CacheWrite5m, r.Counts.CacheWrite1h, r.Counts.WebSearches, r.Estimated, r.CostMicroUSD, r.At))
}

func (s aiUsage) SpentSince(ctx context.Context, account string, since time.Time) (int64, error) {
	return s.sum(ctx, `account = $1`, account, since)
}

func (s aiUsage) GroupSpentSince(ctx context.Context, plan string, since time.Time) (int64, error) {
	return s.sum(ctx, `plan = $1`, plan, since)
}

func (s aiUsage) sum(ctx context.Context, where, value string, since time.Time) (int64, error) {
	var total int64
	err := s.d.pool.QueryRow(ctx, `SELECT COALESCE(sum(cost_micro_usd), 0)::bigint FROM app.ai_usage WHERE `+where+` AND at >= $2`, value, since).Scan(&total)
	return total, mapErr(err)
}
