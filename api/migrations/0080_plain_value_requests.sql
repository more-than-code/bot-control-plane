-- Plain value requests (api-v1 v1.128, spec
-- docs/spec-plain-value-requests.md, DD eny8): a value request can ask for a
-- value that is not a secret, for an env set or for one image entry. Applied
-- only by `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching
-- rollback is 0080_plain_value_requests.down.sql. --migrate does not apply
-- *.down.sql. (No semicolon or apostrophe in these comments: splitSQL does
-- not skip comments.)
--
-- plain is fixed when the request is made. entry_id is set instead of
-- set_name when the value goes to the own env of an entry, and the request
-- goes away with the entry. The value itself is still never stored here.
-- deploybot_api already has table-level SELECT, INSERT and DELETE on
-- app.env_value_requests (0018), which cover new columns, and no UPDATE on
-- them: nothing changes the kind of a request.

ALTER TABLE app.env_value_requests
    ADD COLUMN plain boolean NOT NULL DEFAULT false,
    ADD COLUMN entry_id uuid NULL CONSTRAINT env_value_requests_entry_fk REFERENCES app.catalog_entries (id) ON DELETE CASCADE,
    ALTER COLUMN set_name DROP NOT NULL,
    ADD CONSTRAINT env_value_requests_place_chk CHECK ((set_name IS NULL) <> (entry_id IS NULL)),
    ADD CONSTRAINT env_value_requests_entry_plain_chk CHECK (entry_id IS NULL OR plain),
    ADD CONSTRAINT env_value_requests_plain_generate_chk CHECK (NOT plain OR generate_kind IS NULL);

CREATE INDEX env_value_requests_entry_idx ON app.env_value_requests (entry_id) WHERE entry_id IS NOT NULL;
