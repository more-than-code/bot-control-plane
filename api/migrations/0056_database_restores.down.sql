-- Hand-run rollback for 0056_database_restores.sql. --migrate does not apply this file.
-- Roll the API back to a build without 0056 first, and only when no restore
-- is waiting or running (SELECT 1 FROM app.database_runs WHERE holding OR
-- (kind = 'restore' AND finished_at IS NULL)): services it stopped would stay
-- stopped.
--
-- The rows of tests and restores are deleted. The safety backup of a restore
-- stays in the storage, and nothing deletes it any more: remove it there by
-- hand. Open restore requests and restore test problems are deleted.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0056 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0056_database_restores.sql';

BEGIN;

DELETE FROM app.problems WHERE kind = 'restore_test';
ALTER TABLE app.problems DROP CONSTRAINT problems_kind_chk;
ALTER TABLE app.problems
    ADD CONSTRAINT problems_kind_chk CHECK (kind IN ('host_offline', 'registry_login', 'deploy', 'host_file', 'agent_upgrade', 'host_resource', 'metrics_retention', 'backup_stale', 'backup_failed', 'backup_storage'));

DELETE FROM app.database_requests WHERE kind <> 'setup';
ALTER TABLE app.database_requests DROP CONSTRAINT database_requests_kind_chk;
ALTER TABLE app.database_requests
    ADD CONSTRAINT database_requests_kind_chk CHECK (kind IN ('setup'));

DELETE FROM app.database_runs WHERE kind <> 'backup';
ALTER TABLE app.database_runs DROP CONSTRAINT database_runs_kind_chk;
ALTER TABLE app.database_runs
    DROP COLUMN step, DROP COLUMN source_run_id, DROP COLUMN source_at, DROP COLUMN held, DROP COLUMN holding, DROP COLUMN names,
    ADD CONSTRAINT database_runs_kind_chk CHECK (kind IN ('backup'));

ALTER TABLE app.project_databases DROP COLUMN test;

COMMIT;
