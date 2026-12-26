-- Moving a database to another one (api-v1 v1.93, spec
-- docs/spec-database-backup.md, step 3). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching rollback
-- is 0057_database_moves.down.sql. (No semicolon or apostrophe in these
-- comments: splitSQL does not skip comments.)
--
-- A move is up to three runs, one after another: a backup of source_id, a
-- restore of it into target_id, and for a final move a check that nobody wrote
-- to the source meanwhile. The ids of the runs are chosen when the move
-- starts and are not foreign keys, because each run is added when the one
-- before it has ended.
--
-- The services that a final move stops are held by its backup run until the
-- move is over, not only until that run is.
--
-- source_marks and target_marks change with every write to the schemas.
-- They say what the source was like before the copy, and what the target was
-- like after it: a target is loaded again only while it still is like that.

CREATE TABLE app.database_moves (
    id uuid PRIMARY KEY,
    source_id uuid NOT NULL,
    target_id uuid NOT NULL,
    mode text NOT NULL,
    backup_run_id uuid NOT NULL,
    restore_run_id uuid NOT NULL,
    check_run_id uuid NOT NULL,
    source_marks text NOT NULL DEFAULT '',
    target_marks text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    requested_by uuid,
    via text NOT NULL,
    state text NOT NULL,
    reason text NOT NULL DEFAULT '',
    finished_at timestamptz,
    CONSTRAINT database_moves_source_fk FOREIGN KEY (source_id) REFERENCES app.project_databases (id) ON DELETE CASCADE,
    CONSTRAINT database_moves_target_fk FOREIGN KEY (target_id) REFERENCES app.project_databases (id) ON DELETE CASCADE,
    CONSTRAINT database_moves_user_fk FOREIGN KEY (requested_by) REFERENCES app.users (id) ON DELETE SET NULL,
    CONSTRAINT database_moves_two_chk CHECK (source_id <> target_id),
    CONSTRAINT database_moves_mode_chk CHECK (mode IN ('rehearsal', 'final')),
    CONSTRAINT database_moves_state_chk CHECK (state IN ('running', 'succeeded', 'failed')),
    CONSTRAINT database_moves_finished_chk CHECK ((state = 'running') = (finished_at IS NULL)),
    CONSTRAINT database_moves_reason_chk CHECK ((state = 'failed') = (reason <> ''))
);

CREATE UNIQUE INDEX database_moves_backup_idx ON app.database_moves (backup_run_id);
CREATE UNIQUE INDEX database_moves_restore_idx ON app.database_moves (restore_run_id);
CREATE UNIQUE INDEX database_moves_check_idx ON app.database_moves (check_run_id);
CREATE INDEX database_moves_pair_idx ON app.database_moves (source_id, target_id, created_at DESC);
CREATE INDEX database_moves_target_idx ON app.database_moves (target_id);
CREATE INDEX database_moves_running_idx ON app.database_moves (created_at) WHERE state = 'running';

ALTER TABLE app.database_runs DROP CONSTRAINT database_runs_kind_chk;
ALTER TABLE app.database_runs
    ADD CONSTRAINT database_runs_kind_chk CHECK (kind IN ('backup', 'test', 'restore', 'check'));

ALTER TABLE app.database_requests DROP CONSTRAINT database_requests_kind_chk;
ALTER TABLE app.database_requests
    ADD CONSTRAINT database_requests_kind_chk CHECK (kind IN ('setup', 'restore', 'move'));

REVOKE ALL ON TABLE app.database_moves FROM PUBLIC;
REVOKE ALL ON TABLE app.database_moves FROM deploybot_api;
GRANT SELECT, INSERT, DELETE ON TABLE app.database_moves TO deploybot_api;
GRANT UPDATE (source_marks, target_marks, state, reason, finished_at) ON TABLE app.database_moves TO deploybot_api;
