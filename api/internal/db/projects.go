package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/project"
)

func (d *DB) CreateProject(ctx context.Context, orgID, ownerID uuid.UUID, name, baseSlug string, at time.Time) (store.Project, error) {
	for n := 1; n < 1000; n++ {
		var slug string
		if n == 1 {
			if len(baseSlug) > 80 {
				continue
			}
			slug = baseSlug
		} else {
			slug = store.WithSuffix(baseSlug, n, 80)
		}
		p, err := d.insertProject(ctx, orgID, ownerID, name, slug, at)
		if err == nil {
			return p, nil
		}
		if isUnique(err) {
			continue
		}
		if errors.Is(err, store.ErrNotFound) {
			return store.Project{}, err
		}
		return store.Project{}, mapErr(err)
	}
	return store.Project{}, store.ErrConflict
}

func (d *DB) insertProject(ctx context.Context, orgID, ownerID uuid.UUID, name, slug string, at time.Time) (store.Project, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return store.Project{}, err
	}
	defer tx.Rollback(ctx)
	// The new owner may be on their way out of the organization.
	if _, err := lockOrg(ctx, tx, orgID); err != nil {
		return store.Project{}, err
	}
	if _, err := memberRole(ctx, tx, orgID, ownerID); err != nil {
		return store.Project{}, err
	}
	id := uuid.New()
	if err := exec(ctx, tx, `
INSERT INTO app.projects (id, org_id, name, slug, created_by, created_at)
VALUES ($1::uuid, $2::uuid, $3, $4, $5::uuid, $6)
`, id.String(), orgID.String(), name, slug, ownerID.String(), at); err != nil {
		return store.Project{}, err
	}
	if err := exec(ctx, tx, `
INSERT INTO app.project_members (project_id, user_id, role, added_by, created_at)
VALUES ($1::uuid, $2::uuid, 'owner', $2::uuid, $3)
`, id.String(), ownerID.String(), at); err != nil {
		return store.Project{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return store.Project{}, err
	}
	return store.Project{
		ID:         id,
		OrgID:      orgID,
		Name:       name,
		Slug:       slug,
		Role:       "owner",
		Via:        store.ViaMember,
		Visibility: project.Private,
		CreatedBy:  ownerID,
		CreatedAt:  at,
	}, nil
}

const projectCols = `p.id::text, p.org_id::text, p.name, p.slug, p.protected, p.visibility, p.database_jobs_off_at, p.file_copy_off_at, p.web_off_at, p.log_days, p.log_hour, p.log_tz`

// reachSQL lists the projects $1 can open: a role on the project that counts,
// or an org owner or admin role. With $3 also those that their visibility
// opens to an org member. $2 limits to one org when not null. scanReach turns
// the columns after the project into the caller's role and via.
const reachSQL = `
SELECT ` + projectCols + `, ''::text, ''::text, p.created_by::text, p.created_at, o.name,
       COALESCE(m.role, ''), COALESCE(m.outside, false), COALESCE(om.role, '')
FROM app.projects p
JOIN app.orgs o ON o.id = p.org_id
LEFT JOIN app.project_members m ON m.project_id = p.id AND m.user_id = $1::uuid AND ` + roleCounts + `
LEFT JOIN app.org_members om ON om.org_id = p.org_id AND om.user_id = $1::uuid
WHERE p.deleted_at IS NULL
  AND (m.role IS NOT NULL OR om.role IN ('owner', 'admin')
       OR (CAST($3 AS boolean) AND om.role IS NOT NULL AND p.visibility <> 'private'))
  AND (CAST($2 AS uuid) IS NULL OR p.org_id = CAST($2 AS uuid))`

func (d *DB) ListVisibleProjects(ctx context.Context, userID uuid.UUID, orgID *uuid.UUID, limit int, cursor *store.Cursor) ([]store.Project, *store.Cursor, error) {
	return d.listReach(ctx, userID, orgID, true, limit, cursor)
}

