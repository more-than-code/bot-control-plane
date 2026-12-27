-- Hand-run rollback for 0068_email_identity.sql. --migrate does not apply this
-- file. The added addresses are deleted: those people keep their password and
-- sign in with their account's own address, or as before with Google or
-- GitHub. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0068 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0068_email_identity.sql';

BEGIN;

DELETE FROM app.user_identities WHERE provider = 'email';

ALTER TABLE app.user_identities DROP CONSTRAINT user_identities_provider_chk;

ALTER TABLE app.user_identities ADD CONSTRAINT user_identities_provider_chk
    CHECK (provider IN ('google', 'github'));

COMMIT;
