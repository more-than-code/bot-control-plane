-- Several projects in one setup request (api-v1 v1.100, spec
-- docs/spec-mcp-create-org-project.md). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching
-- rollback is 0061_setup_request_projects.down.sql. --migrate does not
-- apply *.down.sql. (No semicolon or apostrophe in these comments:
-- splitSQL does not skip comments.)
--
-- projects is empty for a request for one project, which keeps using
-- project_id, project_name and project_slug. For several it lists each one
-- as key (its proposed slug), id, name and slug (id is the zero uuid until the project exists), and
-- project_id is null, project_name holds the names and project_slug the
-- sorted slugs, so one open request per subject still holds.

ALTER TABLE app.setup_requests
    ADD COLUMN projects jsonb NOT NULL DEFAULT '[]',
    ADD CONSTRAINT setup_requests_projects_chk CHECK (jsonb_typeof(projects) = 'array');

-- An approval writes the ids of the projects it created. INSERT and SELECT
-- are granted on the whole table since 0046.
GRANT UPDATE (projects) ON TABLE app.setup_requests TO deploybot_api;
