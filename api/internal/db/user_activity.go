package db

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// How far each user got (api-v1 v1.113, migration 0069). Every query starts
// from the account, never from a value a person typed.

// deployFailed is a finished deploy, not a rollback, that did not end well.
const deployFailed = `NOT d.in_flight AND d.outcome NOT IN ('succeeded', 'unchanged') AND d.task_action IS DISTINCT FROM 'rollback'`

// fillProgress sets Progress on every user of the list.
func (d *DB) fillProgress(ctx context.Context, users []store.ListedUser, since time.Time) error {
	if len(users) == 0 {
		return nil
	}
	ids := make([]string, len(users))
	at := make(map[string]*store.ListedUser, len(users))
	for i := range users {
		ids[i] = users[i].ID.String()
		at[ids[i]] = &users[i]
	}
	rows, err := d.pool.Query(ctx, `
WITH who AS (
    SELECT unnest($1::text[])::uuid AS id
), acts AS (
    SELECT a.actor_user_id AS id, max(a.at) AS last,
           min(a.at) FILTER (WHERE a.action = 'account.verified') AS verified,
           min(a.at) FILTER (WHERE a.action IN ('oauth.authorize', 'device.approve') AND a.decision = 'allowed') AS agent,
           min(a.at) FILTER (WHERE a.action = 'host.enroll_request.approve' AND a.decision = 'allowed') AS host,
           min(a.at) FILTER (WHERE a.action = 'catalog.create' AND a.decision = 'allowed') AS service,
           min(a.at) FILTER (WHERE a.action = 'catalog.deploy' AND a.decision = 'allowed' AND a.result = 'succeeded') AS deploy,
           count(*) FILTER (WHERE a.action = 'catalog.deploy' AND a.decision = 'allowed' AND a.result = 'succeeded') AS deploys,
           max(a.at) FILTER (WHERE a.action = 'catalog.deploy' AND a.decision = 'allowed' AND a.result IN ('succeeded', 'unchanged')) AS ended_well
    FROM app.audit_log a
    WHERE a.actor_user_id IN (SELECT id FROM who)
    GROUP BY a.actor_user_id
), grants AS (
    SELECT user_id AS id, min(created_at) AS at FROM app.oauth_grants GROUP BY user_id
), made AS (
    SELECT created_by AS id, min(created_at) AS at FROM app.projects GROUP BY created_by
), joined AS (
    SELECT created_by AS id, min(used_at) AS at FROM app.join_tokens WHERE used_by_host_id IS NOT NULL GROUP BY created_by
), hosts AS (
    SELECT m.user_id AS id, count(*) AS n
    FROM app.org_members m
    JOIN app.orgs o ON o.id = m.org_id AND o.deleted_at IS NULL
    JOIN app.hosts h ON h.org_id = m.org_id AND h.revoked_at IS NULL AND h.archived_at IS NULL
    WHERE m.role IN ('owner', 'admin')
    GROUP BY m.user_id
), failed AS (
    SELECT d.by_user AS id, count(*) AS n, max(d.finished_at) AS at,
           (array_agg(d.outcome ORDER BY d.finished_at DESC, d.id DESC))[1] AS outcome
    FROM app.image_deploys d
    LEFT JOIN acts ON acts.id = d.by_user
    WHERE d.by_user IN (SELECT id FROM who) AND `+deployFailed+`
      AND d.finished_at >= $2 AND (acts.ended_well IS NULL OR d.finished_at > acts.ended_well)
    GROUP BY d.by_user
)
SELECT who.id::text, acts.verified, least(acts.agent, grants.at), made.at, least(acts.host, joined.at), acts.service, acts.deploy,
       COALESCE(hosts.n, 0), COALESCE(acts.deploys, 0), acts.last,
       COALESCE(failed.n, 0), COALESCE(failed.at, 'epoch'), COALESCE(failed.outcome, '')
FROM who
LEFT JOIN acts ON acts.id = who.id
LEFT JOIN grants ON grants.id = who.id
LEFT JOIN made ON made.id = who.id
LEFT JOIN joined ON joined.id = who.id
LEFT JOIN hosts ON hosts.id = who.id
LEFT JOIN failed ON failed.id = who.id
`, ids, since)
	if err != nil {
		return mapErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var p store.UserProgress
		if err := rows.Scan(&id, &p.EmailConfirmedAt, &p.AgentConnectedAt, &p.ProjectMadeAt, &p.HostConnectedAt, &p.ServiceAddedAt, &p.DeployWorkedAt,
			&p.Hosts, &p.DeploysOK, &p.LastActionAt, &p.Failed.Count, &p.Failed.LastAt, &p.Failed.LastOutcome); err != nil {
			return mapErr(err)
		}
		u := at[id]
		if p.Failed.Count == 0 {
			p.Failed = store.DeployFailures{}
		}
		p.EmailConfirmedAt = store.EmailConfirmedAt(*u, p.EmailConfirmedAt)
		u.Progress = p
	}
	if err := rows.Err(); err != nil {
		return mapErr(err)
	}
	refused, err := d.pool.Query(ctx, `
SELECT actor_user_id::text, action, error_code, count(*), max(at)
FROM app.audit_log
WHERE actor_user_id = ANY ($1::text[]::uuid[]) AND at >= $2 AND decision = 'denied' AND error_code IS NOT NULL
GROUP BY actor_user_id, action, error_code
ORDER BY actor_user_id, action, error_code
`, ids, since)
	if err != nil {
		return mapErr(err)
	}
	defer refused.Close()
	for refused.Next() {
		var id string
		var r store.RefusedAction
		if err := refused.Scan(&id, &r.Action, &r.Code, &r.Count, &r.LastAt); err != nil {
			return mapErr(err)
		}
		at[id].Progress.Refused = append(at[id].Progress.Refused, r)
	}
	return mapErr(refused.Err())
}

