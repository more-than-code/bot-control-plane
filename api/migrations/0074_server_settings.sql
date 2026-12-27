-- Settings of the server saved in the console (api-v1 v1.118, spec
-- docs/spec-server-keys-in-console.md, DD 55me). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching rollback
-- is 0074_server_settings.down.sql. --migrate does not apply *.down.sql. (No
-- semicolon or apostrophe in these comments: splitSQL does not skip comments.)
--
-- One row per saved setting. The API checks the name against its own short
-- list. sealed is a 12-byte nonce followed by the AES-256-GCM ciphertext under
-- BOT_SECRETS_KEY, bound to the name, so that a value moved to another row does
-- not open. The API reads the rows once, at its start.

CREATE TABLE app.server_settings (
    name text PRIMARY KEY,
    sealed bytea NOT NULL,
    saved_by uuid,
    saved_at timestamptz NOT NULL,
    CONSTRAINT server_settings_name_len CHECK (octet_length(name) BETWEEN 1 AND 100),
    CONSTRAINT server_settings_sealed_len CHECK (octet_length(sealed) BETWEEN 29 AND 1024),
    CONSTRAINT server_settings_saved_by_fk FOREIGN KEY (saved_by) REFERENCES app.users (id) ON DELETE SET NULL
);

REVOKE ALL ON TABLE app.server_settings FROM deploybot_api;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE app.server_settings TO deploybot_api;
