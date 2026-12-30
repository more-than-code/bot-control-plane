-- Hand-run rollback for 0088_approve_several_projects.sql. --migrate does not
-- apply this file. A request with one project keeps it. A request or an
-- approval with several projects is left with none: a server that connects
-- after this joins its organization without a project, and an owner or admin
-- gives it access on the server's Access tab. The access of servers that
-- already joined is ordinary data and stays.
--
-- Roll the API back to a build without 0088 first, then run this file.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0088 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0088_approve_several_projects.sql';

BEGIN;

ALTER TABLE IF EXISTS app.host_approval_requests
    DROP CONSTRAINT IF EXISTS host_approval_requests_grants_chk,
    DROP COLUMN IF EXISTS grants;

ALTER TABLE IF EXISTS app.enroll_requests
    DROP CONSTRAINT IF EXISTS enroll_requests_grants_chk,
    DROP COLUMN IF EXISTS grants;

COMMIT;
