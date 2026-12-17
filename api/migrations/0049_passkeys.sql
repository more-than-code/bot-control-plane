-- Passkeys for the reveal-again check (api-v1 v1.81, spec
-- docs/spec-secret-reveal.md, DD 2j8w). A passkey never signs anyone in: it
-- confirms a console session before a saved secret value is shown again.
-- Fallback mode (no Google auth_time): app.passkey_removals holds the
-- 24-hour removal of every passkey of a person who lost them all. Applied
-- only by `bot-api-server --migrate` (SET ROLE deploybot_owner). The
-- matching rollback is 0049_passkeys.down.sql. --migrate does not apply
-- *.down.sql. (No semicolon or apostrophe in these comments: splitSQL does
-- not skip comments.)
--
-- A public key is not a secret, so it is stored plain. The API may update
-- only the use columns of a passkey. The one change to an older table is a
-- partial index on app.audit_log for the passkey rows, which the bell and
-- the Passkeys section read by actor (those rows carry no project or org).

CREATE TABLE app.passkeys (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES app.users (id) ON DELETE CASCADE,
    credential_id bytea NOT NULL,
    public_key bytea NOT NULL,
    sign_count bigint NOT NULL DEFAULT 0,
    transports text[] NOT NULL DEFAULT '{}',
    backup_eligible boolean NOT NULL DEFAULT false,
    backed_up boolean NOT NULL DEFAULT false,
    name text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz NULL,
    CONSTRAINT passkeys_credential_unique UNIQUE (credential_id),
    CONSTRAINT passkeys_credential_len CHECK (octet_length(credential_id) BETWEEN 1 AND 1023),
    CONSTRAINT passkeys_name_len CHECK (char_length(name) BETWEEN 1 AND 40)
);

CREATE INDEX passkeys_user ON app.passkeys (user_id);

REVOKE ALL ON TABLE app.passkeys FROM deploybot_api;

GRANT SELECT, INSERT, DELETE ON TABLE app.passkeys TO deploybot_api;

GRANT UPDATE (sign_count, backed_up, last_used_at) ON TABLE app.passkeys TO deploybot_api;

CREATE TABLE app.passkey_removals (
    user_id uuid PRIMARY KEY REFERENCES app.users (id) ON DELETE CASCADE,
    requested_at timestamptz NOT NULL,
    effective_at timestamptz NOT NULL
);

REVOKE ALL ON TABLE app.passkey_removals FROM deploybot_api;

GRANT SELECT, INSERT, DELETE ON TABLE app.passkey_removals TO deploybot_api;

CREATE INDEX audit_log_passkey_actor_idx ON app.audit_log (actor_user_id, at DESC, id DESC)
    WHERE action LIKE 'passkey.%';
