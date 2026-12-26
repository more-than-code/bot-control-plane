-- Hand-run rollback for 0059_users_owner.sql. --migrate does not apply this file.
-- Which account owns the server is lost: set it again by hand after a later up.
-- Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0059 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0059_users_owner.sql';

BEGIN;

DROP INDEX IF EXISTS app.users_one_owner;
ALTER TABLE app.users
    DROP CONSTRAINT IF EXISTS users_owner_not_disabled,
    DROP COLUMN IF EXISTS is_owner;

COMMIT;
