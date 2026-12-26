-- Hand-run rollback for 0058_problem_emails.sql. --migrate does not apply this file.
-- Everyone's switch is lost (a later up turns it on again), and so is which
-- problems were mailed: open ones are mailed once more. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0058 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0058_problem_emails.sql';

BEGIN;

DROP TABLE IF EXISTS app.problem_emails;
ALTER TABLE app.users DROP COLUMN IF EXISTS problem_emails;

COMMIT;
