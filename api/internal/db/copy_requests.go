package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Copy requests (api-v1 v1.90, migration 0054). The table has no value
// column: an approval writes the values into app.env_values in the same
// transaction, with statements that cannot replace a saved value.

// copyRequestTable is the shared request SQL for this table. Its subject
// (both sets) is matched by CreateCopyRequest itself, since the table has
// two project columns.
var copyRequestTable = requestTable{name: "app.env_copy_requests", lockPrefix: "env_copy_requests:"}

const copyRequestSelect = `
SELECT r.user_id, r.to_project_id, r.to_set, r.from_project_id, r.from_set, r.keys,
       r.reason, r.state, r.created_at, r.expires_at, r.done_at
FROM app.env_copy_requests r
JOIN app.projects f ON f.id = r.from_project_id AND f.deleted_at IS NULL
JOIN app.projects t ON t.id = r.to_project_id AND t.deleted_at IS NULL
WHERE r.id_hash = $1`

func (d *DB) CreateCopyRequest(ctx context.Context, hash []byte, in store.CopyRequest) error {
	if !catalog.ValidName(in.Set) || !catalog.ValidName(in.FromSet) {
		return store.ErrInvalid
	}
	keys, err := json.Marshal(in.Keys)
	if err != nil {
		return store.ErrInvalid
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := copyRequestTable.lockCreates(ctx, tx, in.UserID); err != nil {
		return err
	}
	// The sets before any request row, the order an approval takes.
	if err := lockCopySets(ctx, tx, in); err != nil {
		return err
	}
	if err := copyProjectsOK(ctx, tx, in); err != nil {
		return err
	}
	if err := copyRequestTable.prune(ctx, tx, in.CreatedAt); err != nil {
		return err
	}
	// One open request per user and pair of sets: the earlier one expires now.
	if err := exec(ctx, tx, `
UPDATE app.env_copy_requests SET expires_at = $6
WHERE user_id = $1::uuid AND from_project_id = $2::uuid AND from_set = $3
  AND to_project_id = $4::uuid AND to_set = $5
  AND state = 'pending' AND expires_at > $6`,
		in.UserID.String(), in.FromProjectID.String(), in.FromSet, in.ProjectID.String(), in.Set, in.CreatedAt); err != nil {
		return mapErr(err)
	}
	open, err := copyRequestTable.openCount(ctx, tx, in.UserID, in.CreatedAt)
	if err != nil {
		return err
	}
	if open >= store.MaxOpenRequests {
		return store.ErrTooManyCopyRequests
	}
	if err := exec(ctx, tx, `
INSERT INTO app.env_copy_requests (id_hash, user_id, from_project_id, from_set, to_project_id, to_set,
                                   keys, reason, state, created_at, expires_at)
VALUES ($1, $2::uuid, $3::uuid, $4, $5::uuid, $6, $7, $8, 'pending', $9, $10)
`, hash, in.UserID.String(), in.FromProjectID.String(), in.FromSet, in.ProjectID.String(), in.Set,
		keys, in.Reason, in.CreatedAt, in.ExpiresAt); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) GetCopyRequest(ctx context.Context, hash []byte) (store.CopyRequest, error) {
	return scanCopyRequest(d.pool.QueryRow(ctx, copyRequestSelect, hash))
}

func (d *DB) ApproveCopyRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time, to []string, seal store.EnvCopySealer) (store.CopyRequest, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return store.CopyRequest{}, mapErr(err)
	}
	defer tx.Rollback(ctx)
	req, err := lockCopyRequest(ctx, tx, hash, userID, at)
	if err != nil {
		return store.CopyRequest{}, err
	}
	final, ticked, err := store.TickedCopies(req.Keys, to)
	if err != nil {
		return store.CopyRequest{}, err
	}
	if err := copyProjectsOK(ctx, tx, req); err != nil {
		return store.CopyRequest{}, err
	}
	// lockCopyRequest holds both set rows, which every value write takes first.
	source, err := envMaterialRows(ctx, tx, req.FromProjectID, req.FromSet, "")
	if err != nil {
		return store.CopyRequest{}, err
	}
	target, err := envMaterialRows(ctx, tx, req.ProjectID, req.Set, "")
	if err != nil {
		return store.CopyRequest{}, err
	}
	checks := store.CheckCopy(ticked, source, target)
	if err := store.BlockedCopies(checks); err != nil {
		return store.CopyRequest{}, err
	}
	for _, c := range checks {
		value, err := seal(c)
		if err != nil {
			return store.CopyRequest{}, err
		}
		written, err := addCopiedValue(ctx, tx, req, c, value)
		if err != nil {
			return store.CopyRequest{}, err
		}
		if !written {
			c.Why = store.CopyTargetHasValue
			return store.CopyRequest{}, store.BlockedCopies([]store.CopyCheck{c})
		}
	}
	if err := exec(ctx, tx, `
UPDATE app.env_sets SET updated_at = $3, updated_by = $4::uuid
WHERE project_id = $1::uuid AND name = $2
`, req.ProjectID.String(), req.Set, at, userID.String()); err != nil {
		return store.CopyRequest{}, mapErr(err)
	}
	if err := d.rehashTx(ctx, tx, req.ProjectID, req.Set, at); err != nil {
		return store.CopyRequest{}, err
	}
	raw, err := json.Marshal(final)
	if err != nil {
		return store.CopyRequest{}, store.ErrInvalid
	}
	if err := exec(ctx, tx, `
UPDATE app.env_copy_requests SET state = 'approved', done_at = $2, keys = $3 WHERE id_hash = $1
`, hash, at, raw); err != nil {
		return store.CopyRequest{}, mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return store.CopyRequest{}, mapErr(err)
	}
	req.State, req.DoneAt, req.Keys = store.RequestApproved, &at, final
	return req, nil
}

