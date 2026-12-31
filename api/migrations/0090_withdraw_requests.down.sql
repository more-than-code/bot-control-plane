-- Hand-run rollback for 0090_withdraw_requests.sql. --migrate does not apply
-- this file. A request that an agent took back reads declined after it, so
-- its link still cannot be approved. Roll the API back first: an older API
-- shows such a link as an error until this file has run.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0090 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0090_withdraw_requests.sql';

BEGIN;

UPDATE app.env_value_requests SET state = 'declined' WHERE state = 'withdrawn';
ALTER TABLE app.env_value_requests
    DROP CONSTRAINT IF EXISTS env_value_requests_state_chk,
    ADD CONSTRAINT env_value_requests_state_chk CHECK (state IN ('pending', 'filled', 'declined'));

UPDATE app.file_requests SET state = 'declined' WHERE state = 'withdrawn';
ALTER TABLE app.file_requests
    DROP CONSTRAINT IF EXISTS file_requests_state_chk,
    ADD CONSTRAINT file_requests_state_chk CHECK (state IN ('pending', 'filled', 'declined'));

UPDATE app.registry_connect_requests SET state = 'declined' WHERE state = 'withdrawn';
ALTER TABLE app.registry_connect_requests
    DROP CONSTRAINT IF EXISTS registry_connect_requests_state_chk,
    ADD CONSTRAINT registry_connect_requests_state_chk CHECK (state IN ('pending', 'connected', 'declined'));

UPDATE app.setup_requests SET state = 'declined' WHERE state = 'withdrawn';
ALTER TABLE app.setup_requests
    DROP CONSTRAINT IF EXISTS setup_requests_state_chk,
    ADD CONSTRAINT setup_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined'));

UPDATE app.env_copy_requests SET state = 'declined' WHERE state = 'withdrawn';
ALTER TABLE app.env_copy_requests
    DROP CONSTRAINT IF EXISTS env_copy_requests_state_chk,
    ADD CONSTRAINT env_copy_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined'));

UPDATE app.database_requests SET state = 'declined' WHERE state = 'withdrawn';
ALTER TABLE app.database_requests
    DROP CONSTRAINT IF EXISTS database_requests_state_chk,
    ADD CONSTRAINT database_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined'));

UPDATE app.volume_copy_requests SET state = 'declined' WHERE state = 'withdrawn';
ALTER TABLE app.volume_copy_requests
    DROP CONSTRAINT IF EXISTS volume_copy_requests_state_chk,
    ADD CONSTRAINT volume_copy_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined'));

UPDATE app.removal_requests SET state = 'declined' WHERE state = 'withdrawn';
ALTER TABLE app.removal_requests
    DROP CONSTRAINT IF EXISTS removal_requests_state_chk,
    ADD CONSTRAINT removal_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined'));

UPDATE app.host_approval_requests SET state = 'declined' WHERE state = 'withdrawn';
ALTER TABLE app.host_approval_requests
    DROP CONSTRAINT IF EXISTS host_approval_requests_state_chk,
    ADD CONSTRAINT host_approval_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined'));

UPDATE app.unlock_requests SET state = 'declined' WHERE state = 'withdrawn';
ALTER TABLE app.unlock_requests
    DROP CONSTRAINT IF EXISTS unlock_requests_state_chk,
    ADD CONSTRAINT unlock_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined'));

UPDATE app.sql_requests SET state = 'declined' WHERE state = 'withdrawn';
ALTER TABLE app.sql_requests
    DROP CONSTRAINT IF EXISTS sql_requests_state_chk,
    ADD CONSTRAINT sql_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined'));

UPDATE app.host_sessions SET state = 'declined' WHERE state = 'withdrawn';
ALTER TABLE app.host_sessions
    DROP CONSTRAINT IF EXISTS host_sessions_state_chk,
    ADD CONSTRAINT host_sessions_state_chk CHECK (state IN ('pending', 'opening', 'open', 'ended', 'declined', 'failed'));

COMMIT;
