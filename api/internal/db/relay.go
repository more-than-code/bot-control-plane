package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// SSH relays and host sessions (api-v1 v1.135, migration 0083).

const relaySelect = `
SELECT id, org_id, google_project, server_id, service_account, key_version, ca_key, address, created_at, updated_at, last_seen_at
FROM app.relays `

// readRelay reads the relay that where names, with its hosts.
func readRelay(ctx context.Context, q queryer, where, key string) (store.Relay, error) {
	var r store.Relay
	if err := q.QueryRow(ctx, relaySelect+where, key).Scan(&r.ID, &r.OrgID, &r.GoogleProject, &r.ServerID, &r.ServiceAccount,
		&r.KeyVersion, &r.CAKey, &r.Address, &r.CreatedAt, &r.UpdatedAt, &r.LastSeenAt); err != nil {
		return store.Relay{}, mapErr(err)
	}
	var err error
	r.Hosts, err = collect(ctx, q, func(row pgx.Row) (store.RelayHost, error) {
		var h store.RelayHost
		return h, mapErr(row.Scan(&h.HostID, &h.Address, &h.Port, &h.HostKey, &h.LastLoginAt, &h.OffAt, &h.OffBy, &h.HostName))
	}, `
SELECT rh.host_id, rh.address, rh.port, rh.host_key, rh.last_login_at, rh.off_at, rh.off_by, h.name
FROM app.relay_hosts rh JOIN app.hosts h ON h.id = rh.host_id
WHERE rh.relay_id = $1::uuid ORDER BY h.name, rh.host_id`, r.ID.String())
	return r, err
}

func (d *DB) GetRelay(ctx context.Context, orgID uuid.UUID) (store.Relay, error) {
	return readRelay(ctx, d.pool, `WHERE org_id = $1::uuid`, orgID.String())
}

func (d *DB) RelayByServer(ctx context.Context, serverID string) (store.Relay, error) {
	return readRelay(ctx, d.pool, `WHERE server_id = $1`, serverID)
}

func (d *DB) PutRelay(ctx context.Context, in store.Relay) (store.Relay, error) {
	var none store.Relay
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return none, mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := tx.QueryRow(ctx, `
INSERT INTO app.relays (id, org_id, google_project, server_id, service_account, key_version, ca_key, address, created_at, updated_at)
VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9, $9)
ON CONFLICT (org_id) DO UPDATE SET google_project = EXCLUDED.google_project, server_id = EXCLUDED.server_id, service_account = EXCLUDED.service_account,
    key_version = EXCLUDED.key_version, ca_key = EXCLUDED.ca_key, address = EXCLUDED.address, updated_at = EXCLUDED.updated_at
RETURNING id`, in.ID.String(), in.OrgID.String(), in.GoogleProject, in.ServerID, in.ServiceAccount, in.KeyVersion, in.CAKey, in.Address, in.UpdatedAt).Scan(&in.ID); err != nil {
		return none, mapErr(err)
	}
	keep := make([]string, len(in.Hosts))
	for i, h := range in.Hosts {
		keep[i] = h.HostID.String()
	}
	if err := exec(ctx, tx, `DELETE FROM app.relay_hosts WHERE relay_id = $1::uuid AND NOT (host_id = ANY ($2::uuid[]))`, in.ID.String(), keep); err != nil {
		return none, mapErr(err)
	}
	for _, h := range in.Hosts {
		tag, err := tx.Exec(ctx, `
INSERT INTO app.relay_hosts AS rh (host_id, relay_id, address, port, host_key)
SELECT h.id, $2::uuid, $4, $5, $6 FROM app.hosts h WHERE h.id = $1::uuid AND h.org_id = $3::uuid AND h.archived_at IS NULL
ON CONFLICT (host_id) DO UPDATE SET address = EXCLUDED.address, port = EXCLUDED.port, host_key = EXCLUDED.host_key,
    off_at = CASE WHEN $7 THEN NULL ELSE rh.off_at END, off_by = CASE WHEN $7 THEN NULL ELSE rh.off_by END
WHERE rh.relay_id = EXCLUDED.relay_id`, h.HostID.String(), in.ID.String(), in.OrgID.String(), h.Address, h.Port, h.HostKey, h.TurnOn)
		if err != nil {
			return none, mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return none, store.ErrNotFound
		}
	}
	out, err := readRelay(ctx, tx, `WHERE id = $1::uuid`, in.ID.String())
	if err != nil {
		return none, err
	}
	return out, mapErr(tx.Commit(ctx))
}

