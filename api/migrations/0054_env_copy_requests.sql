-- Copy requests (api-v1 v1.90, spec docs/spec-secret-copy.md): an agent asks
-- to copy named keys of one project env set to another, and the person who
-- asked approves on the console page /copy/<id>. Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching
-- rollback is 0054_env_copy_requests.down.sql. --migrate does not apply
-- *.down.sql. (No semicolon or apostrophe in these comments: splitSQL does
-- not skip comments.)
--
-- There is no value column: a request holds names only, and an approval
-- writes the values straight into app.env_values. id_hash is the SHA-256 of
-- the 43-character request id. The id itself is never stored. reason is the
-- note from the agent, shown only on the approval page. keys is an array of
-- {"from","to","state"} rows, state proposed, copied or skipped.
--
-- state is pending, approved or declined. "expired" is computed from
-- expires_at for a pending row and never stored. done_at is set exactly
-- when the row leaves pending.
--
-- Deleting either env set, or the user, removes the request. Deleting a
-- project is a soft delete and removes nothing: the API reads deleted_at.

CREATE TABLE app.env_copy_requests (
    id_hash bytea PRIMARY KEY,
    user_id uuid NOT NULL,
    from_project_id uuid NOT NULL,
    from_set text NOT NULL,
    to_project_id uuid NOT NULL,
    to_set text NOT NULL,
    keys jsonb NOT NULL,
    reason text NOT NULL DEFAULT '',
    state text NOT NULL DEFAULT 'pending',
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    done_at timestamptz,
    CONSTRAINT env_copy_requests_hash_len CHECK (octet_length(id_hash) = 32),
    CONSTRAINT env_copy_requests_projects_chk CHECK (from_project_id <> to_project_id),
    CONSTRAINT env_copy_requests_keys_chk CHECK (jsonb_typeof(keys) = 'array'),
    CONSTRAINT env_copy_requests_reason_len CHECK (char_length(reason) <= 200),
    CONSTRAINT env_copy_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined')),
    CONSTRAINT env_copy_requests_done_chk CHECK ((state = 'pending') = (done_at IS NULL)),
    CONSTRAINT env_copy_requests_user_fk FOREIGN KEY (user_id) REFERENCES app.users (id) ON DELETE CASCADE,
    CONSTRAINT env_copy_requests_from_fk FOREIGN KEY (from_project_id, from_set)
        REFERENCES app.env_sets (project_id, name) ON DELETE CASCADE,
    CONSTRAINT env_copy_requests_to_fk FOREIGN KEY (to_project_id, to_set)
        REFERENCES app.env_sets (project_id, name) ON DELETE CASCADE
);

-- The per-user open count (at most 20 pending, unexpired requests).
CREATE INDEX env_copy_requests_open_idx
    ON app.env_copy_requests (user_id, expires_at)
    WHERE state = 'pending';

-- The 7-day cleanup, and the cascades from a deleted env set on each side.
CREATE INDEX env_copy_requests_expires_idx ON app.env_copy_requests (expires_at);
CREATE INDEX env_copy_requests_from_idx ON app.env_copy_requests (from_project_id, from_set);
CREATE INDEX env_copy_requests_to_idx ON app.env_copy_requests (to_project_id, to_set);

-- The API updates only these columns: a new request for the same pair of
-- sets sets expires_at, an approval keys, state and done_at, a decline
-- state and done_at.
REVOKE ALL ON TABLE app.env_copy_requests FROM deploybot_api;
GRANT SELECT, INSERT, DELETE ON TABLE app.env_copy_requests TO deploybot_api;
GRANT UPDATE (keys, state, done_at, expires_at) ON TABLE app.env_copy_requests TO deploybot_api;