func (d *DB) DeclineCopyRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if _, err := lockCopyRequest(ctx, tx, hash, userID, at); err != nil {
		return err
	}
	if err := exec(ctx, tx, `
UPDATE app.env_copy_requests SET state = 'declined', done_at = $2 WHERE id_hash = $1
`, hash, at); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

// addCopiedValue writes one target key and reports whether it did. It adds
// an absent key or fills a needs_value placeholder and can do nothing else:
// a key with a saved value matches neither statement. It never uses
// upsertEnvValue, which replaces.
func addCopiedValue(ctx context.Context, tx pgx.Tx, req store.CopyRequest, c store.CopyCheck, v store.EnvSecret) (bool, error) {
	var (
		plain             *string
		nonce, ciphertext []byte
		version           *int
	)
	if c.Secret {
		nonce, ciphertext, version = v.Nonce, v.Ciphertext, &v.KeyVersion
	} else {
		plain = &v.Plain
	}
	sql := `
INSERT INTO app.env_values (project_id, set_name, key, is_secret, value, nonce, ciphertext, key_version, reveal_pending, needs_value, generated)
VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, false, false, false)
ON CONFLICT (project_id, set_name, key) DO NOTHING`
	if c.Exists {
		sql = `
UPDATE app.env_values
SET is_secret = $4, value = $5, nonce = $6, ciphertext = $7, key_version = $8,
    reveal_pending = false, needs_value = false, generated = false
WHERE project_id = $1::uuid AND set_name = $2 AND key = $3 AND needs_value`
	}
	tag, err := tx.Exec(ctx, sql, req.ProjectID.String(), req.Set, c.To, c.Secret, plain, nonce, ciphertext, version)
	if err != nil {
		return false, mapErr(err)
	}
	return tag.RowsAffected() == 1, nil
}

// lockCopyRequest locks a request of userID that can still be answered,
// after both set rows: the order a set delete takes (the set, then the
// cascade to its requests). The request is read again under its lock.
func lockCopyRequest(ctx context.Context, tx pgx.Tx, hash []byte, userID uuid.UUID, at time.Time) (store.CopyRequest, error) {
	first, err := scanCopyRequest(tx.QueryRow(ctx, copyRequestSelect, hash))
	if err != nil {
		return store.CopyRequest{}, err
	}
	if first.UserID != userID {
		return store.CopyRequest{}, store.ErrNotFound
	}
	if err := lockCopySets(ctx, tx, first); err != nil {
		return store.CopyRequest{}, err
	}
	req, err := scanCopyRequest(tx.QueryRow(ctx, copyRequestSelect+`
FOR UPDATE OF r`, hash))
	if err != nil {
		return store.CopyRequest{}, err
	}
	if err := req.OpenErr(at); err != nil {
		return store.CopyRequest{}, err
	}
	return req, nil
}

// lockCopySets locks both set rows, always the lower project id first, so
// two copies in opposite directions wait instead of deadlocking.
func lockCopySets(ctx context.Context, tx pgx.Tx, req store.CopyRequest) error {
	type side struct {
		project uuid.UUID
		set     string
	}
	a, b := side{req.FromProjectID, req.FromSet}, side{req.ProjectID, req.Set}
	if b.project.String() < a.project.String() {
		a, b = b, a
	}
	if err := lockEnvSet(ctx, tx, a.project, a.set); err != nil {
		return err
	}
	return lockEnvSet(ctx, tx, b.project, b.set)
}

// copyProjectsOK is ErrNotFound unless both projects are live, and
// ErrCopyOrgs unless they are in one organization.
func copyProjectsOK(ctx context.Context, tx pgx.Tx, req store.CopyRequest) error {
	var live, orgs int
	if err := tx.QueryRow(ctx, `
SELECT count(*), count(DISTINCT org_id) FROM app.projects
WHERE id IN ($1::uuid, $2::uuid) AND deleted_at IS NULL
`, req.FromProjectID.String(), req.ProjectID.String()).Scan(&live, &orgs); err != nil {
		return mapErr(err)
	}
	if live != 2 {
		return store.ErrNotFound
	}
	if orgs != 1 {
		return store.ErrCopyOrgs
	}
	return nil
}

func scanCopyRequest(row pgx.Row) (store.CopyRequest, error) {
	var v store.CopyRequest
	var keys []byte
	err := row.Scan(&v.UserID, &v.ProjectID, &v.Set, &v.FromProjectID, &v.FromSet, &keys,
		&v.Reason, &v.State, &v.CreatedAt, &v.ExpiresAt, &v.DoneAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.CopyRequest{}, store.ErrNotFound
	}
	if err != nil {
		return store.CopyRequest{}, mapErr(err)
	}
	if err := json.Unmarshal(keys, &v.Keys); err != nil {
		return store.CopyRequest{}, store.ErrInvalid
	}
	return v, nil
}
