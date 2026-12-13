-- Hand-run rollback for 0046_setup_requests.sql. --migrate does not apply this file.
-- Pending setup requests are lost: the agent asks for a new link. What an
-- approved request did (projects, host access, domain rows, host policy)
-- is ordinary data and stays. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0046 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0046_setup_requests.sql';

BEGIN;

DROP TABLE IF EXISTS app.setup_requests;

COMMIT;
