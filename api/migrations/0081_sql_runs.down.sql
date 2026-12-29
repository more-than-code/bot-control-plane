-- Hand-run rollback for 0081_sql_runs.sql. --migrate does not apply this file.
-- Roll the API back to a build without 0081 first. The history of SQL runs,
-- the requests of agents and the read logins that databases name are lost.
-- The secrets themselves stay. No other data is touched, and nothing stays on
-- a host: a run removes its container within minutes.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0081 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0081_sql_runs.sql';

BEGIN;

DROP TABLE IF EXISTS app.sql_runs;
DROP TABLE IF EXISTS app.sql_requests;
ALTER TABLE app.project_databases
    DROP CONSTRAINT IF EXISTS project_databases_read_url_chk,
    DROP COLUMN IF EXISTS read_url_set,
    DROP COLUMN IF EXISTS read_url_key;

COMMIT;
