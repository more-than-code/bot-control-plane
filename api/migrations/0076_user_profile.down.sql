-- Hand-run rollback for 0076_user_profile.sql. --migrate does not apply this
-- file. The uploaded pictures and the record of who edited what are lost.
-- Names stay as they are, and the next sign-in with Google or GitHub writes
-- the name and picture from there again. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0076 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0076_user_profile.sql';

BEGIN;

DROP TABLE IF EXISTS app.user_avatars;

ALTER TABLE app.users
    DROP COLUMN IF EXISTS name_edited_at,
    DROP COLUMN IF EXISTS avatar_edited_at;

COMMIT;
