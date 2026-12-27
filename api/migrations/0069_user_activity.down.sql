-- Hand-run rollback for 0069_user_activity.sql. --migrate does not apply
-- this file. It drops two indexes and no data. An older API runs with them,
-- so a rollback of the API does not need it.
--
-- Run as deploybot_owner. The script deletes its applied row, so --migrate
-- would run 0069 again.

BEGIN;

DROP INDEX IF EXISTS app.image_deploys_by_user_idx;
DROP INDEX IF EXISTS app.audit_log_actor_at_idx;

DELETE FROM app.schema_migrations WHERE name = '0069_user_activity.sql';

COMMIT;
