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

func (d *DB) CreateInvite(ctx context.Context, projectID uuid.UUID, hash []byte, role string, createdBy uuid.UUID, expiresAt, at time.Time, maxUses int) (store.Invite, error) {
	var inv store.Invite
	err := d.onProject(ctx, projectID, func(p projectTx) error {
		f, _, err := p.facts(ctx, createdBy, uuid.Nil)
		if err != nil {
			return err
		}
		if err := f.Invite(role); err != nil {
			return err
		}
		if err := offered(role); err != nil {
			return err
		}
		inv, err = scanInvite(p.QueryRow(ctx, `
INSERT INTO app.invites (
    id, project_id, token_hash, role, created_by, created_at, expires_at, max_uses
) VALUES ($1::uuid, $8::uuid, $2, $3, $4::uuid, $5, $6, $7)
RETURNING id::text, project_id::text, role, created_by::text, created_at, expires_at, max_uses, uses, revoked_at
`, uuid.New().String(), hash, role, createdBy.String(), at, expiresAt, maxUses, projectID.String()))
		return err
	})
	return inv, err
}

func (d *DB) ListInvites(ctx context.Context, projectID uuid.UUID, limit int, cursor *store.Cursor) ([]store.Invite, *store.Cursor, error) {
	var alive bool
	if err := d.pool.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM app.projects WHERE id = $1::uuid AND deleted_at IS NULL)
`, projectID.String()).Scan(&alive); err != nil {
		return nil, nil, mapErr(err)
	}
	if !alive {
		return nil, nil, store.ErrNotFound
	}
	lim := pageLimit(limit)
	var atArg any
	var idArg any
	if cursor != nil {
		atArg = cursor.At
		idArg = cursor.ID
	}
	rows, err := d.pool.Query(ctx, `
SELECT id::text, project_id::text, role, created_by::text, created_at, expires_at, max_uses, uses, revoked_at
FROM app.invites
WHERE project_id = $1::uuid
  AND (
    CAST($2 AS timestamptz) IS NULL
    OR (created_at, id) < (CAST($2 AS timestamptz), CAST($3 AS uuid))
  )
ORDER BY created_at DESC, id DESC
LIMIT $4
`, projectID.String(), atArg, idArg, lim+1)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	defer rows.Close()
	items := []store.Invite{}
	for rows.Next() {
		inv, err := scanInvite(rows)
		if err != nil {
			return nil, nil, err
		}
		items = append(items, inv)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, mapErr(err)
	}
	return cutPage(items, lim, func(inv store.Invite) time.Time { return inv.CreatedAt }, func(inv store.Invite) string { return inv.ID.String() })
}

func (d *DB) RevokeInvite(ctx context.Context, projectID, inviteID uuid.UUID, at time.Time) error {
	tag, err := d.pool.Exec(ctx, `
UPDATE app.invites
SET revoked_at = COALESCE(revoked_at, $3)
WHERE id = $2::uuid AND project_id = $1::uuid
`, projectID.String(), inviteID.String(), at)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (d *DB) LookupInvite(ctx context.Context, tokenHash []byte, userID uuid.UUID, at time.Time) (store.InviteLookup, error) {
	inv, stored, err := readInvite(ctx, d.pool, tokenHash)
	if err != nil {
		return store.InviteLookup{}, err
	}
	if !secret.Equal(tokenHash, stored) || !store.InviteUsable(inv, at) {
		return store.InviteLookup{}, store.ErrNotFound
	}
	out := store.InviteLookup{ProjectID: inv.ProjectID, Role: inv.Role}
	var mayInvite bool
	err = d.pool.QueryRow(ctx, `
SELECT p.name, o.id, o.name,
       m.user_id IS NOT NULL,
       NOT EXISTS (SELECT 1 FROM app.org_members c WHERE c.org_id = o.id AND c.user_id = $2::uuid),
       o.personal_of IS NULL AND EXISTS (
           SELECT 1 FROM app.org_members c JOIN app.users u ON u.id = c.user_id AND u.disabled_at IS NULL
           WHERE c.org_id = o.id AND c.user_id = $3::uuid AND c.role IN ('owner', 'admin')
       )
