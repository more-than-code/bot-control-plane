-- Hand-run rollback for 0082_visitor_chats.sql. --migrate does not apply this
-- file. The kept chats, their summaries and the demo server's key are lost.
-- Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0082 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0082_visitor_chats.sql';

BEGIN;

DROP TABLE IF EXISTS app.visitor_chat_key;
DROP TABLE IF EXISTS app.visitor_summaries;
DROP TABLE IF EXISTS app.visitor_chats;

COMMIT;
