-- Hand-run rollback for 0093_relay_owners.sql. --migrate does not apply this
-- file. Roll the API back first. It stops, and changes nothing, while two
-- relays name the same server: remove the draft first. Who set a relay up is
-- forgotten.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0093 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0093_relay_owners.sql';

BEGIN;

DROP INDEX IF EXISTS app.relays_server_idx;
DROP INDEX IF EXISTS app.relays_server_uq;
ALTER TABLE app.relays
    DROP COLUMN IF EXISTS proven_at,
    DROP COLUMN IF EXISTS set_by,
    ADD CONSTRAINT relays_server_uq UNIQUE (server_id);

COMMIT;
