-- Hand-run rollback for 0080_plain_value_requests.sql. --migrate does not
-- apply this file. Plain value requests are deleted, open ones included: their
-- links stop working and the agent asks again. No saved value is touched. Roll
-- the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0080 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0080_plain_value_requests.sql';

BEGIN;

DELETE FROM app.env_value_requests WHERE plain;

ALTER TABLE app.env_value_requests
    DROP CONSTRAINT IF EXISTS env_value_requests_plain_generate_chk,
    DROP CONSTRAINT IF EXISTS env_value_requests_entry_plain_chk,
    DROP CONSTRAINT IF EXISTS env_value_requests_place_chk,
    DROP COLUMN IF EXISTS entry_id,
    DROP COLUMN IF EXISTS plain,
    ALTER COLUMN set_name SET NOT NULL;

COMMIT;
