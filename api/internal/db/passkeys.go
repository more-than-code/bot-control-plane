package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Passkeys and pending passkey removals (api-v1 v1.81, migration 0049).

const passkeyColumns = `id::text, user_id::text, credential_id, public_key, sign_count, transports,
       backup_eligible, backed_up, name, created_at, last_used_at`

func scanPasskey(row pgx.Row) (store.Passkey, error) {
	var p store.Passkey
	var id, user string
	if err := row.Scan(&id, &user, &p.CredentialID, &p.PublicKey, &p.SignCount, &p.Transports,
		&p.BackupEligible, &p.BackedUp, &p.Name, &p.CreatedAt, &p.LastUsedAt); err != nil {
		return store.Passkey{}, mapErr(err)
	}
	var err error
	if p.ID, err = uuid.Parse(id); err != nil {
		return store.Passkey{}, err
	}
	if p.UserID, err = uuid.Parse(user); err != nil {
		return store.Passkey{}, err
	}
	if p.Transports == nil {
		p.Transports = []string{}
	}
	return p, nil
}

func (d *DB) ListPasskeys(ctx context.Context, userID uuid.UUID) ([]store.Passkey, error) {
	return listPasskeys(ctx, d.pool, userID, false)
}

// listPasskeys is the user's passkeys, oldest first; lock takes them FOR UPDATE.
func listPasskeys(ctx context.Context, q queryer, userID uuid.UUID, lock bool) ([]store.Passkey, error) {
	sql := `SELECT ` + passkeyColumns + `
FROM app.passkeys WHERE user_id = $1::uuid
ORDER BY created_at, id`
	if lock {
		sql += ` FOR UPDATE`
	}
	rows, err := q.Query(ctx, sql, userID.String())
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []store.Passkey{}
	for rows.Next() {
		p, err := scanPasskey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, mapErr(rows.Err())
}

// lockUserPasskeys serializes passkey writes of one user for the
// transaction. An advisory lock needs no grant on app.users.
func lockUserPasskeys(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	return exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtextextended('passkeys:' || $1::text, 0))`, userID.String())
}

func (d *DB) CreatePasskey(ctx context.Context, p store.Passkey) (store.Passkey, error) {
	if len(p.CredentialID) < 1 || len(p.CredentialID) > 1023 || p.Name == "" || len([]rune(p.Name)) > 40 {
		return store.Passkey{}, store.ErrInvalid
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return store.Passkey{}, mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := lockUserPasskeys(ctx, tx, p.UserID); err != nil {
		return store.Passkey{}, mapErr(err)
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM app.passkeys WHERE user_id = $1::uuid`, p.UserID.String()).Scan(&n); err != nil {
		return store.Passkey{}, mapErr(err)
	}
	if n >= store.MaxPasskeys {
		return store.Passkey{}, store.ErrConflict
	}
	transports := p.Transports
	if transports == nil {
		transports = []string{}
	}
	out, err := scanPasskey(tx.QueryRow(ctx, `
INSERT INTO app.passkeys (user_id, credential_id, public_key, sign_count, transports, backup_eligible, backed_up, name, created_at)
VALUES ($1::uuid, $2, $3, $4, $5::text[], $6, $7, $8, $9)
RETURNING `+passkeyColumns,
		p.UserID.String(), p.CredentialID, p.PublicKey, p.SignCount, transports, p.BackupEligible, p.BackedUp, p.Name, p.CreatedAt))
	if err != nil {
		return store.Passkey{}, err
	}
	return out, mapErr(tx.Commit(ctx))
}

func (d *DB) DeletePasskey(ctx context.Context, userID, id uuid.UUID) (store.Passkey, error) {
	return scanPasskey(d.pool.QueryRow(ctx, `
DELETE FROM app.passkeys WHERE id = $1::uuid AND user_id = $2::uuid
RETURNING `+passkeyColumns, id.String(), userID.String()))
}

