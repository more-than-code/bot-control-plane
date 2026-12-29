package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/product-kit/server/handle"
)

// orgHandles is the kit's handle.Store on app.org_handles (migration 0052).
type orgHandles struct{ d *DB }

func (d *DB) OrgHandles() handle.Store { return orgHandles{d} }

// currentHandle selects the unique name of the org aliased o, or NULL.
const currentHandle = `(SELECT h.name FROM app.org_handles h WHERE h.org_id = o.id AND h.current)`

// claimHandleTx gives a new name to the org; the primary key lets one of two
// callers win.
func claimHandleTx(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, name string) error {
	tag, err := tx.Exec(ctx, `
INSERT INTO app.org_handles (name, org_id, current) VALUES ($1, $2::uuid, true)
ON CONFLICT (name) DO NOTHING
`, name, orgID.String())
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return handle.ErrUnavailable
	}
	return nil
}

// ownsOrgTx refuses with ErrNotOwner unless the person owns the live org.
// lock keeps the org and the membership until the end of tx, so two renames
// cannot both pass the interval and a transfer waits.
func ownsOrgTx(ctx context.Context, tx pgx.Tx, personID, orgID string, lock bool) error {
	person, perr := uuid.Parse(personID)
	org, oerr := uuid.Parse(orgID)
	if perr != nil || oerr != nil {
		return handle.ErrNotOwner
	}
	sql := `
SELECT 1 FROM app.orgs o
JOIN app.org_members m ON m.org_id = o.id AND m.user_id = $2::uuid AND m.role = 'owner'
WHERE o.id = $1::uuid AND o.deleted_at IS NULL`
	if lock {
		sql += ` FOR UPDATE`
	}
	var one int
	err := tx.QueryRow(ctx, sql, org.String(), person.String()).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return handle.ErrNotOwner
	}
	return mapErr(err)
}

// lookTx is Look within tx, and whether name is the current one.
func lookTx(ctx context.Context, tx pgx.Tx, personID, orgID, name string, lock bool) (state handle.State, current bool, err error) {
	var org any
	if orgID != "" {
		if err := ownsOrgTx(ctx, tx, personID, orgID, lock); err != nil {
			return handle.Held, false, err
		}
		org = orgID
	}
	var exists, own bool
	var after *time.Time
	// The first name is not a rename, so one row sets no date.
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM app.org_handles WHERE name = $2),
       EXISTS (SELECT 1 FROM app.org_handles WHERE name = $2 AND org_id = $1::uuid),
       EXISTS (SELECT 1 FROM app.org_handles WHERE name = $2 AND org_id = $1::uuid AND current),
       (SELECT CASE WHEN count(*) > 1 AND max(taken_at) + make_interval(secs => $3) > now()
               THEN max(taken_at) + make_interval(secs => $3) END
        FROM app.org_handles WHERE org_id = $1::uuid)
`, org, name, handle.RenameInterval.Seconds()).Scan(&exists, &own, &current, &after); err != nil {
		return handle.Held, false, mapErr(err)
	}
	switch {
	case current:
		return handle.Own, true, nil
	case after != nil:
		return handle.Held, false, &handle.TooSoon{After: *after}
	case own:
		return handle.Own, false, nil
	case exists:
		return handle.Held, false, nil
	}
	return handle.Free, false, nil
}

func (h orgHandles) Look(ctx context.Context, personID, orgID, name string) (handle.State, error) {
	tx, err := h.d.pool.Begin(ctx)
	if err != nil {
		return handle.Held, mapErr(err)
	}
	defer tx.Rollback(ctx)
	state, _, err := lookTx(ctx, tx, personID, orgID, name, false)
	return state, err
}

func (h orgHandles) Rename(ctx context.Context, personID, orgID, name string) error {
	tx, err := h.d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := renameHandleTx(ctx, tx, personID, orgID, name); err != nil {
		return err
	}
	return mapErr(tx.Commit(ctx))
}

func renameHandleTx(ctx context.Context, tx pgx.Tx, personID, orgID, name string) error {
	state, current, err := lookTx(ctx, tx, personID, orgID, name, true)
	if err != nil || current {
		return err
	}
	if state == handle.Held {
		return handle.ErrUnavailable
	}
	// lookTx parsed orgID, so this cannot fail.
	org, err := uuid.Parse(orgID)
	if err != nil {
		return handle.ErrNotOwner
	}
	if err := exec(ctx, tx, `UPDATE app.org_handles SET current = false WHERE org_id = $1::uuid AND current`, org.String()); err != nil {
		return mapErr(err)
	}
	if state == handle.Own {
		return mapErr(exec(ctx, tx, `UPDATE app.org_handles SET current = true, taken_at = now() WHERE name = $1`, name))
	}
	return claimHandleTx(ctx, tx, org, name)
}

func (h orgHandles) Hold(ctx context.Context, name string) error {
	return mapErr(exec(ctx, h.d.pool, `INSERT INTO app.org_handles (name) VALUES ($1) ON CONFLICT (name) DO NOTHING`, name))
}
