-- Hand-run rollback for 0066_user_language.sql. --migrate does not apply this
-- file. The saved languages are lost: after a later up, emails are in English
-- until the person opens the console again. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0066 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0066_user_language.sql';

BEGIN;

ALTER TABLE app.users DROP COLUMN IF EXISTS language;

COMMIT;
