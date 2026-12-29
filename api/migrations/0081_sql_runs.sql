-- Running SQL on the database of a project (api-v1 v1.129 and v1.130, spec
-- docs/spec-sql-runs.md, DD 87zn). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching rollback
-- is 0081_sql_runs.down.sql. (No semicolon or apostrophe in these comments:
-- splitSQL does not skip comments.)
--
-- read_url_set and read_url_key name a second secret with a login that can
-- only read. Reads and agents use it when it is set.
--
-- sql_requests: an agent asks to read one database for 30 minutes (access)
-- or proposes statements (change). grant_id is the OAuth grant of the agent
-- connection, so removing the connection removes its access. seen_hash is a
-- keyed hash of the settings and of the login that the person was shown: any
-- change to them ends the access. "expired" and "ended" are computed.
--
-- sql_runs: one run. sql is the text, which is kept for 90 days. job_hash is
-- the SHA-256 of the one-time token of the container and is cleared by its
-- one write. result_nonce and result_ciphertext seal the rows until they are
-- read or until result_until. statements holds counts only, never a value.
-- session_id is the sign-in that started the run of a person, the only one
-- that gets its rows. It has no foreign key: a sign-in may be gone first.
-- privileged is null until the program saw the login. cleanup says that the
-- host may still have the container.

ALTER TABLE app.project_databases
    ADD COLUMN read_url_set text NOT NULL DEFAULT '',
    ADD COLUMN read_url_key text NOT NULL DEFAULT '',
    ADD CONSTRAINT project_databases_read_url_chk CHECK ((read_url_set = '') = (read_url_key = ''));

CREATE TABLE app.sql_requests (
    id_hash bytea PRIMARY KEY,
    user_id uuid NOT NULL,
    project_id uuid NOT NULL,
    database_id uuid NOT NULL,
    grant_id uuid NOT NULL,
    kind text NOT NULL,
    sql text NOT NULL DEFAULT '',
    reason text NOT NULL,
    login text NOT NULL,
    seen_hash text NOT NULL,
    state text NOT NULL DEFAULT 'pending',
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    done_at timestamptz,
    allowed_until timestamptz,
    ended_at timestamptz,
    CONSTRAINT sql_requests_hash_len CHECK (octet_length(id_hash) = 32),
    CONSTRAINT sql_requests_kind_chk CHECK (kind IN ('access', 'change')),
    CONSTRAINT sql_requests_sql_chk CHECK ((kind = 'change') = (sql <> '') AND char_length(sql) <= 20000),
    CONSTRAINT sql_requests_reason_len CHECK (char_length(reason) BETWEEN 1 AND 200),
    CONSTRAINT sql_requests_login_chk CHECK (login IN ('full', 'read')),
    CONSTRAINT sql_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined')),
    CONSTRAINT sql_requests_done_chk CHECK ((state = 'pending') = (done_at IS NULL)),
    CONSTRAINT sql_requests_until_chk CHECK ((allowed_until IS NOT NULL) = (kind = 'access' AND state = 'approved')),
    CONSTRAINT sql_requests_ended_chk CHECK (ended_at IS NULL OR allowed_until IS NOT NULL),
    CONSTRAINT sql_requests_user_fk FOREIGN KEY (user_id) REFERENCES app.users (id) ON DELETE CASCADE,
    CONSTRAINT sql_requests_project_fk FOREIGN KEY (project_id) REFERENCES app.projects (id) ON DELETE CASCADE,
    CONSTRAINT sql_requests_database_fk FOREIGN KEY (database_id) REFERENCES app.project_databases (id) ON DELETE CASCADE,
    CONSTRAINT sql_requests_grant_fk FOREIGN KEY (grant_id) REFERENCES app.oauth_grants (id) ON DELETE CASCADE
);

-- At most one open access per connection and database.
CREATE UNIQUE INDEX sql_requests_access_idx ON app.sql_requests (database_id, grant_id) WHERE allowed_until IS NOT NULL AND ended_at IS NULL;
CREATE INDEX sql_requests_user_idx ON app.sql_requests (user_id, expires_at);
CREATE INDEX sql_requests_grant_idx ON app.sql_requests (grant_id);
CREATE INDEX sql_requests_expires_idx ON app.sql_requests (expires_at);

