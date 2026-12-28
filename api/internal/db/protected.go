package db

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Protected projects and unlocks (api-v1 v1.103, migration 0063).

var unlockRequestTable = requestTable{name: "app.unlock_requests", lockPrefix: "unlock_requests:", subject: []string{"grant_id"}}

const unlockRequestSelect = `
SELECT r.id_hash, r.user_id, r.project_id, r.grant_id, r.reason, r.state, r.created_at, r.expires_at,
       r.done_at, r.unlock_until, r.ended_at, c.name, g.created_at, g.last_used_at, g.revoked_at IS NOT NULL
FROM app.unlock_requests r
JOIN app.projects p ON p.id = r.project_id AND p.deleted_at IS NULL
JOIN app.oauth_grants g ON g.id = r.grant_id
JOIN app.oauth_clients c ON c.id = g.client_id
`

// openUnlockWhere is an unlock that holds at $1.
const openUnlockWhere = `r.state = 'approved' AND r.ended_at IS NULL AND r.unlock_until > $1
  AND g.revoked_at IS NULL AND p.protected`

func scanUnlockRequest(row pgx.Row) (store.UnlockRequest, error) {
	var r store.UnlockRequest
	err := row.Scan(&r.Hash, &r.UserID, &r.ProjectID, &r.GrantID, &r.Reason, &r.State, &r.CreatedAt, &r.ExpiresAt,
		&r.DoneAt, &r.UnlockUntil, &r.EndedAt, &r.ClientName, &r.ConnectedAt, &r.LastUsedAt, &r.GrantRevoked)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.UnlockRequest{}, store.ErrNotFound
	}
	return r, mapErr(err)
}

