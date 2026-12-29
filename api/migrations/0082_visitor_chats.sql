-- What visitors ask (api-v1 v1.133, spec docs/spec-visitor-questions.md, DD
-- 2wgo). Applied only by `bot-api-server --migrate` (SET ROLE
-- deploybot_owner). The matching rollback is 0082_visitor_chats.down.sql.
-- --migrate does not apply *.down.sql. (No semicolon or apostrophe in these
-- comments: splitSQL does not skip comments.)
--
-- visitor_chats: ended chats of the landing page and the demo, for 30 days.
-- Nothing here says who wrote one: day is the day the API received it, and id
-- is random, so that the order of arrival is not kept either. dropped is how
-- many chats the demo server lost since the one before. size is the bytes of
-- text in turns, for the limit over all chats.
--
-- visitor_summaries: one row a week, by the first day it covers. The row is
-- written before the model is asked, so that a restart asks and mails once.
-- result is null until the summary is made.
--
-- visitor_chat_key: at most one row, the SHA-256 of the key with which the demo
-- server hands chats over. No row means that nothing is kept.

CREATE TABLE app.visitor_chats (
    id text PRIMARY KEY,
    chat text NOT NULL,
    language text NOT NULL,
    day date NOT NULL,
    turns jsonb NOT NULL,
    size integer NOT NULL,
    dropped integer NOT NULL,
    CONSTRAINT visitor_chats_id_len CHECK (octet_length(id) BETWEEN 16 AND 64),
    CONSTRAINT visitor_chats_turns_array CHECK (jsonb_typeof(turns) = 'array'),
    CONSTRAINT visitor_chats_size_positive CHECK (size > 0),
    CONSTRAINT visitor_chats_dropped_positive CHECK (dropped >= 0)
);

CREATE INDEX visitor_chats_day_idx ON app.visitor_chats (day, id);

CREATE TABLE app.visitor_summaries (
    week date PRIMARY KEY,
    started_at timestamptz NOT NULL,
    result jsonb,
    mailed_at timestamptz
);

CREATE TABLE app.visitor_chat_key (
    one boolean PRIMARY KEY DEFAULT true,
    key_hash bytea NOT NULL,
    made_at timestamptz NOT NULL,
    CONSTRAINT visitor_chat_key_one CHECK (one),
    CONSTRAINT visitor_chat_key_hash_len CHECK (octet_length(key_hash) = 32)
);

REVOKE ALL ON TABLE app.visitor_chats, app.visitor_summaries, app.visitor_chat_key FROM deploybot_api;
GRANT SELECT, INSERT, DELETE ON TABLE app.visitor_chats TO deploybot_api;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE app.visitor_summaries, app.visitor_chat_key TO deploybot_api;
