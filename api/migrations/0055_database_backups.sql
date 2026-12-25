-- Database backups (api-v1 v1.91, spec docs/spec-database-backup.md, step 1).
-- Applied only by `bot-api-server --migrate` (SET ROLE deploybot_owner). The
-- matching rollback is 0055_database_backups.down.sql. --migrate does not
-- apply *.down.sql. (No semicolon or apostrophe in these comments: splitSQL
-- does not skip comments.)
--
-- app.backup_storage is where the backups of an organization go. One row per
-- organization is current (retired_at null). A change retires the row and
-- adds a new one, and a retired row stays, sealed, while a stored file still
-- needs it. recovery_recipient is a public age key, never a private one.
--
-- app.project_databases is one database of a project. A removed row
-- (removed_at set) stays until its last stored file is gone, because it holds
-- the sealed key that opens those files. url_set and url_key name a secret of
-- the project and are not a foreign key: a missing secret is a failed run.
--
-- app.database_runs is one run. stored is true while a file may be in the
-- storage, so it is what the clean-up deletes by. cleanup is true while a
-- container may be on the host.
--
-- app.instance marks the database of a Deploybot itself. A restore (step 2)
-- refuses a database that has it.

CREATE TABLE app.backup_storage (
    id uuid PRIMARY KEY,
    org_id uuid NOT NULL,
    endpoint text NOT NULL,
    region text NOT NULL,
    bucket text NOT NULL,
    key_id text NOT NULL,
    nonce bytea NOT NULL,
    ciphertext bytea NOT NULL,
    key_version integer NOT NULL,
    recovery_recipient text NOT NULL,
    created_at timestamptz NOT NULL,
    created_by uuid NOT NULL,
    retired_at timestamptz,
    CONSTRAINT backup_storage_org_fk FOREIGN KEY (org_id) REFERENCES app.orgs (id),
    CONSTRAINT backup_storage_user_fk FOREIGN KEY (created_by) REFERENCES app.users (id),
    CONSTRAINT backup_storage_recipient_chk CHECK (recovery_recipient ~ '^age1[a-z0-9]{58}$')
);

CREATE UNIQUE INDEX backup_storage_current_idx ON app.backup_storage (org_id) WHERE retired_at IS NULL;

CREATE TABLE app.project_databases (
    id uuid PRIMARY KEY,
    project_id uuid NOT NULL,
    name text NOT NULL,
    host_id uuid NOT NULL,
    url_set text NOT NULL,
    url_key text NOT NULL,
    network text NOT NULL,
    networks text[] NOT NULL DEFAULT '{}',
    schemas text[] NOT NULL,
    schedule text NOT NULL,
    schedule_at integer NOT NULL DEFAULT 0,
    schedule_day integer NOT NULL DEFAULT 0,
    keep_hourly_days integer NOT NULL,
    keep_daily_days integer NOT NULL,
    recipient text NOT NULL,
    nonce bytea NOT NULL,
    ciphertext bytea NOT NULL,
    key_version integer NOT NULL,
    next_run_at timestamptz,
    scheduled_since timestamptz,
    source_changed_at timestamptz,
    created_at timestamptz NOT NULL,
    created_by uuid NOT NULL,
    updated_at timestamptz NOT NULL,
    updated_by uuid NOT NULL,
    removed_at timestamptz,
    CONSTRAINT project_databases_project_fk FOREIGN KEY (project_id) REFERENCES app.projects (id),
    CONSTRAINT project_databases_host_fk FOREIGN KEY (host_id) REFERENCES app.hosts (id),
    CONSTRAINT project_databases_created_fk FOREIGN KEY (created_by) REFERENCES app.users (id),
    CONSTRAINT project_databases_updated_fk FOREIGN KEY (updated_by) REFERENCES app.users (id),
    CONSTRAINT project_databases_name_chk CHECK (name ~ '^[a-z0-9][a-z0-9-]{0,23}$'),
    CONSTRAINT project_databases_network_chk CHECK (network IN ('host', 'project')),
    CONSTRAINT project_databases_schemas_chk CHECK (cardinality(schemas) BETWEEN 1 AND 16),
    CONSTRAINT project_databases_schedule_chk CHECK (schedule IN ('off', 'hourly', 'daily', 'weekly')),
    CONSTRAINT project_databases_at_chk CHECK (schedule_at BETWEEN 0 AND 1439),
    CONSTRAINT project_databases_day_chk CHECK (schedule_day BETWEEN 0 AND 6),
    CONSTRAINT project_databases_keep_hourly_chk CHECK (keep_hourly_days BETWEEN 1 AND 7),
    CONSTRAINT project_databases_keep_daily_chk CHECK (keep_daily_days BETWEEN 1 AND 90)
);

