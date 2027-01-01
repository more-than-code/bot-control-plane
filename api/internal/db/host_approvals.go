package db

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Host approval requests (api-v1 v1.104, migration 0064). The items are one
// jsonb array: the machines asked for and each one's result.

// hostApprovalTable is the shared request SQL for this table. Its subject is
// the org, which CreateHostApproval matches itself: there is no project_id
// and nothing is replaced.
var hostApprovalTable = requestTable{name: "app.host_approval_requests", lockPrefix: "host_approval_requests:"}

const hostApprovalSelect = `
SELECT r.user_id, r.org_id, r.grant_project_id::text, r.grant_level, r.grants, r.reason, r.client_name, r.client_host,
       r.state, r.items, r.created_at, r.expires_at, r.done_at, coalesce(r.via, '')
FROM app.host_approval_requests r
JOIN app.orgs o ON o.id = r.org_id AND o.deleted_at IS NULL
WHERE r.id_hash = $1`

func (d *DB) CreateHostApproval(ctx context.Context, hash []byte, in store.HostApprovalRequest) (store.HostApprovalRequest, error) {
	none := store.HostApprovalRequest{}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return none, mapErr(err)
	}
	defer tx.Rollback(ctx)
	if err := hostApprovalTable.lockCreates(ctx, tx, in.UserID); err != nil {
		return none, err
	}
	var same bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM app.host_approval_requests
    WHERE user_id = $1::uuid AND org_id = $2::uuid AND state = 'pending' AND expires_at > $3
)`, in.UserID.String(), in.OrgID.String(), in.CreatedAt).Scan(&same); err != nil {
		return none, mapErr(err)
	}
	if same {
		return none, store.ErrHostApprovalOpen
	}
	open, err := hostApprovalTable.openCount(ctx, tx, in.UserID, in.CreatedAt)
	if err != nil {
		return none, err
	}
	if open >= store.MaxOpenRequests {
		return none, store.ErrTooManyHostApprovals
	}
	in.ExpiresAt = in.CreatedAt
	for _, i := range enrollLockOrder(in.Items) {
		if in.Items[i].State != store.HostApprovalWaiting {
			continue
		}
		var until time.Time
		err := tx.QueryRow(ctx, `
UPDATE app.enroll_requests SET expires_at = greatest(expires_at, created_at + make_interval(secs => $3))
WHERE id = $1::uuid AND status = 'pending' AND expires_at > $2
RETURNING expires_at`, in.Items[i].EnrollID.String(), in.CreatedAt, store.HostApprovalWait.Seconds()).Scan(&until)
		if errors.Is(err, pgx.ErrNoRows) {
			return none, store.ErrState
		}
		if err != nil {
			return none, mapErr(err)
		}
		if until.After(in.ExpiresAt) {
			in.ExpiresAt = until
		}
	}
	items, err := json.Marshal(in.Items)
	if err != nil {
		return none, store.ErrInvalid
	}
	grants, project, level, err := grantColumns(in.Grants)
	if err != nil {
		return none, err
	}
	if err := exec(ctx, tx, `
INSERT INTO app.host_approval_requests (
    id_hash, user_id, org_id, grant_project_id, grant_level, reason, client_name, client_host, state, items, created_at, expires_at, grants, via
) VALUES ($1, $2::uuid, $3::uuid, $4::uuid, $5, $6, $7, $8, 'pending', $9, $10, $11, $12, nullif($13, ''))
`, hash, in.UserID.String(), in.OrgID.String(), project, level, in.Reason, in.ClientName, in.ClientHost, items, in.CreatedAt, in.ExpiresAt, grants, in.Via); err != nil {
		return none, mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return none, mapErr(err)
	}
	in.State, in.DoneAt = store.RequestPending, nil
	return in, nil
}

// enrollLockOrder is the indexes of items in the order their enrol requests
// are locked, the same for every transaction, so two requests that list the
// same machines never wait for each other in a circle.
func enrollLockOrder(items []store.HostApprovalItem) []int {
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int {
		return cmp.Compare(items[a].EnrollID.String(), items[b].EnrollID.String())
	})
	return order
}

// grantColumns is grants as the columns of a request: the list, and the two
// nullable columns from before it (migration 0088), set for one project, so
// an API from before 0088 still reads that one.
func grantColumns(grants []store.TokenGrant) (list []byte, project, level *string, err error) {
	if grants == nil {
		grants = []store.TokenGrant{}
	}
	if list, err = json.Marshal(grants); err != nil {
		return nil, nil, nil, store.ErrInvalid
	}
	if one := store.OneGrant(grants); one != nil {
		id := one.ProjectID.String()
		project, level = &id, &one.Level
	}
	return list, project, level, nil
}

// scanGrants reads what grantColumns wrote. A row from before 0088 has an
// empty list and its project in the two older columns.
func scanGrants(list []byte, project, level *string) ([]store.TokenGrant, error) {
	var grants []store.TokenGrant
	if err := json.Unmarshal(list, &grants); err != nil {
		return nil, store.ErrInvalid
	}
	if len(grants) == 0 && project != nil && level != nil {
		id, err := parseID(*project)
		if err != nil {
			return nil, err
		}
		grants = []store.TokenGrant{{ProjectID: id, Level: *level}}
	}
	if len(grants) == 0 {
		return nil, nil
	}
	return grants, nil
}

func (d *DB) GetHostApproval(ctx context.Context, hash []byte) (store.HostApprovalRequest, error) {
	return scanHostApproval(d.pool.QueryRow(ctx, hostApprovalSelect, hash))
}

func (d *DB) ApproveHostApproval(ctx context.Context, hash []byte, userID uuid.UUID, codes []string, grants []store.TokenGrant, at time.Time) (store.HostApprovalRequest, error) {
	return d.endHostApproval(ctx, hash, userID, at, func(tx pgx.Tx, req *store.HostApprovalRequest) error {
		approval := store.EnrollApproval{OrgID: req.OrgID, Grants: grants, By: userID}
		if err := checkEnrollGrants(ctx, tx, approval); err != nil {
			return err
		}
		for _, i := range enrollLockOrder(req.Items) {
			it := &req.Items[i]
			if it.State != store.HostApprovalWaiting {
				continue
			}
			ticked := slices.Contains(codes, it.Code)
			var block store.HostApprovalBlock
			if ticked {
				r, err := scanEnrollRequest(tx.QueryRow(ctx, `SELECT `+enrollCols+` FROM app.enroll_requests WHERE id = $1::uuid FOR UPDATE`, it.EnrollID.String()))
				if err != nil && !errors.Is(err, store.ErrNotFound) {
					return err
				}
				block = store.HostApprovalCheck(r, err == nil, req.OrgID, at)
				if block.Code == "" {
					if err := writeEnrollApproval(ctx, tx, r.ID, approval, at); err != nil {
						return err
					}
				}
			}
			it.Settle(ticked, block)
		}
		items, err := json.Marshal(req.Items)
		if err != nil {
			return store.ErrInvalid
		}
		list, project, level, err := grantColumns(grants)
		if err != nil {
			return err
		}
		if err := exec(ctx, tx, `
