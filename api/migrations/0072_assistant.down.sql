-- Hand-run rollback for 0072_assistant.sql. --migrate does not apply this file.
-- The chats people had with the assistant are lost here, and the record of what
-- the model calls cost: after a later up the spending limits count from zero.
-- Roll the API back first, or take its BOT_ASSISTANT_API_KEY away.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0072 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0072_assistant.sql';

BEGIN;

DROP TABLE IF EXISTS app.assistant_messages;
DROP TABLE IF EXISTS app.assistant_chats;
DROP TABLE IF EXISTS app.assistant_turn_stops;
DROP TABLE IF EXISTS app.ai_usage;

COMMIT;
