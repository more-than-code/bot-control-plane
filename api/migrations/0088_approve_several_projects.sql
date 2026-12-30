-- Several projects in one approval of a new server (api-v1 v1.146,
-- docs/spec-approve-several-projects.md).
--
-- grants lists the project access as project_id and level. Empty means none,
-- or a row from before this migration, whose one project is in
-- grant_project_id and grant_level. Those two columns are still written when
-- there is exactly one project, so an API from before 0088 reads that one,
-- and reads several as none. A project deleted later is dropped when the
-- server connects.

ALTER TABLE app.enroll_requests
    ADD COLUMN grants jsonb NOT NULL DEFAULT '[]',
    ADD CONSTRAINT enroll_requests_grants_chk CHECK (jsonb_typeof(grants) = 'array');

ALTER TABLE app.host_approval_requests
    ADD COLUMN grants jsonb NOT NULL DEFAULT '[]',
    ADD CONSTRAINT host_approval_requests_grants_chk CHECK (jsonb_typeof(grants) = 'array');

-- UPDATE on app.enroll_requests is granted on the whole table since 0044.
GRANT UPDATE (grants) ON TABLE app.host_approval_requests TO deploybot_api;