FROM app.projects p
JOIN app.orgs o ON o.id = p.org_id AND o.deleted_at IS NULL
LEFT JOIN app.project_members m ON m.project_id = p.id AND m.user_id = $2::uuid AND `+roleCounts+`
WHERE p.id = $1::uuid AND p.deleted_at IS NULL
`, inv.ProjectID.String(), userID.String(), inv.CreatedBy.String()).Scan(&out.ProjectName, &out.OrgID, &out.OrgName, &out.AlreadyMember, &out.JoinsOrg, &mayInvite)
	if err != nil {
		return store.InviteLookup{}, mapErr(err)
	}
	if !mayInvite {
		return store.InviteLookup{}, store.ErrNotFound
	}
	return out, nil
}

func (d *DB) AcceptInvite(ctx context.Context, tokenHash []byte, userID uuid.UUID, at time.Time) (store.InviteAccept, error) {
	// The project's organization is locked before the invite, in the order
	// every change of a membership takes, so the invite is read twice.
	look, _, err := readInvite(ctx, d.pool, tokenHash)
	if err != nil {
		return store.InviteAccept{}, err
	}
	var out store.InviteAccept
	err = d.onProject(ctx, look.ProjectID, func(p projectTx) error {
		inv, stored, err := lockInvite(ctx, p, tokenHash)
		if err != nil {
			return err
		}
		if !secret.Equal(tokenHash, stored) || !store.InviteUsable(inv, at) || inv.ProjectID != p.id {
			return store.ErrNotFound
		}
		f, target, err := p.facts(ctx, inv.CreatedBy, userID)
		if err != nil {
			return err
		}
		var usable bool
		if err := p.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM app.users WHERE id = $1::uuid AND disabled_at IS NULL)
   AND EXISTS (SELECT 1 FROM app.users WHERE id = $2::uuid)`, inv.CreatedBy.String(), userID.String()).Scan(&usable); err != nil {
			return mapErr(err)
		}
		orgRole, role, err := f.Join(inv.Role)
		if err != nil || !usable {
			return store.ErrNotFound
		}
		out = store.InviteAccept{InviteID: inv.ID, ProjectID: p.id, OrgID: p.org.id, Role: role}
		if target.counts() {
			out.Before = target.role
			if target.person.OrgRole != "" && target.person.ProjectRole == role {
				out.Role = target.role // the owner stays the owner
				return nil
			}
		}
		if target.person.OrgRole == "" {
			if out.Removed, err = joinOrgTx(ctx, p, p.org, userID, orgRole, inv.CreatedBy, at); err != nil {
				return err
			}
			out.JoinedOrg = true
		}
		if target.counts() && !target.person.Outside {
			err = mapErr(exec(ctx, p, `
UPDATE app.project_members SET role = $3 WHERE project_id = $1::uuid AND user_id = $2::uuid`, p.id.String(), userID.String(), role))
		} else {
			var removed store.OrgRemoval
			removed, err = p.give(ctx, userID, role, inv.CreatedBy, at)
			out.Removed = out.Removed.And(removed)
		}
		if err != nil {
			return err
		}
		tag, err := p.Exec(ctx, `
UPDATE app.invites SET uses = uses + 1 WHERE id = $1::uuid AND uses < max_uses`, inv.ID.String())
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() != 1 {
			return store.ErrNotFound
		}
		return nil
	})
	if err != nil {
		return store.InviteAccept{}, err
	}
	return out, nil
}

// lockInvite rewrites uses to its current value so the row lock is an
// update of a column the runtime role may write.
func lockInvite(ctx context.Context, tx pgx.Tx, tokenHash []byte) (store.Invite, []byte, error) {
	row := tx.QueryRow(ctx, `
UPDATE app.invites
SET uses = uses
WHERE token_hash = $1
RETURNING id::text, project_id::text, token_hash, role, created_by::text,
          created_at, expires_at, max_uses, uses, revoked_at
`, tokenHash)
	return scanInviteHash(tokenHash, row)
}

func readInvite(ctx context.Context, q queryer, tokenHash []byte) (store.Invite, []byte, error) {
	row := q.QueryRow(ctx, `
SELECT id::text, project_id::text, token_hash, role, created_by::text,
       created_at, expires_at, max_uses, uses, revoked_at
FROM app.invites
WHERE token_hash = $1
`, tokenHash)
	return scanInviteHash(tokenHash, row)
}

func scanInviteHash(tokenHash []byte, row pgx.Row) (store.Invite, []byte, error) {
	var inv store.Invite
	var id, project, createdBy string
	var stored []byte
	err := row.Scan(
		&id, &project, &stored, &inv.Role, &createdBy,
		&inv.CreatedAt, &inv.ExpiresAt, &inv.MaxUses, &inv.Uses, &inv.RevokedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		secret.Equal(tokenHash, missHash)
		return store.Invite{}, nil, store.ErrNotFound
	}
	if err != nil {
		return store.Invite{}, nil, mapErr(err)
	}
	if inv.ID, err = parseID(id); err != nil {
		return store.Invite{}, nil, err
	}
	if inv.ProjectID, err = parseID(project); err != nil {
		return store.Invite{}, nil, err
	}
	if inv.CreatedBy, err = parseID(createdBy); err != nil {
		return store.Invite{}, nil, err
	}
	return inv, stored, nil
}

func scanInvite(row pgx.Row) (store.Invite, error) {
	var inv store.Invite
	var id, project, createdBy string
	err := row.Scan(
		&id, &project, &inv.Role, &createdBy,
		&inv.CreatedAt, &inv.ExpiresAt, &inv.MaxUses, &inv.Uses, &inv.RevokedAt,
	)
	if err != nil {
		return store.Invite{}, mapErr(err)
	}
	if inv.ID, err = parseID(id); err != nil {
		return store.Invite{}, err
	}
	if inv.ProjectID, err = parseID(project); err != nil {
		return store.Invite{}, err
	}
	if inv.CreatedBy, err = parseID(createdBy); err != nil {
		return store.Invite{}, err
	}
	return inv, nil
}
