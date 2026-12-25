-- Hand-run rollback for 0054_env_copy_requests.sql. --migrate does not apply this file.
-- Pending copy requests are lost: the agent asks for a new link. Values
-- already copied stay, since each is an ordinary key of its env set. Roll
-- the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0054 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0054_env_copy_requests.sql';

BEGIN;

DROP TABLE IF EXISTS app.env_copy_requests;

COMMIT;
