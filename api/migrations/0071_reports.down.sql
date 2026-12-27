-- Hand-run rollback for 0071_reports.sql. --migrate does not apply this file.
-- The reports people sent are lost here (not in Defect Drainer), and the
-- connection to Defect Drainer with them: after a later up the owner connects
-- again. Disconnect on the Feedback connection page first, or remove the
-- connection in Defect Drainer, so that its token ends. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0071 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0071_reports.sql';

BEGIN;

DROP TABLE IF EXISTS app.report_additions;
DROP TABLE IF EXISTS app.reports;
DROP TABLE IF EXISTS app.feedback_connection;

COMMIT;
