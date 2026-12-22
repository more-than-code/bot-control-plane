-- Hand-run rollback for 0051_email_accounts.sql. --migrate does not apply
-- this file. Passwords and mailed links are forgotten: people who sign in
-- only by email keep their account but cannot sign in until a later up,
-- and then set a password by a reset link. Sign-ups that were never
-- confirmed are deleted, because a later up would take every user it finds
-- as proven. Addresses the up moved to the Google one stay. Roll the API
-- back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0051 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0051_email_accounts.sql';

BEGIN;

DROP INDEX IF EXISTS app.audit_log_account_actor_idx;
DROP TABLE IF EXISTS app.account_links;
DELETE FROM app.users u
WHERE NOT u.email_verified
  AND NOT EXISTS (SELECT 1 FROM app.user_identities i WHERE i.user_id = u.id);
DROP INDEX IF EXISTS app.users_unproven_idx;
ALTER TABLE app.users
    DROP COLUMN IF EXISTS email_verified,
    DROP COLUMN IF EXISTS password_hash;

COMMIT;
