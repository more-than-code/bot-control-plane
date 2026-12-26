-- Removal requests (api-v1 v1.101, spec docs/spec-removal-requests.md): an
-- agent names hosts that are gone for good, and the person who asked
-- removes the ticked ones on one console page. Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching
-- rollback is 0062_removal_requests.down.sql. --migrate does not apply
-- *.down.sql. (No semicolon or apostrophe in these comments: splitSQL does
-- not skip comments.)
--
-- id_hash is the SHA-256 of the 43-character request id. The id itself is
-- never stored. reason is the note from the agent (at most 200 characters,
-- checked by the API). items holds, per host, its kind, id, name when the
-- request was made, and the result, as JSON.
--
-- state is pending, approved or declined. "expired" is computed from
-- expires_at for a pending row and never stored. done_at is set exactly
-- when the row leaves pending.

CREATE TABLE app.removal_requests (
    id_hash bytea PRIMARY KEY,
    user_id uuid NOT NULL,
    org_id uuid NOT NULL,
    reason text NOT NULL DEFAULT '',
    state text NOT NULL DEFAULT 'pending',
    items jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    done_at timestamptz,
    CONSTRAINT removal_requests_hash_len CHECK (octet_length(id_hash) = 32),
    CONSTRAINT removal_requests_reason_len CHECK (char_length(reason) <= 200),
    CONSTRAINT removal_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined')),
    CONSTRAINT removal_requests_done_chk CHECK ((state = 'pending') = (done_at IS NULL)),
    CONSTRAINT removal_requests_items_chk CHECK (jsonb_typeof(items) = 'array'),
    CONSTRAINT removal_requests_user_fk FOREIGN KEY (user_id) REFERENCES app.users (id) ON DELETE CASCADE,
    CONSTRAINT removal_requests_org_fk FOREIGN KEY (org_id) REFERENCES app.orgs (id) ON DELETE CASCADE
);

-- The per-user open count (at most 20 pending, unexpired requests).
CREATE INDEX removal_requests_open_idx
    ON app.removal_requests (user_id, expires_at)
    WHERE state = 'pending';

-- The 7-day cleanup.
CREATE INDEX removal_requests_expires_idx ON app.removal_requests (expires_at);

-- The API updates only these columns: replace sets expires_at, an approval
-- sets items, state and done_at, a decline state and done_at.
REVOKE ALL ON TABLE app.removal_requests FROM deploybot_api;
GRANT SELECT, INSERT, DELETE ON TABLE app.removal_requests TO deploybot_api;
GRANT UPDATE (items, state, done_at, expires_at) ON TABLE app.removal_requests TO deploybot_api;
