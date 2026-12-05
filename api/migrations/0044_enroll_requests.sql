-- Hosts that ask to be enrolled by approval in the console (api-v1 v1.70,
-- spec docs/spec-host-enroll-approve.md). secret_hash is the SHA-256 of the
-- request secret the host made, which is never stored. A row is pending
-- until an org owner or admin approves or denies it, and consumed when the
-- agent collects its credential. expired is derived from expires_at. The
-- API deletes old rows in its hourly sweep. Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching
-- rollback is 0044_enroll_requests.down.sql. --migrate does not apply
-- *.down.sql. (No semicolon or apostrophe in these comments: splitSQL does
-- not skip comments.)

CREATE TABLE app.enroll_requests (
    id uuid PRIMARY KEY,
    secret_hash bytea NOT NULL,
    user_code text NOT NULL,
    hostname text NOT NULL,
    os text NOT NULL,
    arch text NOT NULL,
    agent_version text NOT NULL,
    always_on boolean NOT NULL,
    remote_addr text NOT NULL,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    status text NOT NULL,
    decided_by uuid REFERENCES app.users (id),
    decided_at timestamptz,
    org_id uuid REFERENCES app.orgs (id),
    name text,
    grant_project_id uuid REFERENCES app.projects (id),
    grant_level text,
    host_id uuid REFERENCES app.hosts (id),
    CONSTRAINT enroll_requests_hash_unique UNIQUE (secret_hash),
    CONSTRAINT enroll_requests_hash_len CHECK (octet_length(secret_hash) = 32),
    CONSTRAINT enroll_requests_user_code_unique UNIQUE (user_code),
    CONSTRAINT enroll_requests_status_chk CHECK (status IN ('pending', 'approved', 'denied', 'consumed')),
    CONSTRAINT enroll_requests_grant_chk CHECK (
        (grant_project_id IS NULL AND grant_level IS NULL)
        OR (grant_project_id IS NOT NULL AND grant_level IN ('metrics', 'deploy'))
    ),
    CONSTRAINT enroll_requests_shape_chk CHECK (
        (status = 'pending' AND decided_at IS NULL AND org_id IS NULL AND host_id IS NULL)
        OR (status = 'denied' AND decided_at IS NOT NULL AND org_id IS NULL AND host_id IS NULL)
        OR (status = 'approved' AND decided_at IS NOT NULL AND org_id IS NOT NULL AND host_id IS NULL)
        OR (status = 'consumed' AND decided_at IS NOT NULL AND org_id IS NOT NULL AND host_id IS NOT NULL)
    )
);

CREATE INDEX enroll_requests_addr_idx ON app.enroll_requests (remote_addr, created_at);
CREATE INDEX enroll_requests_status_idx ON app.enroll_requests (status, expires_at);

REVOKE ALL ON TABLE app.enroll_requests FROM deploybot_api;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE app.enroll_requests TO deploybot_api;
