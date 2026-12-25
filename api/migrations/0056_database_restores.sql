-- Restore tests and restores (api-v1 v1.92, spec docs/spec-database-backup.md,
-- step 2). Applied only by `bot-api-server --migrate` (SET ROLE
-- deploybot_owner). The matching rollback is 0056_database_restores.down.sql.
-- (No semicolon or apostrophe in these comments: splitSQL does not skip
-- comments.)
--
-- A run of kind test proves that a backup can be restored. A run of kind
-- restore replaces schemas of its database with a backup, and its own file is
-- the safety backup of what it replaced. source_run_id is the backup either
-- of them reads, and source_at when that backup was made.
--
-- step is settle while the outcome of a restore was lost and the next task of
-- the run only finds out which data the database holds.
--
-- held is the services that a restore stops, and what became of each. holding
-- is true until they were started again. No such service can be started,
-- restarted or deployed by anybody else meanwhile.
--
-- names is the roles, extensions or tables that reason is about.

ALTER TABLE app.project_databases ADD COLUMN test text NOT NULL DEFAULT 'weekly';
ALTER TABLE app.project_databases
    ADD CONSTRAINT project_databases_test_chk CHECK (test IN ('off', 'weekly'));

ALTER TABLE app.database_runs
    ADD COLUMN step text NOT NULL DEFAULT '',
    ADD COLUMN source_run_id uuid,
    ADD COLUMN source_at timestamptz,
    ADD COLUMN held jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN holding boolean NOT NULL DEFAULT false,
    ADD COLUMN names text[] NOT NULL DEFAULT '{}';
ALTER TABLE app.database_runs DROP CONSTRAINT database_runs_kind_chk;
ALTER TABLE app.database_runs
    ADD CONSTRAINT database_runs_kind_chk CHECK (kind IN ('backup', 'test', 'restore')),
    ADD CONSTRAINT database_runs_step_chk CHECK (step = '' OR (step = 'settle' AND kind = 'restore')),
    ADD CONSTRAINT database_runs_source_fk FOREIGN KEY (source_run_id) REFERENCES app.database_runs (id) ON DELETE SET NULL,
    ADD CONSTRAINT database_runs_source_chk CHECK ((kind = 'backup') = (source_at IS NULL)),
    ADD CONSTRAINT database_runs_held_chk CHECK (jsonb_typeof(held) = 'array');

CREATE INDEX database_runs_source_idx ON app.database_runs (source_run_id) WHERE source_run_id IS NOT NULL;
CREATE INDEX database_runs_holding_idx ON app.database_runs (id) WHERE holding;

ALTER TABLE app.database_requests DROP CONSTRAINT database_requests_kind_chk;
ALTER TABLE app.database_requests
    ADD CONSTRAINT database_requests_kind_chk CHECK (kind IN ('setup', 'restore'));

ALTER TABLE app.problems DROP CONSTRAINT problems_kind_chk;
ALTER TABLE app.problems
    ADD CONSTRAINT problems_kind_chk CHECK (kind IN ('host_offline', 'registry_login', 'deploy', 'host_file', 'agent_upgrade', 'host_resource', 'metrics_retention', 'backup_stale', 'backup_failed', 'backup_storage', 'restore_test'));

GRANT UPDATE (test) ON TABLE app.project_databases TO deploybot_api;
GRANT UPDATE (step, held, holding, names) ON TABLE app.database_runs TO deploybot_api;
