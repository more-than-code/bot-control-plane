package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Single approved commands on Deploybot's own server (api-v1 v1.145, migration
// 0087).

const ownCommandSealed = "c.content_nonce, c.content_ciphertext, COALESCE(c.content_key_version, 0)"

var (
	ownCommandSelect = ownCommandColumns(ownCommandSealed)
	// ownCommandBare leaves the content out: it can be large, and the lists are
	// read often.
	ownCommandBare = ownCommandColumns("NULL::bytea, NULL::bytea, 0")
)

func ownCommandColumns(content string) string {
	return `
SELECT c.id, c.id_hash, c.org_id, c.host_id, c.user_id, c.grant_id, c.key_hash, c.reason, c.seconds, c.network,
       ` + content + `, c.state, c.failure, c.passkey,
       c.created_at, c.expires_at, c.answered_at, c.started_at, c.ended_at, c.decided_at, c.stopped,
       h.name, COALESCE(u.name, ''), COALESCE(u.email, ''), COALESCE(cl.name, ''), g.created_at, g.last_used_at, (g.id IS NULL OR g.revoked_at IS NOT NULL)
FROM app.host_commands c
JOIN app.hosts h ON h.id = c.host_id
LEFT JOIN app.users u ON u.id = c.user_id
LEFT JOIN app.oauth_grants g ON g.id = c.grant_id
LEFT JOIN app.oauth_clients cl ON cl.id = g.client_id
`
}

func scanOwnCommand(row pgx.Row) (store.OwnCommand, error) {
	var c store.OwnCommand
	var content seal.Sealed
	err := row.Scan(&c.ID, &c.Hash, &c.OrgID, &c.HostID, &c.UserID, &c.GrantID, &c.KeyHash, &c.Reason, &c.Seconds, &c.Network,
		&content.Nonce, &content.Ciphertext, &content.KeyVersion, &c.State, &c.Failure, &c.Passkey,
		&c.CreatedAt, &c.ExpiresAt, &c.AnsweredAt, &c.StartedAt, &c.EndedAt, &c.DecidedAt, &c.Stopped,
		&c.HostName, &c.UserName, &c.UserEmail, &c.ClientName, &c.ConnectedAt, &c.LastUsedAt, &c.GrantRevoked)
	if content.Ciphertext != nil {
		c.Content = &content
	}
	return c, mapErr(err)
}

// undecidedErr names the index that allows one undecided command on a host.
func undecidedErr(err error) error {
	if err = mapErr(err); errors.Is(err, store.ErrConflict) {
		return store.ErrCommandUndecided
	}
	return err
}

func (d *DB) CreateOwnCommand(ctx context.Context, in store.OwnCommand) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := exec(ctx, tx, `
UPDATE app.host_commands SET expires_at = $3
WHERE grant_id = $1::uuid AND host_id = $2::uuid AND state = 'pending' AND expires_at > $3`, optUUID(in.GrantID), in.HostID.String(), in.CreatedAt); err != nil {
		return mapErr(err)
	}
	tag, err := tx.Exec(ctx, `
INSERT INTO app.host_commands (id, id_hash, org_id, host_id, user_id, grant_id, key_hash, reason, seconds, network,
    content_nonce, content_ciphertext, content_key_version, created_at, expires_at)
SELECT $1::uuid, $2, $3::uuid, $4::uuid, $5::uuid, $6::uuid, $7, $8, $9, $10, $11, $12, $13, $14, $15
WHERE NOT EXISTS (SELECT 1 FROM app.host_commands WHERE host_id = $4::uuid AND state IN ('running', 'held', 'unknown'))`,
		in.ID.String(), in.Hash, in.OrgID.String(), in.HostID.String(), optUUID(in.UserID), optUUID(in.GrantID), in.KeyHash, in.Reason, in.Seconds, in.Network,
		in.Content.Nonce, in.Content.Ciphertext, in.Content.KeyVersion, in.CreatedAt, in.ExpiresAt)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrCommandUndecided
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) GetOwnCommand(ctx context.Context, hash []byte) (store.OwnCommand, error) {
	return scanOwnCommand(d.pool.QueryRow(ctx, ownCommandSelect+`WHERE c.id_hash = $1`, hash))
}

func (d *DB) OwnCommandByID(ctx context.Context, id uuid.UUID) (store.OwnCommand, error) {
	return scanOwnCommand(d.pool.QueryRow(ctx, ownCommandSelect+`WHERE c.id = $1::uuid`, id.String()))
}

func (d *DB) ListOwnCommands(ctx context.Context, hostID uuid.UUID, limit int) ([]store.OwnCommand, error) {
	return collect(ctx, d.pool, scanOwnCommand, ownCommandBare+`
WHERE c.host_id = $1::uuid AND c.state NOT IN ('pending', 'declined', 'withdrawn') ORDER BY c.created_at DESC, c.id DESC LIMIT $2`, hostID.String(), limit)
}

