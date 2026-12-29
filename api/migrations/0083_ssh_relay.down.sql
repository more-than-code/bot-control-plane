-- Hand-run rollback for 0083_ssh_relay.sql. --migrate does not apply this file.
-- Roll the API back to a build without 0083 first. The relay, its hosts and
-- the log of its sessions are lost. A host that was set up still trusts the
-- key until the block that takes the setup away has run on it.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0083 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0083_ssh_relay.sql';

BEGIN;

DROP TABLE IF EXISTS app.host_session_commands;
DROP TABLE IF EXISTS app.host_sessions;
DROP TABLE IF EXISTS app.relay_hosts;
DROP TABLE IF EXISTS app.relays;

COMMIT;
