package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kitorg "github.com/more-than-code/product-kit/server/org"
	"github.com/more-than-code/product-kit/server/project"
)

// Who may open a project, and who changes its people (api-v1 v1.126,
// migration 0078, spec docs/spec-personal-spaces.md).
//
// Every change to a membership locks the organization's row first, then the
// project's, so two of them in one organization run one after the other and
// the second sees the first ("At the same moment"). convert locks the person
// before both.

// roleCounts is true for a row m of app.project_members, on the project p,
// that counts: its person is in the project's organization, or the role is
// marked outside and they are not (D1). Every query that reads the table for
// access or for a list uses it (TestProjectMemberQueries).
const roleCounts = `(m.outside <> EXISTS (SELECT 1 FROM app.org_members c WHERE c.org_id = p.org_id AND c.user_id = m.user_id))`

// lockedOrg is an organization's row held FOR UPDATE.
type lockedOrg struct {
	id         uuid.UUID
	personalOf *uuid.UUID
}

func (o lockedOrg) accountOf() string {
	if o.personalOf == nil {
		return ""
	}
	return o.personalOf.String()
}

func lockOrg(ctx context.Context, tx pgx.Tx, id uuid.UUID) (lockedOrg, error) {
	o := lockedOrg{id: id}
	err := tx.QueryRow(ctx, `
SELECT personal_of FROM app.orgs WHERE id = $1::uuid AND deleted_at IS NULL FOR UPDATE`, id.String()).Scan(&o.personalOf)
	return o, mapErr(err)
}

// orgRoleTx is the person's role in the locked organization, "" for none.
func orgRoleTx(ctx context.Context, tx pgx.Tx, orgID, userID uuid.UUID) (string, error) {
	var role string
	err := tx.QueryRow(ctx, `
SELECT role FROM app.org_members WHERE org_id = $1::uuid AND user_id = $2::uuid FOR UPDATE`, orgID.String(), userID.String()).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return role, mapErr(err)
}

// projectTx is a project whose organization and row are locked.
type projectTx struct {
	pgx.Tx
	org        lockedOrg
	id         uuid.UUID
	visibility string
}

// onProject runs fn with the project's organization and then the project
// locked, and commits. ErrNotFound when either is gone.
func (d *DB) onProject(ctx context.Context, projectID uuid.UUID, fn func(projectTx) error) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	p, err := lockProject(ctx, tx, projectID)
	if err != nil {
		return err
	}
	if err := fn(p); err != nil {
		return err
	}
	return mapErr(tx.Commit(ctx))
}

func lockProject(ctx context.Context, tx pgx.Tx, projectID uuid.UUID) (projectTx, error) {
	p := projectTx{Tx: tx, id: projectID}
	var orgID uuid.UUID
	err := tx.QueryRow(ctx, `SELECT org_id FROM app.projects WHERE id = $1::uuid AND deleted_at IS NULL`, projectID.String()).Scan(&orgID)
	if err != nil {
		return p, mapErr(err)
	}
	if p.org, err = lockOrg(ctx, tx, orgID); err != nil {
		return p, err
	}
	err = tx.QueryRow(ctx, `
SELECT visibility FROM app.projects
WHERE id = $1::uuid AND org_id = $2::uuid AND deleted_at IS NULL FOR UPDATE`, projectID.String(), orgID.String()).Scan(&p.visibility)
	return p, mapErr(err)
}

// storedRole is the person's row on the project, whether it counts or not.
type storedRole struct {
	person project.Person
	role   string // Deploybot's own, "" for no row
}

// counts says whether the row gives its role.
func (r storedRole) counts() bool {
	return r.role != "" && r.person.Outside == (r.person.OrgRole == "")
}

