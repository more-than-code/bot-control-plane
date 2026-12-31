package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Setup requests (api-v1 v1.76, migration 0046; several projects v1.100,
// migration 0061). The steps are one jsonb array: the proposal and each step
// result. A request for one project fills project_id, project_name and
// project_slug and leaves projects empty. One for several fills projects:
// project_id stays null, project_name holds the names for the open list and
// project_slug the sorted slugs, the subject. In the same way a request for
// several hosts fills hosts and leaves host_id null (v1.105, migration 0065).

// setupRequestTable is the shared request SQL for this table. Its subject
// (org, project slug, host) is matched by CreateSetupRequest itself, since
// project_id may be null.
var setupRequestTable = requestTable{name: "app.setup_requests", lockPrefix: "setup_requests:"}

// setupRequestFrom reads a request of a live org whose project, once set,
// is live too.
const setupRequestFrom = `
FROM app.setup_requests r
JOIN app.orgs o ON o.id = r.org_id AND o.deleted_at IS NULL
LEFT JOIN app.projects p ON p.id = r.project_id
WHERE r.id_hash = $1 AND (r.project_id IS NULL OR p.deleted_at IS NULL)`

const setupRequestCols = `r.user_id, r.org_id, r.project_id::text, r.project_name, r.project_slug, r.host_id::text,
       r.reason, r.state, r.steps, r.projects, r.hosts, r.created_at, r.expires_at, r.done_at, coalesce(r.via, '')`

func (d *DB) CreateSetupRequest(ctx context.Context, hash []byte, in store.SetupRequest) error {
	steps, err := json.Marshal(in.Steps)
	if err != nil {
		return store.ErrInvalid
	}
	project, projects, err := setupProjectCols(in.Projects)
	if err != nil {
		return err
	}
	hosts, err := json.Marshal(append([]store.SetupHost{}, in.Hosts...))
	if err != nil {
		return store.ErrInvalid
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := setupRequestTable.lockCreates(ctx, tx, in.UserID); err != nil {
		return err
	}
	if err := setupRequestTable.prune(ctx, tx, in.CreatedAt); err != nil {
		return err
	}
	// One open request per user and subject: the earlier one expires now.
	if err := exec(ctx, tx, `
UPDATE app.setup_requests SET expires_at = $5
WHERE user_id = $1::uuid AND org_id = $2::uuid AND project_slug = $3
  AND host_id IS NOT DISTINCT FROM $4::uuid
  AND ARRAY(SELECT h->>'id' FROM jsonb_array_elements(hosts) AS h ORDER BY (h->>'id') COLLATE "C") = $6::text[]
  AND state = 'pending' AND expires_at > $5`,
		in.UserID.String(), in.OrgID.String(), in.SubjectSlugs(), uuidText(in.HostID), in.CreatedAt, in.SubjectHosts()); err != nil {
		return mapErr(err)
	}
	open, err := setupRequestTable.openCount(ctx, tx, in.UserID, in.CreatedAt)
	if err != nil {
		return err
	}
	if open >= store.MaxOpenRequests {
		return store.ErrTooManySetupRequests
	}
	if err := exec(ctx, tx, `
INSERT INTO app.setup_requests (id_hash, user_id, org_id, project_id, project_name, project_slug, host_id,
                                reason, state, steps, projects, hosts, created_at, expires_at, via)
VALUES ($1, $2::uuid, $3::uuid, $4::uuid, $5, $6, $7::uuid, $8, 'pending', $9, $10, $11, $12, $13, nullif($14, ''))
`, hash, in.UserID.String(), in.OrgID.String(), project, in.ProjectNames(), in.SubjectSlugs(), uuidText(in.HostID),
		in.Reason, steps, projects, hosts, in.CreatedAt, in.ExpiresAt, in.Via); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) GetSetupRequest(ctx context.Context, hash []byte) (store.SetupRequest, error) {
	return scanSetupRequest(d.pool.QueryRow(ctx, `SELECT `+setupRequestCols+setupRequestFrom, hash))
}

func (d *DB) SaveSetupRequest(ctx context.Context, hash []byte, userID uuid.UUID, projects []store.SetupProject, steps []store.SetupStep, approved bool, at time.Time) error {
	raw, err := json.Marshal(steps)
	if err != nil {
		return store.ErrInvalid
	}
	project, rawProjects, err := setupProjectCols(projects)
	if err != nil {
		return err
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	req, err := lockSetupRequest(ctx, tx, hash)
	if err != nil {
		return err
	}
	if req.UserID != userID {
		return store.ErrNotFound
	}
	if req.State != store.RequestPending {
		return store.ErrRequestUsed
	}
	state, done := store.RequestPending, (*time.Time)(nil)
	if approved {
		state, done = store.RequestApproved, &at
	}
	if err := exec(ctx, tx, `
UPDATE app.setup_requests SET project_id = $2::uuid, projects = $3, steps = $4, state = $5, done_at = $6 WHERE id_hash = $1
`, hash, project, rawProjects, raw, state, done); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func (d *DB) DeclineSetupRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	req, err := lockSetupRequest(ctx, tx, hash)
	if err != nil {
		return err
	}
	if req.UserID != userID {
		return store.ErrNotFound
	}
	if err := req.OpenErr(at); err != nil {
		return err
	}
	if err := exec(ctx, tx, `
UPDATE app.setup_requests SET state = 'declined', done_at = $2 WHERE id_hash = $1
`, hash, at); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

// setupProjectCols is project_id and projects for the projects of a request.
func setupProjectCols(projects []store.SetupProject) (*string, []byte, error) {
	if len(projects) == 0 {
		return nil, nil, store.ErrInvalid
	}
	if len(projects) == 1 {
		if projects[0].ID == uuid.Nil {
			return nil, []byte("[]"), nil
		}
		return uuidText(&projects[0].ID), []byte("[]"), nil
	}
	raw, err := json.Marshal(projects)
	if err != nil {
		return nil, nil, store.ErrInvalid
	}
	return nil, raw, nil
}

// lockSetupRequest reads and locks one request.
func lockSetupRequest(ctx context.Context, tx pgx.Tx, hash []byte) (store.SetupRequest, error) {
	return scanSetupRequest(tx.QueryRow(ctx, `SELECT `+setupRequestCols+setupRequestFrom+`
FOR UPDATE OF r`, hash))
}

func scanSetupRequest(row pgx.Row) (store.SetupRequest, error) {
	var (
		s        store.SetupRequest
		one      store.SetupProject
		project  *string
		projects []byte
		host     *string
		steps    []byte
		hosts    []byte
	)
	err := row.Scan(&s.UserID, &s.OrgID, &project, &one.Name, &one.Slug, &host,
		&s.Reason, &s.State, &steps, &projects, &hosts, &s.CreatedAt, &s.ExpiresAt, &s.DoneAt, &s.Via)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.SetupRequest{}, store.ErrNotFound
	}
	if err != nil {
		return store.SetupRequest{}, mapErr(err)
	}
	if project != nil {
		if one.ID, err = parseID(*project); err != nil {
			return store.SetupRequest{}, err
		}
	}
	if host != nil {
		id, err := parseID(*host)
		if err != nil {
			return store.SetupRequest{}, err
		}
		s.HostID = &id
	}
	if err := json.Unmarshal(steps, &s.Steps); err != nil {
		return store.SetupRequest{}, store.ErrInvalid
	}
	if err := json.Unmarshal(projects, &s.Projects); err != nil {
		return store.SetupRequest{}, store.ErrInvalid
	}
	if err := json.Unmarshal(hosts, &s.Hosts); err != nil {
		return store.SetupRequest{}, store.ErrInvalid
	}
	if len(s.Projects) == 0 {
		s.Projects = []store.SetupProject{one}
	}
	return s, nil
}

// uuidText is id as text for a ::uuid parameter, or nil for SQL NULL.
func uuidText(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}
