-- Several hosts in one setup request (api-v1 v1.105, spec
-- docs/spec-setup-several-hosts.md). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching
-- rollback is 0065_setup_request_hosts.down.sql. --migrate does not
-- apply *.down.sql. (No semicolon or apostrophe in these comments:
-- splitSQL does not skip comments.)
--
-- hosts is empty for a request with one host, which keeps using host_id, or
-- with none. For several it lists each one as id and name (the name when the
-- request was made), and host_id is null. The list is not a foreign key: a
-- host removed later is refused when the request is approved.

ALTER TABLE app.setup_requests
    ADD COLUMN hosts jsonb NOT NULL DEFAULT '[]',
    ADD CONSTRAINT setup_requests_hosts_chk CHECK (jsonb_typeof(hosts) = 'array');

-- INSERT and SELECT are granted on the whole table since 0046.
GRANT UPDATE (hosts) ON TABLE app.setup_requests TO deploybot_api;