func (p projectTx) person(ctx context.Context, userID uuid.UUID) (storedRole, error) {
	var r storedRole
	var err error
	if r.person.OrgRole, err = orgRoleTx(ctx, p, p.org.id, userID); err != nil {
		return r, err
	}
	err = p.QueryRow(ctx, `
SELECT role, outside FROM app.project_members WHERE project_id = $1::uuid AND user_id = $2::uuid FOR UPDATE`,
		p.id.String(), userID.String()).Scan(&r.role, &r.person.Outside)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, nil
	}
	r.person.ProjectRole = store.KitRole(r.role)
	return r, mapErr(err)
}

// facts reads what the kit's rules decide by. target is the person's row.
func (p projectTx) facts(ctx context.Context, actorID, targetID uuid.UUID) (f project.Facts, target storedRole, err error) {
	actor, err := p.person(ctx, actorID)
	if err != nil {
		return f, target, err
	}
	if target, err = p.person(ctx, targetID); err != nil {
		return f, target, err
	}
	return project.Facts{ActorID: actorID.String(), TargetID: targetID.String(), Actor: actor.person, Target: target.person,
		Visibility: p.visibility, AccountOf: p.org.accountOf()}, target, nil
}

// endRoles deletes the person's rows on the organization's projects, or on
// one of them, counted or not, with the grants made to them by name on those
// projects. A project they owned passes to the organization's owner. It
// returns those projects.
func endRoles(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, projectID *uuid.UUID, userID uuid.UUID, at time.Time) (store.OrgRemoval, error) {
	var out store.OrgRemoval
	rows, err := tx.Query(ctx, `
DELETE FROM app.project_members m USING app.projects p
WHERE p.id = m.project_id AND p.org_id = $1::uuid AND m.user_id = $2::uuid AND ($3::uuid IS NULL OR p.id = $3::uuid)
RETURNING m.project_id, m.role = 'owner' AND p.deleted_at IS NULL`, orgID.String(), userID.String(), optID(projectID))
	if err != nil {
		return out, mapErr(err)
	}
	var id uuid.UUID
	var owned bool
	if _, err := pgx.ForEachRow(rows, []any{&id, &owned}, func() error {
		if owned {
			out.Passed = append(out.Passed, id)
		}
		return nil
	}); err != nil {
		return out, mapErr(err)
	}
	if err := exec(ctx, tx, `
DELETE FROM app.catalog_grants g USING app.catalog_entries e, app.projects p
WHERE e.id = g.entry_id AND p.id = e.project_id AND p.org_id = $1::uuid AND ($3::uuid IS NULL OR p.id = $3::uuid)
  AND g.subject = 'user:' || $2::text`, orgID.String(), userID.String(), optID(projectID)); err != nil {
		return out, mapErr(err)
	}
	if len(out.Passed) == 0 {
		return out, nil
	}
	if err := tx.QueryRow(ctx, `
SELECT user_id FROM app.org_members WHERE org_id = $1::uuid AND role = 'owner'`, orgID.String()).Scan(&out.NewOwner); err != nil {
		return out, mapErr(err)
	}
	for _, id := range out.Passed {
		// A row the new owner has already becomes the owner's. It is replaced,
		// not updated, because it could be one marked outside.
		if err := exec(ctx, tx, `DELETE FROM app.project_members WHERE project_id = $1::uuid AND user_id = $2::uuid`, id.String(), out.NewOwner.String()); err != nil {
			return out, mapErr(err)
		}
		if err := insertRole(ctx, tx, id, out.NewOwner, "owner", userID, at); err != nil {
			return out, err
		}
	}
	return out, nil
}

func insertRole(ctx context.Context, tx pgx.Tx, projectID, userID uuid.UUID, role string, by uuid.UUID, at time.Time) error {
	return mapErr(exec(ctx, tx, `
INSERT INTO app.project_members (project_id, user_id, role, added_by, created_at)
VALUES ($1::uuid, $2::uuid, $3, $4::uuid, $5)`, projectID.String(), userID.String(), role, by.String(), at))
}

