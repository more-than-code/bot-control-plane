-- Changes the console assistant prepares (api-v1 v1.124, spec
-- docs/spec-deploy-agent.md step 2, DD 256m). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching rollback
-- is 0077_assistant_actions.down.sql. --migrate does not apply *.down.sql. (No
-- semicolon or apostrophe in these comments: splitSQL does not skip comments.)
--
-- assistant_actions: one row for each card. plan_table and plan_hash name the
-- plan that Confirm runs. The key of the plan is stored nowhere. The names and
-- the changed fields are those of the plan, kept so that a card still says what
-- it was about when the project or the host is gone, so they have no foreign
-- keys. deploy_id is the row in image_deploys of a deploy or a rollback. A row
-- goes with its chat, after 30 days at the latest.
--
-- assistant_messages.follow_up: the action whose end a stored message tells the
-- assistant about. The person did not type such a message.
--
-- via on the five plan tables: who made the plan. A plan of the assistant runs
-- only through its action, so the route that confirms the plans of AI apps
-- refuses it.
--
-- audit_log and image_deploys take the value assistant: the person did it with
-- the console assistant.

CREATE TABLE app.assistant_actions (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL,
    chat_id uuid NOT NULL,
    kind text NOT NULL,
    level text NOT NULL,
    project_id uuid NOT NULL,
    project_name text NOT NULL,
    host_id uuid,
    host_name text NOT NULL,
    entry text NOT NULL,
    changes jsonb NOT NULL,
    plan text NOT NULL,
    plan_table text NOT NULL,
    plan_hash bytea NOT NULL,
    idempotency_key text NOT NULL,
    state text NOT NULL,
    outcome text NOT NULL DEFAULT '',
    detail text NOT NULL DEFAULT '',
    deploy_id uuid,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    decided_at timestamptz,
    followed_up_at timestamptz,
    CONSTRAINT assistant_actions_kind_chk CHECK (kind ~ '^[a-z_]{1,40}$'),
    CONSTRAINT assistant_actions_level_chk CHECK (level IN ('ordinary', 'interrupts', 'highest')),
    CONSTRAINT assistant_actions_changes_chk CHECK (jsonb_typeof(changes) = 'array'),
    CONSTRAINT assistant_actions_plan_table_chk CHECK (plan_table IN ('catalog', 'catalog_write', 'service', 'env_set', 'edge')),
    CONSTRAINT assistant_actions_plan_hash_len CHECK (octet_length(plan_hash) = 32),
    CONSTRAINT assistant_actions_state_chk CHECK (state IN ('waiting', 'running', 'done', 'failed', 'cancelled', 'withdrawn')),
    CONSTRAINT assistant_actions_chat_fk FOREIGN KEY (user_id, chat_id) REFERENCES app.assistant_chats (user_id, id) ON DELETE CASCADE
);

CREATE INDEX assistant_actions_chat_idx ON app.assistant_actions (user_id, chat_id, created_at);
CREATE INDEX assistant_actions_day_idx ON app.assistant_actions (user_id, created_at);
CREATE INDEX assistant_actions_waiting_idx ON app.assistant_actions (project_id) WHERE state = 'waiting';

REVOKE ALL ON TABLE app.assistant_actions FROM deploybot_api;
GRANT SELECT, INSERT, DELETE ON TABLE app.assistant_actions TO deploybot_api;
GRANT UPDATE (state, outcome, detail, deploy_id, decided_at, followed_up_at) ON TABLE app.assistant_actions TO deploybot_api;

ALTER TABLE app.assistant_messages ADD COLUMN follow_up uuid;

ALTER TABLE app.catalog_confirmations
    ADD COLUMN via text NOT NULL DEFAULT 'mcp' CONSTRAINT catalog_confirmations_via_chk CHECK (via IN ('mcp', 'assistant'));
ALTER TABLE app.catalog_write_confirmations
    ADD COLUMN via text NOT NULL DEFAULT 'mcp' CONSTRAINT catalog_write_confirmations_via_chk CHECK (via IN ('mcp', 'assistant'));
ALTER TABLE app.service_confirmations
    ADD COLUMN via text NOT NULL DEFAULT 'mcp' CONSTRAINT service_confirmations_via_chk CHECK (via IN ('mcp', 'assistant'));
ALTER TABLE app.env_set_confirmations
    ADD COLUMN via text NOT NULL DEFAULT 'mcp' CONSTRAINT env_set_confirmations_via_chk CHECK (via IN ('mcp', 'assistant'));
ALTER TABLE app.edge_confirmations
    ADD COLUMN via text NOT NULL DEFAULT 'mcp' CONSTRAINT edge_confirmations_via_chk CHECK (via IN ('mcp', 'assistant'));

ALTER TABLE app.audit_log DROP CONSTRAINT audit_log_via_chk;
ALTER TABLE app.audit_log
    ADD CONSTRAINT audit_log_via_chk CHECK (via IN ('console', 'mcp', 'agent', 'system', 'assistant'));

ALTER TABLE app.image_deploys DROP CONSTRAINT image_deploys_via_chk;
ALTER TABLE app.image_deploys
    ADD CONSTRAINT image_deploys_via_chk CHECK (via IN ('console', 'mcp', 'agent', 'assistant'));