CREATE UNIQUE INDEX project_databases_name_idx ON app.project_databases (project_id, name) WHERE removed_at IS NULL;
CREATE INDEX project_databases_due_idx ON app.project_databases (next_run_at) WHERE removed_at IS NULL AND next_run_at IS NOT NULL;

CREATE TABLE app.database_runs (
    id uuid PRIMARY KEY,
    database_id uuid NOT NULL,
    kind text NOT NULL,
    trigger text NOT NULL,
    state text NOT NULL,
    wait text NOT NULL DEFAULT '',
    host_id uuid NOT NULL,
    storage_id uuid,
    object_key text NOT NULL DEFAULT '',
    task_id uuid,
    created_at timestamptz NOT NULL,
    requested_by uuid,
    via text NOT NULL,
    started_at timestamptz,
    limit_sec integer NOT NULL DEFAULT 0,
    deadline_at timestamptz,
    finished_at timestamptz,
    reason text NOT NULL DEFAULT '',
    code text NOT NULL DEFAULT '',
    bytes bigint NOT NULL DEFAULT 0,
    sha256 text NOT NULL DEFAULT '',
    manifest_bytes bigint NOT NULL DEFAULT 0,
    manifest_sha256 text NOT NULL DEFAULT '',
    server_version integer NOT NULL DEFAULT 0,
    tables integer NOT NULL DEFAULT 0,
    row_total bigint NOT NULL DEFAULT 0,
    skipped integer NOT NULL DEFAULT 0,
    other_schemas text[] NOT NULL DEFAULT '{}',
    other_total integer NOT NULL DEFAULT 0,
    large_objects integer NOT NULL DEFAULT 0,
    log_tail text[] NOT NULL DEFAULT '{}',
    stored boolean NOT NULL DEFAULT false,
    cleanup boolean NOT NULL DEFAULT false,
    CONSTRAINT database_runs_database_fk FOREIGN KEY (database_id) REFERENCES app.project_databases (id) ON DELETE CASCADE,
    CONSTRAINT database_runs_host_fk FOREIGN KEY (host_id) REFERENCES app.hosts (id),
    CONSTRAINT database_runs_storage_fk FOREIGN KEY (storage_id) REFERENCES app.backup_storage (id),
    CONSTRAINT database_runs_user_fk FOREIGN KEY (requested_by) REFERENCES app.users (id) ON DELETE SET NULL,
    CONSTRAINT database_runs_kind_chk CHECK (kind IN ('backup')),
    CONSTRAINT database_runs_trigger_chk CHECK (trigger IN ('schedule', 'manual')),
    CONSTRAINT database_runs_state_chk CHECK (state IN ('queued', 'running', 'succeeded', 'failed')),
    CONSTRAINT database_runs_started_chk CHECK (state <> 'running' OR (started_at IS NOT NULL AND deadline_at IS NOT NULL AND task_id IS NOT NULL AND storage_id IS NOT NULL)),
    CONSTRAINT database_runs_finished_chk CHECK ((state IN ('succeeded', 'failed')) = (finished_at IS NOT NULL)),
    CONSTRAINT database_runs_stored_chk CHECK (NOT stored OR (storage_id IS NOT NULL AND object_key <> ''))
);