func (d *DB) ListUndecidedOwnCommands(ctx context.Context) ([]store.OwnCommand, error) {
	return collect(ctx, d.pool, scanOwnCommand, ownCommandBare+`WHERE c.state IN ('running', 'held', 'unknown') ORDER BY c.created_at, c.id`)
}

// answerOwnCommand sets the state of userID's request, which is still open.
func (d *DB) answerOwnCommand(ctx context.Context, id, userID uuid.UUID, state string, at time.Time) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	c, err := scanOwnCommand(tx.QueryRow(ctx, ownCommandSelect+`WHERE c.id = $1::uuid FOR UPDATE OF c`, id.String()))
	if err != nil {
		return err
	}
	if c.UserID == nil || *c.UserID != userID {
		return store.ErrNotFound
	}
	if err := c.OpenErr(at); err != nil {
		return err
	}
	if err := exec(ctx, tx, `UPDATE app.host_commands SET state = $2, answered_at = $3 WHERE id = $1::uuid`, id.String(), state, at); err != nil {
		return undecidedErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) StartOwnCommand(ctx context.Context, id, userID uuid.UUID, at time.Time) error {
	return d.answerOwnCommand(ctx, id, userID, store.OwnCommandRunning, at)
}

func (d *DB) DeclineOwnCommand(ctx context.Context, id, userID uuid.UUID, at time.Time) error {
	return d.answerOwnCommand(ctx, id, userID, store.RequestDeclined, at)
}

func (d *DB) OwnCommandStarted(ctx context.Context, id uuid.UUID, passkey string, at time.Time) error {
	return d.oneRow(ctx, `
WITH started AS (
    UPDATE app.host_commands SET passkey = $2, started_at = $3 WHERE id = $1::uuid AND state = 'running' AND started_at IS NULL RETURNING host_id
), login AS (
    UPDATE app.relay_hosts SET last_login_at = $3 WHERE host_id IN (SELECT host_id FROM started)
)
SELECT host_id FROM started`, id.String(), passkey, at)
}

func (d *DB) FailOwnCommand(ctx context.Context, id uuid.UUID, failure string, at time.Time) error {
	return d.oneRow(ctx, `UPDATE app.host_commands SET state = 'failed', failure = $2, ended_at = $3 WHERE id = $1::uuid AND state = 'running'`, id.String(), failure, at)
}

func (d *DB) HoldOwnCommand(ctx context.Context, id uuid.UUID, content seal.Sealed, at time.Time) error {
	return d.oneRow(ctx, `
UPDATE app.host_commands SET state = 'held', ended_at = $5, content_nonce = $2, content_ciphertext = $3, content_key_version = $4
WHERE id = $1::uuid AND state IN ('running', 'unknown')`, id.String(), content.Nonce, content.Ciphertext, content.KeyVersion, at)
}

func (d *DB) LoseOwnCommand(ctx context.Context, id uuid.UUID, at time.Time) error {
	return d.oneRow(ctx, `UPDATE app.host_commands SET state = 'unknown', ended_at = $2 WHERE id = $1::uuid AND state = 'running'`, id.String(), at)
}

func (d *DB) StopOwnCommand(ctx context.Context, id uuid.UUID, at time.Time) error {
	return d.oneRow(ctx, `
UPDATE app.host_commands SET state = 'unknown', stopped = true, ended_at = COALESCE(ended_at, $2)
WHERE id = $1::uuid AND state IN ('running', 'unknown') AND NOT stopped`, id.String(), at)
}

func (d *DB) SendOwnCommand(ctx context.Context, id uuid.UUID, from string, at time.Time) error {
	return d.oneRow(ctx, `
UPDATE app.host_commands SET state = 'sent', decided_at = $3 WHERE id = $1::uuid AND state = $2 AND state IN ('held', 'unknown')`, id.String(), from, at)
}

func (d *DB) DeleteOwnCommand(ctx context.Context, id uuid.UUID, content *seal.Sealed, at time.Time) error {
	var nonce, ciphertext []byte
	var version *int
	if content != nil {
		nonce, ciphertext, version = content.Nonce, content.Ciphertext, &content.KeyVersion
	}
	return d.oneRow(ctx, `
UPDATE app.host_commands SET state = 'deleted', decided_at = $5, content_nonce = $2, content_ciphertext = $3, content_key_version = $4
WHERE id = $1::uuid AND state IN ('held', 'unknown')`, id.String(), nonce, ciphertext, version, at)
}

func (d *DB) ForgetOwnCommands(ctx context.Context, before time.Time) error {
	return mapErr(exec(ctx, d.pool, `
UPDATE app.host_commands SET content_nonce = NULL, content_ciphertext = NULL, content_key_version = NULL
WHERE created_at < $1 AND content_ciphertext IS NOT NULL AND state NOT IN ('running', 'held', 'unknown')`, before))
}
