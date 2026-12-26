-- Host approval requests (api-v1 v1.104, spec
-- docs/spec-host-approval-requests.md): an agent names the enrol codes its
-- machines printed, and the person who asked approves the ticked ones on
-- one console page. Applied only by `bot-api-server --migrate` (SET ROLE
-- deploybot_owner). The matching rollback is
-- 0064_host_approval_requests.down.sql. --migrate does not apply
-- *.down.sql. (No semicolon or apostrophe in these comments: splitSQL does
-- not skip comments.)
--
-- id_hash is the SHA-256 of the 43-character request id. The id itself is
-- never stored. grant_project_id and grant_level are the project access the
-- agent proposed and, once approved, the access that was approved. reason is
-- the note from the agent (at most 200 characters, checked by the API).
-- client_name and client_host name the connection that asked, empty when it
-- was the console. items holds, per machine, its enrol code, the id of its
-- app.enroll_requests row and the result, as JSON.
--
-- state is pending, approved or declined. "expired" is computed from
-- expires_at for a pending row and never stored. done_at is set exactly
-- when the row leaves pending.

CREATE TABLE app.host_approval_requests (
    id_hash bytea PRIMARY KEY,
    user_id uuid NOT NULL,
    org_id uuid NOT NULL,
    grant_project_id uuid,
    grant_level text,
    reason text NOT NULL DEFAULT '',
    client_name text NOT NULL DEFAULT '',
    client_host text NOT NULL DEFAULT '',
    state text NOT NULL DEFAULT 'pending',
    items jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    done_at timestamptz,
    CONSTRAINT host_approval_requests_hash_len CHECK (octet_length(id_hash) = 32),
    CONSTRAINT host_approval_requests_grant_chk CHECK (
        (grant_project_id IS NULL AND grant_level IS NULL)
        OR (grant_project_id IS NOT NULL AND grant_level IS NOT NULL AND grant_level IN ('metrics', 'deploy'))
    ),
    CONSTRAINT host_approval_requests_reason_len CHECK (char_length(reason) <= 200),
    CONSTRAINT host_approval_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined')),
    CONSTRAINT host_approval_requests_done_chk CHECK ((state = 'pending') = (done_at IS NULL)),
    CONSTRAINT host_approval_requests_items_chk CHECK (jsonb_typeof(items) = 'array'),
    CONSTRAINT host_approval_requests_user_fk FOREIGN KEY (user_id) REFERENCES app.users (id) ON DELETE CASCADE,
    CONSTRAINT host_approval_requests_org_fk FOREIGN KEY (org_id) REFERENCES app.orgs (id) ON DELETE CASCADE,
    CONSTRAINT host_approval_requests_project_fk FOREIGN KEY (grant_project_id) REFERENCES app.projects (id) ON DELETE CASCADE
);

-- The per-user open count (at most 20 pending, unexpired requests).
CREATE INDEX host_approval_requests_open_idx
    ON app.host_approval_requests (user_id, expires_at)
    WHERE state = 'pending';

-- The cleanup, 24 hours after a request ended or expired.
CREATE INDEX host_approval_requests_expires_idx ON app.host_approval_requests (expires_at);

-- The API updates only these columns: an approval sets all five, a decline
-- state and done_at. expires_at never changes.
REVOKE ALL ON TABLE app.host_approval_requests FROM deploybot_api;
GRANT SELECT, INSERT, DELETE ON TABLE app.host_approval_requests TO deploybot_api;
GRANT UPDATE (state, items, grant_project_id, grant_level, done_at) ON TABLE app.host_approval_requests TO deploybot_api;
