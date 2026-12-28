-- A view-only token for one project (oauth-v1 v1.7, api-v1 v1.127, spec
-- docs/spec-public-demo.md part B, DD p1ld). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching rollback
-- is 0079_project_view_sessions.down.sql. --migrate does not apply *.down.sql.
-- (No semicolon or apostrophe in these comments: splitSQL does not skip
-- comments.)
--
-- Sessions gain the kind project_view and the one project such a token reads.
-- That kind must name a project and no other kind may. deploybot_api already
-- has its grants on app.sessions (0001), and they cover the new column.

ALTER TABLE app.sessions
    ADD COLUMN project_id uuid NULL CONSTRAINT sessions_project_fk REFERENCES app.projects (id) ON DELETE CASCADE;

CREATE INDEX sessions_project_idx ON app.sessions (project_id) WHERE project_id IS NOT NULL;

ALTER TABLE app.sessions DROP CONSTRAINT sessions_kind_chk;
ALTER TABLE app.sessions
    ADD CONSTRAINT sessions_kind_chk CHECK (kind IN ('console', 'mcp', 'mcp_access', 'mcp_refresh', 'api_delegated', 'project_view')),
    ADD CONSTRAINT sessions_project_view_chk CHECK ((kind = 'project_view') = (project_id IS NOT NULL));

GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE app.sessions TO deploybot_api;