// joinOrgTx makes the person a member of the locked organization. Whatever
// project roles they still have there end first: they were left by an older
// server or marked outside, and must not count now (spec, "Nothing old comes
// back").
func joinOrgTx(ctx context.Context, tx pgx.Tx, o lockedOrg, userID uuid.UUID, role string, by uuid.UUID, at time.Time) (store.OrgRemoval, error) {
	if err := (kitorg.Facts{AccountOf: o.accountOf()}).Join(role); err != nil {
		return store.OrgRemoval{}, err
	}
	removed, err := endRoles(ctx, tx, o.id, nil, userID, at)
	if err != nil {
		return removed, err
	}
	return removed, mapErr(exec(ctx, tx, `
INSERT INTO app.org_members (org_id, user_id, role, added_by, added_at)
VALUES ($1::uuid, $2::uuid, $3, $4::uuid, $5)`, o.id.String(), userID.String(), role, by.String(), at))
}

// revokeInvites ends the person's open invite links to the organization's projects.
func revokeInvites(ctx context.Context, tx pgx.Tx, orgID, makerID uuid.UUID, at time.Time) error {
	return mapErr(exec(ctx, tx, `
UPDATE app.invites i SET revoked_at = $3 FROM app.projects p
WHERE p.id = i.project_id AND p.org_id = $1::uuid AND i.created_by = $2::uuid AND i.revoked_at IS NULL`,
		orgID.String(), makerID.String(), at))
}

const memberCols = `m.user_id::text, u.email, u.name, ` + avatarURL + `, m.role, m.created_at, m.outside`

func scanMember(row pgx.Row) (store.Member, error) {
	var m store.Member
	var id string
	if err := row.Scan(&id, &m.Email, &m.Name, &m.AvatarURL, &m.Role, &m.CreatedAt, &m.Outside); err != nil {
		return store.Member{}, mapErr(err)
	}
	var err error
	m.UserID, err = parseID(id)
	return m, err
}

func (p projectTx) member(ctx context.Context, userID uuid.UUID) (store.Member, error) {
	return scanMember(p.QueryRow(ctx, `
SELECT `+memberCols+`
FROM app.projects p
JOIN app.project_members m ON m.project_id = p.id AND m.user_id = $2::uuid AND `+roleCounts+`
JOIN app.users u ON u.id = m.user_id
WHERE p.id = $1::uuid`, p.id.String(), userID.String()))
}

func (d *DB) ListMembers(ctx context.Context, projectID uuid.UUID, limit int, cursor *store.Cursor) ([]store.Member, *store.Cursor, error) {
	if err := d.liveProject(ctx, projectID); err != nil {
		return nil, nil, err
	}
	lim := pageLimit(limit)
	var atArg, idArg any
	if cursor != nil {
		atArg, idArg = cursor.At, cursor.ID
	}
	rows, err := d.pool.Query(ctx, `
SELECT `+memberCols+`
FROM app.projects p
JOIN app.project_members m ON m.project_id = p.id AND `+roleCounts+`
JOIN app.users u ON u.id = m.user_id
WHERE p.id = $1::uuid
  AND (
    CAST($2 AS timestamptz) IS NULL
    OR (m.created_at, m.user_id) > (CAST($2 AS timestamptz), CAST($3 AS uuid))
  )
ORDER BY m.created_at ASC, m.user_id ASC
LIMIT $4
`, projectID.String(), atArg, idArg, lim+1)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.Member, error) { return scanMember(row) })
	if err != nil {
		return nil, nil, mapErr(err)
	}
	return cutPage(items, lim, func(m store.Member) time.Time { return m.CreatedAt }, func(m store.Member) string { return m.UserID.String() })
}

