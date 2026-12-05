-- Hand-run rollback for 0044_enroll_requests.sql. --migrate does not apply this file.
-- Pending enrol requests are lost: their hosts run enroll again, or use a
-- join token. Hosts already enrolled by approval are ordinary hosts and
-- stay. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0044 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0044_enroll_requests.sql';

BEGIN;

DROP TABLE IF EXISTS app.enroll_requests;

COMMIT;
