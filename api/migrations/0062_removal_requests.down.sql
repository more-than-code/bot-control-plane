-- Hand-run rollback for 0062_removal_requests.sql. --migrate does not apply this file.
-- Pending removal requests are lost: the agent asks for a new link. Hosts
-- that an approved request removed stay removed. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0062 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0062_removal_requests.sql';

BEGIN;

DROP TABLE IF EXISTS app.removal_requests;

COMMIT;