func (d *DB) ListMemberCandidates(ctx context.Context, projectID uuid.UUID, limit int, cursor *store.Cursor) ([]store.Candidate, *store.Cursor, error) {
	if err := d.liveProject(ctx, projectID); err != nil {
		return nil, nil, err
	}
	lim := pageLimit(limit)
	var idArg any
	if cursor != nil {
		idArg = cursor.ID
	}
	rows, err := d.pool.Query(ctx, `
SELECT u.id, u.name, `+avatarURL+`
FROM app.projects p
JOIN app.orgs o ON o.id = p.org_id AND o.personal_of IS NULL
JOIN app.org_members om ON om.org_id = p.org_id
JOIN app.users u ON u.id = om.user_id
WHERE p.id = $1::uuid AND (CAST($2 AS uuid) IS NULL OR u.id > CAST($2 AS uuid))
  AND NOT EXISTS (
    SELECT 1 FROM app.project_members m WHERE m.project_id = p.id AND m.user_id = u.id AND `+roleCounts+`
)
ORDER BY u.id
LIMIT $3`, projectID.String(), idArg, lim+1)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.Candidate, error) {
		var c store.Candidate
		err := row.Scan(&c.UserID, &c.Name, &c.AvatarURL)
		return c, err
	})
	if err != nil {
		return nil, nil, mapErr(err)
	}
	return cutPage(items, lim, func(store.Candidate) time.Time { return time.Unix(0, 0).UTC() }, func(c store.Candidate) string { return c.UserID.String() })
}

func (d *DB) liveProject(ctx context.Context, id uuid.UUID) error {
	var alive bool
	if err := d.pool.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM app.projects WHERE id = $1::uuid AND deleted_at IS NULL)`, id.String()).Scan(&alive); err != nil {
		return mapErr(err)
	}
	if !alive {
		return store.ErrNotFound
	}
	return nil
}

// give makes role the person's one row on the project. They have none that
// counts, so what an earlier role left behind goes first. When that made them
// the project's owner again, as the organization's owner, they stay it.
func (p projectTx) give(ctx context.Context, userID uuid.UUID, role string, by uuid.UUID, at time.Time) (store.OrgRemoval, error) {
	removed, err := endRoles(ctx, p, p.org.id, &p.id, userID, at)
	if err != nil || removed.NewOwner == userID {
		return removed, err
	}
	return removed, insertRole(ctx, p, p.id, userID, role, by, at)
}

// offered refuses a role Deploybot does not give: the kit also knows member.
func offered(role string) error {
	if role != project.Admin && role != project.Viewer {
		return project.ErrInvalidRole
	}
	return nil
}

func (d *DB) AddMember(ctx context.Context, projectID, userID uuid.UUID, role string, actorID uuid.UUID, at time.Time) (store.PersonAdded, error) {
	var out store.PersonAdded
	err := d.onProject(ctx, projectID, func(p projectTx) error {
		f, _, err := p.facts(ctx, actorID, userID)
		if err != nil {
			return err
		}
		if err := f.Add(role); err != nil {
			return err
		}
		if err := offered(role); err != nil {
			return err
		}
		if out.Removed, err = p.give(ctx, userID, role, actorID, at); err != nil {
			return err
		}
		out.Member, err = p.member(ctx, userID)
		return err
	})
	return out, err
}

func (d *DB) AddPerson(ctx context.Context, projectID, userID uuid.UUID, role string, actorID uuid.UUID, at time.Time) (store.PersonAdded, error) {
	var out store.PersonAdded
	err := d.onProject(ctx, projectID, func(p projectTx) error {
		f, target, err := p.facts(ctx, actorID, userID)
		if err != nil {
			return err
		}
		if err := f.Invite(role); err != nil {
			return err
		}
		if err := offered(role); err != nil {
			return err
		}
		if target.person.OrgRole == "" {
			if out.Removed, err = joinOrgTx(ctx, p, p.org, userID, store.OrgRoleMember, actorID, at); err != nil {
				return err
			}
			out.JoinedOrg = true
		} else if target.counts() {
			return project.ErrAlready
		}
		removed, err := p.give(ctx, userID, role, actorID, at)
		if err != nil {
			return err
		}
		out.Removed = out.Removed.And(removed)
		out.Member, err = p.member(ctx, userID)
		return err
	})
	return out, err
}

func (d *DB) UpdateMemberRole(ctx context.Context, projectID, userID uuid.UUID, role string, actorID uuid.UUID) (store.Member, error) {
	var out store.Member
	err := d.onProject(ctx, projectID, func(p projectTx) error {
		f, target, err := p.facts(ctx, actorID, userID)
		if err != nil {
			return err
		}
		if err := f.SetRole(role); err != nil {
			return err
		}
		if err := offered(role); err != nil {
			return err
		}
		if target.role == "owner" {
			return store.ErrOwner
		}
		if err := exec(ctx, p, `