func (d *DB) DeleteRelay(ctx context.Context, orgID uuid.UUID) error {
	return d.oneRow(ctx, `DELETE FROM app.relays WHERE org_id = $1::uuid`, orgID.String())
}

func (d *DB) SetRelaySeen(ctx context.Context, id uuid.UUID, at time.Time) error {
	return d.oneRow(ctx, `UPDATE app.relays SET last_seen_at = $2 WHERE id = $1::uuid`, id.String(), at)
}

func (d *DB) TurnOffRelayHost(ctx context.Context, hostID, userID uuid.UUID, at time.Time) error {
	return d.oneRow(ctx, `
UPDATE app.relay_hosts SET off_by = $2::uuid, off_at = GREATEST($3::timestamptz, off_at + interval '1 microsecond')
WHERE host_id = $1::uuid`, hostID.String(), userID.String(), at)
}

func (d *DB) TurnOnRelayHost(ctx context.Context, relayID, hostID uuid.UUID, offAt *time.Time) error {
	// The time is compared in the write itself, so that a Turn off counts
	// however close it comes.
	err := d.oneRow(ctx, `
UPDATE app.relay_hosts SET off_at = NULL, off_by = NULL
WHERE relay_id = $1::uuid AND host_id = $2::uuid AND off_at IS NOT DISTINCT FROM $3::timestamptz`, relayID.String(), hostID.String(), offAt)
	if errors.Is(err, store.ErrNotFound) {
		return store.ErrConflict
	}
	return err
}

const hostSessionSelect = `
SELECT s.id, s.id_hash, s.org_id, s.host_id, s.user_id, s.via, s.grant_id, s.key_hash, s.reason, s.minutes, s.state, s.failure, s.passkey,
       s.created_at, s.expires_at, s.answered_at, s.opened_at, s.ends_at, s.ended_at, s.ended_by, s.end_reason,
       h.name, COALESCE(u.name, ''), COALESCE(u.email, ''), COALESCE(c.name, ''), g.created_at, g.last_used_at, (g.id IS NULL OR g.revoked_at IS NOT NULL)
FROM app.host_sessions s
JOIN app.hosts h ON h.id = s.host_id
LEFT JOIN app.users u ON u.id = s.user_id
LEFT JOIN app.oauth_grants g ON g.id = s.grant_id
LEFT JOIN app.oauth_clients c ON c.id = g.client_id
`

func scanHostSession(row pgx.Row) (store.HostSession, error) {
	var s store.HostSession
	err := row.Scan(&s.ID, &s.Hash, &s.OrgID, &s.HostID, &s.UserID, &s.Via, &s.GrantID, &s.KeyHash, &s.Reason, &s.Minutes, &s.State, &s.Failure, &s.Passkey,
		&s.CreatedAt, &s.ExpiresAt, &s.AnsweredAt, &s.OpenedAt, &s.EndsAt, &s.EndedAt, &s.EndedBy, &s.EndReason,
		&s.HostName, &s.UserName, &s.UserEmail, &s.ClientName, &s.ConnectedAt, &s.LastUsedAt, &s.GrantRevoked)
	return s, mapErr(err)
}

func (d *DB) CreateHostSession(ctx context.Context, in store.HostSession) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if in.GrantID != nil {
		if err := exec(ctx, tx, `
UPDATE app.host_sessions SET expires_at = $3
WHERE grant_id = $1::uuid AND host_id = $2::uuid AND state = 'pending' AND expires_at > $3`, in.GrantID.String(), in.HostID.String(), in.CreatedAt); err != nil {
			return mapErr(err)
		}
	}
	if err := exec(ctx, tx, `
INSERT INTO app.host_sessions (id, id_hash, org_id, host_id, user_id, via, grant_id, key_hash, reason, minutes, created_at, expires_at)
VALUES ($1::uuid, $2, $3::uuid, $4::uuid, $5::uuid, $6, $7::uuid, $8, $9, $10, $11, $12)`,
		in.ID.String(), in.Hash, in.OrgID.String(), in.HostID.String(), optUUID(in.UserID), in.Via, optUUID(in.GrantID), in.KeyHash, in.Reason, in.Minutes,
		in.CreatedAt, in.ExpiresAt); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) GetHostSession(ctx context.Context, hash []byte) (store.HostSession, error) {
	return scanHostSession(d.pool.QueryRow(ctx, hostSessionSelect+`WHERE s.id_hash = $1`, hash))
}

