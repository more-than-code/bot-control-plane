-- Hand-run rollback for 0060_identity_label.sql. --migrate does not apply this file.
-- The names of the GitHub accounts are lost until their next sign-in. An older
-- API works on the new schema, so rolling the API back does not need this.
-- Roll the API back first. The grants stay: the default privileges of
-- roles.sql.example give the same.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0060 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0060_identity_label.sql';

BEGIN;

ALTER TABLE app.user_identities DROP COLUMN IF EXISTS label;

COMMIT;
