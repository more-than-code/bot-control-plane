-- The support agent (api-v1 v1.116, spec docs/spec-support-agent.md step 2,
-- DD 4sx0). Applied only by `bot-api-server --migrate` (SET ROLE
-- deploybot_owner). The matching rollback is 0072_assistant.down.sql.
-- --migrate does not apply *.down.sql. (No semicolon or apostrophe in these
-- comments: splitSQL does not skip comments.)
--
-- assistant_chats and assistant_messages: what a person and the agent wrote,
-- after redaction, with the cards it showed. What its lookups returned is not
-- kept. The id of a chat is made by the browser, so it is unique for its person
-- only. Messages older than 30 days are swept, and a chat with them. Nobody but
-- the person can read them through the API.
--
-- assistant_turn_stops: the person pressed Stop. Swept after a day.
--
-- ai_usage: what each model call cost, in millionths of a US dollar. No text of
-- anybody. account is the user id as text and has no foreign key: a deleted
-- account must not lower what the server spent today.

CREATE TABLE app.assistant_chats (
    user_id uuid NOT NULL,
    id uuid NOT NULL,
    title text NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT assistant_chats_pk PRIMARY KEY (user_id, id),
    CONSTRAINT assistant_chats_user_fk FOREIGN KEY (user_id) REFERENCES app.users (id) ON DELETE CASCADE
);

CREATE INDEX assistant_chats_updated_idx ON app.assistant_chats (updated_at);

CREATE TABLE app.assistant_messages (
    user_id uuid NOT NULL,
    chat_id uuid NOT NULL,
    seq integer NOT NULL,
    turn_id uuid NOT NULL,
    role text NOT NULL,
    body text NOT NULL,
    parts jsonb NOT NULL,
    ended text NOT NULL,
    created_at timestamptz NOT NULL,
    CONSTRAINT assistant_messages_pk PRIMARY KEY (user_id, chat_id, seq),
    CONSTRAINT assistant_messages_role_chk CHECK (role IN ('user', 'assistant')),
    CONSTRAINT assistant_messages_chat_fk FOREIGN KEY (user_id, chat_id) REFERENCES app.assistant_chats (user_id, id) ON DELETE CASCADE
);

CREATE INDEX assistant_messages_created_idx ON app.assistant_messages (created_at);

CREATE TABLE app.assistant_turn_stops (
    user_id uuid NOT NULL,
    turn_id uuid NOT NULL,
    stopped_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT assistant_turn_stops_pk PRIMARY KEY (user_id, turn_id),
    CONSTRAINT assistant_turn_stops_user_fk FOREIGN KEY (user_id) REFERENCES app.users (id) ON DELETE CASCADE
);

CREATE TABLE app.ai_usage (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account text NOT NULL,
    plan text NOT NULL,
    surface text NOT NULL,
    model text NOT NULL,
    call_site text NOT NULL,
    action text NOT NULL,
    run_key text NOT NULL,
    input_tokens bigint NOT NULL,
    output_tokens bigint NOT NULL,
    cache_read_tokens bigint NOT NULL,
    cache_write_5m_tokens bigint NOT NULL,
    cache_write_1h_tokens bigint NOT NULL,
    web_searches bigint NOT NULL,
    estimated boolean NOT NULL,
    cost_micro_usd bigint NOT NULL,
    at timestamptz NOT NULL
);

CREATE INDEX ai_usage_account_idx ON app.ai_usage (account, at);
CREATE INDEX ai_usage_plan_idx ON app.ai_usage (plan, at);

REVOKE ALL ON TABLE app.assistant_chats, app.assistant_messages, app.assistant_turn_stops, app.ai_usage FROM deploybot_api;
GRANT SELECT, INSERT, DELETE ON TABLE app.assistant_chats, app.assistant_messages, app.assistant_turn_stops, app.ai_usage TO deploybot_api;
GRANT UPDATE (updated_at) ON TABLE app.assistant_chats TO deploybot_api;