func (d *DB) listReach(ctx context.Context, userID uuid.UUID, orgID *uuid.UUID, visible bool, limit int, cursor *store.Cursor) ([]store.Project, *store.Cursor, error) {
	lim := pageLimit(limit)
	var atArg any
	var idArg any
	if cursor != nil {
		atArg = cursor.At
		idArg = cursor.ID
	}
	rows, err := d.pool.Query(ctx, reachSQL+`
  AND (
    CAST($4 AS timestamptz) IS NULL
    OR (p.created_at, p.id) > (CAST($4 AS timestamptz), CAST($5 AS uuid))
  )
ORDER BY p.created_at ASC, p.id ASC
LIMIT $6
`, userID.String(), optID(orgID), visible, atArg, idArg, lim+1)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.Project, error) { return scanReach(row) })
	if err != nil {
		return nil, nil, mapErr(err)
	}
	return cutPage(items, lim, func(p store.Project) time.Time { return p.CreatedAt }, func(p store.Project) string { return p.ID.String() })
}

func (d *DB) ListAllProjects(ctx context.Context, userID uuid.UUID) ([]store.Project, error) {
	items, _, err := d.listReach(ctx, userID, nil, false, 10000, nil)
	return items, err
}

func (d *DB) ListOrgProjects(ctx context.Context, orgID, userID uuid.UUID) ([]store.Project, error) {
	if _, err := d.GetOrg(ctx, orgID); err != nil {
		return nil, err
	}
	items, _, err := d.listReach(ctx, userID, &orgID, false, 10000, nil)
	return items, err
}

func (d *DB) GetProject(ctx context.Context, id uuid.UUID) (store.Project, error) {
	return scanProject(d.pool.QueryRow(ctx, `
SELECT `+projectCols+`, ''::text, ''::text, p.created_by::text, p.created_at
FROM app.projects p
WHERE p.id = $1::uuid AND p.deleted_at IS NULL
`, id.String()))
}

func (d *DB) Role(ctx context.Context, projectID, userID uuid.UUID) (string, error) {
	var role string
	err := d.pool.QueryRow(ctx, `
SELECT m.role
FROM app.projects p
JOIN app.project_members m ON m.project_id = p.id AND m.user_id = $2::uuid AND `+roleCounts+`
WHERE p.id = $1::uuid AND p.deleted_at IS NULL
`, projectID.String(), userID.String()).Scan(&role)
	if err != nil {
		return "", mapErr(err)
	}
	return role, nil
}

func (d *DB) ProjectAccess(ctx context.Context, projectID, userID uuid.UUID) (store.ProjectAccess, error) {
	var pa store.ProjectAccess
	var orgText string
	err := d.pool.QueryRow(ctx, `
SELECT p.org_id::text, p.visibility, COALESCE(m.role, ''), COALESCE(m.outside, false),
       COALESCE((
           SELECT om.role FROM app.org_members om
           JOIN app.orgs o ON o.id = om.org_id AND o.deleted_at IS NULL
           WHERE om.org_id = p.org_id AND om.user_id = $2::uuid
       ), '')
FROM app.projects p
LEFT JOIN app.project_members m ON m.project_id = p.id AND m.user_id = $2::uuid AND `+roleCounts+`
WHERE p.id = $1::uuid AND p.deleted_at IS NULL
`, projectID.String(), userID.String()).Scan(&orgText, &pa.Visibility, &pa.MemberRole, &pa.Outside, &pa.OrgRole)
	if err != nil {
		return store.ProjectAccess{}, mapErr(err)
	}
	if pa.OrgID, err = parseID(orgText); err != nil {
		return store.ProjectAccess{}, err
	}
	return pa, nil
}

func (d *DB) RenameProject(ctx context.Context, id uuid.UUID, name string) (store.Project, error) {
	return scanProject(d.pool.QueryRow(ctx, `
UPDATE app.projects p
SET name = $2
WHERE p.id = $1::uuid AND p.deleted_at IS NULL
RETURNING `+projectCols+`, ''::text, ''::text, p.created_by::text, p.created_at
`, id.String(), name))
}

// DeleteProject is api-v1 v1.24 item 7: no host is revoked or stopped.
func (d *DB) DeleteProject(ctx context.Context, id uuid.UUID, at time.Time) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := deleteProjectTx(ctx, tx, id, at); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return mapErr(err)
	}
	return nil
}

func deleteProjectTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, at time.Time) error {
	tag, err := tx.Exec(ctx, `
UPDATE app.projects
SET deleted_at = $2
WHERE id = $1::uuid AND deleted_at IS NULL
`, id.String(), at)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	if err := exec(ctx, tx, `DELETE FROM app.host_access WHERE project_id = $1::uuid`, id.String()); err != nil {
		return mapErr(err)
	}
	// api-v1 v1.35: the project's routes and domain assignments go, so
	// their hostnames are free for another project (review 5).
	if err := exec(ctx, tx, `DELETE FROM app.routes WHERE project_id = $1::uuid`, id.String()); err != nil {
		return mapErr(err)
	}
	if err := exec(ctx, tx, `DELETE FROM app.domain_assignments WHERE project_id = $1::uuid`, id.String()); err != nil {
		return mapErr(err)
	}
	if err := exec(ctx, tx, `
UPDATE app.join_tokens
SET revoked_at = $2
WHERE grant_project_id = $1::uuid AND revoked_at IS NULL AND used_at IS NULL
`, id.String(), at); err != nil {
		return mapErr(err)
	}
	// The project's services are gone wherever they run. A row that is
	// already gone keeps its time. Nothing is stopped on the host.
	if err := exec(ctx, tx, `
UPDATE app.services SET gone_at = $2
WHERE project_id = $1::uuid AND gone_at IS NULL
`, id.String(), at); err != nil {
		return mapErr(err)
	}
	// Soft-delete does not fire ON DELETE CASCADE. The function runs as
	// the table owner so deploybot_api can remove invites without DELETE.
	deleted, err := tx.Query(ctx, `SELECT app.invites_delete_for_project($1::uuid)`, id.String())
	if err != nil {
		return mapErr(err)
	}
	deleted.Close()
	if err := deleted.Err(); err != nil {
		return mapErr(err)
	}
	// Soft-delete does not cascade. Catalog DELETE is granted, and it
	// removes grants and confirmations with the entry. Catalog-write plans
	// reference the project, not the entry, so they are removed here.
	for _, q := range []string{
		`DELETE FROM app.catalog_entries WHERE project_id = $1::uuid`,
		`DELETE FROM app.catalog_write_confirmations WHERE project_id = $1::uuid`,
		`DELETE FROM app.env_sets WHERE project_id = $1::uuid`,
		`DELETE FROM app.registries WHERE project_id = $1::uuid`,
		`DELETE FROM app.project_files WHERE project_id = $1::uuid`,
	} {
		if err := exec(ctx, tx, q, id.String()); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func scanProject(row pgx.Row) (store.Project, error) {
	return scanProjectWith(row)
}

// scanReach scans a reachSQL row.
func scanReach(row pgx.Row) (store.Project, error) {
	var orgName string
	var pa store.ProjectAccess
	p, err := scanProjectWith(row, &orgName, &pa.MemberRole, &pa.Outside, &pa.OrgRole)
	if err != nil {
		return store.Project{}, err
	}
	p.OrgName, pa.Visibility = orgName, p.Visibility
	p.Role, p.Via = pa.Standing()
	return p, nil
}

func scanProjectWith(row pgx.Row, extra ...any) (store.Project, error) {
	var p store.Project
	var id, orgID, createdBy string
	var logDays, logHour *int
	var logTZ *string
	dest := append([]any{&id, &orgID, &p.Name, &p.Slug, &p.Protected, &p.Visibility,
		&p.BuiltIn.DatabaseJobs.OffAt, &p.BuiltIn.FileCopy.OffAt, &p.BuiltIn.Web.OffAt, &logDays, &logHour, &logTZ, &p.Role, &p.Via, &createdBy, &p.CreatedAt}, extra...)
	if err := row.Scan(dest...); err != nil {
		return store.Project{}, mapErr(err)
	}
	p.LogLimit = logLimitOf(logDays, logHour, logTZ)
	var err error
	if p.ID, err = parseID(id); err != nil {
		return store.Project{}, err
	}
	if p.OrgID, err = parseID(orgID); err != nil {
		return store.Project{}, err
	}
	if p.CreatedBy, err = parseID(createdBy); err != nil {
		return store.Project{}, err
	}
	return p, nil
}

func cutPage[T any](items []T, limit int, at func(T) time.Time, id func(T) string) ([]T, *store.Cursor, error) {
	if items == nil {
		items = []T{}
	}
	if len(items) > limit {
		items = items[:limit]
		last := items[len(items)-1]
		c := &store.Cursor{At: at(last), ID: id(last)}
		return items, c, nil
	}
	return items, nil, nil
}
