package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kitorg "github.com/more-than-code/product-kit/server/org"
)

// Accounts (api-v1 v1.126): the organization that is one person's alone, how
// it turns into an ordinary one, and the move of an older server's people.

// ensureAccount gives a person whose email is confirmed their account, when
// they have none. The caller holds the person's row.
func ensureAccount(ctx context.Context, tx pgx.Tx, userID uuid.UUID, at time.Time) error {
	var name, email string
	var needs, slugTaken bool
	slug := store.PersonalOrgSlug(userID)
	if err := tx.QueryRow(ctx, `
SELECT u.name, u.email,
       u.email_verified AND NOT EXISTS (SELECT 1 FROM app.orgs o WHERE o.personal_of = u.id AND o.deleted_at IS NULL),
       EXISTS (SELECT 1 FROM app.orgs o WHERE o.slug = $2)
FROM app.users u WHERE u.id = $1::uuid`, userID.String(), slug).Scan(&name, &email, &needs, &slugTaken); err != nil {
		return mapErr(err)
	}
	if !needs {
		return nil
	}
	if slugTaken {
		slug = store.PersonalOrgSlug(uuid.New())
	}
	_, err := createAccountTx(ctx, tx, userID, store.PersonalOrgName(name, email), slug, at)
	return err
}

func createAccountTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID, name, slug string, at time.Time) (uuid.UUID, error) {
	o, err := createOrgTx(ctx, tx, userID, name, slug, "", at)
	if err != nil {
		return uuid.Nil, mapErr(err)
	}
	return o.ID, mapErr(exec(ctx, tx, `UPDATE app.orgs SET personal_of = $2::uuid WHERE id = $1::uuid`, o.ID.String(), userID.String()))
}

// orgConverter is the kit's ConvertStore.
type orgConverter struct {
	d    *DB
	name string
}

func (d *DB) OrgConverter(name string) kitorg.ConvertStore { return orgConverter{d, name} }

func (c orgConverter) Convert(ctx context.Context, personID, orgID, uniqueName string) (string, error) {
	person, perr := uuid.Parse(personID)
	id, oerr := uuid.Parse(orgID)
	if perr != nil || oerr != nil {
		return "", kitorg.ErrForbidden
	}
	tx, err := c.d.pool.Begin(ctx)
	if err != nil {
		return "", mapErr(err)
	}
	defer tx.Rollback(ctx)
	if u, err := lockUser(ctx, tx, person.String()); err != nil || u == nil {
		return "", errors.Join(err, kitorg.ErrForbidden)
	}
	o, err := lockOrg(ctx, tx, id)
	if errors.Is(err, store.ErrNotFound) {
		return "", kitorg.ErrForbidden
	}
	if err != nil {
		return "", err
	}
	facts := kitorg.ConvertFacts{PersonID: person.String(), AccountOf: o.accountOf()}
	if facts.Role, err = orgRoleTx(ctx, tx, id, person); err != nil {
		return "", err
	}
	if facts.Owned, err = ownedOrgs(ctx, tx, person); err != nil {
		return "", err
	}
	if err := facts.Convert(); err != nil {
		return "", err
	}
	if err := renameHandleTx(ctx, tx, person.String(), id.String(), uniqueName); err != nil {
		return "", err
	}
	name := c.name
	if name == "" {
		name = uniqueName
	}
	if err := exec(ctx, tx, `UPDATE app.orgs SET personal_of = NULL, name = $2 WHERE id = $1::uuid`, id.String(), name); err != nil {
		return "", mapErr(err)
	}
	if err := ensureAccount(ctx, tx, person, time.Now().UTC()); err != nil {
		return "", err
	}
	var account uuid.UUID
	if err := tx.QueryRow(ctx, `
SELECT id FROM app.orgs WHERE personal_of = $1::uuid AND deleted_at IS NULL`, person.String()).Scan(&account); err != nil {
		return "", mapErr(err)
	}
	return account.String(), mapErr(tx.Commit(ctx))
}