CREATE TABLE app.sql_runs (
    id uuid PRIMARY KEY,
    database_id uuid NOT NULL,
    user_id uuid,
    grant_id uuid,
    session_id uuid,
    request_hash bytea,
    via text NOT NULL,
    kind text NOT NULL,
    sql text NOT NULL,
    login text NOT NULL,
    seen_hash text NOT NULL,
    state text NOT NULL,
    wait text NOT NULL DEFAULT '',
    host_id uuid NOT NULL,
    created_at timestamptz NOT NULL,
    job_hash bytea,
    job_read_at timestamptz,
    task_id uuid,
    started_at timestamptz,
    deadline_at timestamptz,
    finished_at timestamptz,
    reason text NOT NULL DEFAULT '',
    code text NOT NULL DEFAULT '',
    message text NOT NULL DEFAULT '',
    error_statement integer NOT NULL DEFAULT 0,
    error_position integer NOT NULL DEFAULT 0,
    privileged boolean,
    unguarded boolean NOT NULL DEFAULT false,
    statements jsonb NOT NULL DEFAULT '[]',
    result_nonce bytea,
    result_ciphertext bytea,
    result_until timestamptz,
    cleanup boolean NOT NULL DEFAULT false,
    CONSTRAINT sql_runs_database_fk FOREIGN KEY (database_id) REFERENCES app.project_databases (id) ON DELETE CASCADE,
    CONSTRAINT sql_runs_user_fk FOREIGN KEY (user_id) REFERENCES app.users (id) ON DELETE SET NULL,
    CONSTRAINT sql_runs_grant_fk FOREIGN KEY (grant_id) REFERENCES app.oauth_grants (id) ON DELETE SET NULL,
    CONSTRAINT sql_runs_request_fk FOREIGN KEY (request_hash) REFERENCES app.sql_requests (id_hash) ON DELETE SET NULL,
    CONSTRAINT sql_runs_host_fk FOREIGN KEY (host_id) REFERENCES app.hosts (id),
    CONSTRAINT sql_runs_via_chk CHECK (via IN ('console', 'mcp')),
    CONSTRAINT sql_runs_kind_chk CHECK (kind IN ('read', 'try', 'change', 'tables')),
    CONSTRAINT sql_runs_sql_chk CHECK ((kind = 'tables') = (sql = '') AND char_length(sql) <= 20000),
    CONSTRAINT sql_runs_login_chk CHECK (login IN ('full', 'read')),
    CONSTRAINT sql_runs_state_chk CHECK (state IN ('queued', 'running', 'succeeded', 'failed')),
    CONSTRAINT sql_runs_started_chk CHECK (state <> 'running' OR (started_at IS NOT NULL AND deadline_at IS NOT NULL AND task_id IS NOT NULL AND job_hash IS NOT NULL)),
    CONSTRAINT sql_runs_finished_chk CHECK ((state IN ('succeeded', 'failed')) = (finished_at IS NOT NULL)),
    CONSTRAINT sql_runs_reason_chk CHECK ((state = 'failed') = (reason <> '')),
    CONSTRAINT sql_runs_job_chk CHECK (job_hash IS NULL OR (octet_length(job_hash) = 32 AND state = 'running')),
    CONSTRAINT sql_runs_result_chk CHECK ((result_nonce IS NULL) = (result_ciphertext IS NULL) AND (result_nonce IS NULL) = (result_until IS NULL)),
    CONSTRAINT sql_runs_statements_chk CHECK (jsonb_typeof(statements) = 'array')
);

-- One waiting or running run per database.
CREATE UNIQUE INDEX sql_runs_active_idx ON app.sql_runs (database_id) WHERE state IN ('queued', 'running');
CREATE UNIQUE INDEX sql_runs_job_idx ON app.sql_runs (job_hash) WHERE job_hash IS NOT NULL;
CREATE UNIQUE INDEX sql_runs_task_idx ON app.sql_runs (task_id) WHERE task_id IS NOT NULL;
CREATE INDEX sql_runs_list_idx ON app.sql_runs (database_id, created_at DESC);
CREATE INDEX sql_runs_result_idx ON app.sql_runs (result_until) WHERE result_until IS NOT NULL;
CREATE INDEX sql_runs_cleanup_idx ON app.sql_runs (host_id) WHERE cleanup;
CREATE INDEX sql_runs_request_idx ON app.sql_runs (request_hash) WHERE request_hash IS NOT NULL;
CREATE INDEX sql_runs_grant_idx ON app.sql_runs (grant_id) WHERE grant_id IS NOT NULL;

REVOKE ALL ON TABLE app.sql_requests, app.sql_runs FROM PUBLIC;
REVOKE ALL ON TABLE app.sql_requests, app.sql_runs FROM deploybot_api;
GRANT SELECT, INSERT, DELETE ON TABLE app.sql_requests, app.sql_runs TO deploybot_api;
GRANT UPDATE (state, expires_at, done_at, allowed_until, ended_at) ON TABLE app.sql_requests TO deploybot_api;
-- The text, the kind and the person of a run are written once.
GRANT UPDATE (state, wait, host_id, job_hash, job_read_at, task_id, started_at, deadline_at, finished_at, reason, code, message,
              error_statement, error_position, privileged, unguarded, statements, result_nonce, result_ciphertext, result_until,
              cleanup) ON TABLE app.sql_runs TO deploybot_api;
GRANT UPDATE (read_url_set, read_url_key) ON TABLE app.project_databases TO deploybot_api;
