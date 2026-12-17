-- Hand-run rollback for 0050_catalog_remove_containers.sql. --migrate does not apply this file.
-- Pending remove_leftover plans and delete plans that remove containers
-- are deleted first. That is harmless: nothing was applied yet, and an
-- agent asks for a new plan. Roll the API back first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0050 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0050_catalog_remove_containers.sql';

BEGIN;

DELETE FROM app.catalog_write_confirmations
WHERE action = 'remove_leftover' OR (action = 'delete' AND body IS NOT NULL);

ALTER TABLE app.catalog_write_confirmations
    DROP CONSTRAINT catalog_write_confirmations_action_chk,
    DROP CONSTRAINT catalog_write_confirmations_shape_chk,
    DROP CONSTRAINT IF EXISTS catalog_write_confirmations_host_fk,
    DROP COLUMN IF EXISTS host_id,
    ADD CONSTRAINT catalog_write_confirmations_action_chk CHECK (action IN ('create', 'update', 'delete', 'clone')),
    ADD CONSTRAINT catalog_write_confirmations_shape_chk CHECK (
        (action = 'create' AND body IS NOT NULL AND base_spec_hash IS NULL)
        OR (action = 'update' AND body IS NOT NULL AND base_spec_hash IS NOT NULL)
        OR (action = 'delete' AND body IS NULL AND base_spec_hash IS NOT NULL)
        OR (action = 'clone' AND body IS NOT NULL AND base_spec_hash IS NOT NULL)
    );

COMMIT;
