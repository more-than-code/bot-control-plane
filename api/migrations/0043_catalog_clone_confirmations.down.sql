-- Hand-run rollback for 0043_catalog_clone_confirmations.sql. --migrate does not apply this file.
-- Pending clone plans are deleted first. That is harmless: nothing was
-- applied yet, and an agent asks for a new plan. Entries made by clone are
-- ordinary entries and stay. Roll back the API first.
--
-- Run as deploybot_owner. After this script, delete the applied row before
-- --migrate will run 0043 again:
--
--   DELETE FROM app.schema_migrations WHERE name = '0043_catalog_clone_confirmations.sql';

BEGIN;

DELETE FROM app.catalog_write_confirmations WHERE action = 'clone';

ALTER TABLE app.catalog_write_confirmations
    DROP CONSTRAINT catalog_write_confirmations_action_chk,
    DROP CONSTRAINT catalog_write_confirmations_shape_chk,
    ADD CONSTRAINT catalog_write_confirmations_action_chk CHECK (action IN ('create', 'update', 'delete')),
    ADD CONSTRAINT catalog_write_confirmations_shape_chk CHECK (
        (action = 'create' AND body IS NOT NULL AND base_spec_hash IS NULL)
        OR (action = 'update' AND body IS NOT NULL AND base_spec_hash IS NOT NULL)
        OR (action = 'delete' AND body IS NULL AND base_spec_hash IS NOT NULL)
    );

COMMIT;
