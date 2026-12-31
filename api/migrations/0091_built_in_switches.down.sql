-- Hand-run rollback for 0091_built_in_switches.sql. --migrate does not apply
-- this file. What a project turned off is forgotten: its backups run again and
-- its web addresses answer again. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0091 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0091_built_in_switches.sql';

BEGIN;

ALTER TABLE app.projects
    DROP COLUMN IF EXISTS database_jobs_off_at,
    DROP COLUMN IF EXISTS file_copy_off_at,
    DROP COLUMN IF EXISTS web_off_at;

COMMIT;
