-- api-v1 v1.66 (spec docs/spec-catalog-clone.md): a delegated (MCP) clone of
-- a catalog entry is a plan in app.catalog_write_confirmations with action
-- clone. entry_name is the new entry, base_spec_hash the source entry spec
-- hash at plan time, and body is {"source": name}. No new grant: the API
-- already reads, inserts and marks rows of this table. Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching
-- rollback is 0043_catalog_clone_confirmations.down.sql. --migrate does not
-- apply *.down.sql. (No semicolon or apostrophe in these comments: splitSQL
-- does not skip comments.)

ALTER TABLE app.catalog_write_confirmations
    DROP CONSTRAINT catalog_write_confirmations_action_chk,
    DROP CONSTRAINT catalog_write_confirmations_shape_chk,
    ADD CONSTRAINT catalog_write_confirmations_action_chk CHECK (action IN ('create', 'update', 'delete', 'clone')),
    ADD CONSTRAINT catalog_write_confirmations_shape_chk CHECK (
        (action = 'create' AND body IS NOT NULL AND base_spec_hash IS NULL)
        OR (action = 'update' AND body IS NOT NULL AND base_spec_hash IS NOT NULL)
        OR (action = 'delete' AND body IS NULL AND base_spec_hash IS NOT NULL)
        OR (action = 'clone' AND body IS NOT NULL AND base_spec_hash IS NOT NULL)
    );
