-- Hand-run rollback for 0064_host_approval_requests.sql. --migrate does not apply this file.
-- Pending host approval requests are lost: each machine can still be
-- approved through its own link, or the agent asks again later. Hosts that
-- were approved stay. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0064 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0064_host_approval_requests.sql';

BEGIN;

DROP TABLE IF EXISTS app.host_approval_requests;

COMMIT;
