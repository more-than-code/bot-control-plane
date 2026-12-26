-- Hand-run rollback for 0063_protected_projects.sql. --migrate does not apply
-- this file. Every project loses its protection and every unlock request is
-- lost: turn protection on again after a later up. No other data is touched.
-- Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0063 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0063_protected_projects.sql';

BEGIN;

DROP TABLE IF EXISTS app.unlock_requests;
ALTER TABLE app.projects DROP COLUMN IF EXISTS protected;

COMMIT;