// lockProjectUnlocks makes approvals and switches of one project run one at
// a time, so a switch can not miss an unlock that is being approved.
func lockProjectUnlocks(ctx context.Context, tx pgx.Tx, projectID uuid.UUID) error {
	return mapErr(exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtextextended('unlock:' || $1::text, 0))`, projectID.String()))
}

// endUnlockTx ends the project's approved unlock that is not yet marked as
// ended, and returns it when it still held at at.
func endUnlockTx(ctx context.Context, tx pgx.Tx, projectID uuid.UUID, at time.Time) (*store.UnlockRequest, error) {
	open, err := scanUnlockRequest(tx.QueryRow(ctx, unlockRequestSelect+`WHERE r.project_id = $2::uuid AND `+openUnlockWhere, at, projectID.String()))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	found := err == nil
	if err := exec(ctx, tx, `
UPDATE app.unlock_requests SET ended_at = LEAST($2, unlock_until)
WHERE project_id = $1::uuid AND state = 'approved' AND ended_at IS NULL`, projectID.String(), at); err != nil {
		return nil, mapErr(err)
	}
	if !found {
		return nil, nil
	}
	open.EndedAt = &at
	return &open, nil
}

const (
	// The open invite links of every project in the organization: each brings
	// people into it, a step closer to the protected project (api-v1 v1.126).
	openInviteWhere = `project_id IN (SELECT o.id FROM app.projects p JOIN app.projects o ON o.org_id = p.org_id WHERE p.id = $1::uuid)
  AND revoked_at IS NULL AND expires_at > $2 AND uses < max_uses`
	openJoinTokenWhere = `grant_project_id = $1::uuid AND revoked_at IS NULL AND used_at IS NULL AND expires_at > $2`
)

func (d *DB) SetProjectProtected(ctx context.Context, projectID uuid.UUID, on bool, at time.Time) (store.ProtectionChange, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return store.ProtectionChange{}, mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := lockProjectUnlocks(ctx, tx, projectID); err != nil {
		return store.ProtectionChange{}, err
	}
	// The organization is locked too: no invite link may be made or accepted
	// in it while its open ones are revoked.
	if _, err := lockProject(ctx, tx, projectID); err != nil {
		return store.ProtectionChange{}, err
	}
	var was bool
	if err := tx.QueryRow(ctx, `SELECT protected FROM app.projects WHERE id = $1::uuid`, projectID.String()).Scan(&was); err != nil {
		return store.ProtectionChange{}, mapErr(err)
	}
	if was == on {
		return store.ProtectionChange{}, nil
	}
	out := store.ProtectionChange{Changed: true}
	if out.Ended, err = endUnlockTx(ctx, tx, projectID, at); err != nil {
		return store.ProtectionChange{}, err
	}
	if err := exec(ctx, tx, `UPDATE app.projects SET protected = $2 WHERE id = $1::uuid`, projectID.String(), on); err != nil {
		return store.ProtectionChange{}, mapErr(err)
	}
	if on {
		tag, err := tx.Exec(ctx, `UPDATE app.invites SET revoked_at = $2 WHERE `+openInviteWhere, projectID.String(), at)
		if err != nil {
			return store.ProtectionChange{}, mapErr(err)
		}
		out.Revoked.Invites = int(tag.RowsAffected())
		tag, err = tx.Exec(ctx, `UPDATE app.join_tokens SET revoked_at = $2 WHERE `+openJoinTokenWhere, projectID.String(), at)
		if err != nil {
			return store.ProtectionChange{}, mapErr(err)
		}
		out.Revoked.JoinTokens = int(tag.RowsAffected())
		for _, q := range []string{
			`UPDATE app.assistant_actions SET state = 'withdrawn', decided_at = $2 WHERE state = 'waiting' AND project_id = $1::uuid`,
			`UPDATE app.catalog_confirmations SET used_at = $2 WHERE used_at IS NULL AND project_id = $1::uuid`,
			`UPDATE app.service_confirmations SET used_at = $2 WHERE used_at IS NULL AND project_id = $1::uuid`,
			`UPDATE app.catalog_write_confirmations SET used_at = $2 WHERE used_at IS NULL AND project_id = $1::uuid`,
			`UPDATE app.env_set_confirmations SET used_at = $2 WHERE used_at IS NULL AND project_id = $1::uuid`,
			`UPDATE app.edge_confirmations SET used_at = $2 WHERE used_at IS NULL AND (project_id = $1::uuid
    OR domain_id IN (SELECT a.domain_id FROM app.domain_assignments a WHERE a.project_id = $1::uuid))`,
		} {
			if err := exec(ctx, tx, q, projectID.String(), at); err != nil {
				return store.ProtectionChange{}, mapErr(err)
			}
		}
	}
	return out, mapErr(tx.Commit(ctx))
}

func (d *DB) CountProtectionRevokes(ctx context.Context, projectID uuid.UUID, at time.Time) (store.ProtectionRevokes, error) {
	var n store.ProtectionRevokes
	err := d.pool.QueryRow(ctx, `
SELECT (SELECT count(*) FROM app.invites WHERE `+openInviteWhere+`),
       (SELECT count(*) FROM app.join_tokens WHERE `+openJoinTokenWhere+`)`, projectID.String(), at).Scan(&n.Invites, &n.JoinTokens)
	return n, mapErr(err)
}

func (d *DB) HostProtectedProjects(ctx context.Context, hostID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := d.pool.Query(ctx, `
SELECT p.id FROM app.host_access a
JOIN app.projects p ON p.id = a.project_id AND p.deleted_at IS NULL AND p.protected
WHERE a.host_id = $1::uuid AND a.level = 'deploy'
ORDER BY p.id`, hostID.String())
	if err != nil {
		return nil, mapErr(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	return out, mapErr(err)
}

func (d *DB) OrgHasProtectedProject(ctx context.Context, orgID uuid.UUID) (bool, error) {
	var has bool
	err := d.pool.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM app.projects WHERE org_id = $1::uuid AND deleted_at IS NULL AND protected)`, orgID.String()).Scan(&has)
	return has, mapErr(err)
}

// changesProject is true for a user (SQL expression user) who can change the
// project p: see store.ProjectChanger.
func changesProject(user string) string {
	return `(EXISTS (
    SELECT 1 FROM app.org_members om
    WHERE om.org_id = p.org_id AND om.user_id = ` + user + ` AND om.role IN ('owner', 'admin')
) OR EXISTS (
    SELECT 1 FROM app.project_members m
    WHERE m.project_id = p.id AND m.user_id = ` + user + ` AND ` + roleCounts + ` AND (m.role IN ('owner', 'admin') OR EXISTS (
        SELECT 1 FROM app.catalog_entries e
        JOIN app.catalog_grants cg ON cg.entry_id = e.id
        WHERE e.project_id = p.id AND cg.subject IN ('role:' || m.role, 'user:' || m.user_id::text)
          AND cg.actions && ARRAY['run', 'stop', 'restart', 'deploy']::text[]
    ))
))`
}

func (d *DB) ListChangeableProtected(ctx context.Context, userID uuid.UUID) ([]store.Project, error) {
	rows, err := d.pool.Query(ctx, `
SELECT `+projectCols+`, ''::text, ''::text, p.created_by::text, p.created_at
FROM app.projects p
WHERE p.deleted_at IS NULL AND p.protected AND `+changesProject("$1::uuid")+`
ORDER BY p.id`, userID.String())
	if err != nil {
		return nil, mapErr(err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.Project, error) { return scanProject(row) })
	return out, mapErr(err)
}

