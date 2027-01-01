package db

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Changes the assistant prepared (api-v1 v1.124, migration 0077), and the
// requests and steps of v1.157 (migration 0094). Each change
// of state is one statement with the old state in its WHERE, so two presses, or
// a press and a withdrawal, decide an action once.

// spendPlan marks a plan used, by an action's plan_table.
var spendPlan = map[string]string{
	store.PlanCatalog:      `UPDATE app.catalog_confirmations SET used_at = $2 WHERE used_at IS NULL AND token_hash = $1`,
	store.PlanCatalogWrite: `UPDATE app.catalog_write_confirmations SET used_at = $2 WHERE used_at IS NULL AND token_hash = $1`,
	store.PlanService:      `UPDATE app.service_confirmations SET used_at = $2 WHERE used_at IS NULL AND token_hash = $1`,
	store.PlanEnvSet:       `UPDATE app.env_set_confirmations SET used_at = $2 WHERE used_at IS NULL AND token_hash = $1`,
	store.PlanEdge:         `UPDATE app.edge_confirmations SET used_at = $2 WHERE used_at IS NULL AND token_hash = $1`,
}

const assistantActionCols = `id::text, user_id::text, chat_id::text, kind, level, project_id::text, project_name, host_id::text, host_name, entry,
       changes::text, plan, plan_table, plan_hash, idempotency_key, state, outcome, detail, deploy_id::text, created_at, expires_at, decided_at, followed_up_at,
       org_id::text, org_name, request_type, database_id::text`

func scanAssistantAction(row pgx.Row) (store.AssistantAction, error) {
	var a store.AssistantAction
	var id, user, chat, project, changes string
	var host, deploy, org, database *string
	if err := row.Scan(&id, &user, &chat, &a.Kind, &a.Level, &project, &a.ProjectName, &host, &a.HostName, &a.Entry,
		&changes, &a.Plan, &a.PlanTable, &a.PlanHash, &a.IdempotencyKey, &a.State, &a.Outcome, &a.Detail, &deploy,
		&a.CreatedAt, &a.ExpiresAt, &a.DecidedAt, &a.FollowedUpAt, &org, &a.OrgName, &a.RequestType, &database); err != nil {
		return store.AssistantAction{}, mapErr(err)
	}
	a.Changes = json.RawMessage(changes)
	var errs [8]error
	a.ID, errs[0] = parseID(id)
	a.UserID, errs[1] = parseID(user)
	a.ChatID, errs[2] = parseID(chat)
	a.ProjectID, errs[3] = parseID(project)
	a.HostID, errs[4] = parseOptID(host)
	a.DeployID, errs[5] = parseOptID(deploy)
	a.OrgID, errs[6] = parseOptID(org)
	a.DatabaseID, errs[7] = parseOptID(database)
	return a, errors.Join(errs[:]...)
}

