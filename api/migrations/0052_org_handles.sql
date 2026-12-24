-- Unique organization names (api-v1 v1.85, DD kbmy, spec
-- docs/spec-org-names.md). First come, first served, under the rules of
-- product-kit server/handle. Additive: no older table changes.
--
-- A row is a name for good. Its org keeps it after a change, and it stays
-- taken when the org is deleted, so nobody else gets it. org_id NULL is a
-- name held from everyone. current is the name the org has now.

CREATE TABLE app.org_handles (
    name text PRIMARY KEY,
    org_id uuid NULL REFERENCES app.orgs (id) ON DELETE SET NULL,
    current boolean NOT NULL DEFAULT false,
    taken_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_handles_name_chk CHECK (length(name) <= 39 AND name ~ '^[a-z0-9]+(-[a-z0-9]+)*$')
);

CREATE UNIQUE INDEX org_handles_one_current ON app.org_handles (org_id) WHERE current;
CREATE INDEX org_handles_org_idx ON app.org_handles (org_id);

-- The name is on the reserved list of the kit, so its owner cannot take it
-- in the console. An installation without that org gets no row.
INSERT INTO app.org_handles (name, org_id, current)
SELECT slug, id, true FROM app.orgs
WHERE slug = 'more-than-code' AND deleted_at IS NULL;

-- Default privileges give the API role every right on a new table. It must
-- not move a name to another org or delete one.
REVOKE ALL ON TABLE app.org_handles FROM deploybot_api;

GRANT SELECT, INSERT ON TABLE app.org_handles TO deploybot_api;
GRANT UPDATE (current, taken_at) ON TABLE app.org_handles TO deploybot_api;