func (d *DB) ListProjectChangers(ctx context.Context, projectID uuid.UUID) ([]store.ProjectChanger, error) {
	rows, err := d.pool.Query(ctx, `
SELECT u.id, u.email, u.name,
       COALESCE((SELECT m.role FROM app.project_members m WHERE m.project_id = p.id AND m.user_id = u.id AND `+roleCounts+`), ''),
       COALESCE((SELECT om.role FROM app.org_members om WHERE om.org_id = p.org_id AND om.user_id = u.id AND om.role IN ('owner', 'admin')), ''),
       EXISTS (SELECT 1 FROM app.passkeys k WHERE k.user_id = u.id)
FROM app.projects p
JOIN app.users u ON `+changesProject("u.id")+`
WHERE p.id = $1::uuid AND p.deleted_at IS NULL
ORDER BY lower(u.email) COLLATE "C", u.id`, projectID.String())
	if err != nil {
		return nil, mapErr(err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.ProjectChanger, error) {
		var c store.ProjectChanger
		err := row.Scan(&c.UserID, &c.Email, &c.Name, &c.Role, &c.OrgRole, &c.HasPasskey)
		return c, err
	})
	return out, mapErr(err)
}

func (d *DB) FindProject(ctx context.Context, orgName, slug string) (store.Project, error) {
	return scanProject(d.pool.QueryRow(ctx, `
SELECT `+projectCols+`, ''::text, ''::text, p.created_by::text, p.created_at
FROM app.projects p
JOIN app.orgs o ON o.id = p.org_id AND o.deleted_at IS NULL
WHERE p.slug = $2 AND p.deleted_at IS NULL AND COALESCE(`+currentHandle+`, o.slug) = $1`, orgName, slug))
}

func (d *DB) CreateUnlockRequest(ctx context.Context, hash []byte, in store.UnlockRequest) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := unlockRequestTable.lockCreates(ctx, tx, in.UserID); err != nil {
		return err
	}
	var protected bool
	if err := tx.QueryRow(ctx, `
SELECT protected FROM app.projects WHERE id = $1::uuid AND deleted_at IS NULL`, in.ProjectID.String()).Scan(&protected); err != nil {
		return mapErr(err)
	}
	if !protected {
		return store.ErrConflict
	}
	if err := unlockRequestTable.openSlot(ctx, tx, in.RequestMeta, store.ErrTooManyUnlockRequests, in.GrantID.String()); err != nil {
		return err
	}
	if err := exec(ctx, tx, `
INSERT INTO app.unlock_requests (id_hash, project_id, user_id, grant_id, reason, state, created_at, expires_at)
VALUES ($1, $2::uuid, $3::uuid, $4::uuid, $5, 'pending', $6, $7)
`, hash, in.ProjectID.String(), in.UserID.String(), in.GrantID.String(), in.Reason, in.CreatedAt, in.ExpiresAt); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) GetUnlockRequest(ctx context.Context, hash []byte) (store.UnlockRequest, error) {
	return scanUnlockRequest(d.pool.QueryRow(ctx, unlockRequestSelect+`WHERE r.id_hash = $1`, hash))
}

func (d *DB) ApproveUnlockRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) (store.UnlockRequest, error) {
	until := at.Add(store.UnlockFor)
	return d.answerUnlockRequest(ctx, hash, userID, at, func(tx pgx.Tx, req *store.UnlockRequest) error {
		var protected bool
		if err := tx.QueryRow(ctx, `
SELECT protected FROM app.projects WHERE id = $1::uuid AND deleted_at IS NULL`, req.ProjectID.String()).Scan(&protected); err != nil {
			return mapErr(err)
		}
		if !protected {
			return store.ErrConflict
		}
		if _, err := endUnlockTx(ctx, tx, req.ProjectID, at); err != nil {
			return err
		}
		req.State, req.DoneAt, req.UnlockUntil = store.RequestApproved, &at, &until
		return mapErr(exec(ctx, tx, `
UPDATE app.unlock_requests SET state = 'approved', done_at = $2, unlock_until = $3 WHERE id_hash = $1`, hash, at, until))
	})
}

func (d *DB) DeclineUnlockRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	_, err := d.answerUnlockRequest(ctx, hash, userID, at, func(tx pgx.Tx, _ *store.UnlockRequest) error {
		return mapErr(exec(ctx, tx, `
UPDATE app.unlock_requests SET state = 'declined', done_at = $2 WHERE id_hash = $1`, hash, at))
	})
	return err
}

