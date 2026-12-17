-- Hand-run rollback for 0047_value_request_generate.sql. --migrate does not apply this file.
-- Open value requests lose their generate kind: their fill pages open on
-- Type or paste, as before v1.78. No value is touched. Roll the API back
-- first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0047 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0047_value_request_generate.sql';

BEGIN;

ALTER TABLE app.env_value_requests
    DROP CONSTRAINT IF EXISTS env_value_requests_generate_length_chk,
    DROP CONSTRAINT IF EXISTS env_value_requests_generate_kind_chk,
    DROP COLUMN IF EXISTS generate_length,
    DROP COLUMN IF EXISTS generate_kind;

COMMIT;
