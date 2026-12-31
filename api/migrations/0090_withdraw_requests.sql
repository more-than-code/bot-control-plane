-- An agent takes back a link it made (api-v1 v1.148,
-- docs/spec-withdraw-requests.md).
--
-- Every table of requests that a person answers behind a link takes one more
-- state, withdrawn: the agent closed the request before anyone answered it.
-- withdrawn is a done state like declined, so the other checks of these
-- tables hold as they are. The API may already write the state.

ALTER TABLE app.env_value_requests
    DROP CONSTRAINT IF EXISTS env_value_requests_state_chk,
    ADD CONSTRAINT env_value_requests_state_chk CHECK (state IN ('pending', 'filled', 'declined', 'withdrawn'));

ALTER TABLE app.file_requests
    DROP CONSTRAINT IF EXISTS file_requests_state_chk,
    ADD CONSTRAINT file_requests_state_chk CHECK (state IN ('pending', 'filled', 'declined', 'withdrawn'));

ALTER TABLE app.registry_connect_requests
    DROP CONSTRAINT IF EXISTS registry_connect_requests_state_chk,
    ADD CONSTRAINT registry_connect_requests_state_chk CHECK (state IN ('pending', 'connected', 'declined', 'withdrawn'));

ALTER TABLE app.setup_requests
    DROP CONSTRAINT IF EXISTS setup_requests_state_chk,
    ADD CONSTRAINT setup_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined', 'withdrawn'));

ALTER TABLE app.env_copy_requests
    DROP CONSTRAINT IF EXISTS env_copy_requests_state_chk,
    ADD CONSTRAINT env_copy_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined', 'withdrawn'));

ALTER TABLE app.database_requests
    DROP CONSTRAINT IF EXISTS database_requests_state_chk,
    ADD CONSTRAINT database_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined', 'withdrawn'));

ALTER TABLE app.volume_copy_requests
    DROP CONSTRAINT IF EXISTS volume_copy_requests_state_chk,
    ADD CONSTRAINT volume_copy_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined', 'withdrawn'));

ALTER TABLE app.removal_requests
    DROP CONSTRAINT IF EXISTS removal_requests_state_chk,
    ADD CONSTRAINT removal_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined', 'withdrawn'));

ALTER TABLE app.host_approval_requests
    DROP CONSTRAINT IF EXISTS host_approval_requests_state_chk,
    ADD CONSTRAINT host_approval_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined', 'withdrawn'));

ALTER TABLE app.unlock_requests
    DROP CONSTRAINT IF EXISTS unlock_requests_state_chk,
    ADD CONSTRAINT unlock_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined', 'withdrawn'));

ALTER TABLE app.sql_requests
    DROP CONSTRAINT IF EXISTS sql_requests_state_chk,
    ADD CONSTRAINT sql_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined', 'withdrawn'));

ALTER TABLE app.host_sessions
    DROP CONSTRAINT IF EXISTS host_sessions_state_chk,
    ADD CONSTRAINT host_sessions_state_chk CHECK (state IN ('pending', 'opening', 'open', 'ended', 'declined', 'failed', 'withdrawn'));
