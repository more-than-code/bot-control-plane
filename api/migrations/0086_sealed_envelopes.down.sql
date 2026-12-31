-- Hand-run rollback for 0086_sealed_envelopes.sql. --migrate does not apply
-- this file. It refuses while a value has the new form, which the API of the
-- release before can not read. To get there, run `deploybot-server relock`
-- without BOT_KMS_KEY and with BOT_SECRETS_KEY (docs/spec-keys-in-kms.md).
-- The command comes with a later part of that spec. A server without it must
-- not have a confirmed recovery key yet, so it holds no value to take back.
-- Then roll the API back to a build without 0086.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0086 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0086_sealed_envelopes.sql';

BEGIN;

DO $check$
BEGIN
    IF EXISTS (SELECT 1 FROM app.env_values WHERE key_version > 1)
       OR EXISTS (SELECT 1 FROM app.env_retired_values WHERE key_version > 1)
       OR EXISTS (SELECT 1 FROM app.project_files WHERE key_version > 1)
       OR EXISTS (SELECT 1 FROM app.registries WHERE key_version > 1)
       OR EXISTS (SELECT 1 FROM app.host_file_versions WHERE key_version > 1)
       OR EXISTS (SELECT 1 FROM app.backup_storage WHERE key_version > 1)
       OR EXISTS (SELECT 1 FROM app.project_databases WHERE key_version > 1)
       OR EXISTS (SELECT 1 FROM app.server_settings WHERE key_version > 1)
       OR EXISTS (SELECT 1 FROM app.sql_runs WHERE result_nonce IS NOT NULL AND result_key_version > 1)
       OR EXISTS (SELECT 1 FROM app.report_pictures WHERE file_key LIKE 'locked:%')
       OR EXISTS (SELECT 1 FROM app.feedback_connection WHERE sealed_token LIKE 'locked:%') THEN
        RAISE EXCEPTION 'values in the new form exist';
    END IF;
END
$check$;

CREATE OR REPLACE FUNCTION app.env_values_retire()
RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, app
AS $fn$
BEGIN
    IF OLD.is_secret AND NOT OLD.needs_value AND OLD.ciphertext IS NOT NULL
       AND NOT EXISTS (
           SELECT 1 FROM app.env_values v
           WHERE v.project_id = OLD.project_id AND v.set_name = OLD.set_name
             AND v.key = OLD.key AND v.is_secret AND v.ciphertext = OLD.ciphertext)
       AND EXISTS (SELECT 1 FROM app.projects WHERE id = OLD.project_id) THEN
        INSERT INTO app.env_retired_values (project_id, set_name, key, nonce, ciphertext, key_version, generated, retired_at)
        VALUES (OLD.project_id, OLD.set_name, OLD.key, OLD.nonce, OLD.ciphertext, OLD.key_version, OLD.generated, clock_timestamp());
    END IF;
    RETURN NULL;
END
$fn$;

REVOKE UPDATE (file_key) ON TABLE app.report_pictures FROM deploybot_api;
REVOKE UPDATE (nonce, content_cipher, key_version) ON TABLE app.host_file_versions FROM deploybot_api;
REVOKE UPDATE (nonce, ciphertext, key_version) ON TABLE app.env_retired_values, app.backup_storage, app.project_databases FROM deploybot_api;

ALTER TABLE app.sql_runs DROP COLUMN result_key_version;

ALTER TABLE app.server_settings DROP CONSTRAINT server_settings_sealed_len;
ALTER TABLE app.server_settings DROP COLUMN key_version;
ALTER TABLE app.server_settings ADD CONSTRAINT server_settings_sealed_len CHECK (octet_length(sealed) BETWEEN 29 AND 1024);

ALTER TABLE app.host_file_versions DROP CONSTRAINT host_file_versions_form_chk;
ALTER TABLE app.host_file_versions ADD CONSTRAINT host_file_versions_form_chk CHECK (
    (
        NOT secret
        AND content IS NOT NULL
        AND octet_length(content) = size
        AND sha256 ~ '^[0-9a-f]{64}$'
        AND nonce IS NULL
        AND content_cipher IS NULL
        AND key_version IS NULL
    )
    OR (
        secret
        AND content IS NULL
        AND sha256 IS NULL
        AND octet_length(nonce) = 12
        AND octet_length(content_cipher) = size + 16
        AND key_version >= 1
    )
);

ALTER TABLE app.project_files DROP CONSTRAINT project_files_form_chk;
ALTER TABLE app.project_files ADD CONSTRAINT project_files_form_chk CHECK (
    (
        NOT is_secret
        AND content_plain IS NOT NULL
        AND octet_length(content_plain) = size
        AND nonce IS NULL
        AND content_cipher IS NULL
        AND key_version IS NULL
    )
    OR (
        is_secret
        AND content_plain IS NULL
        AND octet_length(nonce) = 12
        AND content_cipher IS NOT NULL
        AND octet_length(content_cipher) = size + 16
        AND key_version >= 1
    )
);

ALTER TABLE app.registries DROP CONSTRAINT registries_seal_chk;
ALTER TABLE app.registries ADD CONSTRAINT registries_seal_chk CHECK (
    octet_length(nonce) = 12
    AND octet_length(ciphertext) BETWEEN 16 AND 4112
    AND key_version >= 1
);

ALTER TABLE app.env_values DROP CONSTRAINT env_values_form_chk;
ALTER TABLE app.env_values ADD CONSTRAINT env_values_form_chk CHECK (
    (
        NOT is_secret
        AND value IS NOT NULL
        AND nonce IS NULL
        AND ciphertext IS NULL
        AND key_version IS NULL
    )
    OR (
        is_secret
        AND value IS NULL
        AND octet_length(nonce) = 12
        AND octet_length(ciphertext) BETWEEN 16 AND 4112
        AND key_version >= 1
    )
);

COMMIT;
