-- A small key for each sealed value, locked by AWS KMS and by a recovery key
-- (api-v1 v1.144, spec docs/spec-keys-in-kms.md, DD o0oc). Applied only by
-- `deploybot-server api --migrate` (SET ROLE deploybot_owner). The matching
-- rollback is 0086_sealed_envelopes.down.sql. (No semicolon or apostrophe in
-- these comments: splitSQL does not skip comments.)
--
-- A ciphertext with key_version 2 begins with both locks, 2069 bytes at most
-- (api/internal/seal, MaxEnvelope). The checks of a length allow that much
-- more. Nothing is converted here. The API does it, row by row, and the
-- grants are for that.
--
-- server_settings.key_version and sql_runs.result_key_version have the old
-- form as their default, for the API of the release before, which does not
-- know them.
--
-- env_values_retire keeps each replaced secret value. A conversion changes
-- the form and not the value, so in a transaction that sets
-- deploybot.reseal an update keeps nothing.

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
        AND octet_length(ciphertext) BETWEEN 16 AND CASE key_version WHEN 1 THEN 4112 ELSE 4112 + 2069 END
        AND key_version >= 1
    )
);

ALTER TABLE app.registries DROP CONSTRAINT registries_seal_chk;
ALTER TABLE app.registries ADD CONSTRAINT registries_seal_chk CHECK (
    octet_length(nonce) = 12
    AND octet_length(ciphertext) BETWEEN 16 AND CASE key_version WHEN 1 THEN 4112 ELSE 4112 + 2069 END
    AND key_version >= 1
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
        AND octet_length(content_cipher) BETWEEN size + 16 AND size + 16 + CASE key_version WHEN 1 THEN 0 ELSE 2069 END
        AND key_version >= 1
    )
);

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
        AND octet_length(content_cipher) BETWEEN size + 16 AND size + 16 + CASE key_version WHEN 1 THEN 0 ELSE 2069 END
        AND key_version >= 1
    )
);

ALTER TABLE app.server_settings ADD COLUMN key_version integer NOT NULL DEFAULT 1;
ALTER TABLE app.server_settings ADD CONSTRAINT server_settings_version_chk CHECK (key_version >= 1);
ALTER TABLE app.server_settings DROP CONSTRAINT server_settings_sealed_len;
ALTER TABLE app.server_settings ADD CONSTRAINT server_settings_sealed_len CHECK (
    octet_length(sealed) BETWEEN 29 AND CASE key_version WHEN 1 THEN 1024 ELSE 1024 + 2069 END
);

ALTER TABLE app.sql_runs ADD COLUMN result_key_version integer NOT NULL DEFAULT 1;
ALTER TABLE app.sql_runs ADD CONSTRAINT sql_runs_result_version_chk CHECK (result_key_version >= 1);

GRANT UPDATE (result_key_version) ON TABLE app.sql_runs TO deploybot_api;
GRANT UPDATE (nonce, ciphertext, key_version) ON TABLE app.env_retired_values, app.backup_storage, app.project_databases TO deploybot_api;
GRANT UPDATE (nonce, content_cipher, key_version) ON TABLE app.host_file_versions TO deploybot_api;
GRANT UPDATE (file_key) ON TABLE app.report_pictures TO deploybot_api;

CREATE OR REPLACE FUNCTION app.env_values_retire()
RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, app
AS $fn$
BEGIN
    IF TG_OP = 'UPDATE' AND current_setting('deploybot.reseal', true) = 'on' THEN
        RETURN NULL;
    END IF;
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
