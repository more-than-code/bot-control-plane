-- Hand-run rollback for 0074_server_settings.sql. --migrate does not apply this
-- file. The settings saved in the console are lost here: put them in the file on
-- the host first, or the robot check and the release webhook go off. Roll the
-- API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0074 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0074_server_settings.sql';

BEGIN;

DROP TABLE IF EXISTS app.server_settings;

COMMIT;
