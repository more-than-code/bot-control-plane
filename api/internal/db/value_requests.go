package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Value requests (api-v1 v1.28). The table has no value column; a fill
// writes the value into app.env_values in the same transaction.

// valueRequestQuery reads one request by its hash, with the name of the entry
// it is for.
const valueRequestQuery = `
SELECT r.user_id, r.project_id, coalesce(r.set_name, ''), r.key, r.reason, r.state, r.created_at, r.expires_at, r.done_at,
       r.generate_kind, r.generate_length, r.plain, r.entry_id, coalesce(e.name, '')
FROM app.env_value_requests r
JOIN app.projects p ON p.id = r.project_id
LEFT JOIN app.catalog_entries e ON e.id = r.entry_id
WHERE r.id_hash = $1 AND p.deleted_at IS NULL
`

func (d *DB) CreateValueRequest(ctx context.Context, hash []byte, in store.ValueRequest) error {
	forEntry := in.EntryID != uuid.Nil
	if forEntry && (!in.Plain || in.Set != "") || !forEntry && !catalog.ValidEnvSetName(in.Set) || in.Plain && in.Generate != nil {
		return store.ErrInvalid
	}
	if err := catalog.ValidateEnvKey(in.Key); err != nil {
		return store.ErrInvalid
	}
	var genKind *string
	var genLength *int
	if in.Generate != nil {
		if in.Generate.Validate() != nil {
			return store.ErrInvalid
		}
		genKind, genLength = &in.Generate.Kind, in.Generate.Length
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := valueRequestTable.lockCreates(ctx, tx, in.UserID); err != nil {
		return err
	}
	if err := requireLiveProject(ctx, tx, in.ProjectID); err != nil {
		return err
	}
	// The set or entry row is locked so a fill or delete of it waits.
	var set, entry any
	if forEntry {
		entry = in.EntryID
		kind, _, _, err := lockRequestEntry(ctx, tx, in.ProjectID, in.EntryID)
		if err != nil {
			return err
		}
		if kind != "image" {
			return store.ErrInvalid
		}
		if err := entryKeyNotSecret(ctx, tx, in.EntryID, in.Key); err != nil {
			return err
		}
	} else {
		set = in.Set
		if err := lockEnvSet(ctx, tx, in.ProjectID, in.Set); err != nil {
			return err
		}
		if _, err := keyOpenRow(ctx, tx, in.ProjectID, in.Set, in.Key, in.Plain); err != nil {
			return err
		}
	}
	// After that lock (the order fill takes): the 7-day cleanup (api-v1
	// v1.28 item 7), the replace of this user's open request for the key
	// (rev 3), and the open limit.
	if err := valueRequestTable.openSlot(ctx, tx, in.RequestMeta, store.ErrTooManyRequests, set, entry, in.Key); err != nil {
		return err
	}
	if err := exec(ctx, tx, `
INSERT INTO app.env_value_requests (id_hash, user_id, project_id, set_name, key, reason, state, created_at, expires_at, generate_kind, generate_length, plain, entry_id)
VALUES ($1, $2::uuid, $3::uuid, $4, $5, $6, 'pending', $7, $8, $9, $10, $11, $12)
`, hash, in.UserID.String(), in.ProjectID.String(), set, in.Key, in.Reason, in.CreatedAt, in.ExpiresAt, genKind, genLength, in.Plain, entry); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) GetValueRequest(ctx context.Context, hash []byte) (store.ValueRequest, error) {
	return scanValueRequest(d.pool.QueryRow(ctx, valueRequestQuery, hash))
}

func (d *DB) FillValueRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time, in store.EnvKeyPut) (store.EnvKey, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return store.EnvKey{}, mapErr(err)
	}
	defer tx.Rollback(ctx)
	req, err := lockValueRequest(ctx, tx, hash, userID, at)
	if err != nil {
		return store.EnvKey{}, err
	}
	if in.Key != req.Key || req.EntryID != uuid.Nil || in.PlainWrite() != req.Plain {
		return store.EnvKey{}, store.ErrInvalid
	}
	// lockValueRequest holds the set row's lock.
	exists, err := keyOpenRow(ctx, tx, req.ProjectID, req.Set, req.Key, req.Plain)
	if err != nil {
		return store.EnvKey{}, err
	}
	// A key that is not a placeholder gets a new value: a secret is rotated
	// (v1.33 item 3), a plain value is replaced (v1.128).
	replaced := false
	if exists {
		if err := tx.QueryRow(ctx, `
SELECT NOT needs_value FROM app.env_values
WHERE project_id = $1::uuid AND set_name = $2 AND key = $3
`, req.ProjectID.String(), req.Set, req.Key).Scan(&replaced); err != nil {
			return store.EnvKey{}, mapErr(err)
		}
	}
	// Written secret, whatever a placeholder was (plain to secret is the
	// allowed direction), unless the request is a plain one; upsertEnvValue
	// sets every v1.27 flag.
	if req.Plain {
		err = upsertEnvValue(ctx, tx, req.ProjectID, req.Set, req.Key, false, in.Plain, nil, nil, 0, !exists, false)
	} else {
		err = upsertEnvValue(ctx, tx, req.ProjectID, req.Set, req.Key, true, "", in.Nonce, in.Ciphertext, in.KeyVersion, !exists, in.Generated)
	}
	if err != nil {
		return store.EnvKey{}, err
	}
	pid := req.ProjectID.String()
	if err := exec(ctx, tx, `
UPDATE app.env_sets SET updated_at = $3, updated_by = $4::uuid
WHERE project_id = $1::uuid AND name = $2
`, pid, req.Set, at, userID.String()); err != nil {
		return store.EnvKey{}, mapErr(err)
	}
	if err := d.rehashTx(ctx, tx, req.ProjectID, req.Set, at); err != nil {
		return store.EnvKey{}, err
	}
	if err := exec(ctx, tx, `
UPDATE app.env_value_requests SET state = 'filled', done_at = $2 WHERE id_hash = $1
`, hash, at); err != nil {
		return store.EnvKey{}, mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return store.EnvKey{}, mapErr(err)
	}
	if req.Plain {
		return store.EnvKey{Key: req.Key, Replaced: replaced}, nil
	}
	return store.EnvKey{Key: req.Key, IsSecret: true, RevealPending: in.Generated, Generated: in.Generated, Replaced: replaced}, nil
}