// The steps of the first start, in the order of the spec's "Migration 0078".
// api/migrations/hand/0078_personal_spaces_list.sql shows the same without
// changing anything; TestAdoptionListAgrees compares the two.
const (
	// Step 2: everyone with a role on a live project whose organization they
	// are not in joins it, except a role marked outside.
	adoptJoin = `
WITH joining AS (
    INSERT INTO app.org_members (org_id, user_id, role, added_by, added_at)
    SELECT DISTINCT p.org_id, m.user_id, 'member', w.user_id, $1::timestamptz
    FROM app.project_members m
    JOIN app.projects p ON p.id = m.project_id AND p.deleted_at IS NULL
    JOIN app.orgs o ON o.id = p.org_id AND o.deleted_at IS NULL
    JOIN app.org_members w ON w.org_id = o.id AND w.role = 'owner'
    WHERE NOT m.outside AND NOT EXISTS (
        SELECT 1 FROM app.org_members c WHERE c.org_id = p.org_id AND c.user_id = m.user_id
    )
    RETURNING org_id, user_id
), noted AS (
    INSERT INTO app.org_adoption (kind, user_id, org_id, returned, created_at)
    SELECT 'joined', j.user_id, j.org_id, EXISTS (
        SELECT 1 FROM app.audit_log a
        WHERE a.org_id = j.org_id AND a.action = 'org_member.remove' AND a.decision = 'allowed'
          AND a.detail->>'user_id' = j.user_id::text
    ), $1
    FROM joining j
    ON CONFLICT (kind, user_id, org_id) DO NOTHING
)
SELECT count(*) FROM joining`

	// Step 3: links whose maker may no longer invite.
	adoptLinks = `
WITH ended AS (
    UPDATE app.invites i SET revoked_at = $1
    FROM app.projects p
    WHERE p.id = i.project_id AND p.deleted_at IS NULL
      AND i.revoked_at IS NULL AND i.expires_at > $1 AND i.uses < i.max_uses
      AND NOT EXISTS (
        SELECT 1 FROM app.org_members c
        WHERE c.org_id = p.org_id AND c.user_id = i.created_by AND c.role IN ('owner', 'admin')
    )
    RETURNING i.id
)
SELECT count(*) FROM ended`

	// Step 4: a sign-up organization that nobody named or shared is its
	// owner's account.
	adoptMark = `
WITH marked AS (
    UPDATE app.orgs o SET personal_of = o.created_by
    FROM app.users u
    WHERE u.id = o.created_by AND u.email_verified AND o.deleted_at IS NULL AND o.personal_of IS NULL
      AND o.slug = 'u-' || left(replace(u.id::text, '-', ''), 12)
      AND right(o.name, 6) = '''s org'
      AND EXISTS (SELECT 1 FROM app.org_members c WHERE c.org_id = o.id AND c.user_id = u.id AND c.role = 'owner')
      AND NOT EXISTS (SELECT 1 FROM app.org_members c WHERE c.org_id = o.id AND c.user_id <> u.id)
      AND NOT EXISTS (
        SELECT 1 FROM app.project_members m JOIN app.projects p ON p.id = m.project_id AND p.deleted_at IS NULL
        WHERE p.org_id = o.id AND m.user_id <> u.id
    )
      AND NOT EXISTS (
        SELECT 1 FROM app.invites i JOIN app.projects p ON p.id = i.project_id AND p.deleted_at IS NULL
        WHERE p.org_id = o.id AND i.revoked_at IS NULL AND i.expires_at > $1 AND i.uses < i.max_uses
    )
      AND NOT EXISTS (SELECT 1 FROM app.org_handles h WHERE h.org_id = o.id)
      AND NOT EXISTS (SELECT 1 FROM app.orgs x WHERE x.personal_of = u.id AND x.deleted_at IS NULL)
    RETURNING o.id, o.personal_of
), noted AS (
    INSERT INTO app.org_adoption (kind, user_id, org_id, created_at)
    SELECT 'account_marked', personal_of, id, $1 FROM marked
    ON CONFLICT (kind, user_id, org_id) DO NOTHING
)
SELECT count(*) FROM marked`

	// Step 5: everyone else whose email is confirmed.
	adoptOpen = `
SELECT u.id::text FROM app.users u
WHERE u.email_verified AND NOT EXISTS (
    SELECT 1 FROM app.orgs o WHERE o.personal_of = u.id AND o.deleted_at IS NULL
)
ORDER BY u.id`
)