UPDATE app.host_approval_requests
SET items = $2, grant_project_id = $3::uuid, grant_level = $4, state = 'approved', done_at = $5, grants = $6
WHERE id_hash = $1
`, hash, items, project, level, at, list); err != nil {
			return mapErr(err)
		}
		req.Grants, req.State = grants, store.RequestApproved
		return nil
	})
}

func (d *DB) DeclineHostApproval(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	_, err := d.endHostApproval(ctx, hash, userID, at, func(tx pgx.Tx, req *store.HostApprovalRequest) error {
		req.State = store.RequestDeclined
		return mapErr(exec(ctx, tx, `
UPDATE app.host_approval_requests SET state = 'declined', done_at = $2 WHERE id_hash = $1
`, hash, at))
	})
	return err
}

// endHostApproval runs write on userID's open request with its row locked
// and returns the request as write left it, done at at.
func (d *DB) endHostApproval(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time, write func(pgx.Tx, *store.HostApprovalRequest) error) (store.HostApprovalRequest, error) {
	none := store.HostApprovalRequest{}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return none, mapErr(err)
	}
	defer tx.Rollback(ctx)
	req, err := scanHostApproval(tx.QueryRow(ctx, hostApprovalSelect+` FOR UPDATE OF r`, hash))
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
	if err := tx.Commit(ctx); err != nil {
		return none, mapErr(err)
	}
	req.DoneAt = &at
	return req, nil
}

func scanHostApproval(row pgx.Row) (store.HostApprovalRequest, error) {
	var (
		r              store.HostApprovalRequest
		project, level *string
		grants, items  []byte
	)
	err := row.Scan(&r.UserID, &r.OrgID, &project, &level, &grants, &r.Reason, &r.ClientName, &r.ClientHost,
		&r.State, &items, &r.CreatedAt, &r.ExpiresAt, &r.DoneAt, &r.Via)
	if err != nil {
		return store.HostApprovalRequest{}, mapErr(err)
	}
	if r.Grants, err = scanGrants(grants, project, level); err != nil {
		return store.HostApprovalRequest{}, err
	}
	if err := json.Unmarshal(items, &r.Items); err != nil {
		return store.HostApprovalRequest{}, store.ErrInvalid
	}
	return r, nil
}

func (d *DB) EnrollRequestByID(ctx context.Context, id uuid.UUID) (store.EnrollRequest, error) {
	return scanEnrollRequest(d.pool.QueryRow(ctx, `SELECT `+enrollCols+` FROM app.enroll_requests WHERE id = $1::uuid`, id.String()))
}

func (d *DB) HostApprovalOf(ctx context.Context, enrollID uuid.UUID) ([]byte, error) {
	var hash []byte
	err := d.pool.QueryRow(ctx, `
SELECT id_hash FROM app.host_approval_requests
WHERE state = 'approved'
  AND items @> jsonb_build_array(jsonb_build_object('enroll_id', $1::text, 'state', 'approved'))
LIMIT 1`, enrollID.String()).Scan(&hash)
	return hash, mapErr(err)
}

func (d *DB) DeleteOldHostApprovals(ctx context.Context, before time.Time) error {
	_, err := d.pool.Exec(ctx, `
DELETE FROM app.host_approval_requests WHERE coalesce(done_at, expires_at) < $1`, before)
	return mapErr(err)
}
