-- Relays that the owner of an organization sets up (api-v1 v1.156, spec
-- docs/spec-ssh-relay-setup.md, DD zww3). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching rollback
-- is 0093_relay_owners.down.sql. (No semicolon or apostrophe in these
-- comments: splitSQL does not skip comments.)
--
-- proven_at: when the server that the row names first connected as this relay.
-- Before that the row is a draft, and a server id in a draft keeps nobody else
-- from using it. A relay that exists already counts as proven.
--
-- set_by: who set the relay up in the Google project it has now, null once the
-- account is gone.

ALTER TABLE app.relays
    ADD COLUMN proven_at timestamptz,
    ADD COLUMN set_by uuid,
    DROP CONSTRAINT relays_server_uq,
    ADD CONSTRAINT relays_set_by_fk FOREIGN KEY (set_by) REFERENCES app.users (id) ON DELETE SET NULL;

UPDATE app.relays r SET proven_at = COALESCE(r.last_seen_at, r.created_at),
    set_by = (SELECT m.user_id FROM app.org_members m WHERE m.org_id = r.org_id AND m.role = 'owner');

CREATE UNIQUE INDEX relays_server_uq ON app.relays (server_id) WHERE proven_at IS NOT NULL;
CREATE INDEX relays_server_idx ON app.relays (server_id);

GRANT UPDATE (proven_at, set_by) ON TABLE app.relays TO deploybot_api;
