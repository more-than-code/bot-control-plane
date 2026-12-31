-- The built-in services of Deploybot turned off for one project (api-v1 v1.152,
-- spec docs/spec-builtin-switch.md, DD jqu5). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching rollback
-- is 0091_built_in_switches.down.sql. --migrate does not apply *.down.sql.
-- (No semicolon or apostrophe in these comments: splitSQL does not skip
-- comments.)
--
-- Each column is the time the project turned that service off, null while it
-- is on. Every project starts with all of them on, as before.

ALTER TABLE app.projects
    ADD COLUMN database_jobs_off_at timestamptz NULL,
    ADD COLUMN file_copy_off_at timestamptz NULL,
    ADD COLUMN web_off_at timestamptz NULL;

GRANT UPDATE (database_jobs_off_at, file_copy_off_at, web_off_at) ON TABLE app.projects TO deploybot_api;
