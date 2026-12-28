-- Hand-run rollback for 0078_personal_spaces.sql. --migrate does not apply
-- this file. Roll the API back first, then run it as deploybot_owner.
--
-- It takes back the memberships the adoption gave, unless somebody raised them
-- since, and marks the accounts it made as deleted when they are still empty
-- (the audit log points at them, so the rows stay). Project roles were never
-- touched. Revoked invite links stay revoked. Every project is private to the
-- older server, which knows no visibility.
--
-- After this script, delete the applied row before --migrate will run 0078
-- again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0078_personal_spaces.sql';

BEGIN;

DELETE FROM app.org_members m USING app.org_adoption a
WHERE a.kind = 'joined' AND a.org_id = m.org_id AND a.user_id = m.user_id AND m.role = 'member';

UPDATE app.orgs o SET deleted_at = now()
FROM app.org_adoption a
WHERE a.kind = 'account_made' AND a.org_id = o.id AND o.deleted_at IS NULL AND o.personal_of IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM app.projects p WHERE p.org_id = o.id)
  AND NOT EXISTS (SELECT 1 FROM app.hosts h WHERE h.org_id = o.id)
  AND NOT EXISTS (SELECT 1 FROM app.org_domains d WHERE d.org_id = o.id)
  AND NOT EXISTS (SELECT 1 FROM app.org_handles n WHERE n.org_id = o.id)
  AND NOT EXISTS (SELECT 1 FROM app.org_members m WHERE m.org_id = o.id AND m.user_id <> o.personal_of);

DROP INDEX app.audit_log_owner_passed_idx;
DROP TABLE app.org_adoption;

GRANT INSERT, UPDATE ON TABLE app.project_members TO deploybot_api;
ALTER TABLE app.project_members DROP COLUMN outside;
ALTER TABLE app.projects DROP COLUMN visibility;
ALTER TABLE app.orgs DROP COLUMN personal_of;

COMMIT;
