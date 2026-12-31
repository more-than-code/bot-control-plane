-- The assistant of the console asks for the bigger jobs (api-v1 v1.157, spec
-- docs/spec-assistant-requests.md, DD k2sv). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching rollback
-- is 0094_assistant_requests.down.sql. --migrate does not apply *.down.sql.
-- (No semicolon or apostrophe in these comments: splitSQL does not skip
-- comments.)
--
-- An assistant_actions row holds a plan (as before), a request that the person
-- answers on its page (plan_table request, plan_hash is the id_hash of the
-- request) or a direct step without a plan (plan_table step). Both new forms
-- begin in the state open and are never waiting, which is the state an older
-- API acts on. request_type is the type of the request, or of the one that a
-- step takes back. database_id is the database a step backs up. project_id is
-- the zero id where there is no project.
--
-- via on the five tables of requests: who asked. mcp, assistant or console,
-- null for rows from before.
--
-- The API reads and inserts whole rows of these tables already, and updates
-- none of the new columns, so no grant changes.

ALTER TABLE app.assistant_actions
    ADD COLUMN org_id uuid NULL,
    ADD COLUMN org_name text NOT NULL DEFAULT '',
    ADD COLUMN request_type text NOT NULL DEFAULT '',
    ADD COLUMN database_id uuid NULL,
    DROP CONSTRAINT assistant_actions_plan_table_chk,
    ADD CONSTRAINT assistant_actions_plan_table_chk CHECK (plan_table IN ('catalog', 'catalog_write', 'service', 'env_set', 'edge', 'request', 'step')),
    DROP CONSTRAINT assistant_actions_state_chk,
    ADD CONSTRAINT assistant_actions_state_chk CHECK (state IN ('waiting', 'open', 'running', 'done', 'failed', 'cancelled', 'withdrawn')),
    ADD CONSTRAINT assistant_actions_form_chk CHECK (CASE WHEN plan_table IN ('request', 'step') THEN state <> 'waiting' ELSE state <> 'open' END),
    ADD CONSTRAINT assistant_actions_request_chk CHECK (plan_table <> 'request' OR request_type <> '');

ALTER TABLE app.setup_requests
    ADD COLUMN via text NULL CONSTRAINT setup_requests_via_chk CHECK (via IN ('mcp', 'assistant', 'console'));
ALTER TABLE app.database_requests
    ADD COLUMN via text NULL CONSTRAINT database_requests_via_chk CHECK (via IN ('mcp', 'assistant', 'console'));
ALTER TABLE app.volume_copy_requests
    ADD COLUMN via text NULL CONSTRAINT volume_copy_requests_via_chk CHECK (via IN ('mcp', 'assistant', 'console'));
ALTER TABLE app.removal_requests
    ADD COLUMN via text NULL CONSTRAINT removal_requests_via_chk CHECK (via IN ('mcp', 'assistant', 'console'));
ALTER TABLE app.host_approval_requests
    ADD COLUMN via text NULL CONSTRAINT host_approval_requests_via_chk CHECK (via IN ('mcp', 'assistant', 'console'));
