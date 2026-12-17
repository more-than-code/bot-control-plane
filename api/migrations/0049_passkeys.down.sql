-- Hand-run rollback for 0049_passkeys.sql. --migrate does not apply this file.
-- Every passkey and pending passkey removal is forgotten: people add their
-- passkeys again after a later up. No other data is touched. Roll the API
-- back first (an older API ignores these tables).
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0049 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0049_passkeys.sql';

BEGIN;

DROP INDEX IF EXISTS app.audit_log_passkey_actor_idx;
DROP TABLE IF EXISTS app.passkey_removals;
DROP TABLE IF EXISTS app.passkeys;

COMMIT;