// answerUnlockRequest runs write on userID's open request with the
// project's unlocks and the row locked.
func (d *DB) answerUnlockRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time, write func(pgx.Tx, *store.UnlockRequest) error) (store.UnlockRequest, error) {
	var none store.UnlockRequest
	first, err := d.GetUnlockRequest(ctx, hash)
	if err != nil {
		return none, err
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return none, mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := lockProjectUnlocks(ctx, tx, first.ProjectID); err != nil {
		return none, err
	}
	req, err := scanUnlockRequest(tx.QueryRow(ctx, unlockRequestSelect+`WHERE r.id_hash = $1 FOR UPDATE OF r`, hash))
	if err != nil {
		return none, err
	}
	if req.UserID != userID {
		return none, store.ErrNotFound
	}
	if err := req.OpenErr(at); err != nil {
		return none, err
	}
	if err := write(tx, &req); err != nil {
		return none, err
	}
	return req, mapErr(tx.Commit(ctx))
}

func (d *DB) OpenUnlock(ctx context.Context, projectID uuid.UUID, at time.Time) (store.UnlockRequest, error) {
	return scanUnlockRequest(d.pool.QueryRow(ctx, unlockRequestSelect+`WHERE r.project_id = $2::uuid AND `+openUnlockWhere, at, projectID.String()))
}

func (d *DB) EndUnlock(ctx context.Context, projectID uuid.UUID, at time.Time) (store.UnlockRequest, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return store.UnlockRequest{}, mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := lockProjectUnlocks(ctx, tx, projectID); err != nil {
		return store.UnlockRequest{}, err
	}
	ended, err := endUnlockTx(ctx, tx, projectID, at)
	if err != nil {
		return store.UnlockRequest{}, err
	}
	if ended == nil {
		return store.UnlockRequest{}, store.ErrNotFound
	}
	return *ended, mapErr(tx.Commit(ctx))
}

func (d *DB) EndUserUnlocks(ctx context.Context, userID uuid.UUID, at time.Time) ([]store.UnlockRequest, error) {
	rows, err := d.pool.Query(ctx, unlockRequestSelect+`WHERE r.user_id = $2::uuid AND `+openUnlockWhere+` ORDER BY r.project_id`, at, userID.String())
	if err != nil {
		return nil, mapErr(err)
	}
	open, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.UnlockRequest, error) { return scanUnlockRequest(row) })
	if err != nil {
		return nil, mapErr(err)
	}
	var out []store.UnlockRequest
	for _, r := range open {
		tag, err := d.pool.Exec(ctx, `
UPDATE app.unlock_requests SET ended_at = $2 WHERE id_hash = $1 AND state = 'approved' AND ended_at IS NULL`, r.Hash, at)
		if err != nil {
			return out, mapErr(err)
		}
		if tag.RowsAffected() == 1 {
			r.EndedAt = &at
			out = append(out, r)
		}
	}
	return out, nil
}

func (d *DB) ListProtectionAudit(ctx context.Context, userID uuid.UUID, actions []string, since time.Time, limit int) ([]store.AuditEntry, error) {
	// Each project's rows come from audit_log's (project_id, at) index.
	rows, err := d.pool.Query(ctx, `
SELECT a.id, a.at, a.actor_user_id, a.project_id, a.via, a.action, a.decision, a.error_code, a.detail
FROM app.projects p
JOIN app.audit_log a ON a.project_id = p.id AND a.at >= $3 AND a.action = ANY($2::text[]) AND a.decision = 'allowed'
WHERE p.deleted_at IS NULL AND (
    EXISTS (SELECT 1 FROM app.project_members m WHERE m.project_id = p.id AND m.user_id = $1::uuid AND m.role = 'owner' AND `+roleCounts+`)
    OR EXISTS (SELECT 1 FROM app.org_members om WHERE om.org_id = p.org_id AND om.user_id = $1::uuid AND om.role = 'owner')
)
ORDER BY a.at DESC, a.id DESC
LIMIT $4`, userID.String(), actions, since, pageLimit(limit))
	if err != nil {
		return nil, mapErr(err)
	}
	return collectAudit(rows)
}

func collectAudit(rows pgx.Rows) ([]store.AuditEntry, error) {
	defer rows.Close()
	out := []store.AuditEntry{}
	for rows.Next() {
		var e store.AuditEntry
		var id int64
		var detail []byte
		if err := rows.Scan(&id, &e.At, &e.ActorUserID, &e.ProjectID, &e.Via, &e.Action, &e.Decision, &e.ErrorCode, &detail); err != nil {
			return nil, mapErr(err)
		}
		e.ID = strconv.FormatInt(id, 10)
		if detail == nil {
			detail = []byte(`{}`)
		}
		e.Detail = detail
		out = append(out, e)
	}
	return out, mapErr(rows.Err())
}