func (d *DB) FillEntryValueRequest(ctx context.Context, hash []byte, userID uuid.UUID, base string, in store.CatalogWrite) (string, store.CatalogEntry, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return "", store.CatalogEntry{}, mapErr(err)
	}
	defer tx.Rollback(ctx)
	req, err := lockValueRequest(ctx, tx, hash, userID, in.At)
	if err != nil {
		return "", store.CatalogEntry{}, err
	}
	if req.EntryID == uuid.Nil || in.Kind != "image" {
		return "", store.CatalogEntry{}, store.ErrInvalid
	}
	// lockValueRequest holds the entry row's lock.
	kind, name, current, err := lockRequestEntry(ctx, tx, req.ProjectID, req.EntryID)
	if err != nil {
		return "", store.CatalogEntry{}, err
	}
	if kind != "image" || name != in.Name {
		return "", store.CatalogEntry{}, store.ErrInvalid
	}
	if current != base {
		return "", store.CatalogEntry{}, store.ErrConflict
	}
	if err := entryKeyNotSecret(ctx, tx, req.EntryID, req.Key); err != nil {
		return "", store.CatalogEntry{}, err
	}
	old, entry, err := replaceCatalogEntry(ctx, tx, req.ProjectID, name, in)
	if err != nil {
		return "", store.CatalogEntry{}, err
	}
	if err := exec(ctx, tx, `
UPDATE app.env_value_requests SET state = 'filled', done_at = $2 WHERE id_hash = $1
`, hash, in.At); err != nil {
		return "", store.CatalogEntry{}, mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", store.CatalogEntry{}, mapErr(err)
	}
	return old, entry, nil
}

func (d *DB) DeclineValueRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if _, err := lockValueRequest(ctx, tx, hash, userID, at); err != nil {
		return err
	}
	if err := exec(ctx, tx, `
UPDATE app.env_value_requests SET state = 'declined', done_at = $2 WHERE id_hash = $1
`, hash, at); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

