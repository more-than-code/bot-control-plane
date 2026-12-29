-- Your account, project visibility and roles marked outside (api-v1 v1.126,
-- spec docs/spec-personal-spaces.md, DD gf71). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching rollback
-- is 0078_personal_spaces.down.sql. --migrate does not apply *.down.sql.
-- (No semicolon or apostrophe in these comments: splitSQL does not skip
-- comments.)
--
-- This file changes no membership and makes no account. The new server does
-- that at its first start, once the operator has said yes
-- (BOT_API_ACCOUNTS_ADOPTION). It records what it did in app.org_adoption.

-- The person whose account the organization is, or NULL for any other.
ALTER TABLE app.orgs ADD COLUMN personal_of uuid NULL CONSTRAINT orgs_personal_of_fk REFERENCES app.users (id);
CREATE UNIQUE INDEX orgs_one_account ON app.orgs (personal_of) WHERE personal_of IS NOT NULL AND deleted_at IS NULL;

ALTER TABLE app.projects
    ADD COLUMN visibility text NOT NULL DEFAULT 'private',
    ADD CONSTRAINT projects_visibility_chk CHECK (visibility IN ('private', 'org_view'));

-- A role that counts without the organization. Only the operator of the
-- database sets it: deploybot_api may not write the column.
ALTER TABLE app.project_members ADD COLUMN outside boolean NOT NULL DEFAULT false;
REVOKE INSERT, UPDATE ON TABLE app.project_members FROM deploybot_api;
GRANT INSERT (project_id, user_id, role, added_by, created_at) ON TABLE app.project_members TO deploybot_api;
GRANT UPDATE (role) ON TABLE app.project_members TO deploybot_api;
GRANT SELECT, DELETE ON TABLE app.project_members TO deploybot_api;

GRANT UPDATE (personal_of) ON TABLE app.orgs TO deploybot_api;
GRANT UPDATE (visibility) ON TABLE app.projects TO deploybot_api;

-- What the first start did, for the emails and for undoing it. The one row of
-- kind done says that it ran.
CREATE TABLE app.org_adoption (
    kind text NOT NULL,
    user_id uuid NULL REFERENCES app.users (id) ON DELETE CASCADE,
    org_id uuid NULL REFERENCES app.orgs (id) ON DELETE CASCADE,
    -- Someone had removed the person from the organization before.
    returned boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL,
    -- When the joined person, and the owner of the organization, got the email.
    emailed_at timestamptz NULL,
    owner_emailed_at timestamptz NULL,
    CONSTRAINT org_adoption_kind_chk CHECK (kind IN ('joined', 'account_made', 'account_marked', 'done')),
    CONSTRAINT org_adoption_ids_chk CHECK ((kind = 'done') = (user_id IS NULL) AND (kind = 'done') = (org_id IS NULL)),
    CONSTRAINT org_adoption_unique UNIQUE (kind, user_id, org_id)
);
CREATE UNIQUE INDEX org_adoption_done ON app.org_adoption (kind) WHERE kind = 'done';
REVOKE ALL ON TABLE app.org_adoption FROM deploybot_api;
GRANT SELECT, INSERT ON TABLE app.org_adoption TO deploybot_api;
GRANT UPDATE (emailed_at, owner_emailed_at) ON TABLE app.org_adoption TO deploybot_api;

-- The bell reads the projects that passed to the owner of the organization.
CREATE INDEX audit_log_owner_passed_idx ON app.audit_log (at DESC, id DESC) WHERE action = 'project.owner_passed';

-- The demo account works in the twelve demo projects from outside their
-- organization, and must stay outside. No name, address or id is needed to
-- find it: one person who is admin of all twelve and not in the organization.
-- On another installation this finds nothing.
WITH demo AS (
    SELECT p.id, p.org_id, count(*) OVER (PARTITION BY p.org_id) AS n
    FROM app.projects p
    WHERE p.deleted_at IS NULL AND p.slug ~ '^demo-s(0[1-9]|1[0-2])$'
), helper AS (
    SELECT m.user_id, d.org_id
    FROM demo d
    JOIN app.project_members m ON m.project_id = d.id AND m.role = 'admin'
    WHERE d.n = 12 AND NOT EXISTS (
        SELECT 1 FROM app.org_members o WHERE o.org_id = d.org_id AND o.user_id = m.user_id
    )
    GROUP BY m.user_id, d.org_id
    HAVING count(*) = 12
)
UPDATE app.project_members m SET outside = true
FROM demo d, helper h
WHERE m.project_id = d.id AND h.org_id = d.org_id AND m.user_id = h.user_id;
