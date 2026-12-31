-- Hand-run rollback for 0087_host_commands.sql. --migrate does not apply this
-- file. Roll the API back to a build without 0087 first. The log of the single
-- commands on Deploybots own server is lost.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0087 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0087_host_commands.sql';

BEGIN;

DROP TABLE IF EXISTS app.host_commands;

COMMIT;