UPDATE app.project_members SET role = $3 WHERE project_id = $1::uuid AND user_id = $2::uuid`, projectID.String(), userID.String(), role); err != nil {
			return mapErr(err)
		}
		out, err = p.member(ctx, userID)
		return err
	})
	return out, err
}

func (d *DB) RemoveMember(ctx context.Context, projectID, userID, actorID uuid.UUID) (store.OrgRemoval, error) {
	var out store.OrgRemoval
	err := d.onProject(ctx, projectID, func(p projectTx) error {
		f, target, err := p.facts(ctx, actorID, userID)
		if err != nil {
			return err
		}
		if err := f.Remove(); err != nil {
			return err
		}
		if target.role == "owner" && target.counts() {
			return store.ErrOwner
		}
		// The time only marks a passed ownership, from a row that does not count.
		out, err = endRoles(ctx, p, p.org.id, &p.id, userID, time.Now().UTC())
		return err
	})
	return out, err
}

func (d *DB) SetProjectVisibility(ctx context.Context, projectID uuid.UUID, visibility string, actorID uuid.UUID) (store.Project, error) {
	err := d.onProject(ctx, projectID, func(p projectTx) error {
		f, _, err := p.facts(ctx, actorID, uuid.Nil)
		if err != nil {
			return err
		}
		if err := f.SetVisibility(visibility, store.Visibilities); err != nil {
			return err
		}
		return mapErr(exec(ctx, p, `UPDATE app.projects SET visibility = $2 WHERE id = $1::uuid`, projectID.String(), visibility))
	})
	if err != nil {
		return store.Project{}, err
	}
	return d.GetProject(ctx, projectID)
}

func (d *DB) TransferOwnership(ctx context.Context, projectID, newOwner uuid.UUID) error {
	return d.onProject(ctx, projectID, func(p projectTx) error {
		if p.org.personalOf != nil {
			return kitorg.ErrPersonal
		}
		target, err := p.person(ctx, newOwner)
		if err != nil {
			return err
		}
		if !target.counts() || target.person.Outside {
			return store.ErrNotFound
		}
		if target.role == "owner" {
			return nil
		}
		tag, err := p.Exec(ctx, `UPDATE app.project_members SET role = 'admin' WHERE project_id = $1::uuid AND role = 'owner'`, projectID.String())
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return store.ErrState
		}
		return mapErr(exec(ctx, p, `
UPDATE app.project_members SET role = 'owner' WHERE project_id = $1::uuid AND user_id = $2::uuid`, projectID.String(), newOwner.String()))
	})
}

func (d *DB) ListPassedOwnership(ctx context.Context, userID uuid.UUID, since time.Time, limit int) ([]store.AuditEntry, error) {
	// audit_log_owner_passed_idx holds these rows alone, and they are few.
	rows, err := d.pool.Query(ctx, `
SELECT a.id, a.at, a.actor_user_id, a.project_id, a.via, a.action, a.decision, a.error_code, a.detail
FROM app.audit_log a
WHERE a.action = 'project.owner_passed' AND a.at >= $2 AND $1::text IN (a.detail->>'from', a.detail->>'to')
ORDER BY a.at DESC, a.id DESC
LIMIT $3`, userID.String(), since, pageLimit(limit))
	if err != nil {
		return nil, mapErr(err)
	}
	return collectAudit(rows)
}

func (d *DB) HasOutsideRole(ctx context.Context, userID uuid.UUID) (has bool, err error) {
	err = d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM app.project_members WHERE user_id = $1::uuid AND outside)`, userID.String()).Scan(&has)
	return has, mapErr(err)
}
