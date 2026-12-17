-- Generated value requests (api-v1 v1.78, spec
-- docs/spec-request-generated-value.md, DD 3qbu): a value request can ask
-- the fill page to open on Generate with a kind set. Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching
-- rollback is 0047_value_request_generate.down.sql. --migrate does not
-- apply *.down.sql. (No semicolon or apostrophe in these comments:
-- splitSQL does not skip comments.)
--
-- generate_kind is NULL when the request did not ask for a generated
-- value. generate_length is only for kind password (16 to 64), NULL for
-- the default length and for the fixed-size kinds. The value itself is
-- still never stored here. deploybot_api already has table-level SELECT
-- and INSERT on app.env_value_requests (0018), which cover new columns.

ALTER TABLE app.env_value_requests
    ADD COLUMN generate_kind text,
    ADD COLUMN generate_length int,
    ADD CONSTRAINT env_value_requests_generate_kind_chk
        CHECK (generate_kind IS NULL OR generate_kind IN ('password', 'hex', 'base64url')),
    ADD CONSTRAINT env_value_requests_generate_length_chk
        CHECK (generate_length IS NULL OR (generate_kind = 'password' AND generate_length BETWEEN 16 AND 64));
