-- Hand-run rollback for 0079_project_view_sessions.sql. --migrate does not
-- apply this file. The view-only tokens are deleted. They live 5 minutes and
-- the client asks for a new one. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0079 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0079_project_view_sessions.sql';

BEGIN;

DELETE FROM app.sessions WHERE kind = 'project_view';

ALTER TABLE app.sessions DROP CONSTRAINT sessions_project_view_chk;
ALTER TABLE app.sessions DROP CONSTRAINT sessions_kind_chk;
ALTER TABLE app.sessions
    ADD CONSTRAINT sessions_kind_chk CHECK (kind IN ('console', 'mcp', 'mcp_access', 'mcp_refresh', 'api_delegated'));

ALTER TABLE app.sessions DROP COLUMN project_id;

COMMIT;
