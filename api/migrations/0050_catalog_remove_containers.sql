-- Remove an entry containers before and after the entry is deleted
-- (api-v1 v1.79, spec docs/spec-remove-entry-containers.md section 6, DD
-- f76v). Applied only by `bot-api-server --migrate` (SET ROLE
-- deploybot_owner). The matching rollback is
-- 0050_catalog_remove_containers.down.sql. --migrate does not apply
-- *.down.sql. (No semicolon or apostrophe in these comments: splitSQL does
-- not skip comments.)
--
-- A delegated delete plan may carry the body {"remove_containers": true}.
-- The hosts are read again at confirm, so the plan stores no host list.
-- A remove_leftover plan removes the container of a deleted entry on one
-- host: entry_name is the deleted name, body and base_spec_hash are NULL,
-- and host_id is required for it and NULL for every other action. No new
-- grant: deploybot_api already reads, inserts and marks rows of this
-- table (0013), and table-level INSERT covers the new column.

ALTER TABLE app.catalog_write_confirmations
    ADD COLUMN host_id uuid,
    ADD CONSTRAINT catalog_write_confirmations_host_fk
        FOREIGN KEY (host_id) REFERENCES app.hosts (id) ON DELETE CASCADE,
    DROP CONSTRAINT catalog_write_confirmations_action_chk,
    DROP CONSTRAINT catalog_write_confirmations_shape_chk,
    ADD CONSTRAINT catalog_write_confirmations_action_chk
        CHECK (action IN ('create', 'update', 'delete', 'clone', 'remove_leftover')),
    ADD CONSTRAINT catalog_write_confirmations_shape_chk CHECK (
        (action = 'create' AND body IS NOT NULL AND base_spec_hash IS NULL AND host_id IS NULL)
        OR (action = 'update' AND body IS NOT NULL AND base_spec_hash IS NOT NULL AND host_id IS NULL)
        OR (action = 'delete' AND (body IS NULL OR body = '{"remove_containers": true}'::jsonb)
            AND base_spec_hash IS NOT NULL AND host_id IS NULL)
        OR (action = 'clone' AND body IS NOT NULL AND base_spec_hash IS NOT NULL AND host_id IS NULL)
        OR (action = 'remove_leftover' AND body IS NULL AND base_spec_hash IS NULL AND host_id IS NOT NULL)
    );