// lockValueRequest locks a request row of userID that can still be filled
// or declined: pending, unexpired, of a live project. It locks the set or
// entry row before the request row, the order a delete of either takes (the
// set or entry, then the cascade to its requests), so a fill racing a delete
// waits instead of deadlocking. The request is read again under its lock.
func lockValueRequest(ctx context.Context, tx pgx.Tx, hash []byte, userID uuid.UUID, at time.Time) (store.ValueRequest, error) {
	first, err := scanValueRequest(tx.QueryRow(ctx, valueRequestQuery, hash))
	if err != nil {
		return store.ValueRequest{}, err
	}
	if first.UserID != userID {
		return store.ValueRequest{}, store.ErrNotFound
	}
	if first.EntryID != uuid.Nil {
		if _, _, _, err := lockRequestEntry(ctx, tx, first.ProjectID, first.EntryID); err != nil {
			return store.ValueRequest{}, err
		}
	} else if err := lockEnvSet(ctx, tx, first.ProjectID, first.Set); err != nil {
		return store.ValueRequest{}, err
	}
	req, err := scanValueRequest(tx.QueryRow(ctx, valueRequestQuery+`FOR UPDATE OF r`, hash))
	if err != nil {
		return store.ValueRequest{}, err
	}
	if req.UserID != userID {
		return store.ValueRequest{}, store.ErrNotFound
	}
	if err := req.OpenErr(at); err != nil {
		return store.ValueRequest{}, err
	}
	return req, nil
}

func scanValueRequest(row pgx.Row) (store.ValueRequest, error) {
	var v store.ValueRequest
	var genKind *string
	var genLength *int
	var entryID *uuid.UUID
	err := row.Scan(&v.UserID, &v.ProjectID, &v.Set, &v.Key, &v.Reason, &v.State, &v.CreatedAt, &v.ExpiresAt, &v.DoneAt, &genKind, &genLength, &v.Plain, &entryID, &v.Entry)
	if err == nil && genKind != nil {
		v.Generate = &catalog.Generate{Kind: *genKind, Length: genLength}
	}
	if err == nil && entryID != nil {
		v.EntryID = *entryID
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ValueRequest{}, store.ErrNotFound
	}
	if err != nil {
		return store.ValueRequest{}, mapErr(err)
	}
	return v, nil
}

// keyOpenRow locks the key's row and reports whether it exists. A plain key
// with a value is ErrKeyExists; a secret key with a value may be replaced
// (api-v1 v1.33 item 3, a rotation). For a plain request (v1.128) it is the
// other way round: a plain value may be replaced and a secret key, a
// placeholder included, is ErrKeySecret.
func keyOpenRow(ctx context.Context, tx pgx.Tx, projectID uuid.UUID, set, key string, plain bool) (bool, error) {
	var needs, secret bool
	err := tx.QueryRow(ctx, `
SELECT needs_value, is_secret FROM app.env_values
WHERE project_id = $1::uuid AND set_name = $2 AND key = $3
FOR UPDATE
`, projectID.String(), set, key).Scan(&needs, &secret)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, mapErr(err)
	}
	if plain && secret {
		return true, store.ErrKeySecret
	}
	if !plain && !needs && !secret {
		return true, store.ErrKeyExists
	}
	return true, nil
}

// entryKeyNotSecret is ErrKeySecret when a set in the entry's env_sets holds
// key as a secret, a placeholder included: a plain value in the entry's own
// env would take its place (api-v1 v1.128 rule 2).
func entryKeyNotSecret(ctx context.Context, tx pgx.Tx, entryID uuid.UUID, key string) error {
	var secret bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (
  SELECT 1 FROM app.catalog_entries e
  JOIN app.env_values v ON v.project_id = e.project_id AND v.key = $2 AND v.is_secret
  WHERE e.id = $1::uuid AND COALESCE(e.spec->'env_sets', '[]'::jsonb) ? v.set_name
)
`, entryID.String(), key).Scan(&secret); err != nil {
		return mapErr(err)
	}
	if secret {
		return store.ErrKeySecret
	}
	return nil
}

// lockRequestEntry locks an entry a value request is for and returns its
// kind, name and spec_hash.
func lockRequestEntry(ctx context.Context, tx pgx.Tx, projectID, entryID uuid.UUID) (kind, name, hash string, err error) {
	err = tx.QueryRow(ctx, `
SELECT kind, name, spec_hash FROM app.catalog_entries
WHERE id = $1::uuid AND project_id = $2::uuid
FOR UPDATE
`, entryID.String(), projectID.String()).Scan(&kind, &name, &hash)
	return kind, name, hash, mapErr(err)
}

// requireLiveProject is ErrNotFound for a missing or deleted project.
func requireLiveProject(ctx context.Context, tx pgx.Tx, projectID uuid.UUID) error {
	var alive bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM app.projects WHERE id = $1::uuid AND deleted_at IS NULL)
`, projectID.String()).Scan(&alive); err != nil {
		return mapErr(err)
	}
	if !alive {
		return store.ErrNotFound
	}
	return nil
}
