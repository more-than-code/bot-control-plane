-- Hand-run rollback for 0067_host_specs.sql. --migrate does not apply this
-- file. The stored specs are lost: after a later up, each host sends them
-- again when its agent next connects. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0067 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0067_host_specs.sql';

BEGIN;

ALTER TABLE app.hosts DROP COLUMN IF EXISTS specs;

COMMIT;
