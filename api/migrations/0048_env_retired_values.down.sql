-- Hand-run rollback for 0048_env_retired_values.sql. --migrate does not apply this file.
-- Retired secret values are forgotten: redaction falls back to the values
-- stored now, so an old value still held by a running container is no
-- longer redacted. No other data is touched. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0048 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0048_env_retired_values.sql';

BEGIN;

DROP TRIGGER IF EXISTS env_values_retire ON app.env_values;
DROP FUNCTION IF EXISTS app.env_values_retire();
DROP TABLE IF EXISTS app.env_retired_values;

COMMIT;