func (d *DB) TouchPasskey(ctx context.Context, id uuid.UUID, signCount int64, backedUp bool, at time.Time) error {
	tag, err := d.pool.Exec(ctx, `
UPDATE app.passkeys SET sign_count = $2, backed_up = $3, last_used_at = $4
WHERE id = $1::uuid`, id.String(), signCount, backedUp, at)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

// changesProtected is true for a user (SQL expression) who can change a
// protected project.
func changesProtected(user string) string {
	return `EXISTS (SELECT 1 FROM app.projects p WHERE p.protected AND p.deleted_at IS NULL AND ` + changesProject(user) + `)`
}

// removalEffective is when the removal r takes effect. It is judged on every
// read: a person who came to a protected project after the request waits
// store.ProtectedRemovalHold (7 days) from the request too.
var removalEffective = `CASE WHEN ` + changesProtected("r.user_id") + `
    THEN GREATEST(r.effective_at, r.requested_at + interval '7 days') ELSE r.effective_at END`

func scanRemoval(row pgx.Row) (store.PasskeyRemoval, error) {
	var r store.PasskeyRemoval
	var user string
	if err := row.Scan(&user, &r.RequestedAt, &r.EffectiveAt); err != nil {
		return store.PasskeyRemoval{}, mapErr(err)
	}
	var err error
	r.UserID, err = uuid.Parse(user)
	return r, err
}

func (d *DB) RequestPasskeyRemoval(ctx context.Context, userID uuid.UUID, at time.Time) (store.PasskeyRemoval, bool, error) {
	// ON CONFLICT DO NOTHING keeps a pending request as it is; the SELECT
	// then returns it. One inserted row means this call made the request.
	tag, err := d.pool.Exec(ctx, `
INSERT INTO app.passkey_removals (user_id, requested_at, effective_at)
SELECT $1::uuid, $2, CASE WHEN `+changesProtected("$1::uuid")+` THEN $4::timestamptz ELSE $3::timestamptz END
ON CONFLICT (user_id) DO NOTHING`, userID.String(), at, at.Add(store.PasskeyRemovalHold), at.Add(store.ProtectedRemovalHold))
	if err != nil {
		return store.PasskeyRemoval{}, false, mapErr(err)
	}
	rm, err := d.GetPasskeyRemoval(ctx, userID)
	return rm, err == nil && tag.RowsAffected() == 1, err
}

func (d *DB) GetPasskeyRemoval(ctx context.Context, userID uuid.UUID) (store.PasskeyRemoval, error) {
	return scanRemoval(d.pool.QueryRow(ctx, `
SELECT r.user_id::text, r.requested_at, `+removalEffective+` FROM app.passkey_removals r WHERE r.user_id = $1::uuid`, userID.String()))
}

func (d *DB) CancelPasskeyRemoval(ctx context.Context, userID uuid.UUID) error {
	tag, err := d.pool.Exec(ctx, `DELETE FROM app.passkey_removals WHERE user_id = $1::uuid`, userID.String())
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (d *DB) ApplyPasskeyRemovals(ctx context.Context, at time.Time, userID *uuid.UUID) ([]store.AppliedPasskeyRemoval, error) {
	rows, err := d.pool.Query(ctx, `
SELECT r.user_id::text FROM app.passkey_removals r
WHERE `+removalEffective+` <= $1 AND ($2::uuid IS NULL OR r.user_id = $2::uuid)
ORDER BY r.user_id`, at, optUUID(userID))
	if err != nil {
		return nil, mapErr(err)
	}
	var due []uuid.UUID
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			rows.Close()
			return nil, mapErr(err)
		}
		id, err := uuid.Parse(s)
		if err != nil {
			rows.Close()
			return nil, err
		}
		due = append(due, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	var out []store.AppliedPasskeyRemoval
	for _, id := range due {
		applied, ok, err := d.applyPasskeyRemoval(ctx, id, at)
		if err != nil {
			return out, err
		}
		if ok {
			out = append(out, applied)
		}
	}
	return out, nil
}

// applyPasskeyRemoval deletes one due request and the user's passkeys in
// one transaction. ok is false when another caller (or a cancel) got there first.
func (d *DB) applyPasskeyRemoval(ctx context.Context, userID uuid.UUID, at time.Time) (store.AppliedPasskeyRemoval, bool, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return store.AppliedPasskeyRemoval{}, false, mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := lockUserPasskeys(ctx, tx, userID); err != nil {
		return store.AppliedPasskeyRemoval{}, false, mapErr(err)
	}
	tag, err := tx.Exec(ctx, `
DELETE FROM app.passkey_removals r WHERE r.user_id = $1::uuid AND `+removalEffective+` <= $2`, userID.String(), at)
	if err != nil {
		return store.AppliedPasskeyRemoval{}, false, mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.AppliedPasskeyRemoval{}, false, nil
	}
	keys, err := listPasskeys(ctx, tx, userID, true)
	if err != nil {
		return store.AppliedPasskeyRemoval{}, false, err
	}
	if err := exec(ctx, tx, `DELETE FROM app.passkeys WHERE user_id = $1::uuid`, userID.String()); err != nil {
		return store.AppliedPasskeyRemoval{}, false, mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return store.AppliedPasskeyRemoval{}, false, mapErr(err)
	}
	return store.AppliedPasskeyRemoval{UserID: userID, Passkeys: keys}, true, nil
}

func (d *DB) ListPasskeyAudit(ctx context.Context, userID uuid.UUID, since time.Time, limit int) ([]store.AuditEntry, error) {
	// The LIKE matches the partial index audit_log_passkey_actor_idx.
	return d.listActorAudit(ctx, `action LIKE 'passkey.%'`, userID, since, limit)
}

func (d *DB) DeleteConsoleSessions(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := d.pool.Query(ctx, `
DELETE FROM app.sessions WHERE user_id = $1::uuid AND kind = $2
RETURNING id::text`, userID.String(), store.KindConsole)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, mapErr(err)
		}
		id, err := uuid.Parse(s)
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, mapErr(rows.Err())
}

func (d *DB) ReadEnvSecret(ctx context.Context, projectID uuid.UUID, set, key string) (store.EnvMaterial, error) {
	mat := store.EnvMaterial{Key: key, IsSecret: true}
	var secret bool
	err := d.pool.QueryRow(ctx, `
SELECT v.is_secret, v.needs_value, v.nonce, v.ciphertext, COALESCE(v.key_version, 0), v.generated
FROM app.env_values v JOIN app.projects p ON p.id = v.project_id
WHERE v.project_id = $1::uuid AND v.set_name = $2 AND v.key = $3 AND p.deleted_at IS NULL
`, projectID.String(), set, key).Scan(&secret, &mat.NeedsValue, &mat.Nonce, &mat.Ciphertext, &mat.KeyVersion, &mat.Generated)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.EnvMaterial{}, store.ErrNotFound
	}
	if err != nil {
		return store.EnvMaterial{}, mapErr(err)
	}
	if !secret || mat.NeedsValue {
		return store.EnvMaterial{}, store.ErrConflict
	}
	return mat, nil
}
