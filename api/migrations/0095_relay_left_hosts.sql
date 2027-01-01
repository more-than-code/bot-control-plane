-- Hosts that an SSH relay left (api-v1 v1.158, spec
-- docs/spec-relay-left-hosts.md, DD z0xl). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching rollback
-- is 0095_relay_left_hosts.down.sql. (No semicolon or apostrophe in these
-- comments: splitSQL does not skip comments.)
--
-- A row is a host that stopped being the relay host of its organization. It
-- still has that setup until the removal block has run there, which only a
-- person can say. left_at is the last time it left.

CREATE TABLE app.relay_left_hosts (
    org_id uuid NOT NULL,
    host_id uuid NOT NULL,
    left_at timestamptz NOT NULL,
    PRIMARY KEY (org_id, host_id),
    CONSTRAINT relay_left_hosts_org_fk FOREIGN KEY (org_id) REFERENCES app.orgs (id) ON DELETE CASCADE,
    CONSTRAINT relay_left_hosts_host_fk FOREIGN KEY (host_id) REFERENCES app.hosts (id) ON DELETE CASCADE
);
CREATE INDEX relay_left_hosts_host_idx ON app.relay_left_hosts (host_id);

REVOKE ALL ON TABLE app.relay_left_hosts FROM PUBLIC;
REVOKE ALL ON TABLE app.relay_left_hosts FROM deploybot_api;
GRANT SELECT, INSERT, DELETE ON TABLE app.relay_left_hosts TO deploybot_api;
GRANT UPDATE (left_at) ON TABLE app.relay_left_hosts TO deploybot_api;