func (d *DB) PutAssistantAction(ctx context.Context, a store.AssistantAction) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	user, chat := a.UserID.String(), a.ChatID.String()
	// The chat's row holds two turns of one chat apart: one card waits at a time.
	var found bool
	if err := tx.QueryRow(ctx, `SELECT true FROM app.assistant_chats WHERE user_id = $1::uuid AND id = $2::uuid FOR UPDATE`, user, chat).Scan(&found); err != nil {
		return mapErr(err)
	}
	if open, err := openRequest(ctx, tx, user, chat, a.CreatedAt); err == nil {
		if a.PlanTable != store.PlanStep || !bytes.Equal(a.PlanHash, open.PlanHash) {
			return store.ErrConflict
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if err := endWaiting(ctx, tx, store.ActionWithdrawn, a.CreatedAt, `user_id = $3::uuid AND chat_id = $4::uuid`, user, chat); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if err := exec(ctx, tx, `
INSERT INTO app.assistant_actions (id, user_id, chat_id, kind, level, project_id, project_name, host_id, host_name, entry,
    changes, plan, plan_table, plan_hash, idempotency_key, state, created_at, expires_at, org_id, org_name, request_type, database_id)
VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6::uuid, $7, $8::uuid, $9, $10, $11::text::jsonb, $12, $13, $14, $15,
    CASE WHEN $13 IN ('request', 'step') THEN 'open' ELSE 'waiting' END, $16, $17, $18::uuid, $19, $20, $21::uuid)`,
		a.ID.String(), user, chat, a.Kind, a.Level, a.ProjectID.String(), a.ProjectName, optUUID(a.HostID), a.HostName, a.Entry,
		string(a.Changes), a.Plan, a.PlanTable, a.PlanHash, a.IdempotencyKey, a.CreatedAt, a.ExpiresAt,
		optUUID(a.OrgID), a.OrgName, a.RequestType, optUUID(a.DatabaseID)); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

// openRequest is the chat's action whose request nobody has answered at at.
func openRequest(ctx context.Context, q queryer, user, chat string, at time.Time) (store.AssistantAction, error) {
	return scanAssistantAction(q.QueryRow(ctx, `
SELECT `+assistantActionCols+` FROM app.assistant_actions a
WHERE user_id = $1::uuid AND chat_id = $2::uuid AND state = 'open' AND plan_table = 'request' AND EXISTS (
    SELECT 1 FROM (
        SELECT id_hash, user_id, state, expires_at FROM app.setup_requests
        UNION ALL SELECT id_hash, user_id, state, expires_at FROM app.database_requests
        UNION ALL SELECT id_hash, user_id, state, expires_at FROM app.volume_copy_requests
        UNION ALL SELECT id_hash, user_id, state, expires_at FROM app.removal_requests
        UNION ALL SELECT id_hash, user_id, state, expires_at FROM app.host_approval_requests
    ) r WHERE r.id_hash = a.plan_hash AND r.user_id = a.user_id AND r.state = 'pending' AND r.expires_at > $3)
ORDER BY created_at DESC LIMIT 1`, user, chat, at))
}

func (d *DB) OpenAssistantRequest(ctx context.Context, userID, chatID uuid.UUID, at time.Time) (store.AssistantAction, error) {
	return openRequest(ctx, d.pool, userID.String(), chatID.String(), at)
}

func (d *DB) SettleAssistantRequest(ctx context.Context, id uuid.UUID, end store.AssistantActionEnd, at time.Time) error {
	tag, err := d.pool.Exec(ctx, `
UPDATE app.assistant_actions SET state = $2, outcome = $3, detail = $4, decided_at = $5
WHERE id = $1::uuid AND state = 'open' AND plan_table = 'request'`, id.String(), end.State, end.Outcome, end.Detail, at)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

// endWaiting ends the waiting plans and open steps that where names, and
// spends the plans. An open request stays: it ends as the request does. It is
// ErrNotFound when there was none.
func endWaiting(ctx context.Context, tx pgx.Tx, state string, at time.Time, where string, args ...any) error {
	rows, err := tx.Query(ctx, `
UPDATE app.assistant_actions SET state = $1, decided_at = $2
WHERE (state = 'waiting' OR state = 'open' AND plan_table = 'step') AND `+where+`
RETURNING plan_table, plan_hash`, append([]any{state, at}, args...)...)
	if err != nil {
		return mapErr(err)
	}
	type plan struct {
		Table string
		Hash  []byte
	}
	plans, err := pgx.CollectRows(rows, pgx.RowToStructByPos[plan])
	if err != nil {
		return mapErr(err)
	}
	if len(plans) == 0 {
		return store.ErrNotFound
	}
	for _, p := range plans {
		spend, ok := spendPlan[p.Table]
		if !ok {
			continue // a step has no plan
		}
		if err := exec(ctx, tx, spend, p.Hash, at); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (d *DB) GetAssistantAction(ctx context.Context, userID, id uuid.UUID) (store.AssistantAction, error) {
	return scanAssistantAction(d.pool.QueryRow(ctx, `
SELECT `+assistantActionCols+` FROM app.assistant_actions WHERE user_id = $1::uuid AND id = $2::uuid`, userID.String(), id.String()))
}

func (d *DB) ListAssistantActions(ctx context.Context, userID, chatID uuid.UUID) ([]store.AssistantAction, error) {
	rows, err := d.pool.Query(ctx, `
SELECT `+assistantActionCols+` FROM app.assistant_actions
WHERE user_id = $1::uuid AND chat_id = $2::uuid ORDER BY created_at, id`, userID.String(), chatID.String())
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []store.AssistantAction
	for rows.Next() {
		a, err := scanAssistantAction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, mapErr(rows.Err())
}

func (d *DB) CountAssistantActions(ctx context.Context, userID uuid.UUID, since time.Time) (int, error) {
	var n int
	err := d.pool.QueryRow(ctx, `SELECT count(*) FROM app.assistant_actions WHERE user_id = $1::uuid AND created_at >= $2`, userID.String(), since).Scan(&n)
	return n, mapErr(err)
}

func (d *DB) ClaimAssistantAction(ctx context.Context, userID, id uuid.UUID, at time.Time) (store.AssistantAction, error) {
	a, err := scanAssistantAction(d.pool.QueryRow(ctx, `
UPDATE app.assistant_actions SET state = 'running', decided_at = $3
WHERE user_id = $1::uuid AND id = $2::uuid AND (state = 'waiting' OR state = 'open' AND plan_table = 'step') AND expires_at > $3
RETURNING `+assistantActionCols, userID.String(), id.String(), at))
	if errors.Is(err, store.ErrNotFound) {
		return store.AssistantAction{}, d.lostAction(ctx, userID, id)
	}
	return a, err
}

// lostAction is why a change of state found no row: ErrNotFound when the person
// has no such action, else ErrConflict.
func (d *DB) lostAction(ctx context.Context, userID, id uuid.UUID) error {
	if _, err := d.GetAssistantAction(ctx, userID, id); err != nil {
		return err
	}
	return store.ErrConflict
}

func (d *DB) CancelAssistantAction(ctx context.Context, userID, id uuid.UUID, at time.Time) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	err = endWaiting(ctx, tx, store.ActionCancelled, at, `user_id = $3::uuid AND id = $4::uuid`, userID.String(), id.String())
	if errors.Is(err, store.ErrNotFound) {
		tag, err := tx.Exec(ctx, `
UPDATE app.assistant_actions SET state = 'cancelled', decided_at = $3
WHERE user_id = $1::uuid AND id = $2::uuid AND state = 'open' AND plan_table = 'request'`, userID.String(), id.String(), at)
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return d.lostAction(ctx, userID, id)
		}
	} else if err != nil {
		return err
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) FollowUpAssistantAction(ctx context.Context, userID, id uuid.UUID, at time.Time) error {
	tag, err := d.pool.Exec(ctx, `
UPDATE app.assistant_actions SET followed_up_at = $3
WHERE user_id = $1::uuid AND id = $2::uuid AND state IN ('done', 'failed') AND followed_up_at IS NULL`, userID.String(), id.String(), at)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return d.lostAction(ctx, userID, id)
	}
	return nil
}

func (d *DB) SetAssistantActionDeploy(ctx context.Context, id, deployID uuid.UUID) error {
	return d.runningAction(ctx, `deploy_id = $2::uuid`, id, deployID.String())
}

func (d *DB) EndAssistantAction(ctx context.Context, id uuid.UUID, end store.AssistantActionEnd) error {
	return d.runningAction(ctx, `state = $2, outcome = $3, detail = $4, decided_at = CASE WHEN $2 = 'waiting' THEN NULL ELSE decided_at END`,
		id, end.State, end.Outcome, end.Detail)
}

func (d *DB) runningAction(ctx context.Context, set string, id uuid.UUID, args ...any) error {
	tag, err := d.pool.Exec(ctx, `UPDATE app.assistant_actions SET `+set+` WHERE id = $1::uuid AND state = 'running'`, append([]any{id.String()}, args...)...)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}