func (d *DB) UserActivity(ctx context.Context, userID uuid.UUID, now, problemsSince, daysSince time.Time) (store.UserActivity, error) {
	users, _, err := d.listUsers(ctx, now, problemsSince, 1, &userID)
	if err != nil {
		return store.UserActivity{}, err
	}
	if len(users) == 0 {
		return store.UserActivity{}, store.ErrNotFound
	}
	out := store.UserActivity{User: users[0]}
	id := userID.String()
	if err := d.pool.QueryRow(ctx, `
SELECT (SELECT count(*) FROM app.org_members m JOIN app.orgs o ON o.id = m.org_id AND o.deleted_at IS NULL WHERE m.user_id = $1::uuid),
       (SELECT count(*) FROM app.image_deploys d WHERE d.by_user = $1::uuid AND `+deployFailed+`)
`, id).Scan(&out.Orgs, &out.DeploysFailed); err != nil {
		return store.UserActivity{}, mapErr(err)
	}
	if out.Agents, err = listOf(ctx, d, func(row pgx.Rows, v *string) error { return row.Scan(v) }, `
SELECT c.name FROM app.oauth_grants g JOIN app.oauth_clients c ON c.id = g.client_id
WHERE g.user_id = $1::uuid GROUP BY c.name ORDER BY max(g.created_at) DESC, c.name
`, id); err != nil {
		return store.UserActivity{}, err
	}
	if out.Hosts, err = listOf(ctx, d, func(row pgx.Rows, h *store.Host) error {
		var hostID string
		if err := row.Scan(&hostID, &h.AlwaysOn); err != nil {
			return err
		}
		parsed, err := parseID(hostID)
		h.ID = parsed
		return err
	}, `
SELECT h.id::text, h.always_on
FROM app.org_members m
JOIN app.orgs o ON o.id = m.org_id AND o.deleted_at IS NULL
JOIN app.hosts h ON h.org_id = m.org_id AND h.revoked_at IS NULL AND h.archived_at IS NULL
WHERE m.user_id = $1::uuid AND m.role IN ('owner', 'admin')
ORDER BY h.id
`, id); err != nil {
		return store.UserActivity{}, err
	}
	if out.Projects, err = listOf(ctx, d, func(row pgx.Rows, p *store.UserProject) error {
		return row.Scan(&p.Name, &p.Org, &p.Role, &p.Hosts, &p.Services, &p.MadeAt, &p.Deleted)
	}, `
SELECT p.name, o.name, COALESCE(m.role, ''),
       (SELECT count(*) FROM app.host_access x JOIN app.hosts h ON h.id = x.host_id AND h.revoked_at IS NULL AND h.archived_at IS NULL WHERE x.project_id = p.id),
       (SELECT count(*) FROM app.catalog_entries e WHERE e.project_id = p.id),
       p.created_at, p.deleted_at IS NOT NULL
FROM app.projects p
JOIN app.orgs o ON o.id = p.org_id
LEFT JOIN app.project_members m ON m.project_id = p.id AND m.user_id = $1::uuid AND `+roleCounts+`
WHERE (p.deleted_at IS NULL AND m.user_id IS NOT NULL) OR (p.deleted_at IS NOT NULL AND p.created_by = $1::uuid)
ORDER BY p.created_at DESC, p.id DESC
`, id); err != nil {
		return store.UserActivity{}, err
	}
	for _, p := range out.Projects {
		out.Services += p.Services
	}
	// A late result (detail "late") is a second row of the same deploy.
	out.Days, err = listOf(ctx, d, func(row pgx.Rows, c *store.ActionCount) error {
		return row.Scan(&c.Day, &c.Action, &c.Via, &c.Count, &c.Failed)
	}, `
SELECT (a.at AT TIME ZONE 'UTC')::date AS day, a.action, a.via, count(*),
       count(*) FILTER (WHERE a.decision = 'denied' OR a.error_code IS NOT NULL)
FROM app.audit_log a
WHERE a.actor_user_id = $1::uuid AND a.at >= $2 AND NOT a.detail ? 'late'
GROUP BY day, a.action, a.via
ORDER BY day DESC, a.action, a.via
`, id, daysSince)
	return out, err
}

func listOf[T any](ctx context.Context, d *DB, scan func(pgx.Rows, *T) error, sql string, args ...any) ([]T, error) {
	rows, err := d.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var v T
		if err := scan(rows, &v); err != nil {
			return nil, mapErr(err)
		}
		out = append(out, v)
	}
	return out, mapErr(rows.Err())
}
