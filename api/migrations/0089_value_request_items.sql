-- Value requests for several values (api-v1 v1.147, spec
-- docs/spec-fill-several-values.md, DD 1r1b): one request can name several
-- keys of one env set or one image entry, answered together. Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching rollback
-- is 0089_value_request_items.down.sql. --migrate does not apply *.down.sql.
-- (No semicolon or apostrophe in these comments: splitSQL does not skip
-- comments.)
--
-- items is a list of {key, plain, generate_kind, generate_length} and replaces
-- key, which is null then. A request for one key is stored as before. An entry
-- request with items may mix plain values with private secrets. No value is
-- ever stored here. deploybot_api already has table-level SELECT, INSERT and
-- DELETE on app.env_value_requests (0018), which cover a new column, and no
-- UPDATE on it: nothing changes what a request asks for.

ALTER TABLE app.env_value_requests
    ADD COLUMN items jsonb NULL,
    ALTER COLUMN key DROP NOT NULL,
    DROP CONSTRAINT env_value_requests_entry_plain_chk,
    ADD CONSTRAINT env_value_requests_entry_plain_chk CHECK (entry_id IS NULL OR plain OR items IS NOT NULL),
    ADD CONSTRAINT env_value_requests_key_items_chk CHECK ((key IS NULL) <> (items IS NULL)),
    ADD CONSTRAINT env_value_requests_items_chk CHECK (items IS NULL OR jsonb_typeof(items) = 'array');
