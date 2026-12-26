-- Hand-run rollback for 0055_database_backups.sql. --migrate does not apply this file.
-- Roll the API back to a build without 0055 first.
--
-- THIS FORGETS EVERY BACKUP: the settings, the storage login and the sealed
-- keys of the databases are deleted. The files stay in the storage and open
-- only with the recovery key of the organization (docs/database-recovery.md).
-- Every open backup problem is deleted, then the 0039 kind list comes back.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0055 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0055_database_backups.sql';

BEGIN;

DELETE FROM app.problems WHERE kind IN ('backup_stale', 'backup_failed', 'backup_storage');
ALTER TABLE app.problems DROP CONSTRAINT problems_kind_chk;
ALTER TABLE app.problems
    ADD CONSTRAINT problems_kind_chk CHECK (kind IN ('host_offline', 'registry_login', 'deploy', 'host_file', 'agent_upgrade', 'host_resource', 'metrics_retention'));

DROP TABLE IF EXISTS app.database_requests;
DROP TABLE IF EXISTS app.database_runs;
DROP TABLE IF EXISTS app.project_databases;
DROP TABLE IF EXISTS app.backup_storage;
DROP TABLE IF EXISTS app.instance;

COMMIT;
