-- Hand-run rollback for 0095_relay_left_hosts.sql. --migrate does not apply
-- this file. The list of hosts that still need the removal block is lost. Roll
-- the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0095 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0095_relay_left_hosts.sql';

BEGIN;

DROP TABLE IF EXISTS app.relay_left_hosts;

COMMIT;