func (d *DB) HostSessionByID(ctx context.Context, id uuid.UUID) (store.HostSession, error) {
	return scanHostSession(d.pool.QueryRow(ctx, hostSessionSelect+`WHERE s.id = $1::uuid`, id.String()))
}

func (d *DB) ListHostSessions(ctx context.Context, hostID uuid.UUID, limit int) ([]store.HostSession, error) {
	return collect(ctx, d.pool, scanHostSession, hostSessionSelect+`
WHERE s.host_id = $1::uuid AND s.state NOT IN ('pending', 'declined', 'withdrawn') ORDER BY s.created_at DESC, s.id DESC LIMIT $2`, hostID.String(), limit)
}

func (d *DB) ListActiveHostSessions(ctx context.Context) ([]store.HostSession, error) {
	return collect(ctx, d.pool, scanHostSession, hostSessionSelect+`WHERE s.state IN ('opening', 'open') ORDER BY s.created_at, s.id`)
}

// answerHostSession sets the state of userID's request, which is still open.
func (d *DB) answerHostSession(ctx context.Context, id, userID uuid.UUID, state string, at time.Time) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	s, err := scanHostSession(tx.QueryRow(ctx, hostSessionSelect+`WHERE s.id = $1::uuid FOR UPDATE OF s`, id.String()))
	if err != nil {
		return err
	}
	if s.UserID == nil || *s.UserID != userID {
		return store.ErrNotFound
	}
	if err := s.OpenErr(at); err != nil {
		return err
	}
	if err := exec(ctx, tx, `UPDATE app.host_sessions SET state = $2, answered_at = $3 WHERE id = $1::uuid`, id.String(), state, at); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) StartHostSession(ctx context.Context, id, userID uuid.UUID, at time.Time) error {
	return d.answerHostSession(ctx, id, userID, store.HostSessionOpening, at)
}

func (d *DB) DeclineHostSession(ctx context.Context, id, userID uuid.UUID, at time.Time) error {
	return d.answerHostSession(ctx, id, userID, store.RequestDeclined, at)
}

func (d *DB) HostSessionOpened(ctx context.Context, id uuid.UUID, passkey string, at, ends time.Time) error {
	return d.oneRow(ctx, `
WITH opened AS (
    UPDATE app.host_sessions SET state = 'open', passkey = $2, opened_at = $3, ends_at = $4
    WHERE id = $1::uuid AND state = 'opening' RETURNING host_id
), login AS (
    UPDATE app.relay_hosts SET last_login_at = $3 WHERE host_id IN (SELECT host_id FROM opened)
)
SELECT host_id FROM opened`, id.String(), passkey, at, ends)
}

func (d *DB) FailHostSession(ctx context.Context, id uuid.UUID, failure string) error {
	return d.oneRow(ctx, `
UPDATE app.host_sessions SET state = 'failed', failure = $2 WHERE id = $1::uuid AND state = 'opening'`, id.String(), failure)
}

func (d *DB) EndHostSession(ctx context.Context, id uuid.UUID, by *uuid.UUID, why string, at time.Time) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `
UPDATE app.host_sessions SET state = 'ended', ended_at = $2, ended_by = $3::uuid, end_reason = $4
WHERE id = $1::uuid AND state IN ('opening', 'open')`, id.String(), at, optUUID(by), why)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	if err := exec(ctx, tx, `
UPDATE app.host_session_commands SET state = 'unknown', finished_at = $2, changed_at = $2 WHERE session_id = $1::uuid AND state = 'running'`, id.String(), at); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) AddHostCommand(ctx context.Context, sessionID uuid.UUID, command string, seconds, most int, at time.Time) (int, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return 0, mapErr(err)
	}
	defer tx.Rollback(ctx)
	// The row lock keeps the end of the session out until the command is in.
	var state string
	if err := tx.QueryRow(ctx, `SELECT state FROM app.host_sessions WHERE id = $1::uuid FOR UPDATE`, sessionID.String()).Scan(&state); err != nil {
		return 0, mapErr(err)
	}
	if state != store.HostSessionOpen {
		return 0, store.ErrState
	}
	var last int
	if err := tx.QueryRow(ctx, `SELECT COALESCE(max(number), 0) FROM app.host_session_commands WHERE session_id = $1::uuid`, sessionID.String()).Scan(&last); err != nil {
		return 0, mapErr(err)
	}
	if last >= most {
		return 0, store.ErrTooManyHostCommands
	}
	if err := exec(ctx, tx, `
INSERT INTO app.host_session_commands (session_id, number, command, seconds, started_at, changed_at) VALUES ($1::uuid, $2, $3, $4, $5, $5)`,
		sessionID.String(), last+1, command, seconds, at); err != nil {
		return 0, mapErr(err)
	}
	return last + 1, mapErr(tx.Commit(ctx))
}

