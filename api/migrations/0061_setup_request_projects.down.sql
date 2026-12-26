-- Hand-run rollback for 0061_setup_request_projects.sql. --migrate does not
-- apply this file. Setup requests for several projects are lost: the agent
-- asks for new links. What an approved one did (projects, host access,
-- domain rows, host policy) is ordinary data and stays. Roll the API back
-- first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0061 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0061_setup_request_projects.sql';

BEGIN;

DELETE FROM app.setup_requests WHERE jsonb_array_length(projects) > 1;

ALTER TABLE app.setup_requests
    DROP CONSTRAINT IF EXISTS setup_requests_projects_chk,
    DROP COLUMN IF EXISTS projects;

COMMIT;