-- One waiting or running run per database.
CREATE UNIQUE INDEX database_runs_active_idx ON app.database_runs (database_id) WHERE state IN ('queued', 'running');
CREATE UNIQUE INDEX database_runs_task_idx ON app.database_runs (task_id) WHERE task_id IS NOT NULL;
CREATE INDEX database_runs_list_idx ON app.database_runs (database_id, created_at DESC);
CREATE INDEX database_runs_storage_idx ON app.database_runs (storage_id) WHERE stored;
CREATE INDEX database_runs_cleanup_idx ON app.database_runs (host_id) WHERE cleanup;

-- As app.env_copy_requests. settings is what PUT would store, without any
-- value of a secret. kind is setup in step 1.
CREATE TABLE app.database_requests (
    id_hash bytea PRIMARY KEY,
    user_id uuid NOT NULL,
    project_id uuid NOT NULL,
    kind text NOT NULL,
    name text NOT NULL,
    settings jsonb NOT NULL,
    reason text NOT NULL DEFAULT '',
    state text NOT NULL DEFAULT 'pending',
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    done_at timestamptz,
    CONSTRAINT database_requests_hash_len CHECK (octet_length(id_hash) = 32),
    CONSTRAINT database_requests_kind_chk CHECK (kind IN ('setup')),
    CONSTRAINT database_requests_settings_chk CHECK (jsonb_typeof(settings) = 'object'),
    CONSTRAINT database_requests_reason_len CHECK (char_length(reason) <= 200),
    CONSTRAINT database_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined')),
    CONSTRAINT database_requests_done_chk CHECK ((state = 'pending') = (done_at IS NULL)),
    CONSTRAINT database_requests_user_fk FOREIGN KEY (user_id) REFERENCES app.users (id) ON DELETE CASCADE,
    CONSTRAINT database_requests_project_fk FOREIGN KEY (project_id) REFERENCES app.projects (id) ON DELETE CASCADE
);

CREATE INDEX database_requests_open_idx ON app.database_requests (user_id, expires_at) WHERE state = 'pending';
CREATE INDEX database_requests_expires_idx ON app.database_requests (expires_at);

CREATE TABLE app.instance (
    only_row boolean PRIMARY KEY DEFAULT true,
    id uuid NOT NULL,
    CONSTRAINT instance_only_row_chk CHECK (only_row)
);

INSERT INTO app.instance (id) VALUES (gen_random_uuid());

ALTER TABLE app.problems DROP CONSTRAINT problems_kind_chk;
ALTER TABLE app.problems
    ADD CONSTRAINT problems_kind_chk CHECK (kind IN ('host_offline', 'registry_login', 'deploy', 'host_file', 'agent_upgrade', 'host_resource', 'metrics_retention', 'backup_stale', 'backup_failed', 'backup_storage'));

REVOKE ALL ON TABLE app.backup_storage, app.project_databases, app.database_runs, app.database_requests, app.instance FROM deploybot_api;
GRANT SELECT, INSERT, DELETE ON TABLE app.backup_storage, app.project_databases, app.database_runs, app.database_requests TO deploybot_api;
GRANT SELECT ON TABLE app.instance TO deploybot_api;
GRANT UPDATE (retired_at) ON TABLE app.backup_storage TO deploybot_api;
-- The key of a database (recipient, nonce, ciphertext, key_version) is
-- written once and never updated: its files need it.
GRANT UPDATE (host_id, url_set, url_key, network, networks, schemas, schedule, schedule_at, schedule_day,
              keep_hourly_days, keep_daily_days, next_run_at, scheduled_since, source_changed_at,
              updated_at, updated_by, removed_at) ON TABLE app.project_databases TO deploybot_api;
GRANT UPDATE (state, wait, host_id, storage_id, object_key, task_id, started_at, limit_sec, deadline_at, finished_at,
              reason, code, bytes, sha256, manifest_bytes, manifest_sha256, server_version, tables, row_total,
              skipped, other_schemas, other_total, large_objects, log_tail, stored, cleanup) ON TABLE app.database_runs TO deploybot_api;
GRANT UPDATE (state, done_at, expires_at) ON TABLE app.database_requests TO deploybot_api;
