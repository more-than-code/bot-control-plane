package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// api-v1 v1.70: enrol requests (spec docs/spec-host-enroll-approve.md).

const enrollCols = `id::text, secret_hash, user_code, hostname, os, arch, agent_version, always_on, remote_addr,
       created_at, expires_at, status, decided_by::text, decided_at, org_id::text, name,
       grant_project_id::text, grant_level, host_id::text`

func scanEnrollRequest(row pgx.Row) (store.EnrollRequest, error) {
	var r store.EnrollRequest
	var id string
	var decidedBy, orgID, grantProject, grantLevel, hostID *string
	err := row.Scan(&id, &r.Hash, &r.UserCode, &r.Hostname, &r.OS, &r.Arch, &r.AgentVersion, &r.AlwaysOn, &r.RemoteAddr,
		&r.CreatedAt, &r.ExpiresAt, &r.Status, &decidedBy, &r.DecidedAt, &orgID, &r.Name,
		&grantProject, &grantLevel, &hostID)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.EnrollRequest{}, store.ErrNotFound
	}
	if err != nil {
		return store.EnrollRequest{}, mapErr(err)
	}
	if r.ID, err = parseID(id); err != nil {
		return store.EnrollRequest{}, err
	}
	if r.DecidedBy, err = parseOptID(decidedBy); err != nil {
		return store.EnrollRequest{}, err
	}
	if r.OrgID, err = parseOptID(orgID); err != nil {
		return store.EnrollRequest{}, err
	}
	if r.HostID, err = parseOptID(hostID); err != nil {
		return store.EnrollRequest{}, err
	}
	if grantProject != nil && grantLevel != nil {
		pid, err := parseID(*grantProject)
		if err != nil {
			return store.EnrollRequest{}, err
		}
		r.Grant = &store.TokenGrant{ProjectID: pid, Level: *grantLevel}
	}
	return r, nil
}

func (d *DB) OpenEnrollRequest(ctx context.Context, in store.EnrollRequest) (store.EnrollRequest, bool, error) {
	r, err := scanEnrollRequest(d.pool.QueryRow(ctx, `SELECT `+enrollCols+` FROM app.enroll_requests WHERE secret_hash = $1`, in.Hash))
	if err == nil {
		return r, false, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return store.EnrollRequest{}, false, err
	}
	tag, err := d.pool.Exec(ctx, `
INSERT INTO app.enroll_requests (
    id, secret_hash, user_code, hostname, os, arch, agent_version, always_on, remote_addr,
    created_at, expires_at, status
) VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'pending')
ON CONFLICT (secret_hash) DO NOTHING
`, in.ID.String(), in.Hash, in.UserCode, in.Hostname, in.OS, in.Arch, in.AgentVersion, in.AlwaysOn, in.RemoteAddr,
		in.CreatedAt, in.ExpiresAt)
	if err != nil {
		if isUnique(err) {
			return store.EnrollRequest{}, false, store.ErrConflict
		}
		return store.EnrollRequest{}, false, mapErr(err)
	}
	// A racing open with the same secret won: return its row.
	r, err = scanEnrollRequest(d.pool.QueryRow(ctx, `SELECT `+enrollCols+` FROM app.enroll_requests WHERE secret_hash = $1`, in.Hash))
	if err != nil {
		return store.EnrollRequest{}, false, err
	}
	return r, tag.RowsAffected() == 1, nil
}

// CountEnrollRequests groups addresses in Go (store.EnrollRateGroup), so
// remote_addr stays the text the approval page shows. The rows created in
// the window are few: new requests stop at enrollMaxPending pending.
func (d *DB) CountEnrollRequests(ctx context.Context, addr string, since, now time.Time) (int, int, error) {
	var pending int
	if err := d.pool.QueryRow(ctx, `
SELECT count(*) FROM app.enroll_requests WHERE status = 'pending' AND expires_at > $1
`, now).Scan(&pending); err != nil {
		return 0, 0, mapErr(err)
	}
	rows, err := d.pool.Query(ctx, `SELECT remote_addr FROM app.enroll_requests WHERE created_at >= $1`, since)
	if err != nil {
		return 0, 0, mapErr(err)
	}
	defer rows.Close()
	group := store.EnrollRateGroup(addr)
	fromAddr := 0
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return 0, 0, mapErr(err)
		}
		if store.EnrollRateGroup(a) == group {
			fromAddr++
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, mapErr(err)
	}
	return fromAddr, pending, nil
}

func (d *DB) EnrollRequestByHash(ctx context.Context, hash []byte) (store.EnrollRequest, error) {
	return scanEnrollRequest(d.pool.QueryRow(ctx, `SELECT `+enrollCols+` FROM app.enroll_requests WHERE secret_hash = $1`, hash))
}

func (d *DB) EnrollRequestByCode(ctx context.Context, code string) (store.EnrollRequest, error) {
	return scanEnrollRequest(d.pool.QueryRow(ctx, `SELECT `+enrollCols+` FROM app.enroll_requests WHERE user_code = $1`, code))
}

