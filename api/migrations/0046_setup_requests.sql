-- Setup requests (api-v1 v1.76, spec docs/spec-setup-requests.md): an agent
-- proposes the steps that put a project on a host (create the project,
-- host access, a domain assignment, host policy), and the person who asked
-- approves them on one console page. Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching
-- rollback is 0046_setup_requests.down.sql. --migrate does not apply
-- *.down.sql. (No semicolon or apostrophe in these comments: splitSQL does
-- not skip comments.)
--
-- id_hash is the SHA-256 of the 43-character request id. The id itself is
-- never stored. reason is the note from the agent (at most 200 characters,
-- checked by the API). project_id is null until the project exists.
-- project_slug is the slug of the named project, or the slug a new one
-- would get. steps holds the proposal and each step result as JSON. No
-- step holds a secret.
--
-- state is pending, approved or declined. "expired" is computed from
-- expires_at for a pending row and never stored. done_at is set exactly
-- when the row leaves pending.

CREATE TABLE app.setup_requests (
    id_hash bytea PRIMARY KEY,
    user_id uuid NOT NULL,
    org_id uuid NOT NULL,
    project_id uuid,
    project_name text NOT NULL,
    project_slug text NOT NULL,
    host_id uuid,
    reason text NOT NULL DEFAULT '',
    state text NOT NULL DEFAULT 'pending',
    steps jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    done_at timestamptz,
    CONSTRAINT setup_requests_hash_len CHECK (octet_length(id_hash) = 32),
    CONSTRAINT setup_requests_reason_len CHECK (char_length(reason) <= 200),
    CONSTRAINT setup_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined')),
    CONSTRAINT setup_requests_done_chk CHECK ((state = 'pending') = (done_at IS NULL)),
    CONSTRAINT setup_requests_steps_chk CHECK (jsonb_typeof(steps) = 'array'),
    CONSTRAINT setup_requests_user_fk FOREIGN KEY (user_id) REFERENCES app.users (id) ON DELETE CASCADE,
    CONSTRAINT setup_requests_org_fk FOREIGN KEY (org_id) REFERENCES app.orgs (id) ON DELETE CASCADE,
    CONSTRAINT setup_requests_project_fk FOREIGN KEY (project_id) REFERENCES app.projects (id) ON DELETE SET NULL,
    CONSTRAINT setup_requests_host_fk FOREIGN KEY (host_id) REFERENCES app.hosts (id) ON DELETE CASCADE
);

-- The per-user open count (at most 20 pending, unexpired requests).
CREATE INDEX setup_requests_open_idx
    ON app.setup_requests (user_id, expires_at)
    WHERE state = 'pending';

-- The 7-day cleanup.
CREATE INDEX setup_requests_expires_idx ON app.setup_requests (expires_at);

-- The API updates only these columns: replace sets expires_at, an approval
-- sets project_id, steps, state and done_at, a decline state and done_at.
REVOKE ALL ON TABLE app.setup_requests FROM deploybot_api;
GRANT SELECT, INSERT, DELETE ON TABLE app.setup_requests TO deploybot_api;
GRANT UPDATE (project_id, steps, state, done_at, expires_at) ON TABLE app.setup_requests TO deploybot_api;
