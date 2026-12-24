-- Hand-run rollback for 0052_org_handles.sql. --migrate does not apply this
-- file. Unique organization names and their history are lost, and a later up
-- starts empty again apart from more-than-code. An older API ignores the
-- table, so going back to one does not need this script. Roll the API back
-- first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0052 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0052_org_handles.sql';

BEGIN;

DROP TABLE IF EXISTS app.org_handles;

COMMIT;
