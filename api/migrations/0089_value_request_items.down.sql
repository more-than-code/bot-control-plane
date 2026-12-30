-- Hand-run rollback for 0089_value_request_items.sql. --migrate does not
-- apply this file. Requests for several values are deleted, open ones
-- included: their links stop working and the agent asks again. No saved value
-- is touched. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0089 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0089_value_request_items.sql';

BEGIN;

DELETE FROM app.env_value_requests WHERE items IS NOT NULL;

ALTER TABLE app.env_value_requests
    DROP CONSTRAINT IF EXISTS env_value_requests_items_chk,
    DROP CONSTRAINT IF EXISTS env_value_requests_key_items_chk,
    DROP CONSTRAINT IF EXISTS env_value_requests_entry_plain_chk,
    DROP COLUMN IF EXISTS items,
    ALTER COLUMN key SET NOT NULL,
    ADD CONSTRAINT env_value_requests_entry_plain_chk CHECK (entry_id IS NULL OR plain);

COMMIT;