func (d *DB) SetHostCommandOutput(ctx context.Context, sessionID uuid.UUID, number int, stdout, stderr store.HostOutput, at time.Time) error {
	return d.oneRow(ctx, `
UPDATE app.host_session_commands SET stdout = $3, stdout_tail = $4, stdout_cut = $5, stderr = $6, stderr_tail = $7, stderr_cut = $8, changed_at = $9
WHERE session_id = $1::uuid AND number = $2 AND state = 'running'`,
		sessionID.String(), number, stdout.Head, stdout.Tail, stdout.Cut, stderr.Head, stderr.Tail, stderr.Cut, at)
}

func (d *DB) FinishHostCommand(ctx context.Context, sessionID uuid.UUID, in store.HostCommand) error {
	return d.oneRow(ctx, `
UPDATE app.host_session_commands SET stdout = $3, stdout_tail = $4, stdout_cut = $5, stderr = $6, stderr_tail = $7, stderr_cut = $8,
    state = $9, exit_code = $10, finished_at = $11, changed_at = $11
WHERE session_id = $1::uuid AND number = $2 AND state = 'running'`,
		sessionID.String(), in.Number, in.Stdout.Head, in.Stdout.Tail, in.Stdout.Cut, in.Stderr.Head, in.Stderr.Tail, in.Stderr.Cut,
		in.State, in.Exit, in.FinishedAt)
}

const hostCommandColumns = `c.number, c.command, c.seconds, c.state, c.exit_code, c.stdout, c.stdout_tail, c.stdout_cut, c.stderr, c.stderr_tail, c.stderr_cut, c.started_at, c.changed_at, c.finished_at`

func hostCommandFields(c *store.HostCommand) []any {
	return []any{&c.Number, &c.Command, &c.Seconds, &c.State, &c.Exit, &c.Stdout.Head, &c.Stdout.Tail, &c.Stdout.Cut,
		&c.Stderr.Head, &c.Stderr.Tail, &c.Stderr.Cut, &c.StartedAt, &c.ChangedAt, &c.FinishedAt}
}

func (d *DB) GetHostCommand(ctx context.Context, sessionID uuid.UUID, number int) (store.HostCommand, error) {
	var c store.HostCommand
	return c, mapErr(d.pool.QueryRow(ctx, `
SELECT `+hostCommandColumns+` FROM app.host_session_commands c
WHERE c.session_id = $1::uuid AND ($2 = 0 OR c.number = $2) ORDER BY c.number DESC LIMIT 1`, sessionID.String(), number).Scan(hostCommandFields(&c)...))
}

func (d *DB) ListHostCommands(ctx context.Context, sessionID uuid.UUID, since time.Time, maxBytes int) ([]store.HostCommand, bool, error) {
	total := 0
	// The sizes choose the rows first, so only the texts of the answer are read.
	list, err := collect(ctx, d.pool, func(row pgx.Row) (store.HostCommand, error) {
		var c store.HostCommand
		return c, mapErr(row.Scan(append(hostCommandFields(&c), &total)...))
	}, `
WITH sized AS (
    SELECT number, row_number() OVER w AS place, count(*) OVER () AS total,
        sum(octet_length(command) + octet_length(stdout) + octet_length(stdout_tail) + octet_length(stderr) + octet_length(stderr_tail)) OVER w AS size
    FROM app.host_session_commands WHERE session_id = $1::uuid AND changed_at >= $2
    WINDOW w AS (ORDER BY changed_at, number ROWS UNBOUNDED PRECEDING)
)
SELECT `+hostCommandColumns+`, s.total FROM sized s JOIN app.host_session_commands c ON c.session_id = $1::uuid AND c.number = s.number
WHERE s.place <= 2 OR s.size <= $3 ORDER BY s.place`, sessionID.String(), since, maxBytes)
	return list, len(list) < total, err
}

func (d *DB) ForgetHostCommands(ctx context.Context, before time.Time) error {
	return mapErr(exec(ctx, d.pool, `
UPDATE app.host_session_commands SET command = '', stdout = '', stdout_tail = '', stderr = '', stderr_tail = ''
WHERE started_at < $1 AND command <> '' AND state <> 'running'`, before))
}
