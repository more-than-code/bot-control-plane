-- Hand-run rollback for 0077_assistant_actions.sql. --migrate does not apply
-- this file. The cards of the chats are lost, and the plans behind them can no
-- longer be confirmed. What was done with the assistant is recorded as done in
-- the console after this, where the person pressed the button. Roll the API back
-- first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0077 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0077_assistant_actions.sql';

BEGIN;

ALTER TABLE app.image_deploys DROP CONSTRAINT image_deploys_via_chk;
UPDATE app.image_deploys SET via = 'console' WHERE via = 'assistant';
ALTER TABLE app.image_deploys
    ADD CONSTRAINT image_deploys_via_chk CHECK (via IN ('console', 'mcp', 'agent'));

ALTER TABLE app.audit_log DROP CONSTRAINT audit_log_via_chk;
UPDATE app.audit_log SET via = 'console' WHERE via = 'assistant';
ALTER TABLE app.audit_log
    ADD CONSTRAINT audit_log_via_chk CHECK (via IN ('console', 'mcp', 'agent', 'system'));

DELETE FROM app.catalog_confirmations WHERE via = 'assistant';
DELETE FROM app.catalog_write_confirmations WHERE via = 'assistant';
DELETE FROM app.service_confirmations WHERE via = 'assistant';
DELETE FROM app.env_set_confirmations WHERE via = 'assistant';
DELETE FROM app.edge_confirmations WHERE via = 'assistant';
ALTER TABLE app.catalog_confirmations DROP COLUMN via;
ALTER TABLE app.catalog_write_confirmations DROP COLUMN via;
ALTER TABLE app.service_confirmations DROP COLUMN via;
ALTER TABLE app.env_set_confirmations DROP COLUMN via;
ALTER TABLE app.edge_confirmations DROP COLUMN via;

DELETE FROM app.assistant_messages WHERE follow_up IS NOT NULL;
ALTER TABLE app.assistant_messages DROP COLUMN follow_up;
DROP TABLE app.assistant_actions;

COMMIT;
