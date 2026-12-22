-- Email and password accounts (api-v1 v1.84, spec docs/spec-email-sign-in.md,
-- DD xpmw). Applied only by `bot-api-server --migrate` (SET ROLE
-- deploybot_owner). The matching rollback is 0051_email_accounts.down.sql.
-- --migrate does not apply *.down.sql. (No semicolon or apostrophe in these
-- comments: splitSQL does not skip comments.)
--
-- Every user who exists now signed in with Google, so each address is
-- proven. A later insert that leaves the column out is unproven. A user
-- keeps the address of the first Google sign-in, so where Google reports a
-- newer one that no other user holds, the user takes it. Two users whose
-- identities report the same address both keep what they have.

ALTER TABLE app.users
    ADD COLUMN password_hash text NOT NULL DEFAULT '',
    ADD COLUMN email_verified boolean NOT NULL DEFAULT false;

UPDATE app.users SET email_verified = true;

WITH latest AS (
    SELECT DISTINCT ON (user_id) user_id, lower(email) AS email
    FROM app.user_identities
    WHERE provider = 'google' AND email <> ''
    ORDER BY user_id, last_login_at DESC, id DESC
), sole AS (
    SELECT email, min(user_id::text)::uuid AS user_id
    FROM latest
    GROUP BY email
    HAVING count(*) = 1
)
UPDATE app.users u
SET email = s.email
FROM sole s
WHERE s.user_id = u.id
  AND s.email <> u.email
  AND NOT EXISTS (SELECT 1 FROM app.users held WHERE held.email = s.email);

-- The sweep of sign-ups that were never confirmed.
CREATE INDEX users_unproven_idx ON app.users (created_at) WHERE NOT email_verified;

GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE app.users TO deploybot_api;

-- Mailed links. A link is stored as the SHA-256 of its token, never the
-- token. A verify link carries the name typed at that sign-up.
CREATE TABLE app.account_links (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES app.users (id) ON DELETE CASCADE,
    purpose text NOT NULL,
    token_hash bytea NOT NULL,
    email text NOT NULL,
    pending_password_hash text NULL,
    pending_name text NULL,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at timestamptz NULL,
    CONSTRAINT account_links_purpose_chk CHECK (purpose IN ('verify', 'reset', 'change_email')),
    CONSTRAINT account_links_token_unique UNIQUE (token_hash),
    CONSTRAINT account_links_token_len CHECK (octet_length(token_hash) = 32),
    CONSTRAINT account_links_pending_chk CHECK ((pending_password_hash IS NULL) = (pending_name IS NULL))
);

CREATE INDEX account_links_user_idx ON app.account_links (user_id);
CREATE INDEX account_links_expires_idx ON app.account_links (expires_at);

REVOKE ALL ON TABLE app.account_links FROM deploybot_api;

GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE app.account_links TO deploybot_api;

-- The bell reads the account rows of one person by actor.
CREATE INDEX audit_log_account_actor_idx ON app.audit_log (actor_user_id, at DESC, id DESC)
    WHERE action LIKE 'account.%';
