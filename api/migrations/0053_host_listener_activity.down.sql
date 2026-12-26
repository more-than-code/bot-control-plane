-- Hand-run rollback for 0053_host_listener_activity.sql. --migrate does not
-- apply this file. The watch of the last 90 days is lost, and a later up
-- starts it again. An older API ignores the table, so going back to one does
-- not need this script. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0053 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0053_host_listener_activity.sql';

BEGIN;

DROP TABLE IF EXISTS app.host_listener_activity;

COMMIT;
