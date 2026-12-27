-- Hand-run rollback for 0065_setup_request_hosts.sql. --migrate does not
-- apply this file. Setup requests for several hosts are lost: the agent asks
-- for new links. What an approved one did (projects, host access, domain
-- rows, host policy) is ordinary data and stays.
--
-- Roll the API back to a build without 0065 first, then run this file
-- straight after: until it has run, the older API reads a waiting request
-- for several hosts as one with no host.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0065 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0065_setup_request_hosts.sql';

BEGIN;

DELETE FROM app.setup_requests WHERE jsonb_array_length(hosts) > 1;

ALTER TABLE app.setup_requests
    DROP CONSTRAINT IF EXISTS setup_requests_hosts_chk,
    DROP COLUMN IF EXISTS hosts;

COMMIT;