func (d *DB) AdoptAccounts(ctx context.Context, approved bool, at time.Time) (store.Adoption, error) {
	var out store.Adoption
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return out, mapErr(err)
	}
	defer tx.Rollback(ctx)
	// Of two servers that start at once the second waits, then sees the row.
	if err := exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtextextended('org_adoption', 0))`); err != nil {
		return out, mapErr(err)
	}
	var done bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM app.org_adoption WHERE kind = 'done')`).Scan(&done); err != nil || done {
		return out, mapErr(err)
	}
	for _, step := range []struct {
		sql string
		n   *int
	}{{adoptJoin, &out.Joined}, {adoptLinks, &out.Links}, {adoptMark, &out.Marked}} {
		if err := tx.QueryRow(ctx, step.sql, at).Scan(step.n); err != nil {
			return store.Adoption{}, mapErr(err)
		}
	}
	people, err := collectIDs(ctx, tx, adoptOpen)
	if err != nil {
		return store.Adoption{}, err
	}
	for _, id := range people {
		if err := ensureAccount(ctx, tx, id, at); err != nil {
			return store.Adoption{}, err
		}
	}
	out.Opened = len(people)
	if err := exec(ctx, tx, `
INSERT INTO app.org_adoption (kind, user_id, org_id, created_at)
SELECT 'account_made', o.personal_of, o.id, $2 FROM app.orgs o
WHERE o.personal_of = ANY($1::uuid[]) AND o.deleted_at IS NULL
ON CONFLICT (kind, user_id, org_id) DO NOTHING`, people, at); err != nil {
		return store.Adoption{}, mapErr(err)
	}
	if out.Touches() && !approved {
		return out, store.ErrAdoptionNeedsYes
	}
	out.Ran = true
	if err := exec(ctx, tx, `INSERT INTO app.org_adoption (kind, created_at) VALUES ('done', $1)`, at); err != nil {
		return store.Adoption{}, mapErr(err)
	}
	return out, mapErr(tx.Commit(ctx))
}

func (d *DB) ListAdoptionMails(ctx context.Context) ([]store.AdoptionMail, error) {
	rows, err := d.pool.Query(ctx, `
SELECT a.org_id, o.name, w.user_id, a.user_id, u.name, a.returned, a.emailed_at IS NULL, a.owner_emailed_at IS NULL,
       ARRAY(SELECT p.name FROM app.projects p
             JOIN app.project_members m ON m.project_id = p.id AND m.user_id = a.user_id AND `+roleCounts+`
             WHERE p.org_id = a.org_id AND p.deleted_at IS NULL ORDER BY p.name, p.id)
FROM app.org_adoption a
JOIN app.orgs o ON o.id = a.org_id AND o.deleted_at IS NULL
JOIN app.org_members w ON w.org_id = o.id AND w.role = 'owner'
JOIN app.org_members c ON c.org_id = o.id AND c.user_id = a.user_id
JOIN app.users u ON u.id = a.user_id
WHERE a.kind = 'joined' AND (a.emailed_at IS NULL OR a.owner_emailed_at IS NULL)
ORDER BY a.org_id, u.name, a.user_id`)
	if err != nil {
		return nil, mapErr(err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.AdoptionMail, error) {
		var m store.AdoptionMail
		err := row.Scan(&m.OrgID, &m.OrgName, &m.OwnerID, &m.UserID, &m.Name, &m.Returned, &m.Person, &m.Owner, &m.Projects)
		return m, err
	})
	return out, mapErr(err)
}

func (d *DB) MarkAdoptionMail(ctx context.Context, orgID, userID uuid.UUID, owner bool, at time.Time) error {
	column := "emailed_at"
	if owner {
		column = "owner_emailed_at"
	}
	return mapErr(exec(ctx, d.pool, `
UPDATE app.org_adoption SET `+column+` = $3 WHERE kind = 'joined' AND org_id = $1::uuid AND user_id = $2::uuid`, orgID.String(), userID.String(), at))
}
