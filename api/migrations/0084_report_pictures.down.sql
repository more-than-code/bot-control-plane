-- Hand-run rollback for 0084_report_pictures.sql. --migrate does not apply this
-- file. Roll the API back to a build without 0084 first. The keys of the small
-- copies are lost here, so the files left in the bucket open for nobody. Empty
-- the bucket by hand afterwards (api/README.md, "Report pictures").
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0084 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0084_report_pictures.sql';

BEGIN;

DROP TABLE IF EXISTS app.report_pictures;
DROP TABLE IF EXISTS app.files_to_delete;
DROP FUNCTION IF EXISTS app.report_picture_deleted();

COMMIT;
