-- Read only: whom the first start with api-v1 v1.126 would move, and what
-- else it would change (docs/spec-personal-spaces.md, "Migration 0078").
-- Run it by hand as a role that can read app, before the release, on the
-- database of the older server. It gives the same answer after migration
-- 0078, until the new server has started. TestAdoptionListAgrees compares it
-- with what the server does.
--
-- It prints names, never an email address.
BEGIN READ ONLY;

WITH person AS (
    SELECT u.id, u.email_verified,
           CASE WHEN btrim(u.name) = '' OR u.name LIKE '%@%' THEN 'person ' || left(u.id::text, 8) ELSE u.name END AS name
    FROM app.users u
), org AS (
    SELECT o.id, o.name, o.slug, o.created_by, w.user_id AS owner_id
    FROM app.orgs o LEFT JOIN app.org_members w ON w.org_id = o.id AND w.role = 'owner'
    WHERE o.deleted_at IS NULL
), role AS (
    SELECT m.user_id, m.project_id, m.role, p.org_id, p.name AS project, p.slug,
           EXISTS (SELECT 1 FROM app.org_members c WHERE c.org_id = p.org_id AND c.user_id = m.user_id) AS in_org,
           -- The mark is a column of migration 0078, so it is read in a way that also works before.
           COALESCE((to_jsonb(m)->>'outside')::boolean, false) AS marked
    FROM app.project_members m
    JOIN app.projects p ON p.id = m.project_id AND p.deleted_at IS NULL
    JOIN org o ON o.id = p.org_id
), demo AS (
    SELECT r.user_id, r.org_id FROM role r
    WHERE NOT r.in_org AND r.role = 'admin' AND r.slug ~ '^demo-s(0[1-9]|1[0-2])$'
    GROUP BY r.user_id, r.org_id HAVING count(*) = 12
), outside AS (
    SELECT r.* FROM role r LEFT JOIN demo d ON d.user_id = r.user_id AND d.org_id = r.org_id
    WHERE NOT r.in_org AND (r.marked OR (d.user_id IS NOT NULL AND r.slug ~ '^demo-s(0[1-9]|1[0-2])$'))
), joins AS (
    SELECT r.user_id, r.org_id, string_agg(r.project || ' (' || r.role || ')', ', ' ORDER BY r.project) AS projects,
           EXISTS (
               SELECT 1 FROM app.audit_log a
               WHERE a.org_id = r.org_id AND a.action = 'org_member.remove' AND a.decision = 'allowed'
                 AND a.detail->>'user_id' = r.user_id::text
           ) AS returned
    FROM role r JOIN org o ON o.id = r.org_id AND o.owner_id IS NOT NULL
    WHERE NOT r.in_org AND NOT EXISTS (
        SELECT 1 FROM outside x WHERE x.user_id = r.user_id AND x.project_id = r.project_id
    )
    GROUP BY r.user_id, r.org_id
), link AS (
    SELECT i.id, i.created_by, i.role, p.org_id, p.name AS project,
           EXISTS (
               SELECT 1 FROM app.org_members c
               WHERE c.org_id = p.org_id AND c.user_id = i.created_by AND c.role IN ('owner', 'admin')
           ) AS stays
    FROM app.invites i JOIN app.projects p ON p.id = i.project_id AND p.deleted_at IS NULL
    WHERE i.revoked_at IS NULL AND i.expires_at > now() AND i.uses < i.max_uses
), signup AS (
    SELECT o.id, o.name, o.created_by,
           concat_ws(', ',
               CASE WHEN o.owner_id IS DISTINCT FROM o.created_by THEN 'has another owner' END,
               CASE WHEN right(o.name, 6) <> '''s org' THEN 'was renamed' END,
               CASE WHEN EXISTS (SELECT 1 FROM app.org_handles h WHERE h.org_id = o.id) THEN 'has a unique name' END,
               CASE WHEN EXISTS (SELECT 1 FROM app.org_members c WHERE c.org_id = o.id AND c.user_id <> o.created_by)
                      OR EXISTS (SELECT 1 FROM role r WHERE r.org_id = o.id AND r.user_id <> o.created_by) THEN 'has other people' END,
               CASE WHEN EXISTS (SELECT 1 FROM link l WHERE l.org_id = o.id AND l.stays) THEN 'has an open invite link' END
           ) AS why
    FROM org o JOIN person u ON u.id = o.created_by AND u.email_verified
    WHERE o.slug = 'u-' || left(replace(u.id::text, '-', ''), 12)
), line AS (
    SELECT 1 AS step, 'stays outside' AS what, u.name AS who, o.name AS org, 'projects: ' || count(*) AS detail
    FROM outside x JOIN person u ON u.id = x.user_id JOIN org o ON o.id = x.org_id GROUP BY x.user_id, x.org_id, u.name, o.name
    UNION ALL
    SELECT 2, CASE WHEN j.returned THEN 'joins, was removed before' ELSE 'joins' END, u.name, o.name, j.projects
    FROM joins j JOIN person u ON u.id = j.user_id JOIN org o ON o.id = j.org_id
    UNION ALL
    SELECT 3, 'invite link ends', u.name, o.name, l.project || ' (' || l.role || ')'
    FROM link l JOIN person u ON u.id = l.created_by JOIN org o ON o.id = l.org_id WHERE NOT l.stays
    UNION ALL
    SELECT 4, 'becomes the account', u.name, s.name, ''
    FROM signup s JOIN person u ON u.id = s.created_by WHERE s.why = ''
    UNION ALL
    SELECT 5, 'gets a new, empty account', u.name, '', ''
    FROM person u WHERE u.email_verified AND NOT EXISTS (SELECT 1 FROM signup s WHERE s.created_by = u.id AND s.why = '')
    UNION ALL
    SELECT 6, 'stays an organization', u.name, s.name, s.why
    FROM signup s JOIN person u ON u.id = s.created_by WHERE s.why <> ''
)
SELECT step, what, who, org, detail FROM (
    SELECT step, what, who, org, detail FROM line
    UNION ALL
    SELECT 0, 'number of lines in step ' || n, '', '', (SELECT count(*) FROM line WHERE step = n)::text FROM generate_series(1, 6) AS n
) AS list
ORDER BY step, what DESC, org, who, detail;

ROLLBACK;
