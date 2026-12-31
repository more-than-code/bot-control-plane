-- Hand-run rollback for 0094_assistant_requests.sql. --migrate does not apply
-- this file. The cards of the assistant's requests, backups and withdrawals
-- are lost. A request that is open stays valid and can still be answered on
-- its page. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0094 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0094_assistant_requests.sql';

BEGIN;

ALTER TABLE app.host_approval_requests DROP COLUMN via;
ALTER TABLE app.removal_requests DROP COLUMN via;
ALTER TABLE app.volume_copy_requests DROP COLUMN via;
ALTER TABLE app.database_requests DROP COLUMN via;
ALTER TABLE app.setup_requests DROP COLUMN via;

DELETE FROM app.assistant_actions WHERE plan_table IN ('request', 'step');
ALTER TABLE app.assistant_actions
    DROP CONSTRAINT assistant_actions_request_chk,
    DROP CONSTRAINT assistant_actions_form_chk,
    DROP CONSTRAINT assistant_actions_state_chk,
    ADD CONSTRAINT assistant_actions_state_chk CHECK (state IN ('waiting', 'running', 'done', 'failed', 'cancelled', 'withdrawn')),
    DROP CONSTRAINT assistant_actions_plan_table_chk,
    ADD CONSTRAINT assistant_actions_plan_table_chk CHECK (plan_table IN ('catalog', 'catalog_write', 'service', 'env_set', 'edge')),
    DROP COLUMN database_id,
    DROP COLUMN request_type,
    DROP COLUMN org_name,
    DROP COLUMN org_id;

COMMIT;