// decideEnrollRequest locks a request by code and checks it is pending and
// unexpired at at.
func decideEnrollRequest(ctx context.Context, tx pgx.Tx, code string, at time.Time) (store.EnrollRequest, error) {
	r, err := scanEnrollRequest(tx.QueryRow(ctx, `SELECT `+enrollCols+` FROM app.enroll_requests WHERE user_code = $1 FOR UPDATE`, code))
	if err != nil {
		return store.EnrollRequest{}, err
	}
	if store.EnrollRequestStatus(r, at) != store.EnrollPending {
		return store.EnrollRequest{}, store.ErrState
	}
	return r, nil
}

// checkEnrollGrant is ErrNotFound for a grant whose project is not a live
// project of the org.
func checkEnrollGrant(ctx context.Context, tx pgx.Tx, in store.EnrollApproval) error {
	if in.Grant == nil {
		return nil
	}
	var live bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM app.projects WHERE id = $1::uuid AND org_id = $2::uuid AND deleted_at IS NULL)
`, in.Grant.ProjectID.String(), in.OrgID.String()).Scan(&live); err != nil {
		return mapErr(err)
	}
	if !live {
		return store.ErrNotFound
	}
	return nil
}

// writeEnrollApproval stores the approval on a request the caller locked and
// checked to be pending.
func writeEnrollApproval(ctx context.Context, tx pgx.Tx, id uuid.UUID, in store.EnrollApproval, at time.Time) error {
	project, level := grantColumns(in.Grant)
	return mapErr(exec(ctx, tx, `
UPDATE app.enroll_requests
SET status = 'approved', decided_by = $2::uuid, decided_at = $3, org_id = $4::uuid, name = $5,
    grant_project_id = $6::uuid, grant_level = $7
WHERE id = $1::uuid
`, id.String(), in.By.String(), at, in.OrgID.String(), in.Name, project, level))
}

func (d *DB) ApproveEnrollRequest(ctx context.Context, code string, in store.EnrollApproval, at time.Time) (store.EnrollRequest, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return store.EnrollRequest{}, mapErr(err)
	}
	defer tx.Rollback(ctx)
	r, err := decideEnrollRequest(ctx, tx, code, at)
	if err != nil {
		return store.EnrollRequest{}, err
	}
	if err := checkEnrollGrant(ctx, tx, in); err != nil {
		return store.EnrollRequest{}, err
	}
	if err := writeEnrollApproval(ctx, tx, r.ID, in, at); err != nil {
		return store.EnrollRequest{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return store.EnrollRequest{}, mapErr(err)
	}
	by, org := in.By, in.OrgID
	r.Status = store.EnrollApproved
	r.DecidedBy, r.DecidedAt = &by, &at
	r.OrgID, r.Name, r.Grant = &org, in.Name, in.Grant
	return r, nil
}

func (d *DB) DenyEnrollRequest(ctx context.Context, code string, by uuid.UUID, at time.Time) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	r, err := decideEnrollRequest(ctx, tx, code, at)
	if err != nil {
		return err
	}
	if err := exec(ctx, tx, `
UPDATE app.enroll_requests SET status = 'denied', decided_by = $2::uuid, decided_at = $3 WHERE id = $1::uuid
`, r.ID.String(), by.String(), at); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) ConsumeEnrollRequest(ctx context.Context, hash []byte, in store.EnrollInput, credentialID uuid.UUID, credentialHash []byte, at time.Time) (store.Host, store.EnrollRequest, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return store.Host{}, store.EnrollRequest{}, mapErr(err)
	}
	defer tx.Rollback(ctx)
	r, err := scanEnrollRequest(tx.QueryRow(ctx, `SELECT `+enrollCols+` FROM app.enroll_requests WHERE secret_hash = $1 FOR UPDATE`, hash))
	if errors.Is(err, store.ErrNotFound) {
		secret.Equal(hash, missHash)
		return store.Host{}, store.EnrollRequest{}, store.ErrUnauthorized
	}
	if err != nil {
		return store.Host{}, store.EnrollRequest{}, err
	}
	if !secret.Equal(hash, r.Hash) || store.EnrollRequestStatus(r, at) != store.EnrollApproved || r.OrgID == nil || r.DecidedBy == nil {
		return store.Host{}, store.EnrollRequest{}, store.ErrUnauthorized
	}
	in.Name = r.Hostname
	if r.Name != nil && *r.Name != "" {
		in.Name = *r.Name
	}
	host, err := enrolHost(ctx, tx, *r.OrgID, r.DecidedBy.String(), in, r.Grant, credentialID, credentialHash, at)
	if err != nil {
		return store.Host{}, store.EnrollRequest{}, err
	}
	if err := exec(ctx, tx, `
UPDATE app.enroll_requests SET status = 'consumed', host_id = $2::uuid WHERE id = $1::uuid
`, r.ID.String(), host.ID.String()); err != nil {
		return store.Host{}, store.EnrollRequest{}, mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return store.Host{}, store.EnrollRequest{}, mapErr(err)
	}
	hostID := host.ID
	r.Status = store.EnrollConsumed
	r.HostID = &hostID
	return host, r, nil
}

func (d *DB) DeleteOldEnrollRequests(ctx context.Context, before time.Time) error {
	_, err := d.pool.Exec(ctx, `
DELETE FROM app.enroll_requests
WHERE (status IN ('pending', 'approved') AND expires_at < $1::timestamptz - interval '5 minutes')
   OR (status IN ('denied', 'consumed') AND coalesce(decided_at, created_at) < $1::timestamptz)
`, before)
	return mapErr(err)
}
