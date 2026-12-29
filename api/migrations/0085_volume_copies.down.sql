-- Hand-run rollback for 0085_volume_copies.sql. --migrate does not apply this
-- file. Roll the API back to a build without 0085 first, when no copy is open.
-- A copy that is still open leaves its containers, its marker in the new
-- volume and stopped services behind, for a person to clean up. The old volume
-- is as it was.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0085 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0085_volume_copies.sql';

BEGIN;

DROP TABLE IF EXISTS app.volume_copies;
DROP TABLE IF EXISTS app.volume_copy_requests;
ALTER TABLE app.image_deploys DROP COLUMN IF EXISTS volumes;

COMMIT;
