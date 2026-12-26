-- Protected projects (api-v1 v1.103, spec docs/spec-protected-projects.md,
-- DD n5ok). A change to a protected project needs a passkey check, or for an
-- agent an unlock the person approved. Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching
-- rollback is 0063_protected_projects.down.sql. --migrate does not apply
-- *.down.sql. (No semicolon or apostrophe in these comments: splitSQL does
-- not skip comments.)
--
-- unlock_requests: an agent asks to change one protected project, and the
-- person its connection belongs to approves it for 30 minutes. id_hash is
-- the SHA-256 of the 43-character request id. The id itself is never stored.
-- grant_id is the OAuth grant of the agent connection, so removing the
-- connection removes its unlock.
--
-- state is pending, approved or declined. "expired" (a pending row past
-- expires_at) and "ended" (an approved row past unlock_until, or with
-- ended_at set) are computed and never stored. done_at is set exactly when
-- the row leaves pending, unlock_until exactly when it is approved.

ALTER TABLE app.projects
    ADD COLUMN protected boolean NOT NULL DEFAULT false;

CREATE TABLE app.unlock_requests (
    id_hash bytea PRIMARY KEY,
    project_id uuid NOT NULL,
    user_id uuid NOT NULL,
    grant_id uuid NOT NULL,
    reason text NOT NULL,
    state text NOT NULL DEFAULT 'pending',
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    done_at timestamptz,
    unlock_until timestamptz,
    ended_at timestamptz,
    CONSTRAINT unlock_requests_hash_len CHECK (octet_length(id_hash) = 32),
    CONSTRAINT unlock_requests_reason_len CHECK (char_length(reason) BETWEEN 1 AND 200),
    CONSTRAINT unlock_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined')),
    CONSTRAINT unlock_requests_done_chk CHECK ((state = 'pending') = (done_at IS NULL)),
    CONSTRAINT unlock_requests_until_chk CHECK ((state = 'approved') = (unlock_until IS NOT NULL)),
    CONSTRAINT unlock_requests_ended_chk CHECK (ended_at IS NULL OR state = 'approved'),
    CONSTRAINT unlock_requests_project_fk FOREIGN KEY (project_id) REFERENCES app.projects (id) ON DELETE CASCADE,
    CONSTRAINT unlock_requests_user_fk FOREIGN KEY (user_id) REFERENCES app.users (id) ON DELETE CASCADE,
    CONSTRAINT unlock_requests_grant_fk FOREIGN KEY (grant_id) REFERENCES app.oauth_grants (id) ON DELETE CASCADE
);

-- At most one unlock per project. Approving one ends the one before it.
CREATE UNIQUE INDEX unlock_requests_open_idx
    ON app.unlock_requests (project_id)
    WHERE state = 'approved' AND ended_at IS NULL;

-- The per-user open count, and the end of the unlocks of one person.
CREATE INDEX unlock_requests_user_idx ON app.unlock_requests (user_id, expires_at);

-- The cascade from a deleted grant.
CREATE INDEX unlock_requests_grant_idx ON app.unlock_requests (grant_id);

-- The 7-day cleanup.
CREATE INDEX unlock_requests_expires_idx ON app.unlock_requests (expires_at);

REVOKE ALL ON TABLE app.unlock_requests FROM deploybot_api;
GRANT SELECT, INSERT, DELETE ON TABLE app.unlock_requests TO deploybot_api;
GRANT UPDATE (state, expires_at, done_at, unlock_until, ended_at) ON TABLE app.unlock_requests TO deploybot_api;
GRANT UPDATE (protected) ON TABLE app.projects TO deploybot_api;
